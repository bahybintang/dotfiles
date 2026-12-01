package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/jobs"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/search"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/tmux"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

const (
	// ownSelectGrace: a pane change this soon after the sidebar's own
	// select-pane is ours, not the user leaving.
	ownSelectGrace = 400 * time.Millisecond
	// focusGrace: after a focus-in report, wait this long for the mouse
	// press that explains it (a click) before handing focus back.
	focusGrace = 150 * time.Millisecond
	// kbdClickGrace: a delayed outside-click report this soon after the
	// sidebar took focus is from an earlier click.
	kbdClickGrace = time.Second
)

// onInput handles one mouse or key event; true means tmux state must be
// re-synced (expand/collapse, window switched, ...).
func (s *Sidebar) onInput(in ui.Input) bool {
	switch {
	case in.Bg != "":
		bg := ui.Darken(in.Bg, ui.SidebarShade)
		changed := bg != s.bg
		s.bg = bg
		return changed
	case in.Theme:
		s.queryBg() // the scheme changed: the background may have
		return false
	case in.Key == nil && in.Mouse == nil:
		return false
	}
	if in.Key != nil {
		return s.onKey(*in.Key)
	}
	m := *in.Mouse
	s.lastMouse = time.Now()
	s.mouseX, s.mouseY = m.X, m.Y
	s.menuOpen = false
	if !s.expanded && !s.pinned && m.Motion && s.pressed == nil && m.X >= s.w-1 {
		// The rail's last column, next to the border: an overlay opened
		// here would cover the border a drag to widen the rail starts on.
		return false
	}
	dirty := false
	if !s.expanded {
		s.expanded = true
		dirty = true
	}
	if !s.pinned && !s.kbd {
		s.armCollapse()
	}
	if done, sync := s.edgeDragInput(m); done {
		return sync
	}
	// Hit-test in the geometry on screen: the pane's current width. Rows
	// move when the rail expands, and the resize lands after this event.
	hit := s.hitAt(m.X, m.Y)
	s.setHover(hit)
	if m.Wheel != 0 {
		// Scrolls without taking focus: tmux sends the wheel to the pane
		// under the pointer without selecting it.
		if s.logOpen {
			s.logBack = min(max(s.logBack-wheelLines*m.Wheel, 0), max(0, len(s.logLines)-1))
		} else {
			s.scrollBy(wheelLines * m.Wheel)
		}
		s.setHover(s.hitAt(m.X, m.Y))
		return dirty
	}
	switch {
	case m.Motion:
		// A window header drags to reorder; a pane line to another pane
		// (swap) or window (join), dropped where it is released.
		if s.pressed != nil && s.pressed.button == ui.ButtonLeft && s.pressed.hit.Kind == ui.HitRow {
			if hit.Kind == ui.HitRow {
				s.dragTo, s.dragPane = hit.Row, hit.Pane
			}
			// Dragging onto the first or last list line scrolls.
			g := s.layout()
			switch {
			case m.Y <= g.ListTop && g.Scroll > 0:
				s.scrollBy(-1)
			case m.Y >= g.ListTop+g.ListH-1 && g.Scroll < g.MaxScroll:
				s.scrollBy(1)
			}
		}
		return dirty
	case m.Press:
		// Any click focuses the sidebar (tmux's binding selected the pane),
		// except on the buttons, the scroll indicators and a pane line.
		switch {
		case hit.Kind == ui.HitButton, hit.Kind == ui.HitCompact, hit.Kind == ui.HitUp, hit.Kind == ui.HitDown:
		case hit.IsPane() && m.Button == ui.ButtonLeft:
			// A pane line: the release focuses that pane. Keyboard mode
			// now would draw the cursor's fill for the moment until then.
		case hit.Kind == ui.HitActivity:
			s.openLog() // keys scroll it: it takes focus
		default:
			s.enterKbd()
		}
		switch m.Button {
		case ui.ButtonLeft:
			s.pressed = &press{hit: hit, button: m.Button, x: m.X, y: m.Y, width: s.w}
			s.dragTo = -1
		case ui.ButtonMiddle:
			if hit.IsPane() {
				s.closePane(s.rows[hit.Row].Panes[hit.Pane].ID)
			} else if hit.Kind == ui.HitRow {
				s.closeWindow(s.rows[hit.Row].ID)
			}
		case ui.ButtonRight:
			if hit.Kind == ui.HitRow {
				s.setCursor(hit)
				// Opened after the sync that widens the pane: resizing the
				// pane under an open menu closes it.
				s.menuReq = &menuReq{hit: hit, x: m.X, y: m.Y}
			}
		}
		return true
	default: // release
		p := s.pressed
		s.pressed = nil
		dragTo := s.dragTo
		s.dragTo = -1
		if p == nil || p.button != ui.ButtonLeft || m.Button != ui.ButtonLeft {
			return dirty
		}
		hit, dragTo = releaseTarget(p, m, hit, dragTo, s.w)
		switch {
		case p.hit.Kind == ui.HitRow && !p.hit.IsPane() && dragTo >= 0 && dragTo != p.hit.Row && hit.Kind == ui.HitRow:
			s.reorder(p.hit.Row, dragTo)
		case p.hit.IsPane() && dragTo >= 0 && hit.Kind == ui.HitRow && hit != p.hit:
			s.dropPane(p.hit, hit)
		case p.hit.Kind == ui.HitRow && hit == p.hit:
			s.setCursor(hit)
			id := s.hitID(hit)
			if s.lastClick.row == id && time.Since(s.lastClick.at) < doubleClick {
				s.lastClick = click{}
				s.startEditHit(hit, false)
				return true
			}
			s.lastClick = click{row: id, at: time.Now()}
			if s.scrollbackFind(hit) != nil {
				s.jump() // the cursor is on it: Enter's scrollback landing
				return true
			}
			if hit.IsPane() {
				// A pane line: go to that pane and leave focus there (out
				// of keyboard mode, or the sidebar takes focus back, here
				// or after following into the pane's window).
				s.exitKbd(false)
				s.selectHit(hit, true)
				return true
			}
			s.selectHit(hit, false)
		case p.hit.Kind == ui.HitPlus && hit.Kind == ui.HitPlus:
			s.exitKbd(false)
			s.newWindow("")
		case p.hit.Kind == ui.HitSearch && hit.Kind == ui.HitSearch:
			s.openSearch()
		case p.hit.Kind == ui.HitSettings && hit.Kind == ui.HitSettings:
			if s.setOpen {
				s.setOpen = false
			} else {
				s.openSettings()
			}
		case p.hit.Kind == ui.HitActivity && hit.Kind == ui.HitActivity:
		case p.hit.Kind == ui.HitSetting && hit == p.hit:
			s.setCur = hit.Row
			s.changeSetting(hit.Row, 1)
		case p.hit.Kind == ui.HitCompact && hit.Kind == ui.HitCompact:
			s.toggleCompact()
		case p.hit.Kind == ui.HitUp && hit.Kind == ui.HitUp:
			s.scrollBy(-s.layout().Page())
		case p.hit.Kind == ui.HitDown && hit.Kind == ui.HitDown:
			s.scrollBy(s.layout().Page())
		case p.hit.Kind == ui.HitButton && hit.Kind == ui.HitButton:
			s.toggleCollapsed()
			if s.kbd {
				s.exitKbd(true)
			}
		}
		return true
	}
}

// edgeDrag is a left drag started on the hover overlay's right edge,
// where it covers the rail's border: a resize of the sidebar, like
// dragging that border (DragWidth's thresholds).
type edgeDrag struct {
	x     int
	moved bool
}

// edgeDragInput runs the overlay-edge drag: a left press within one
// column of the unpinned overlay's right edge starts it, motion tracks it,
// and the release at a width past expandAbove pins the sidebar at that
// width; a narrower one, or no movement, leaves the rail as it was.
// done reports that the event was the drag's.
func (s *Sidebar) edgeDragInput(m ui.Mouse) (done, sync bool) {
	e := s.edge
	switch {
	case e == nil:
		if !m.Press || m.Motion || m.Wheel != 0 || m.Button != ui.ButtonLeft || s.pinned || s.w <= ui.CollapsedWidth || m.X < s.w-2 {
			return false, false
		}
		s.edge = &edgeDrag{x: m.X}
		s.pressed, s.dragTo = nil, -1
		return true, false
	case m.Motion:
		e.moved = e.moved || m.X != e.x
		return true, false
	case m.Press:
		return true, false
	}
	s.edge = nil
	if !e.moved && m.X == e.x {
		return true, false
	}
	pinned, live := DragWidth(false, m.X+1)
	if !pinned {
		return true, false
	}
	s.pinned, s.expanded, s.expW = true, true, live
	s.tm.Run("set -gu @tmux_sidebar_collapsed")
	s.onDragSettled()
	return true, true
}

// hitAt hit-tests in the frame on screen when there is one at this width
// (the geometry render recorded), else in a fresh layout.
func (s *Sidebar) hitAt(x, y int) ui.Hit {
	if s.geomOK && s.geom.Width == s.w && s.geom.Height == s.h {
		return s.geom.Hit(x, y)
	}
	return ui.HitTest(s.view(), x, y)
}

func (s *Sidebar) setHover(hit ui.Hit) {
	s.hover, s.hoverPane, s.hoverPlus, s.hoverSearch, s.hoverButton, s.hoverCompact = -1, -1, false, false, false, false
	s.hoverSettings, s.settingHover = false, -1
	switch hit.Kind {
	case ui.HitSettings:
		s.hoverSettings = true
	case ui.HitSetting:
		s.settingHover = hit.Row
	case ui.HitButton:
		s.hoverButton = true
	case ui.HitCompact:
		s.hoverCompact = true
	case ui.HitRow:
		s.hover, s.hoverPane = hit.Row, hit.Pane
	case ui.HitPlus:
		s.hoverPlus = true
	case ui.HitSearch:
		s.hoverSearch = true
	}
}

// refreshHover re-hit-tests the last pointer position after a resize: the
// rows have moved under a pointer that has not. Only while the pointer is
// still over the sidebar (expanded, recent motion).
func (s *Sidebar) refreshHover() {
	if !s.expanded || time.Since(s.lastMouse) >= collapseAfter {
		return
	}
	s.setHover(ui.HitTest(s.view(), s.mouseX, s.mouseY))
}

// releaseTarget fixes up a left release when the pane changed width since
// the press (the rail expanded under a quick click): the rows moved, so a
// release on the very cell of the press is a click on the pressed target,
// not a drag to whatever row is there now.
func releaseTarget(p *press, m ui.Mouse, hit ui.Hit, dragTo, width int) (ui.Hit, int) {
	if p.width != width && m.X == p.x && m.Y == p.y {
		return p.hit, -1
	}
	return hit, dragTo
}

// hitID is the tmux id of a row hit: the pane's for a pane row.
func (s *Sidebar) hitID(h ui.Hit) string {
	if h.Kind != ui.HitRow || h.Row < 0 || h.Row >= len(s.rows) {
		return ""
	}
	r := s.rows[h.Row]
	if h.Pane >= 0 && h.Pane < len(r.Panes) {
		return r.Panes[h.Pane].ID
	}
	return r.ID
}

// me is the sidebar's own pane in the last snapshot.
func (s *Sidebar) me() *Pane { return s.snap.Pane(s.self) }

// selectSelf gives the sidebar pane tmux's focus.
func (s *Sidebar) selectSelf() {
	s.ownSelect = time.Now()
	s.tm.Run("select-pane -t " + s.self)
}

// enterKbd starts keyboard mode: the overlay stays open, keys come here,
// and a cursor shows. Only a click, prefix+e, prefix+, or prefix+. lead
// here; tmux moving focus onto the sidebar by itself is bounced back.
func (s *Sidebar) enterKbd() {
	if !s.kbd {
		s.kbd, s.kbdAt = true, time.Now()
		s.curWin, s.curPane, s.curLost = "", "", false
		if a := s.snap.ActiveWindow(); a != nil {
			s.curWin = a.ID
		}
	}
	s.expanded = true
	if me := s.me(); me == nil || !me.Active {
		s.selectSelf()
	}
}

// refocusGrace: prefix+e this soon after leaving keyboard mode puts the
// cursor back where it was; later it goes to what the user is looking at.
const refocusGrace = 2 * time.Second

// focusCursor is prefix+e: keyboard mode with the cursor on the active
// window's active pane's line (in a single-pane window too), so r, R, U
// and a act on the pane the user is looking at; k goes up to the window. Pressed again while the
// sidebar has focus, or within refocusGrace of leaving, the cursor stays.
func (s *Sidebar) focusCursor() {
	me := s.me()
	stay := s.kbd && me != nil && me.Active
	back := !s.kbd && time.Since(s.kbdLeft) < refocusGrace && s.leftWin != "" && s.rowIndex(s.leftWin) >= 0 &&
		(s.leftPane == "" || s.snap.Pane(s.leftPane) != nil)
	s.enterKbd()
	switch {
	case stay:
	case back:
		s.curWin, s.curPane, s.curLost = s.leftWin, s.leftPane, false
	default:
		s.curWin, s.curPane, s.curLost = "", "", false
		if a := s.snap.ActiveWindow(); a != nil {
			s.curWin = a.ID
			if users := s.snap.UserPanes(a.ID); len(users) > 0 {
				s.curPane = s.activeUserPane(a.ID, users)
			}
		}
	}
}

// activeUserPane is the window's active user pane: tmux's active pane, or
// the one last active when the sidebar itself has focus there.
func (s *Sidebar) activeUserPane(win string, users []Pane) string {
	for _, p := range users {
		if p.Active {
			return p.ID
		}
	}
	for _, p := range users {
		if p.ID == s.lastActive[win] {
			return p.ID
		}
	}
	return ""
}

// exitKbd ends keyboard mode; restore hands focus back to the pane that
// had it. The overlay collapses unless pinned.
func (s *Sidebar) exitKbd(restore bool) {
	s.closeSearch()
	if s.kbd {
		s.kbdLeft, s.leftWin, s.leftPane = time.Now(), s.curWin, s.curPane
	}
	s.kbd, s.pendingG, s.editReturn, s.setOpen, s.logOpen = false, false, false, false, false
	s.edit, s.editWin, s.editPane = nil, "", ""
	if restore {
		s.restoreFocus()
	}
	if !s.pinned {
		s.expanded = false
		s.hover, s.hoverPane, s.hoverPlus, s.hoverSearch = -1, -1, false, false
	}
}

// restoreFocus hands keyboard focus back to the user's pane.
func (s *Sidebar) restoreFocus() bool {
	me := s.me()
	if me == nil {
		return false
	}
	if t := s.focusTarget(me.Window); t != "" {
		s.ownSelect = time.Now()
		s.tm.Run("select-pane -t " + t)
	}
	return false
}

// selectHit switches to the window (and pane) of a row hit. leave hands
// focus to that pane; otherwise the sidebar keeps it.
func (s *Sidebar) selectHit(h ui.Hit, leave bool) {
	if h.Kind != ui.HitRow || h.Row >= len(s.rows) {
		return
	}
	win := s.rows[h.Row].ID
	pane := ""
	if h.IsPane() {
		pane = s.rows[h.Row].Panes[h.Pane].ID
	}
	s.selectTarget(win, pane, leave)
}

// selectTarget selects a window (and pane); then runs in the same control
// command after the selection.
func (s *Sidebar) selectTarget(win, pane string, leave bool, then ...string) {
	if pane == "" {
		pane = s.focusTarget(win)
	}
	if pane != "" {
		s.lastActive[win] = pane
	}
	me := s.me()
	here := me != nil && me.Window == win
	var cmds []string
	if !here && me != nil && !s.kbd {
		// Leave the old window with its user pane current, not the sidebar.
		if t := s.focusTarget(me.Window); t != "" {
			cmds = append(cmds, "select-pane -t "+t)
		}
	}
	cmds = append(cmds, "select-window -t "+win)
	if pane != "" {
		cmds = append(cmds, "select-pane -t "+pane)
	}
	if s.kbd && !leave && here {
		cmds = append(cmds, "select-pane -t "+s.self)
	}
	cmds = append(cmds, then...)
	s.ownSelect = time.Now()
	if _, err := s.tm.Run(cmds...); err != nil && len(then) > 0 {
		logf("jump to scrollback hit: %v", err)
	}
}

func (s *Sidebar) activePath(win string) string {
	if t := s.focusTarget(win); t != "" {
		if p := s.snap.Pane(t); p != nil {
			return p.Path
		}
	}
	return s.home
}

// newWindow opens a window in the current folder; after != "" inserts it
// right after that window.
func (s *Sidebar) newWindow(after string) {
	base := after
	if base == "" {
		if a := s.snap.ActiveWindow(); a != nil {
			base = a.ID
		}
	}
	// -c is format-expanded: a '#' in the folder name must stay literal.
	cmd := "new-window -c " + tmux.Quote(tmux.EscapeFormat(s.activePath(base)))
	if after != "" {
		cmd += " -a -t " + after
	} else {
		cmd += " -t " + s.sid + ":"
	}
	s.ownSelect = time.Now()
	_, err := s.tm.Run(cmd)
	s.actErr(err, "new window")
}

// reorder moves the window at row from to row to by adjacent swaps, then
// reselects the window that was current.
func (s *Sidebar) reorder(from, to int) {
	if from < 0 || to < 0 || from >= len(s.rows) || to >= len(s.rows) || from == to {
		return
	}
	step := 1
	if to < from {
		step = -1
	}
	cur := s.rows[from].ID
	var cmds []string
	for i := from; i != to; i += step {
		cmds = append(cmds, "swap-window -d -s "+cur+" -t "+s.rows[i+step].ID)
	}
	if a := s.snap.ActiveWindow(); a != nil {
		cmds = append(cmds, "select-window -t "+a.ID)
	}
	if _, err := s.tm.Run(cmds...); err != nil {
		logf("reorder: %v", err)
	}
}

func (s *Sidebar) busyWindow(win string) bool {
	for _, p := range s.snap.UserPanes(win) {
		if !IsShell(p.Cmd) {
			return true
		}
	}
	return false
}

// client is the tmux client a prompt, menu or message goes to: the one
// whose key binding or menu sent the current msg, else one showing the
// sidebar's window (the focused one first), else the first. "" when none.
func (s *Sidebar) client() string {
	clients := s.snap.RealClients()
	if len(clients) == 0 {
		return ""
	}
	for _, c := range clients {
		if s.reqClient != "" && c.Name == s.reqClient {
			return c.Name
		}
	}
	win := ""
	if me := s.me(); me != nil {
		win = me.Window
	} else if a := s.snap.ActiveWindow(); a != nil {
		win = a.ID
	}
	pick := ""
	for _, c := range clients {
		if c.Window != win {
			continue
		}
		if pick == "" {
			pick = c.Name
		}
		if strings.Contains(","+c.Flags+",", ",focused,") {
			return c.Name
		}
	}
	if pick != "" {
		return pick
	}
	return clients[0].Name
}

// confirm asks on the acting client, then runs `msg <action> <id>`. -b:
// without it the prompt holds the control client's queue, and every
// command the sidebar sends, until it is answered.
func (s *Sidebar) confirm(prompt, action, id string) {
	c := s.client()
	if c == "" {
		return
	}
	cmd := "run -b " + tmux.Quote(tmux.EscapeFormat(s.selfCmd("msg", s.sid, action, id)))
	s.tm.Run("confirm-before -b -t " + tmux.Quote(c) + " -p " + tmux.Quote(tmux.EscapeFormat(prompt)) + " " + tmux.Quote(cmd))
}

// closeWindow kills win, asking first when something other than a shell
// runs in it.
func (s *Sidebar) closeWindow(win string) {
	w := s.snap.Window(win)
	if w == nil {
		return
	}
	if !s.busyWindow(win) {
		s.killWindow(win)
		return
	}
	s.confirm(fmt.Sprintf("Close window %d (%s)? (y/n)", w.Index, w.Name), "kill", win)
}

func (s *Sidebar) killWindow(win string) {
	if a := s.snap.ActiveWindow(); a != nil && a.ID == win {
		s.killActiveWindow(win, -1)
		return
	}
	_, err := s.tm.Run("kill-window -t " + win)
	s.actErr(err, "closed window "+win)
}

// closePane kills a user pane, asking first when it runs something other
// than a shell. The window's last user pane closes the window.
func (s *Sidebar) closePane(id string) {
	p := s.snap.Pane(id)
	if p == nil || p.Role != "" {
		return
	}
	if !IsShell(p.Cmd) {
		s.confirm(fmt.Sprintf("Close pane (%s)? (y/n)", PaneName(*p, nil, s.home)), "pkill", id)
		return
	}
	s.killPane(id)
}

func (s *Sidebar) killPane(id string) {
	p := s.snap.Pane(id)
	if p == nil || p.Role != "" {
		return
	}
	if len(s.snap.UserPanes(p.Window)) <= 1 {
		s.killWindow(p.Window)
		return
	}
	_, err := s.tm.Run("kill-pane -t " + id)
	s.actErr(err, "closed pane "+id)
}

func (s *Sidebar) menu(h ui.Hit, x, y int) {
	client := s.client()
	if client == "" || h.Kind != ui.HitRow || h.Row < 0 || h.Row >= len(s.rows) {
		return
	}
	r := s.rows[h.Row]
	act := s.menuCmd(client)
	var title string
	var items []string
	if h.IsPane() {
		p := r.Panes[h.Pane]
		autoname := act("rerun", p.ID)
		autoLabel := "Re-run auto-name"
		if locked, _ := s.rowLocks(r.ID, p.ID); locked {
			autoname, autoLabel = act("unlock", p.ID), "Unlock & auto-name pane"
		}
		title = tmux.EscapeFormat(fmt.Sprintf(" %d · %s ", r.Index, p.Name))
		items = []string{
			"Rename pane", "r", act("prename", p.ID),
			"Close pane", "x", act("pclose", p.ID),
			"", "", "",
			"Move up", "u", act("pup", p.ID),
			"Move down", "d", act("pdown", p.ID),
			"Move to window…", "m", act("pmove", p.ID),
			"Break to new window", "b", act("pbreak", p.ID),
			"", "", "",
			autoLabel, "a", autoname,
		}
	} else {
		autoname := act("rerun", r.ID)
		autoLabel := "Re-run auto-name"
		if locked, _ := s.rowLocks(r.ID, ""); locked {
			autoname, autoLabel = act("unlock", r.ID), "Unlock & auto-name"
		}
		title = tmux.EscapeFormat(fmt.Sprintf(" %d %s ", r.Index, r.Name))
		items = []string{
			"Rename", "r", act("rename", r.ID),
			"Close", "x", act("close", r.ID),
			"", "", "",
			"Move up", "u", act("up", r.ID),
			"Move down", "d", act("down", r.ID),
			"", "", "",
			"New window here", "n", act("new", r.ID),
			autoLabel, "a", autoname,
		}
	}
	s.showMenu(client, title, items, x, y)
}

// menuCmd builds a menu item's command: `msg <action> <id> <client>` to
// this sidebar. Menu commands are format-expanded when the menu is built
// and again by run-shell, so the shell command is escaped twice.
func (s *Sidebar) menuCmd(client string) func(a, id string) string {
	esc2 := func(sh string) string { return tmux.EscapeFormat(tmux.EscapeFormat(sh)) }
	return func(a, id string) string {
		return tmux.Quote("run -b " + tmux.Quote(esc2(s.selfCmd("msg", s.sid, a, id, client))))
	}
}

// showMenu opens a display-menu of (label, key, command) triples, a ""
// label being a separator, under line y.
func (s *Sidebar) showMenu(client, title string, items []string, x, y int) {
	// Not opened from a mouse binding, so -M to take clicks, and -O so the
	// release of the right button that opened it does not close it.
	cmd := []string{"display-menu", "-O", "-M", "-b", "rounded",
		"-s", tmux.Quote("fg=#" + ui.Text + ",bg=#" + ui.Base),
		"-S", tmux.Quote("fg=#" + ui.Surface2 + ",bg=#" + ui.Base),
		"-H", tmux.Quote("fg=#" + ui.Mauve + ",bg=#" + ui.Surface0 + ",bold"),
		"-c", tmux.Quote(client), "-t", s.self,
		"-T", tmux.Quote("#[align=centre]" + title),
		"-x", itoa(x + 1), "-y", itoa(menuBottom(y, len(items)/3, s.h))}
	for i := 0; i < len(items); i += 3 {
		if items[i] == "" {
			cmd = append(cmd, "''")
			continue
		}
		cmd = append(cmd, tmux.Quote(items[i]), tmux.Quote(items[i+1]), items[i+2])
	}
	if _, err := s.tm.Run(strings.Join(cmd, " ")); err != nil {
		logf("menu: %v", err)
	}
}

// menuBottom converts the clicked line into display-menu's -y, which is
// the menu's bottom line: the menu opens just below the pointer, or above
// it when it would not fit (tmux drops a menu that does not fit).
func menuBottom(y, items, screen int) int {
	h := items + 2
	if b := y + h; b < screen {
		return b
	}
	return max(h-1, y)
}

// menuAction runs an action from the menu, a confirm prompt or a key
// binding (`tmux-sidebar msg`). target is a window id, or a pane id for
// the pane actions; it may be empty for focus.
func (s *Sidebar) menuAction(action, target string) {
	switch action {
	case "focus":
		if a := s.snap.ActiveWindow(); a != nil && a.Zoomed {
			s.display("unzoom to use the sidebar")
			return
		}
		s.focusCursor()
		return
	case "rename-window":
		win := target
		if s.snap.Window(win) == nil {
			if a := s.snap.ActiveWindow(); a != nil {
				win = a.ID
			}
		}
		if w := s.snap.Window(win); w != nil && w.Zoomed {
			s.promptRenameWindow(win)
			return
		}
		s.enterKbd()
		s.startEditWindow(win, true)
		return
	case "rename-pane":
		s.renamePaneKey(target)
		return
	case "rerun", "unlock": // the menu's "Re-run auto-name" / "Unlock & auto-name"
		run := s.rerunName // like `a`
		if action == "unlock" {
			run = s.unlockRename
		}
		if p := s.snap.Pane(target); p != nil && p.Role == "" {
			run(p.Window, target)
		} else if s.snap.Window(target) != nil {
			run(target, "")
		}
		return
	case "prename", "pclose", "pkill", "pup", "pdown", "pmove", "pbreak":
		if s.snap.Pane(target) == nil {
			return
		}
		switch action {
		case "pup", "pdown":
			s.enterKbd() // the cursor follows the pane, for J/K next
			d := -1
			if action == "pdown" {
				d = 1
			}
			s.movePane(target, d)
		case "pmove":
			if h, ok := s.paneHit(target); ok {
				s.menuReq = &menuReq{hit: h, x: 1, y: -1, move: true}
			}
		case "pbreak":
			s.breakPane(target, false)
		case "prename":
			s.enterKbd()
			s.startEditPane(target, false)
		case "pclose":
			s.closePane(target)
		case "pkill":
			s.killPane(target)
		}
		return
	}
	if win, ok := strings.CutPrefix(action, "pjoin:"); ok {
		if s.snap.Pane(target) != nil && s.snap.Window(win) != nil {
			s.joinPane(target, win, false)
		}
		return
	}
	if s.snap.Window(target) == nil {
		return
	}
	switch action {
	case "rename":
		s.enterKbd()
		s.startEditWindow(target, false)
	case "close":
		s.closeWindow(target)
	case "kill":
		s.killWindow(target)
	case "up", "down":
		i := s.rowIndex(target)
		j := i - 1
		if action == "down" {
			j = i + 1
		}
		if i >= 0 && j >= 0 && j < len(s.rows) {
			s.reorder(i, j)
		}
	case "new":
		s.newWindow(target)
	}
}

// renamePaneKey is prefix+.: rename the current pane inline, on its own
// line (a single pane's too). In a zoomed window, tmux's prompt.
func (s *Sidebar) renamePaneKey(target string) {
	p := s.snap.Pane(target)
	if p == nil || p.Role != "" {
		target = ""
		if a := s.snap.ActiveWindow(); a != nil {
			target = s.focusTarget(a.ID)
		}
		if p = s.snap.Pane(target); p == nil {
			return
		}
	}
	// Selecting the sidebar would unzoom the window, and a pane with no
	// line of its own (compact view, an idle unnamed lone shell) has no
	// place to edit in: tmux's prompt instead.
	if w := s.snap.Window(p.Window); (w == nil || !w.Zoomed) && s.paneShown(target) {
		s.enterKbd()
		s.startEditPane(target, true)
		return
	}
	c := s.client()
	if c == "" {
		return
	}
	s.tm.Run("command-prompt -b -t " + tmux.Quote(c) + " -I " + tmux.Quote(tmux.EscapeFormat(PaneName(*p, nil, s.home))) +
		" -p '(rename-pane)' " + tmux.Quote(renamePaneTmpl(target)))
}

// paneShown reports whether pane has a line of its own in the expanded
// list (an edit expands the sidebar), so it can be renamed inline.
func (s *Sidebar) paneShown(pane string) bool {
	v := s.view()
	v.Width = max(v.Width, ui.ExpandedWidth)
	v.Search = nil
	for _, l := range ui.Layout(v).Content {
		if l.Hit.IsPane() && s.hitID(l.Hit) == pane {
			return true
		}
	}
	return false
}

// promptRenameWindow renames win with tmux's prompt (the window is zoomed).
func (s *Sidebar) promptRenameWindow(win string) {
	w, c := s.snap.Window(win), s.client()
	if w == nil || c == "" {
		return
	}
	s.tm.Run("command-prompt -b -t " + tmux.Quote(c) + " -I " + tmux.Quote(tmux.EscapeFormat(w.Name)) +
		" -p '(rename-window)' " + tmux.Quote(renameWindowTmpl(win)))
}

// display shows a short message on the acting client.
func (s *Sidebar) display(msg string) {
	if c := s.client(); c != "" {
		s.tm.Run("display-message -c " + tmux.Quote(c) + " " + tmux.Quote(tmux.EscapeFormat(msg)))
	}
}

// promptID writes a pane id for a command-prompt template: the template
// replaces "%1" (and the "%1" in "%12") with the reply, so the digits get
// a leading 0, which tmux's id lookup ignores.
func promptID(id string) string {
	if strings.HasPrefix(id, "%") {
		return "%0" + id[1:]
	}
	return id
}

// renamePaneTmpl is a command-prompt template that names pane and locks
// the name. The reply ("%%%", escaped for double quotes) goes through a
// scratch option so an empty reply changes nothing, and so it is never
// read as a format.
func renamePaneTmpl(pane string) string {
	t := promptID(pane)
	return "set -p -t " + t + ` @pane_name_new "%%%" ; ` +
		"if -F -t " + t + ` "#{!=:#{@pane_name_new},}" { set -pF -t ` + t + ` @pane_name "#{@pane_name_new}" ; set -p -t ` + t + " @pane_name_locked 1 } ; " +
		"set -pu -t " + t + " @pane_name_new"
}

// renameWindowTmpl is renamePaneTmpl for a window name.
func renameWindowTmpl(win string) string {
	return "set -w -t " + win + ` @name_new "%%%" ; ` +
		"if -F -t " + win + ` "#{!=:#{@name_new},}" { rename-window -t ` + win + ` -- "#{@name_new}" ; set -w -t ` + win + " @name_locked 1 ; set -w -t " + win +
		" automatic-rename off ; set -wu -t " + win + " @name_fallback } ; set -wu -t " + win + " @name_new"
}

func (s *Sidebar) startEditHit(h ui.Hit, ret bool) {
	if id := s.hitID(h); id != "" {
		if h.IsPane() {
			s.startEditPane(id, ret)
		} else {
			s.startEditWindow(id, ret)
		}
	}
}

// startEditWindow opens the inline editor on a window's name. ret: the
// edit came from a key binding, so focus goes back once it ends.
func (s *Sidebar) startEditWindow(win string, ret bool) {
	i := s.rowIndex(win)
	if i < 0 {
		return
	}
	name := []rune(s.rows[i].Name)
	s.edit = &ui.Edit{Row: i, Pane: -1, Text: name, Cursor: len(name)}
	s.editWin, s.editPane, s.editReturn = win, "", ret
	s.curWin, s.curPane, s.curLost = win, "", false
	s.closeSearch()
	s.expanded = true
	if i, j, ok := s.editTarget(); ok {
		s.reveal(ui.Hit{Kind: ui.HitRow, Row: i, Pane: j})
	}
	s.lastMouse = time.Now()
	// Keys must come to this pane while editing.
	if me := s.me(); me == nil || !me.Active {
		s.selectSelf()
	}
}

func (s *Sidebar) startEditPane(pane string, ret bool) {
	p := s.snap.Pane(pane)
	if p == nil {
		return
	}
	i := s.rowIndex(p.Window)
	name := []rune(PaneName(*p, s.byPane[pane], s.home))
	if i >= 0 {
		if j := paneIndex(s.rows[i], pane); j >= 0 {
			name = []rune(s.rows[i].Panes[j].Name) // what the row shows
		}
	}
	s.edit = &ui.Edit{Row: i, Pane: -1, Text: name, Cursor: len(name)}
	s.editWin, s.editPane, s.editReturn = p.Window, pane, ret
	s.curWin, s.curPane, s.curLost = p.Window, pane, false
	s.closeSearch()
	s.expanded = true
	if i, j, ok := s.editTarget(); ok {
		s.reveal(ui.Hit{Kind: ui.HitRow, Row: i, Pane: j})
	}
	s.lastMouse = time.Now()
	if me := s.me(); me == nil || !me.Active {
		s.selectSelf()
	}
}

func (s *Sidebar) endEdit(commit bool) {
	e, win, pane, ret := s.edit, s.editWin, s.editPane, s.editReturn
	s.edit, s.editWin, s.editPane, s.editReturn = nil, "", "", false
	if commit && e != nil {
		name := strings.TrimSpace(string(e.Text))
		switch {
		case name == "":
		case pane != "":
			_, err := s.tm.Run(
				"set -p -t "+pane+" @pane_name "+tmux.Quote(name),
				"set -p -t "+pane+" @pane_name_locked 1",
			)
			s.actErr(err, "renamed "+pane+" “"+name+"”")
			if err == nil && s.cfg.JobOn(jobs.WindowNaming) {
				// The window is a summary of its panes: it follows (a
				// locked window name stays; one pane's name, no call).
				if p := s.snap.Pane(pane); p != nil {
					s.runBackground("name", "--window", p.Window)
				}
			}
		default:
			_, err := s.tm.Run(
				"rename-window -t "+win+" -- "+tmux.Quote(tmux.EscapeFormat(name)),
				"set -w -t "+win+" @name_locked 1",
				"set -w -t "+win+" automatic-rename off",
				"set -wu -t "+win+" @name_fallback",
			)
			s.actErr(err, "renamed "+win+" “"+name+"”")
		}
	}
	if ret || !s.kbd {
		s.exitKbd(true)
	}
	s.lastMouse = time.Now()
}

func (s *Sidebar) onKey(k ui.Key) bool {
	switch k.Name {
	case "focus-in":
		if !s.kbd {
			// A click explains it, and its press follows; otherwise tmux
			// moved focus here by itself and gets it back after focusGrace.
			s.focusInAt = time.Now()
			time.AfterFunc(focusGrace, func() { signal1(s.focusC) })
		}
		return false
	case "focus-out":
		return true
	}
	if s.edit != nil {
		return s.editKey(k)
	}
	if !s.kbd {
		// Focus landed here without a click or key binding: give it back.
		return s.restoreFocus()
	}
	if s.setOpen {
		return s.settingsKey(k)
	}
	if s.logOpen {
		return s.logKey(k)
	}
	if s.search != nil {
		return s.searchKey(k)
	}
	return s.navKey(k)
}

func (s *Sidebar) editKey(k ui.Key) bool {
	e := s.edit
	switch k.Name {
	case "enter":
		s.endEdit(true)
		return true
	case "esc", "ctrl-c":
		s.endEdit(false)
		return true
	case "backspace":
		if e.Cursor > 0 {
			e.Text = append(e.Text[:e.Cursor-1], e.Text[e.Cursor:]...)
			e.Cursor--
		}
	case "delete":
		if e.Cursor < len(e.Text) {
			e.Text = append(e.Text[:e.Cursor], e.Text[e.Cursor+1:]...)
		}
	case "left", "ctrl-b":
		if e.Cursor > 0 {
			e.Cursor--
		}
	case "right", "ctrl-f":
		if e.Cursor < len(e.Text) {
			e.Cursor++
		}
	case "home", "ctrl-a":
		e.Cursor = 0
	case "end", "ctrl-e":
		e.Cursor = len(e.Text)
	case "ctrl-u":
		e.Text, e.Cursor = e.Text[e.Cursor:], 0
	case "ctrl-w":
		i := e.Cursor
		for i > 0 && e.Text[i-1] == ' ' {
			i--
		}
		for i > 0 && e.Text[i-1] != ' ' {
			i--
		}
		e.Text = append(e.Text[:i], e.Text[e.Cursor:]...)
		e.Cursor = i
	case "":
		if ui.Printable(k.Rune) && len(e.Text) < 64 {
			e.Text = append(e.Text[:e.Cursor], append([]rune{k.Rune}, e.Text[e.Cursor:]...)...)
			e.Cursor++
		}
	}
	return false
}

// navKey is keyboard mode without a search or an edit.
func (s *Sidebar) navKey(k ui.Key) bool {
	g := s.pendingG
	s.pendingG = false
	r := rune(0)
	if k.Name == "" {
		r = k.Rune
	}
	switch {
	case k.Name == "down" || k.Name == "ctrl-n" || r == 'j':
		s.moveCursor(1)
	case k.Name == "up" || k.Name == "ctrl-p" || r == 'k':
		s.moveCursor(-1)
	case r == 'g':
		if g {
			s.cursorEnd(false)
			s.scroll = 0
		} else {
			s.pendingG = true
		}
	case r == 'G':
		s.cursorEnd(true)
		s.scroll = s.layout().MaxScroll
	case k.Name == "ctrl-d":
		s.pageMove(max(1, s.layout().ListH/2))
	case k.Name == "ctrl-u":
		s.pageMove(-max(1, s.layout().ListH/2))
	case k.Name == "pgdn" || k.Name == "ctrl-f":
		s.pageMove(s.layout().Page())
	case k.Name == "pgup" || k.Name == "ctrl-b":
		s.pageMove(-s.layout().Page())
	case r == 'c':
		s.toggleCompact()
	case r == 's':
		s.openSettings()
	case r == 'L':
		s.openLog()
	case r == 'R' || r == 'U' || r == 'a':
		if h, ok := s.cursorHit(); ok {
			win := s.rows[h.Row].ID
			pane := ""
			if h.IsPane() {
				pane = s.hitID(h)
			}
			switch r {
			case 'a':
				s.rerunName(win, pane)
			case 'U':
				s.unlockRename(win, pane)
			default:
				s.renameNow(win, pane)
			}
		}
	case k.Name == "enter" || r == 'l':
		s.jump()
	case r == 'h':
		if s.curPane != "" {
			s.curPane = ""
		}
	case r == '/':
		s.openSearch()
	case r == 'r':
		if h, ok := s.cursorHit(); ok {
			s.startEditHit(h, false)
		}
	case r == 'x':
		if h, ok := s.cursorHit(); ok {
			if h.IsPane() {
				s.closePane(s.hitID(h))
			} else {
				s.closeWindow(s.hitID(h))
			}
		}
	case r == 'K' || r == 'J':
		if h, ok := s.cursorHit(); ok {
			d := 1
			if r == 'K' {
				d = -1
			}
			s.moveRow(h, d)
		}
	case r == 'm':
		if h, ok := s.cursorHit(); ok && h.IsPane() {
			s.menuReq = &menuReq{hit: h, x: 1, y: -1, move: true}
		}
	case r == 'b':
		if h, ok := s.cursorHit(); ok && h.IsPane() {
			s.breakPane(s.hitID(h), false)
		}
	case r == 'n':
		s.exitKbd(false)
		s.newWindow("")
	case k.Name == "esc" || k.Name == "ctrl-c" || r == 'q':
		s.exitKbd(true)
	default:
		return false
	}
	return true
}

func (s *Sidebar) openSearch() {
	s.enterKbd()
	s.search = &ui.Search{}
	if s.transcripts == nil {
		s.transcripts = map[string]*search.Transcript{}
	}
	s.loadSearch(true)
	if s.searchT == nil {
		s.searchT = time.NewTicker(searchEvery)
	}
	s.cursorEnd(false)
}

// searchKey edits the query; letters (j and k included) go into it, so
// the arrows and Ctrl-n/Ctrl-p move among matches.
func (s *Sidebar) searchKey(k ui.Key) bool {
	q := s.search
	switch k.Name {
	case "esc", "ctrl-c":
		s.closeSearch()
		return true
	case "tab":
		// The cursor pane's next content hit.
		if s.sdata != nil && s.curPane != "" {
			s.sdata.Pick[s.curPane]++
			s.sdata.Ver++
		} else if s.sdata != nil && s.curWin != "" {
			if r := s.rowIndex(s.curWin); r >= 0 && len(s.rows[r].Panes) == 1 {
				s.sdata.Pick[s.rows[r].Panes[0].ID]++
				s.sdata.Ver++
			}
		}
		return true
	case "ctrl-r":
		s.loadSearch(true)
		return true
	case "enter":
		if _, ok := s.cursorHit(); ok {
			s.jump()
		}
		return true
	case "down", "ctrl-n":
		s.moveCursor(1)
		return true
	case "up", "ctrl-p":
		s.moveCursor(-1)
		return true
	case "backspace":
		if len(q.Query) > 0 {
			q.Query = q.Query[:len(q.Query)-1]
		}
	case "ctrl-u":
		q.Query = nil
	case "ctrl-w":
		t := strings.TrimRight(string(q.Query), " ")
		if i := strings.LastIndexByte(t, ' '); i >= 0 {
			q.Query = []rune(t[:i+1])
		} else {
			q.Query = nil
		}
	case "":
		if ui.Printable(k.Rune) && len(q.Query) < 64 {
			q.Query = append(q.Query, k.Rune)
		}
	default:
		return false
	}
	s.cursorEnd(false) // the first match
	return true
}

// cursorHit is the cursor as a hit in the current rows.
func (s *Sidebar) cursorHit() (ui.Hit, bool) {
	v := s.view()
	if v.Cursor == nil {
		return ui.Hit{}, false
	}
	return ui.Hit{Kind: ui.HitRow, Row: v.Cursor.Row, Pane: v.Cursor.Pane}, true
}

func (s *Sidebar) setCursor(h ui.Hit) {
	if h.Kind != ui.HitRow || h.Row < 0 || h.Row >= len(s.rows) {
		return
	}
	s.curWin, s.curPane, s.curLost = s.rows[h.Row].ID, "", false
	if h.IsPane() {
		s.curPane = s.rows[h.Row].Panes[h.Pane].ID
	}
}

// moveCursor moves among the cursor stops on screen, stopping at the ends.
func (s *Sidebar) moveCursor(d int) {
	v := s.view()
	nav := ui.Nav(v)
	if len(nav) == 0 {
		return
	}
	if v.Cursor == nil { // lost: j starts at the top, k at the bottom
		s.cursorEnd(d < 0)
		return
	}
	at := 0
	for i, h := range nav {
		if h.Row == v.Cursor.Row && h.Pane == v.Cursor.Pane {
			at = i
		}
	}
	at = min(max(at+d, 0), len(nav)-1)
	s.setCursor(nav[at])
	s.revealCursor()
}

func (s *Sidebar) cursorEnd(bottom bool) {
	nav := ui.Nav(s.view())
	if len(nav) == 0 {
		// A search with no result yet: the first one to appear (a
		// capture or transcript arriving) gets the cursor.
		s.curTop = s.search != nil
		return
	}
	s.curTop = false
	if bottom {
		s.setCursor(nav[len(nav)-1])
	} else {
		s.setCursor(nav[0])
	}
	s.revealCursor()
}

// jump goes to the cursor's window (and pane) and gives that pane focus.
// On a search's scrollback hit the pane then lands on the matched text in
// copy mode (SPEC §5b).
func (s *Sidebar) jump() {
	h, ok := s.cursorHit()
	if !ok {
		return
	}
	win, pane := s.rows[h.Row].ID, ""
	if h.IsPane() {
		pane = s.rows[h.Row].Panes[h.Pane].ID
	}
	find := s.scrollbackFind(h)
	s.exitKbd(false)
	s.selectTarget(win, pane, true, find...)
}

// scrollbackFind is, for a row hit whose search hit (the best, or the
// one Tab picked) comes from the pane's scrollback, the commands that put
// that pane in copy mode from its bottom and search back for the matched
// text: plain text (search-backward-text; search-backward takes a
// regular expression), single-quoted for the parser; a search string is
// not format-expanded, so '#' stays as it is. nil for any other hit.
func (s *Sidebar) scrollbackFind(h ui.Hit) []string {
	if s.search == nil || h.Kind != ui.HitRow || h.Row < 0 || h.Row >= len(s.rows) {
		return nil
	}
	r := s.rows[h.Row]
	pane := ""
	switch {
	case h.IsPane() && h.Pane < len(r.Panes):
		pane = r.Panes[h.Pane].ID
	case !h.IsPane() && len(r.Panes) == 1:
		pane = r.Panes[0].ID // a one-pane window's hit is its pane's
	default:
		return nil
	}
	hit := s.view().SearchHit(h.Row, h.Pane)
	if hit == nil || hit.Glyph != search.GlyphScrollback {
		return nil
	}
	text := matchedText(hit.Snippet, hit.SnipPos)
	if text == "" {
		return nil
	}
	t := " -t " + pane
	return []string{
		"copy-mode" + t,
		"send-keys" + t + " -X history-bottom",
		"send-keys" + t + " -X search-backward-text " + tmux.Quote(text),
	}
}

// matchMax caps the text searched for: past it, only the longest run of
// matched characters.
const matchMax = 120

// matchedText is the part of line the query matched: from its first
// matched character to its last, verbatim, so the search lands on that
// line; when that is long, the longest run of consecutive matches.
func matchedText(line string, pos []int) string {
	r := []rune(line)
	lo, hi := len(r), -1
	on := map[int]bool{}
	for _, p := range pos {
		if p < 0 || p >= len(r) {
			continue
		}
		lo, hi = min(lo, p), max(hi, p)
		on[p] = true
	}
	if hi < 0 {
		return ""
	}
	if hi-lo < matchMax {
		return string(r[lo : hi+1])
	}
	best, bestAt := 0, 0
	for i := lo; i <= hi; i++ {
		if on[i] && !on[i-1] {
			n := 0
			for on[i+n] {
				n++
			}
			if n > best {
				best, bestAt = n, i
			}
		}
	}
	return string(r[bestAt : bestAt+min(best, matchMax)])
}
