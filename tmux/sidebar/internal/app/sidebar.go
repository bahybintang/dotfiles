package app

import (
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/claude"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ipc"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/tmux"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

// Pane widths: ui.CollapsedWidth, and expandedWidth() for the rest.
const (
	collapseAfter = 1500 * time.Millisecond
	doubleClick   = 400 * time.Millisecond
	spinEvery     = 120 * time.Millisecond
	flashFor      = time.Second
)

// runner runs tmux command lines and returns each reply block.
type runner interface {
	Run(cmds ...string) ([][]string, error)
}

type press struct {
	hit    ui.Hit
	button int
	x, y   int
	width  int // pane width at the press: the geometry hit was tested in
}

type menuReq struct {
	hit  ui.Hit
	x, y int
}

type click struct {
	row string // window id
	at  time.Time
}

// Sidebar is the process running in the sidebar pane.
type Sidebar struct {
	sid, self, exe string
	sessName       string
	ctl            *tmux.Control
	tm             runner // runs tmux commands: ctl, or a recorder in tests
	term           *ui.Term
	sock           *ipc.Conn
	sockPath       string
	watcher        *claude.Watcher
	stale          *claude.StaleChecker
	home           string

	w, h       int
	snap       Snapshot
	rows       []ui.Row
	sessions   []claude.Session
	staleN     int
	lastActive map[string]string
	badges     map[string]string
	byPane     map[string][]claude.Session
	wasBusy    map[string]bool // windows whose Claude was busy at the last build
	wasBusyP   map[string]bool // panes whose Claude was busy at the last build
	borderSync bool

	// pinned: expanded and tiled beside the panes, the default; false
	// when the user collapsed the sidebar to the rail
	// (@tmux_sidebar_collapsed, global, so it survives a restart).
	// expanded: drawn at expW, tiled (pinned) or as the hover overlay.
	expanded, pinned bool
	expW             int // @tmux_sidebar_width, clamped
	geom             ui.Geometry
	geomOK           bool // geom is the frame on screen
	lastMouse        time.Time
	mouseX, mouseY   int // last pointer cell, to re-hit-test after a resize
	hover            int
	hoverPane        int
	hoverPlus        bool
	hoverSearch      bool
	hoverButton      bool
	pressed          *press
	dragTo           int
	lastClick        click
	edit             *ui.Edit
	editWin          string
	editPane         string // pane id when the edit renames a pane
	editReturn       bool   // the edit came from a key binding: give focus back after
	flash            string
	menuReq          *menuReq
	menuOpen         bool // a menu may be on screen: do not collapse under it
	menuAt           time.Time
	spin             int
	clickSeq         string // last @tmux_sidebar_click seen; "" before the first report
	clickSeen        bool

	// Keyboard mode: the sidebar has tmux's focus and keeps the overlay
	// open, with a cursor (curWin, and curPane on a pane row).
	kbd             bool
	kbdAt           time.Time
	curWin, curPane string
	curLost         bool   // the cursor's row vanished: no cursor until j/k/gg/G
	reqClient       string // the client whose key binding or menu sent this msg
	search          *ui.Search
	pendingG        bool      // "g" pressed, waiting for the second
	ownSelect       time.Time // the sidebar's own last select-pane
	focusInAt       time.Time
	followed        bool // moved windows since the last reconcile

	collapseC chan struct{}
	flashC    chan struct{}
	minuteC   chan struct{}
	resolvedC chan struct{}
	focusC    chan struct{}
	collapseT *time.Timer
	flashT    *time.Timer
	spinT     *time.Ticker
	quit      bool
}

// RunUI is `tmux-sidebar ui <session-id>`.
func RunUI(args []string) int {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "usage: tmux-sidebar ui <session-id>")
		return 2
	}
	s := &Sidebar{
		sid:        args[0],
		self:       os.Getenv("TMUX_PANE"),
		lastActive: map[string]string{},
		badges:     map[string]string{},
		hover:      -1,
		hoverPane:  -1,
		dragTo:     -1,
		collapseC:  make(chan struct{}, 1),
		flashC:     make(chan struct{}, 1),
		minuteC:    make(chan struct{}, 1),
		resolvedC:  make(chan struct{}, 1),
		focusC:     make(chan struct{}, 1),
	}
	if _, err := tmux.ResolveSocket(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	s.exe, _ = os.Executable()
	s.home, _ = os.UserHomeDir()
	capLog()
	return s.run()
}

func signal1(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

func (s *Sidebar) run() (code int) {
	defer func() {
		if r := recover(); r != nil {
			buf := make([]byte, 8192)
			buf = buf[:runtime.Stack(buf, false)]
			logf("panic: %v\n%s", r, buf)
			code = 1
		}
		s.cleanup()
	}()
	var err error
	if s.term, err = ui.Open(); err != nil {
		logf("terminal: %v", err)
		return 1
	}
	s.w, s.h = s.term.Size()
	if s.ctl, err = tmux.Dial(s.sid); err != nil {
		logf("control: %v", err)
		return 1
	}
	s.tm = s.ctl
	s.sockPath = ipc.Path(ipc.ServerKey(tmux.SocketPath()), s.sid)
	if s.sock, err = ipc.Listen(s.sockPath); err != nil {
		logf("socket: %v", err)
	}
	s.stale = claude.NewStaleChecker()
	if w, err := claude.Watch(claude.Dir()); err == nil {
		s.watcher = w
	}
	s.init()

	inputC := make(chan []byte, 16)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := s.term.Read(buf)
			if err != nil {
				close(inputC)
				return
			}
			b := make([]byte, n)
			copy(b, buf[:n])
			inputC <- b
		}
	}()
	msgC := make(chan string, 32)
	if s.sock != nil {
		go func() {
			buf := make([]byte, 1024)
			for {
				n, err := s.sock.Read(buf)
				if err != nil {
					return
				}
				msgC <- string(buf[:n])
			}
		}()
	}
	sigC := make(chan os.Signal, 4)
	signal.Notify(sigC, syscall.SIGWINCH, syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT)
	var watchC chan struct{}
	if s.watcher != nil {
		watchC = s.watcher.C
	}
	s.scheduleMinute()
	var rest []byte

	s.reloadClaude()
	s.sync()
	s.render()
	for !s.quit {
		var spinC <-chan time.Time
		if s.spinT != nil {
			spinC = s.spinT.C
		}
		dirty := false
		select {
		case ev := <-s.ctl.Events:
			dirty = s.onEvent(ev)
			// Coalesce a burst (window switch = several notifications).
			for more := true; more; {
				select {
				case ev := <-s.ctl.Events:
					dirty = s.onEvent(ev) || dirty
				default:
					more = false
				}
			}
		case <-s.ctl.Done:
			return 0
		case m := <-msgC:
			dirty = s.onMessage(strings.TrimSpace(m))
		case b, ok := <-inputC:
			if !ok {
				return 0
			}
			var evs []ui.Input
			evs, rest = ui.Parse(append(rest, b...))
			for _, e := range evs {
				if s.onInput(e) {
					dirty = true
				}
			}
		case sig := <-sigC:
			if sig == syscall.SIGWINCH {
				s.w, s.h = s.term.Size()
				s.term.Invalidate()
				s.refreshHover()
			} else {
				return 0
			}
		case <-watchC:
			s.reloadClaude()
		case <-s.resolvedC:
			s.staleN = s.stale.Count(s.sessions, nil)
		case <-s.collapseC:
			dirty = s.onCollapseTimer()
		case <-s.focusC:
			dirty = true // reconcile hands back focus nobody asked for
		case <-s.flashC:
			s.flash = ""
		case <-s.minuteC:
			s.onMinute()
			s.scheduleMinute()
		case <-spinC:
			s.spin++
		}
		if dirty {
			s.sync()
		}
		if r := s.menuReq; r != nil {
			s.menuReq = nil
			s.render()
			s.menu(r.hit, r.x, s.menuLine(r.hit, r.y))
			s.menuOpen, s.menuAt = true, time.Now()
		}
		s.render()
	}
	return 0
}

const (
	logName = "sidebar.log"
	logKeep = 256 << 10 // sidebar.log is cut to its last 256 KB at start
)

// capLog trims sidebar.log once per sidebar start.
func capLog() {
	if f, err := ipc.OpenLog(logName, logKeep, logKeep); err == nil {
		f.Close()
	}
}

func logf(format string, a ...any) {
	f, err := ipc.OpenLog(logName, 0, 0)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, time.Now().Format(time.RFC3339)+" "+format+"\n", a...)
}

func (s *Sidebar) init() {
	out, _ := s.tm.Run(
		"display -p -t "+s.sid+" '#{session_name}'",
		"show -gqv @pane_status_fmt",
		// tmux.conf's MouseDown1Pane bumps this on every click in a user
		// pane; the change arrives as %subscription-changed (within a
		// second). It is the only signal for a click on a pane that is
		// already active.
		"refresh-client -B "+tmux.Quote(clickSub+"::#{@tmux_sidebar_click}"),
	)
	if len(out) > 0 && len(out[0]) > 0 {
		s.sessName = out[0][0]
	}
	s.borderSync = len(out) > 1 && len(out[1]) > 0 && out[1][0] != ""
	if o, err := s.tm.Run(optsCmd(s.sid)); err == nil && len(o) > 0 {
		s.applyOpts(o[0])
	}
	if s.self != "" {
		s.tm.Run(
			"set -p -t "+s.self+" @tmux_sidebar 1",
			"set -p -t "+s.self+" @tmux_sidebar_role "+RoleSidebar,
			"select-pane -t "+s.self+" -T tmux-sidebar",
		)
	}
	// The binary owns the status bar: off while a sidebar runs (tmux.conf
	// turns it back on when the last sidebar pane goes).
	s.tm.Run("set -g status off")
}

func (s *Sidebar) cleanup() {
	if s.term != nil {
		s.term.Close()
	}
	if s.sock != nil {
		s.sock.Close()
		os.Remove(s.sockPath)
	}
	if s.ctl != nil {
		s.ctl.Close()
	}
	// Restore the status bar unless another session still has a sidebar.
	out, err := tmux.Run("list-panes", "-a", "-F", "#{pane_id} #{@tmux_sidebar_role}")
	if err != nil {
		return
	}
	for _, l := range tmux.Lines(out) {
		f := strings.Fields(l)
		if len(f) == 2 && f[1] == RoleSidebar && f[0] != s.self {
			return
		}
	}
	tmux.Run("set", "-g", "status", "on")
}

func (s *Sidebar) scheduleMinute() {
	now := time.Now()
	next := now.Truncate(time.Minute).Add(time.Minute)
	time.AfterFunc(next.Sub(now)+50*time.Millisecond, func() { signal1(s.minuteC) })
}

func (s *Sidebar) onMinute() {
	// The process lives for days: hand freed pages back once a minute. Not
	// a memory limit: a limit under the runtime's own footprint (RSS idles
	// near 9 MB) turned each mouse motion into about four GCs.
	debug.FreeOSMemory()
	if runtime.GOOS == "linux" {
		s.reloadClaude() // no pid-exit events there
	}
	s.staleN = s.stale.Count(s.sessions, func() { signal1(s.resolvedC) })
	// tmux-continuum autosaves from a #() in status-right, which never runs
	// with the status bar off. Its script throttles itself.
	cs := s.home + "/.tmux/plugins/tmux-continuum/scripts/continuum_save.sh"
	if st, err := os.Stat(cs); err == nil && st.Mode()&0o111 != 0 {
		s.tm.Run("run -b " + tmux.Quote(tmux.EscapeFormat(tmux.ShellQuote(cs))))
	}
}

func (s *Sidebar) reloadClaude() {
	s.sessions = claude.Load(claude.Dir())
	if s.watcher != nil {
		pids := make([]int, 0, len(s.sessions))
		for _, c := range s.sessions {
			pids = append(pids, c.Pid)
		}
		s.watcher.WatchPids(pids)
	}
	s.staleN = s.stale.Count(s.sessions, func() { signal1(s.resolvedC) })
	s.buildRows()
}

// clickSub is the control-mode subscription to @tmux_sidebar_click.
const clickSub = "tmux_sidebar_click"

// outsideClickGrace keeps the overlay open when a click elsewhere is
// reported while the pointer is (again) over the sidebar.
const outsideClickGrace = 300 * time.Millisecond

// onEvent reports whether tmux state must be reloaded.
func (s *Sidebar) onEvent(ev tmux.Event) bool {
	switch ev.Name {
	case "output", "extended-output", "begin", "end":
		return false
	case "subscription-changed":
		// %subscription-changed name $s @w idx %p ... : value
		if len(ev.Args) == 0 || ev.Args[0] != clickSub {
			return false
		}
		v := ""
		for i, a := range ev.Args {
			if a == ":" {
				v = strings.Join(ev.Args[i+1:], " ")
				break
			}
		}
		return s.onOutsideClick(v)
	case "session-window-changed":
		// The sidebar is about to follow into another window: a mouse-up
		// for a press made in the old one never arrives.
		s.pressed, s.dragTo = nil, -1
	case "window-pane-changed":
		if len(ev.Args) == 2 && ev.Args[1] != s.self {
			if time.Since(s.ownSelect) < ownSelectGrace {
				break // the sidebar's own select-pane
			}
			// Focus left the sidebar (a click on a pane, a pane key).
			if s.kbd || s.edit != nil {
				s.exitKbd(false)
			}
			// A click in another pane collapses the overlay.
			if s.expanded && !s.pinned && time.Since(s.lastMouse) > 300*time.Millisecond {
				s.expanded = false
			}
		}
	}
	return true
}

// onOutsideClick handles a new @tmux_sidebar_click value: the user
// clicked a pane that is not the sidebar's, so the overlay collapses. The
// first report is the value at subscription time, not a click.
func (s *Sidebar) onOutsideClick(v string) bool {
	first, prev := !s.clickSeen, s.clickSeq
	s.clickSeen, s.clickSeq = true, v
	if first || v == prev {
		return false
	}
	if s.kbd {
		if time.Since(s.kbdAt) < kbdClickGrace {
			return false // from a click before the sidebar took focus
		}
		s.exitKbd(false)
		return true
	}
	if !s.expanded || s.pinned || s.edit != nil || time.Since(s.lastMouse) < outsideClickGrace {
		return false
	}
	s.expanded = false
	s.hover, s.hoverPlus = -1, false
	s.pressed, s.dragTo = nil, -1
	return true
}

func (s *Sidebar) onMessage(m string) bool {
	f := strings.Fields(m)
	s.menuOpen = false
	if len(f) == 0 {
		return false
	}
	switch f[0] {
	case "quit":
		s.quit = true
		return false
	case "pin":
		s.toggleCollapsed()
	case "msg":
		if len(f) >= 2 {
			target := ""
			if len(f) >= 3 {
				target = f[2]
			}
			if len(f) >= 4 {
				s.reqClient = f[3]
			}
			s.menuAction(f[1], target)
			s.reqClient = ""
		}
	}
	return true // "refresh" and anything else: reload
}

// sync reloads tmux state and fixes whatever drifted, at most a few rounds.
func (s *Sidebar) sync() {
	for i := 0; i < 4; i++ {
		if !s.reload() {
			return
		}
		if !s.reconcile() {
			break
		}
	}
	s.buildRows()
	s.dropVanished()
}

// dropVanished ends an edit whose window or pane is gone, as Esc would,
// and drops a keyboard cursor whose row is gone: x or r must not land on
// whatever row slid into its place.
func (s *Sidebar) dropVanished() {
	if s.edit != nil {
		if _, _, ok := s.editTarget(); !ok {
			s.endEdit(false)
		}
	}
	if s.kbd && !s.curLost && (s.curWin != "" && s.rowIndex(s.curWin) < 0 || s.curPane != "" && s.snap.Pane(s.curPane) == nil) {
		s.curWin, s.curPane, s.curLost = "", "", true
	}
}

// editTarget is the edit's row, and pane item (-1 for a window), in rows.
func (s *Sidebar) editTarget() (i, j int, ok bool) {
	i, j = s.rowIndex(s.editWin), -1
	if i >= 0 && s.editPane != "" {
		j = paneIndex(s.rows[i], s.editPane)
	}
	return i, j, i >= 0 && (s.editPane == "" || j >= 0)
}

func (s *Sidebar) reload() bool {
	out, err := s.tm.Run(
		"list-windows -t "+s.sid+" -F "+tmux.Quote(windowFormat),
		"list-panes -s -t "+s.sid+" -F "+tmux.Quote(paneFormat),
		"list-clients -t "+s.sid+" -F "+tmux.Quote(clientFormat),
		optsCmd(s.sid),
	)
	if err != nil || len(out) < 4 {
		logf("reload: %v", err)
		if strings.Contains(fmt.Sprint(err), "can't find session") {
			s.quit = true
		}
		return false
	}
	snap, err := ParseSnapshot(out[0], out[1], out[2])
	if err != nil {
		// Keep the last good snapshot; the next event reloads again.
		logf("reload: %v", err)
		return false
	}
	s.snap = snap
	s.applyOpts(out[3])
	for _, p := range s.snap.Panes {
		if p.Active && p.Role == "" {
			s.lastActive[p.Window] = p.ID
		}
	}
	return true
}

// optsCmd reads the global sidebar options: collapsed, and the width.
func optsCmd(sid string) string {
	return "display -p -t " + sid + " '#{@tmux_sidebar_collapsed}\t#{@tmux_sidebar_width}'"
}

// Expanded width bounds for @tmux_sidebar_width.
const (
	minWidth = 28
	maxWidth = 80
)

// ExpandedWidth is @tmux_sidebar_width clamped to minWidth..maxWidth, or
// ui.ExpandedWidth when unset or not a number.
func ExpandedWidth(opt string) int {
	n, err := strconv.Atoi(strings.TrimSpace(opt))
	if err != nil || n <= 0 {
		return ui.ExpandedWidth
	}
	return min(max(n, minWidth), maxWidth)
}

// applyOpts takes the options line (another sidebar may have toggled).
func (s *Sidebar) applyOpts(lines []string) {
	l := ""
	if len(lines) > 0 {
		l = lines[0]
	}
	collapsed, width, _ := strings.Cut(l, "\t")
	s.expW = ExpandedWidth(width)
	pinned := collapsed != "1"
	if pinned != s.pinned {
		s.pinned = pinned
		s.expanded = pinned || s.kbd
	}
}

// toggleCollapsed is prefix+W and the ‹ / › button: collapse to the rail,
// or expand back to the tiled sidebar. The choice is a global option.
func (s *Sidebar) toggleCollapsed() {
	s.pinned = !s.pinned
	s.expanded = s.pinned || s.kbd
	if s.pinned {
		s.tm.Run("set -gu @tmux_sidebar_collapsed")
	} else {
		s.tm.Run("set -g @tmux_sidebar_collapsed 1")
		s.hover, s.hoverPane = -1, -1
	}
}

func (s *Sidebar) width() int {
	if s.expanded || s.pinned {
		return s.expandedWidth()
	}
	return ui.CollapsedWidth
}

func (s *Sidebar) expandedWidth() int {
	if s.expW == 0 {
		return ui.ExpandedWidth
	}
	return s.expW
}

// spacerWidth is the tiled pane under the sidebar: rail-wide, or the full
// overlay width while pinned (the user's panes make room for it).
func (s *Sidebar) spacerWidth() int {
	if s.pinned {
		return s.expandedWidth()
	}
	return ui.CollapsedWidth
}

func (s *Sidebar) syncBorder(win string) string {
	if !s.borderSync {
		return ""
	}
	return "set -wF -t " + win + " pane-border-status '#{E:@pane_status_fmt}'"
}

// reconcile makes tmux match the desired layout. It returns true when it
// changed something, so the caller reloads.
func (s *Sidebar) reconcile() bool {
	snap := s.snap
	if len(snap.RealClients()) == 0 {
		s.quit = true // detached: start brings us back on attach
		return false
	}
	me := snap.Pane(s.self)
	// Two sidebars after a start race: the older one (lower id) stays.
	for _, p := range snap.RolePanes("", RoleSidebar) {
		if p.ID != s.self && atoi(strings.TrimPrefix(p.ID, "%")) < atoi(strings.TrimPrefix(s.self, "%")) {
			s.quit = true
			s.tm.Run("kill-pane -t " + s.self)
			return false
		}
	}
	active := snap.ActiveWindow()
	if active == nil || me == nil {
		return false
	}
	var cmds []string
	for _, p := range snap.RolePanes("", RolePlaceholder) {
		cmds = append(cmds, "kill-pane -t "+p.ID)
	}
	for _, w := range snap.Windows {
		if len(snap.UserPanes(w.ID)) == 0 {
			// Only our panes are left: the user closed their last pane.
			// Close the window the way tmux would have.
			n := 0
			for _, p := range snap.Panes {
				if p.Window == w.ID {
					n++
				}
			}
			if w.Active && len(snap.Windows) > 1 {
				s.killActiveWindow(w.ID, n)
				return true
			}
			cmds = append(cmds, killIfOnlyRoles(w.ID, n))
			continue
		}
		if w.Zoomed {
			continue
		}
		spacers := snap.RolePanes(w.ID, RoleSpacer)
		if len(spacers) == 0 {
			s.createSpacer(w.ID)
			cmds = append(cmds, "") // force a reload
			continue
		}
		for _, sp := range spacers[1:] {
			cmds = append(cmds, "kill-pane -t "+sp.ID)
		}
		if spacers[0].Width != s.spacerWidth() {
			cmds = append(cmds, fmt.Sprintf("resize-pane -t %s -x %d", spacers[0].ID, s.spacerWidth()))
		}
	}
	if me.Window != active.ID {
		s.follow(active)
		return true
	}
	if active.Zoomed {
		// Resizing or moving panes would unzoom the window.
		return s.runAll(cmds)
	}
	if me.Width != s.width() || me.Height != active.Height {
		cmds = append(cmds, fmt.Sprintf("resize-pane -t %s -x %d -y %d", s.self, s.width(), active.Height))
		if s.width() > ui.CollapsedWidth {
			cmds = append(cmds, "move-pane -P front -t "+s.self)
		}
	}
	if me.Left != 0 || me.Top != 0 {
		cmds = append(cmds, "move-pane -t "+s.self+" -X 0 -Y 0")
	}
	// Keyboard pane moves can land on the spacer (input disabled); hand
	// focus back to the user's pane.
	for _, p := range snap.RolePanes(active.ID, RoleSpacer) {
		if p.Active {
			if t := s.focusTarget(active.ID); t != "" {
				cmds = append(cmds, "select-pane -t "+t)
				s.ownSelect = time.Now()
			}
		}
	}
	switch {
	case s.kbd && s.followed && !me.Active:
		// Keyboard focus follows the sidebar into the new window.
		cmds = append(cmds, "select-pane -t "+s.self)
		s.ownSelect = time.Now()
	case me.Active && !s.kbd && s.edit == nil && time.Since(s.focusInAt) >= focusGrace:
		// tmux put focus here by itself (a pane closed, a pane key): only
		// a click or a sidebar key binding may keep it.
		if t := s.focusTarget(active.ID); t != "" {
			cmds = append(cmds, "select-pane -t "+t)
			s.ownSelect = time.Now()
		}
	}
	s.followed = false
	// Badges clear on visiting the window and its current pane (only
	// while someone is looking).
	if snap.Focused() {
		if active.Badge != "" {
			cmds = append(cmds, "set -wu -t "+active.ID+" @badge")
		}
		if p := snap.Pane(s.focusTarget(active.ID)); p != nil && p.Badge != "" {
			cmds = append(cmds, "set -pu -t "+p.ID+" @pane_badge")
		}
	}
	return s.runAll(cmds)
}

func (s *Sidebar) runAll(cmds []string) bool {
	changed := false
	var real []string
	for _, c := range cmds {
		changed = true
		if c != "" {
			real = append(real, c)
		}
	}
	if len(real) > 0 {
		if _, err := s.tm.Run(real...); err != nil {
			logf("reconcile: %v (%s)", err, strings.Join(real, " ; "))
		}
	}
	return changed
}

func (s *Sidebar) focusTarget(win string) string {
	users := s.snap.UserPanes(win)
	if id := s.lastActive[win]; id != "" {
		for _, p := range users {
			if p.ID == id {
				return id
			}
		}
	}
	if len(users) > 0 {
		return users[0].ID
	}
	return ""
}

func (s *Sidebar) createSpacer(win string) {
	users := s.snap.UserPanes(win)
	if len(users) == 0 {
		return
	}
	out, err := s.tm.Run(fmt.Sprintf("split-window -hbfdI -l %d -t %s -P -F '#{pane_id}'", s.spacerWidth(), users[0].ID))
	if err != nil || len(out) == 0 || len(out[0]) == 0 {
		logf("spacer: %v", err)
		return
	}
	id := out[0][0]
	cmds := []string{
		"set -p -t " + id + " @tmux_sidebar 1",
		"set -p -t " + id + " @tmux_sidebar_role " + RoleSpacer,
		"select-pane -d -t " + id,
	}
	if c := s.syncBorder(win); c != "" {
		cmds = append(cmds, c)
	}
	s.tm.Run(cmds...)
}

// follow moves the sidebar into win without killing it: a floating
// placeholder is created there, swapped with the sidebar, and the
// placeholder (now in the old window) is killed. move-pane would tile the
// pane and resize the user's panes twice.
func (s *Sidebar) follow(win *Window) {
	// A press made in the old window gets no mouse-up here.
	s.pressed, s.dragTo = nil, -1
	// Zoom survives only with -A (creating, or later killing, a plain
	// floating pane in a zoomed window unzooms it) and swap-pane -Z.
	out, err := s.tm.Run(fmt.Sprintf("new-pane -dIA -B none -x %d -y %d -X 0 -Y 0 -t %s -P -F '#{pane_id}'", s.width(), win.Height, win.ID))
	if err != nil || len(out) == 0 || len(out[0]) == 0 {
		logf("follow: %v", err)
		return
	}
	ph := out[0][0]
	s.followed = true
	cmds := []string{
		"set -p -t " + ph + " @tmux_sidebar 1",
		"set -p -t " + ph + " @tmux_sidebar_role " + RolePlaceholder,
		"swap-pane -dZ -s " + s.self + " -t " + ph,
		"kill-pane -t " + ph,
	}
	// No border-status sync here: tmux.conf's after-kill-pane hook does it
	// when the placeholder dies, and setting it on a zoomed window unzooms.
	if _, err := s.tm.Run(cmds...); err != nil {
		logf("follow: %v", err)
	}
}

// killIfOnlyRoles kills win only if, when tmux runs it, the window still
// has exactly n panes and none of them is a user pane (no role). The check
// runs inside tmux, so a pane opened since the snapshot, or a snapshot that
// missed one, leaves the window alone.
func killIfOnlyRoles(win string, n int) string {
	cond := fmt.Sprintf("#{&&:#{==:#{window_panes},%d},#{==:#{P:#{?#{@tmux_sidebar_role},,x}},}}", n)
	return "if -F -t " + win + " " + tmux.Quote(cond) + " " + tmux.Quote("kill-window -t "+win)
}

// killActiveWindow closes the window the sidebar is in, moving the sidebar
// out first so it survives. rolePanes >= 0 makes the kill conditional:
// win must hold only that many sidebar-owned panes (counted before the
// sidebar leaves). rolePanes < 0 is an explicit user close.
func (s *Sidebar) killActiveWindow(win string, rolePanes int) {
	kill := func(n int) string {
		if rolePanes < 0 {
			return "kill-window -t " + win
		}
		return killIfOnlyRoles(win, n)
	}
	var target *Window
	for i := range s.snap.Windows {
		w := &s.snap.Windows[i]
		if w.ID == win {
			continue
		}
		if w.Last || target == nil {
			target = w
		}
	}
	if target == nil {
		s.tm.Run(kill(rolePanes))
		return
	}
	s.tm.Run("select-window -t " + target.ID)
	s.follow(target)
	// The sidebar has left win (when follow worked): one pane fewer.
	n := rolePanes
	if me := s.snap.Pane(s.self); me != nil && me.Window == win {
		n--
	}
	s.tm.Run(kill(n))
}

func (s *Sidebar) buildRows() {
	s.byPane = ClaudeByPane(s.snap, s.sessions, claude.Ppid)
	// The hooks clear "!" on prompt and tool use; this covers a session
	// that resumes without one (and an older hook binary).
	busyP := BusyPanes(s.snap, s.byPane)
	if ids := PaneAttentionToClear(s.snap, busyP, s.wasBusyP); len(ids) > 0 {
		cmds := make([]string, 0, len(ids))
		for _, id := range ids {
			cmds = append(cmds, "set -pu -t "+id+" @pane_badge")
			if p := s.snap.Pane(id); p != nil {
				p.Badge = ""
			}
		}
		if _, err := s.tm.Run(cmds...); err != nil {
			logf("badge: %v", err)
		}
	}
	s.wasBusyP = busyP
	busyW := BusyWindows(s.snap, busyP)
	if ids := AttentionToClear(s.snap, busyW, s.wasBusy); len(ids) > 0 {
		cmds := make([]string, 0, len(ids))
		for _, id := range ids {
			cmds = append(cmds, "set -wu -t "+id+" @badge")
			if w := s.snap.Window(id); w != nil {
				w.Badge = ""
			}
		}
		if _, err := s.tm.Run(cmds...); err != nil {
			logf("badge: %v", err)
		}
	}
	s.wasBusy = busyW
	s.rows = BuildRows(s.snap, s.byPane, s.lastActive, s.home)
	busy := len(busyP) > 0
	for _, r := range s.rows {
		if prev, ok := s.badges[r.ID]; r.Badge != "" && (!ok || prev != r.Badge) && !r.Active {
			s.startFlash(r.Badge)
		}
	}
	s.badges = map[string]string{}
	for _, r := range s.rows {
		s.badges[r.ID] = r.Badge
	}
	switch {
	case busy && s.spinT == nil:
		s.spinT = time.NewTicker(spinEvery)
	case !busy && s.spinT != nil:
		s.spinT.Stop()
		s.spinT = nil
	}
}

func (s *Sidebar) startFlash(kind string) {
	if kind == "attention" || s.flash == "" {
		s.flash = kind
	}
	if s.flashT != nil {
		s.flashT.Stop()
	}
	s.flashT = time.AfterFunc(flashFor, func() { signal1(s.flashC) })
}

func (s *Sidebar) view() ui.View {
	v := ui.View{
		Width: s.w, Height: s.h, Rows: s.rows, Session: s.sessName,
		Stale: s.staleN, Spin: s.spin, Hover: s.hover, HoverPane: s.hoverPane,
		HoverPlus: s.hoverPlus, HoverSearch: s.hoverSearch,
		DragFrom: -1, DragTo: -1, Flash: s.flash, Pinned: s.pinned, Search: s.search,
		Collapsed: !s.pinned, HoverButton: s.hoverButton,
		Now: time.Now(),
	}
	if s.edit != nil {
		// A vanished target is ended by dropVanished; until then, no editor.
		if i, j, ok := s.editTarget(); ok {
			s.edit.Row, s.edit.Pane = i, j
			v.Edit = s.edit
		}
	}
	if s.kbd {
		v.Cursor = s.resolveCursor(v)
	}
	if s.pressed != nil && s.pressed.hit.Kind == ui.HitRow && !s.pressed.hit.IsPane() && s.dragTo >= 0 {
		v.DragFrom, v.DragTo = s.pressed.hit.Row, s.dragTo
	}
	for _, r := range s.rows {
		if r.Badge == "attention" {
			v.Attention++
		}
	}
	v.Clock = time.Now().Format("15:04") // onMinute redraws
	return v
}

func paneIndex(r ui.Row, id string) int {
	for j, p := range r.Panes {
		if p.ID == id {
			return j
		}
	}
	return -1
}

// resolveCursor maps curWin/curPane onto the rows and onto a stop that is
// on screen: a pane row that is gone or hidden falls back to its window,
// a window that is gone to the active one, then to the first stop.
func (s *Sidebar) resolveCursor(v ui.View) *ui.Cursor {
	nav := ui.Nav(v)
	if len(nav) == 0 || s.curLost {
		return nil
	}
	i := s.rowIndex(s.curWin)
	if i < 0 {
		for k, r := range s.rows {
			if r.Active {
				i = k
			}
		}
	}
	j := -1
	if i >= 0 && s.curPane != "" {
		j = paneIndex(s.rows[i], s.curPane)
	}
	pick := nav[0]
	found := false
	for _, h := range nav {
		if h.Row == i && h.Pane == j {
			pick, found = h, true
			break
		}
	}
	if !found {
		for _, h := range nav {
			if h.Row == i {
				pick = h
				break
			}
		}
	}
	s.setCursor(pick)
	return &ui.Cursor{Row: pick.Row, Pane: pick.Pane}
}

// menuLine is the line a menu opens under: the window's header, or the
// pane item's last line, in the geometry the pane is about to have. A right-click on the rail
// expands it, so the row is no longer on the line that was clicked.
func (s *Sidebar) menuLine(h ui.Hit, y int) int {
	v := s.view()
	v.Width = s.width()
	g := ui.Layout(v)
	at := -1
	switch {
	case h.IsPane():
		at = g.BlockEnd(h)
	case h.Kind == ui.HitRow:
		at = g.RowY(h.Row)
	}
	if at >= 0 {
		return at
	}
	return y
}

func (s *Sidebar) render() {
	if s.term == nil || s.w <= 0 || s.h <= 0 {
		return
	}
	lines, g := ui.RenderFrame(s.view())
	s.geom, s.geomOK = g, true
	s.term.Draw(lines)
}

// menuGrace is how long a menu is assumed open without a result: tmux
// does not report a menu dismissed with Esc or a click outside it.
const menuGrace = 5 * time.Second

// onCollapseTimer collapses the overlay once the pointer has been away
// long enough. While a menu, a press or an edit holds it open the timer is
// re-armed, so the overlay still collapses once that ends.
func (s *Sidebar) onCollapseTimer() bool {
	if !s.expanded || s.pinned || s.kbd {
		return false // keyboard mode holds the overlay until focus leaves
	}
	if s.menuOpen && time.Since(s.menuAt) >= menuGrace {
		s.menuOpen = false
	}
	idle := time.Since(s.lastMouse)
	if s.pressed != nil && idle >= collapseAfter {
		// No mouse event for that long while "pressed": the mouse-up went
		// to another pane (the sidebar moved, or tmux focus changed).
		s.pressed, s.dragTo = nil, -1
	}
	if s.edit != nil || s.pressed != nil || s.menuOpen {
		s.armCollapse()
		return false
	}
	if idle < collapseAfter-50*time.Millisecond {
		// Mouse activity since this timer was armed: wait out the rest
		// instead of dropping the timer (that would leave it open).
		s.armCollapseIn(collapseAfter - idle)
		return false
	}
	s.expanded = false
	s.hover, s.hoverPane, s.hoverPlus, s.hoverSearch = -1, -1, false, false
	return true
}

func (s *Sidebar) armCollapse() { s.armCollapseIn(collapseAfter) }

func (s *Sidebar) armCollapseIn(d time.Duration) {
	if s.collapseT != nil {
		s.collapseT.Stop()
	}
	s.collapseT = time.AfterFunc(d, func() { signal1(s.collapseC) })
}

func (s *Sidebar) rowIndex(win string) int {
	for i, r := range s.rows {
		if r.ID == win {
			return i
		}
	}
	return -1
}

// selfCmd is a shell command running this binary, for menu items and
// confirm prompts that call back into the sidebar.
func (s *Sidebar) selfCmd(args ...string) string {
	parts := []string{tmux.ShellQuote(s.exe)}
	for _, a := range args {
		parts = append(parts, tmux.ShellQuote(a))
	}
	return strings.Join(parts, " ")
}

func itoa(n int) string { return strconv.Itoa(n) }
