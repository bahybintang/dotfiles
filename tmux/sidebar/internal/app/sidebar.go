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
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/headwatch"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ipc"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/jobs"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/namer"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/search"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/settings"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/tmux"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/usage"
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
	move bool // the "Move to window…" chooser, not the row's menu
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
	heads          *headwatch.Watcher // HEAD files of the repos shown: branch switches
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
	hoverCompact     bool
	// scroll is the list's first content line; scrolledAt is when the user
	// last scrolled it (wheel, page keys, ▲ / ▼): following the active
	// window waits until that is scrollFollowAfter old.
	scroll     int
	scrolledAt time.Time
	compact    bool   // @tmux_sidebar_compact: one line per item
	followWin  string // the active window the list last scrolled to

	cfg           settings.Settings // the settings file, reloaded when it changes
	cfgStamp      settings.Stamp    // the file version cfg was read from
	setOpen       bool              // the settings menu replaces the list
	setCur        int               // its cursor line
	settingHover  int               // its line under the pointer, -1 none
	hoverSettings bool              // the ⚙ button
	lastRefresh   time.Time         // the last periodic re-name started
	unlockAsk     time.Time         // "Unlock all": the first Enter, waiting for the second
	hintUnlockAt  time.Time         // R on a locked row: the hints lead with U

	// A border drag in progress (drag.go): the live width is not taken
	// from @tmux_sidebar_width until it settles.
	dragging bool
	dragT    *time.Timer
	dragC    chan struct{}
	winW     map[string]int // each window's width at the last sync
	spW      map[string]int // each window's spacer width at the last sync

	// Activity (activity.go): the footer glyph, the log view, the job
	// registry.
	ind      indicator
	actC     chan struct{} // an outcome expired: redraw
	actWatch *headwatch.Watcher
	logOff   int64 // activity.log read up to here
	logOpen  bool
	logBack  int // log view: lines up from the newest
	logLines []string
	reg      *jobs.Registry
	use      usageState         // the Claude usage block (usage.go)
	useWatch *headwatch.Watcher // cswap's cache file

	// Content search (searchdata.go).
	sdata       *ui.SearchData
	capStamp    map[string]string // pane: history_size:pane_activity at its last capture
	transcripts map[string]*search.Transcript
	searchT     *time.Ticker
	capRun      *capJob         // the scrollback capture under way
	captureC    chan *capResult // delivers it, from off the event loop
	paneBusy    bool            // a Claude pane is working: the spinner ticks
	pressed     *press
	dragTo      int
	dragPane    int // with dragTo: the pane item under the pointer, -1 the header
	lastClick   click
	edit        *ui.Edit
	editWin     string
	editPane    string // pane id when the edit renames a pane
	editReturn  bool   // the edit came from a key binding: give focus back after
	flash       string
	menuReq     *menuReq
	menuOpen    bool // a menu may be on screen: do not collapse under it
	menuAt      time.Time
	spin        int
	clickSeq    string // last @tmux_sidebar_click seen; "" before the first report
	clickSeen   bool

	// Keyboard mode: the sidebar has tmux's focus and keeps the overlay
	// open, with a cursor (curWin, and curPane on a pane row).
	kbd             bool
	kbdAt           time.Time
	curWin, curPane string
	curLost         bool // the cursor's row vanished: no cursor until j/k/gg/G
	// kbdLeft, leftWin, leftPane: when keyboard mode last ended and where
	// its cursor was (prefix+e soon after puts it back).
	kbdLeft           time.Time
	edge              *edgeDrag // a resize drag from the overlay's edge
	leftWin, leftPane string
	curTop            bool   // a search had no result: the first to appear takes the cursor
	reqClient         string // the client whose key binding or menu sent this msg
	search            *ui.Search
	pendingG          bool      // "g" pressed, waiting for the second
	ownSelect         time.Time // the sidebar's own last select-pane
	focusInAt         time.Time
	followed          bool      // moved windows since the last reconcile
	bg                string    // the sidebar's background: the terminal's, darkened (queryBg)
	winLayout         string    // the active window's #{window_layout}
	refloatAt         time.Time // the last move of a misplaced sidebar cell (floatpos.go)

	collapseC chan struct{}
	flashC    chan struct{}
	minuteC   chan struct{}
	resolvedC chan struct{}
	// transcriptC delivers a transcript's first (cold, up to 8 MB) read,
	// done off the event loop; tLoading: pane -> path being read.
	transcriptC chan *search.Transcript
	tLoading    map[string]string
	focusC      chan struct{}
	paneSubC    chan struct{} // a pane's folder or command changed (debounced)
	paneSubT    *time.Timer
	collapseT   *time.Timer
	flashT      *time.Timer
	spinT       *time.Ticker
	quit        bool
}

// RunUI is `tmux-sidebar ui <session-id>`.
func RunUI(args []string) int {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "usage: tmux-sidebar ui <session-id>")
		return 2
	}
	s := &Sidebar{
		sid:         args[0],
		self:        os.Getenv("TMUX_PANE"),
		lastActive:  map[string]string{},
		badges:      map[string]string{},
		hover:       -1,
		hoverPane:   -1,
		dragTo:      -1,
		collapseC:   make(chan struct{}, 1),
		flashC:      make(chan struct{}, 1),
		minuteC:     make(chan struct{}, 1),
		resolvedC:   make(chan struct{}, 1),
		transcriptC: make(chan *search.Transcript, 8),
		captureC:    make(chan *capResult, 4),
		focusC:      make(chan struct{}, 1),
		paneSubC:    make(chan struct{}, 1),
		dragC:       make(chan struct{}, 1),
		actC:        make(chan struct{}, 1),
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
	if w, err := headwatch.New(); err == nil {
		s.heads = w
	}
	namer.CapActivity()
	s.logOff = namer.ActivitySize()
	if w, err := headwatch.New(); err == nil {
		s.actWatch = w
		w.Set([]string{namer.ActivityPath()})
	}
	s.use.bin = usage.Bin()
	s.use.c, s.use.dueC = make(chan usageResult, 2), make(chan struct{}, 1)
	if s.use.bin != "" {
		if w, err := headwatch.New(); err == nil {
			s.useWatch = w
		}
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
	var watchC, headC, actWatchC, useWatchC chan struct{}
	if s.useWatch != nil {
		useWatchC = s.useWatch.C
	}
	s.queryBg()
	s.watchUsage()
	s.fetchUsage()
	if s.actWatch != nil {
		actWatchC = s.actWatch.C
	}
	if s.watcher != nil {
		watchC = s.watcher.C
	}
	if s.heads != nil {
		headC = s.heads.C
	}
	s.scheduleMinute()
	var rest []byte

	s.reloadClaude()
	s.sync()
	s.render()
	for !s.quit {
		var spinC, searchC <-chan time.Time
		if s.spinT != nil {
			spinC = s.spinT.C
		}
		if s.searchT != nil {
			searchC = s.searchT.C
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
				s.queryBg() // another client's terminal may answer now
			} else {
				return 0
			}
		case <-watchC:
			s.reloadClaude()
		case <-headC:
			s.buildRows() // a branch switch: the rows read HEAD again
		case <-actWatchC:
			s.readActivity()
		case <-useWatchC:
			s.watchUsage() // the file was replaced: watch the new one
			s.fetchUsage()
		case r := <-s.use.c:
			s.onUsage(r)
		case <-s.use.dueC:
			s.onUsageDue()
		case <-s.actC:
			// an outcome expired: the redraw below drops it
		case <-s.dragC:
			s.onDragSettled()
			dirty = true
		case <-s.paneSubC:
			s.paneSubT = nil
			dirty = true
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
		case <-searchC:
			s.onSearchTick()
		case t := <-s.transcriptC:
			s.onTranscript(t)
		case r := <-s.captureC:
			s.onCapture(r)
		case <-spinC:
			s.spin++
		}
		if dirty {
			s.sync()
		}
		if r := s.menuReq; r != nil {
			s.menuReq = nil
			s.render()
			if r.move {
				s.moveMenu(r.hit, r.x, s.menuLine(r.hit, r.y))
			} else {
				s.menu(r.hit, r.x, s.menuLine(r.hit, r.y))
			}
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
	// The settings file is the source of truth: its keys go to the tmux
	// options the other processes and the next reload read.
	s.cfgStamp = settings.CurrentStamp()
	cfg, has := settings.LoadHas()
	s.cfg = cfg
	cmds := cfg.TmuxCmds(has)
	if cfg.StartCollapsed {
		cmds = append(cmds, "set -g @tmux_sidebar_collapsed 1")
	}
	if len(cmds) > 0 {
		s.tm.Run(cmds...)
	}
	// Every pane's folder and command (a cd fires no other event), while
	// its job is on.
	s.applyWatch()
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
	s.reloadSettings() // the jobs below run on what the file says now
	if s.reg == nil {
		s.reg = s.newRegistry()
	}
	s.reg.Tick(time.Now())
}

// newRegistry attaches the sidebar's periodic jobs (internal/jobs) to
// their work. The registry checks each job's switch and interval.
func (s *Sidebar) newRegistry() *jobs.Registry {
	r := jobs.NewRegistry(func() map[string]jobs.Conf { return s.cfg.Jobs }, s.act)
	r.Handle(jobs.NameRefresh, func(now time.Time, c jobs.Conf, budget bool) jobs.Result {
		return s.maybeRefresh(now, c.Every, budget)
	})
	r.Handle(jobs.StaleCheck, func(time.Time, jobs.Conf, bool) jobs.Result {
		s.staleN = s.stale.Count(s.sessions, func() { signal1(s.resolvedC) })
		return jobs.Result{}
	})
	r.Handle(jobs.ContinuumSave, func(time.Time, jobs.Conf, bool) jobs.Result {
		// tmux-continuum autosaves from a #() in status-right, which never
		// runs with the status bar off. Its script throttles itself.
		cs := s.home + "/.tmux/plugins/tmux-continuum/scripts/continuum_save.sh"
		if st, err := os.Stat(cs); err == nil && st.Mode()&0o111 != 0 {
			s.tm.Run("run -b " + tmux.Quote(tmux.EscapeFormat(tmux.ShellQuote(cs))))
		}
		return jobs.Result{}
	})
	r.Handle(jobs.ClaudeUsage, func(time.Time, jobs.Conf, bool) jobs.Result {
		s.fetchUsage() // the fallback when the cache file is not watched
		return jobs.Result{}
	})
	r.Handle(jobs.Clock, func(time.Time, jobs.Conf, bool) jobs.Result { return jobs.Result{} }) // the loop redraws after the tick
	r.Handle(jobs.LogTrim, func(time.Time, jobs.Conf, bool) jobs.Result {
		namer.CapActivity()
		s.logOff = namer.ActivitySize()
		return jobs.Result{}
	})
	return r
}

// headFiles are the HEAD files to watch: none while branch lines are
// hidden (search reads the branch at reload anyway).
func (s *Sidebar) headFiles() []string {
	if !s.cfg.ShowBranch {
		return nil
	}
	return HeadFiles(s.snap)
}

// applyWatch turns the folder/command subscription and the HEAD watches on
// or off with their job switch.
func (s *Sidebar) applyWatch() {
	if s.cfg.JobOn(jobs.CwdBranchWatch) {
		s.tm.Run("refresh-client -B " + tmux.Quote(PaneSub+":%*:#{pane_current_path}|#{pane_current_command}"))
		if s.heads != nil {
			s.heads.Set(s.headFiles())
		}
		return
	}
	s.tm.Run("refresh-client -B " + PaneSub)
	if s.heads != nil {
		s.heads.Set(nil)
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
		if len(ev.Args) > 0 && ev.Args[0] == PaneSub {
			s.onPaneSub()
			return false
		}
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

// paneSubDelay coalesces the pane subscription's reports: tmux sends one
// per changed pane, and a cd in several panes at once is one reload.
const paneSubDelay = 200 * time.Millisecond

// onPaneSub schedules a reload for a changed pane folder or command.
func (s *Sidebar) onPaneSub() {
	if s.paneSubT == nil {
		s.paneSubT = time.AfterFunc(paneSubDelay, func() { signal1(s.paneSubC) })
	}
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
		if i == 0 {
			s.adoptDrag()
		}
		if !s.reconcile() {
			break
		}
	}
	s.lockHandRenamed()
	s.buildRows()
	s.dropVanished()
	s.followActive()
	if s.heads != nil && s.cfg.JobOn(jobs.CwdBranchWatch) {
		s.heads.Set(s.headFiles())
	}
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
		"display -p -t "+s.sid+" '#{window_layout}'",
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
	s.winLayout = ""
	if len(out) > 4 && len(out[4]) > 0 {
		s.winLayout = out[4][0]
	}
	for _, p := range s.snap.Panes {
		if p.Active && p.Role == "" {
			s.lastActive[p.Window] = p.ID
		}
	}
	return true
}

// optsCmd reads the global sidebar options: collapsed, the width, and
// compact.
func optsCmd(sid string) string {
	return "display -p -t " + sid + " '#{@tmux_sidebar_collapsed}\t#{@tmux_sidebar_width}\t#{@tmux_sidebar_compact}'"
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
	collapsed, rest, _ := strings.Cut(l, "\t")
	width, compact, _ := strings.Cut(rest, "\t")
	if !s.dragging {
		s.expW = ExpandedWidth(width)
	}
	s.compact = compact == "1"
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
	var err error
	if s.pinned {
		_, err = s.tm.Run("set -gu @tmux_sidebar_collapsed")
	} else {
		_, err = s.tm.Run("set -g @tmux_sidebar_collapsed 1")
		s.hover, s.hoverPane = -1, -1
	}
	switch {
	case err != nil:
		s.act(namer.GlyphFail, "collapse: "+err.Error())
	case s.pinned:
		s.act(namer.GlyphDone, "expanded")
	default:
		s.act(namer.GlyphDone, "collapsed")
	}
}

// toggleCompact is c and the ▤ button: one line per item, or the full
// view. The choice is a global option, like collapsed.
func (s *Sidebar) toggleCompact() {
	s.compact = !s.compact
	if s.compact {
		s.tm.Run("set -g @tmux_sidebar_compact 1")
	} else {
		s.tm.Run("set -gu @tmux_sidebar_compact")
	}
	if err := s.setSetting("compact", func(c *settings.Settings) { c.Compact = s.compact }); err != nil {
		s.act(namer.GlyphFail, "settings not saved: "+err.Error())
	} else if s.compact {
		s.act(namer.GlyphDone, "compact on")
	} else {
		s.act(namer.GlyphDone, "compact off")
	}
	s.revealCursor()
}

// setSetting changes one setting: the file is read afresh, the change
// applied to it and only that key written back (settings.Set). s.cfg
// takes the result, a failure included: the change holds for this run.
func (s *Sidebar) setSetting(key string, change func(*settings.Settings)) error {
	s.reloadSettings() // apply what changed meanwhile before this change
	cfg, err := settings.Set(key, change)
	s.cfg, s.cfgStamp = cfg, settings.CurrentStamp()
	if err != nil {
		logf("settings: %v", err)
	}
	return err
}

// reloadSettings rereads the settings file when it changed (a stat, no
// read otherwise): another sidebar or a hand edit takes effect without a
// restart. The keys whose values changed are mirrored into tmux and
// applied here.
func (s *Sidebar) reloadSettings() {
	st := settings.CurrentStamp()
	if st == s.cfgStamp {
		return
	}
	s.cfgStamp = st
	old := s.cfg
	cfg, _ := settings.LoadHas()
	s.cfg = cfg
	changed := settings.Changed(old, cfg)
	if len(changed) == 0 {
		return
	}
	logf("settings: reloaded, changed %v", changed)
	s.tm.Run(cfg.TmuxCmds(changed)...)
	for k := range changed {
		s.applySetting(k)
	}
}

// applySetting applies a changed setting (a TmuxCmds key) here.
func (s *Sidebar) applySetting(key string) {
	switch key {
	case "compact":
		s.compact = s.cfg.Compact
	case "width":
		s.expW = ExpandedWidth(strconv.Itoa(s.cfg.Width))
	case "jobs." + jobs.CwdBranchWatch, "show_branch":
		s.applyWatch()
	case "jobs." + jobs.ClaudeUsage:
		s.watchUsage()
		s.fetchUsage()
	}
}

// unlockConfirm is how long "Unlock all & refresh names" waits for its
// second Enter.
const unlockConfirm = 3 * time.Second

// openSettings shows the settings menu in place of the list.
func (s *Sidebar) openSettings() {
	s.enterKbd()
	s.reloadSettings()                                // another sidebar may have changed it
	s.setOpen, s.setCur, s.settingHover = true, 1, -1 // the first row under the heading
	s.search, s.edit, s.logOpen = nil, nil, false
}

// changeSetting changes menu row i by dir: saves, mirrors it into tmux
// and applies it here. An action row runs its action.
func (s *Sidebar) changeSetting(i, dir int) {
	rows := settings.Rows()
	if i < 0 || i >= len(rows) || rows[i].Header() {
		return
	}
	key := rows[i].Key
	switch key {
	case settings.ActionRefreshAll:
		s.refreshAll()
		return
	case settings.ActionUnlockAll:
		// Asks first: a second Enter on the row within unlockConfirm.
		if now := time.Now(); now.Sub(s.unlockAsk) < unlockConfirm {
			s.unlockAsk = time.Time{}
			s.unlockAll()
		} else {
			s.unlockAsk = now
			if s.actC != nil {
				time.AfterFunc(unlockConfirm+50*time.Millisecond, func() { signal1(s.actC) })
			}
		}
		return
	case settings.ActionLog:
		s.openLog()
		return
	}
	// The change is made to the file as it is now, not to what this
	// sidebar read earlier.
	s.reloadSettings()
	before := s.cfg.Display(key)
	var after string
	err := s.setSetting(key, func(c *settings.Settings) {
		c.Cycle(key, dir)
		after = c.Display(key)
	})
	if after == before && err == nil {
		return
	}
	if err != nil {
		s.act(namer.GlyphFail, "settings not saved: "+err.Error())
	} else {
		s.act(namer.GlyphDone, strings.TrimSpace(rows[i].Label)+": "+after)
	}
	mk := settings.MirrorKey(key)
	s.tm.Run(s.cfg.TmuxCmds(map[string]bool{mk: true})...)
	s.applySetting(mk)
}

// settingsKey is a key while the settings menu is open; the cursor skips
// section headings.
func (s *Sidebar) settingsKey(k ui.Key) bool {
	r := rune(0)
	if k.Name == "" {
		r = k.Rune
	}
	rows := settings.Rows()
	move := func(from, d int) int {
		for i := from + d; i >= 0 && i < len(rows); i += d {
			if !rows[i].Header() {
				return i
			}
		}
		return from
	}
	switch {
	case k.Name == "down" || k.Name == "ctrl-n" || r == 'j':
		s.setCur = move(s.setCur, 1)
	case k.Name == "up" || k.Name == "ctrl-p" || r == 'k':
		s.setCur = move(s.setCur, -1)
	case r == 'g':
		s.setCur = move(-1, 1)
	case r == 'G':
		s.setCur = move(len(rows), -1)
	case k.Name == "enter" || r == ' ' || r == 'l' || k.Name == "right":
		s.changeSetting(s.setCur, 1)
	case r == 'h' || k.Name == "left":
		s.changeSetting(s.setCur, -1)
	case k.Name == "esc" || k.Name == "ctrl-c" || r == 's' || r == 'q':
		s.setOpen = false
	default:
		return false
	}
	return true
}

// scrollOff is how many lines of context the cursor keeps (vim's
// scrolloff), and scrollFollowAfter how long a user's scroll holds the
// list before it follows the active window again.
const (
	scrollOff         = 2
	scrollFollowAfter = 5 * time.Second
	wheelLines        = 3
)

// layout is the geometry of the view about to be drawn.
func (s *Sidebar) layout() ui.Geometry { return ui.Layout(s.view()) }

// scrollBy scrolls the list by d lines, clamped, as the user's scroll.
func (s *Sidebar) scrollBy(d int) {
	g := s.layout()
	s.scroll = min(max(g.Scroll+d, 0), g.MaxScroll)
	s.scrolledAt = time.Now()
}

// reveal scrolls the list so h shows with scrollOff lines around it.
func (s *Sidebar) reveal(h ui.Hit) {
	g := s.layout()
	if y := g.ContentY(h); y >= 0 {
		s.scroll = g.ScrollToShow(y, scrollOff)
	}
}

// revealCursor keeps the keyboard cursor in view.
func (s *Sidebar) revealCursor() {
	if h, ok := s.cursorHit(); ok {
		s.reveal(h)
	}
}

// followActive scrolls to the active window when it changes (a click, a
// follow, prefix+N), unless the user scrolled the list just now.
func (s *Sidebar) followActive() {
	for i, r := range s.rows {
		if !r.Active || r.ID == s.followWin {
			continue
		}
		s.followWin = r.ID
		if time.Since(s.scrolledAt) >= scrollFollowAfter {
			s.reveal(ui.RowHit(i))
		}
	}
}

// pageMove scrolls by d lines and takes the cursor along: to the stop
// nearest the line it was on, d lines further.
func (s *Sidebar) pageMove(d int) {
	v := s.view()
	g := ui.Layout(v)
	nav := ui.Nav(v)
	if len(nav) == 0 {
		return
	}
	from := g.Scroll
	if v.Cursor != nil {
		from = g.ContentY(ui.Hit{Kind: ui.HitRow, Row: v.Cursor.Row, Pane: v.Cursor.Pane})
	}
	s.scroll = min(max(g.Scroll+d, 0), g.MaxScroll)
	s.scrolledAt = time.Now()
	target := from + d
	pick := nav[0]
	if d > 0 {
		pick = nav[len(nav)-1]
		for _, h := range nav {
			if g.ContentY(h) >= target {
				pick = h
				break
			}
		}
	} else {
		for _, h := range nav {
			if g.ContentY(h) <= target {
				pick = h
			}
		}
	}
	s.setCursor(pick)
	s.revealCursor()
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
		if spacerMisplaced(spacers[0], w) {
			// A swap-pane (prefix+{ / }), rotate-window or layout change moved
			// it into the user's panes: recreate it as the left column.
			cmds = append(cmds, "kill-pane -t "+spacers[0].ID)
			continue
		}
		// Mid-drag the user owns the active spacer's width: resizing it back
		// would end tmux's border drag (onDragSettled snaps it afterwards).
		if spacers[0].Width != s.spacerWidth() && !(s.dragging && w.ID == active.ID) {
			cmds = append(cmds, fmt.Sprintf("resize-pane -t %s -x %d", spacers[0].ID, s.spacerWidth()))
		}
	}
	if !me.Floating {
		// A swap-pane aimed at the sidebar tiled it and floated the user's
		// pane in its place: swap them back.
		if f := floatingUserPane(snap, me.Window); f != "" {
			s.tm.Run("swap-pane -d -s " + s.self + " -t " + f)
		} else {
			s.follow(active)
		}
		return true
	}
	if me.Window != active.ID {
		s.follow(active)
		return true
	}
	// A cell with a tiled sibling after it breaks mouse resizing of the
	// user's stacked panes (floatpos.go): move it behind them.
	if !active.Zoomed && !s.dragging && time.Since(s.refloatAt) >= refloatEvery && floatMisplaced(s.winLayout, s.self) {
		s.refloatAt = time.Now()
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

// queryBg asks the terminal for its background (ui.Term.QueryBg); the
// reply sets s.bg (onInput). Without a terminal (tests), nothing.
func (s *Sidebar) queryBg() {
	if s.term != nil {
		s.term.QueryBg()
	}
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
	out, err := s.tm.Run(fmt.Sprintf("new-pane -dIA -B none -x %d -y %d -X 0 -Y 0 -t %s -P -F '#{pane_id}'", s.width(), win.Height, floatTarget(&s.snap, win)))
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

// spacerMisplaced: the spacer is no longer the full-height column at the
// window's left edge (a pane border status line may take one row).
func spacerMisplaced(sp Pane, w Window) bool {
	return sp.Floating || sp.Left != 0 || sp.Top > 1 || (w.Height > 0 && sp.Height < w.Height-1)
}

// floatingUserPane is the floating user pane of win a swap with the
// sidebar left in its cell (at 0,0; else any floating one); "" when none.
func floatingUserPane(snap Snapshot, win string) string {
	pick := ""
	for _, p := range snap.UserPanes(win) {
		switch {
		case p.Floating && p.Left == 0 && p.Top == 0:
			return p.ID
		case p.Floating && pick == "":
			pick = p.ID
		}
	}
	return pick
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
	if ids := ExpireNaming(&s.snap, time.Now()); len(ids) > 0 {
		cmds := make([]string, 0, len(ids))
		for _, id := range ids {
			scope := "-pu"
			if strings.HasPrefix(id, "@") {
				scope = "-wu"
			}
			cmds = append(cmds, "set "+scope+" -t "+id+" @naming")
		}
		if _, err := s.tm.Run(cmds...); err != nil {
			logf("naming: %v", err)
		}
	}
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
	if s.sdata != nil {
		s.sdata.Ver++ // the rows a search ranks changed
	}
	s.paneBusy = len(busyP) > 0
	for _, r := range s.rows {
		if prev, ok := s.badges[r.ID]; r.Badge != "" && (!ok || prev != r.Badge) && !r.Active {
			s.startFlash(r.Badge)
		}
	}
	s.badges = map[string]string{}
	for _, r := range s.rows {
		s.badges[r.ID] = r.Badge
	}
	s.updateSpin()
}

// updateSpin runs the spinner tick while anything is working: a Claude
// pane, a task the footer counts, a scrollback capture (whose glyph
// shows only once it is slow, so the tick starts with it).
func (s *Sidebar) updateSpin() {
	busy := s.paneBusy || s.running() > 0 || s.capRun != nil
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
		DragFrom: -1, DragFromPane: -1, DragTo: -1, DragToPane: -1, Flash: s.flash, Bg: s.bg, Pinned: s.pinned, Search: s.search,
		Collapsed: !s.pinned, HoverButton: s.hoverButton,
		Scroll: s.scroll, Compact: s.compact, HoverCompact: s.hoverCompact,
		NoPreviews: !s.cfg.Previews, NoElapsed: !s.cfg.Elapsed, NoBranch: !s.cfg.ShowBranch, HoverSettings: s.hoverSettings,
		Now: time.Now(),
	}
	if s.edit != nil {
		// A vanished target is ended by dropVanished; until then, no editor.
		if i, j, ok := s.editTarget(); ok {
			s.edit.Row, s.edit.Pane = i, j
			v.Edit = s.edit
		}
	}
	if s.search != nil && s.sdata != nil {
		// Before the cursor: it resolves over what the search shows, and
		// an item matched only by its content is a stop too.
		v.SearchData = s.sdata
	}
	if s.kbd {
		v.Cursor = s.resolveCursor(v)
	}
	if s.pressed != nil && s.pressed.button == ui.ButtonLeft && s.pressed.hit.Kind == ui.HitRow && s.dragTo >= 0 {
		v.DragFrom, v.DragFromPane = s.pressed.hit.Row, s.pressed.hit.Pane
		v.DragTo, v.DragToPane = s.dragTo, s.dragPane
	}
	for _, r := range s.rows {
		if r.Badge == "attention" {
			v.Attention++
		}
	}
	v.Clock = time.Now().Format("15:04") // onMinute redraws
	if s.setOpen {
		m := &ui.SettingsMenu{Cursor: s.setCur, Hover: s.settingHover}
		for _, r := range settings.Rows() {
			if r.Key == settings.ActionUnlockAll && time.Since(s.unlockAsk) < unlockConfirm {
				r.Label = "press Enter again to confirm"
			}
			m.Labels = append(m.Labels, r.Label)
			m.Values = append(m.Values, s.cfg.Display(r.Key))
			m.Headers = append(m.Headers, r.Header())
		}
		v.Settings = m
	}
	if s.logOpen && !s.setOpen {
		v.Log = &ui.LogView{Lines: s.logLines, Back: s.logBack}
	}
	v.ActRun = s.running()
	v.HintUnlock = time.Since(s.hintUnlockAt) < hintFor
	if s.usageOn() {
		v.Usage = s.use.accts
	}
	v.ActGlyph = s.ind.current(time.Now())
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
	if s.curTop {
		s.curTop, found = false, true // results appeared: the first
	}
	for _, h := range nav {
		if found {
			break
		}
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
	s.scroll = g.Scroll // clamped to the content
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
