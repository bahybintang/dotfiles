package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/tmux"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

// onInput handles one mouse or key event; true means tmux state must be
// re-synced (expand/collapse, window switched, ...).
func (s *Sidebar) onInput(in ui.Input) bool {
	if in.Key != nil {
		return s.onKey(*in.Key)
	}
	m := *in.Mouse
	s.lastMouse = time.Now()
	s.mouseX, s.mouseY = m.X, m.Y
	s.menuOpen = false
	dirty := false
	if !s.expanded {
		s.expanded = true
		dirty = true
	}
	if !s.pinned {
		s.armCollapse()
	}
	// Hit-test in the geometry on screen: the pane's current width. Rows
	// move when the rail expands (one line per row becomes two), and the
	// resize lands after this event.
	hit := ui.HitTest(s.view(), m.X, m.Y)
	s.setHover(hit)
	if m.Wheel != 0 {
		return dirty
	}
	switch {
	case m.Motion:
		if s.pressed != nil && s.pressed.button == ui.ButtonLeft && s.pressed.hit.Kind == ui.HitRow && hit.Kind == ui.HitRow {
			s.dragTo = hit.Row
		}
		return dirty
	case m.Press:
		switch m.Button {
		case ui.ButtonLeft:
			s.pressed = &press{hit: hit, button: m.Button, x: m.X, y: m.Y, width: s.w}
			s.dragTo = -1
		case ui.ButtonMiddle:
			if hit.Kind == ui.HitRow {
				s.closeWindow(s.rows[hit.Row].ID)
				return true
			}
		case ui.ButtonRight:
			if hit.Kind == ui.HitRow {
				// Opened after the sync that widens the pane: resizing the
				// pane under an open menu closes it.
				s.menuReq = &menuReq{row: hit.Row, x: m.X, y: m.Y}
				return true
			}
		}
		return s.restoreFocus() || dirty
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
		case p.hit.Kind == ui.HitRow && dragTo >= 0 && dragTo != p.hit.Row && hit.Kind == ui.HitRow:
			s.reorder(p.hit.Row, dragTo)
		case p.hit.Kind == ui.HitRow && hit.Kind == ui.HitRow && hit.Row == p.hit.Row:
			id := s.rows[hit.Row].ID
			if s.lastClick.row == id && time.Since(s.lastClick.at) < doubleClick {
				s.lastClick = click{}
				s.startEdit(id)
				return true
			}
			s.lastClick = click{row: id, at: time.Now()}
			s.selectWindow(id)
		case p.hit.Kind == ui.HitPlus && hit.Kind == ui.HitPlus:
			s.newWindow("")
		}
		s.restoreFocus()
		return true
	}
}

func (s *Sidebar) setHover(hit ui.Hit) {
	s.hover, s.hoverPlus = -1, false
	switch hit.Kind {
	case ui.HitRow:
		s.hover = hit.Row
	case ui.HitPlus:
		s.hoverPlus = true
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

// restoreFocus hands keyboard focus back to the user's pane: tmux's default
// MouseDown binding selects the pane that was clicked.
func (s *Sidebar) restoreFocus() bool {
	if s.edit != nil {
		return false
	}
	me := s.snap.Pane(s.self)
	if me == nil {
		return false
	}
	if t := s.focusTarget(me.Window); t != "" {
		s.ctl.Run("select-pane -t " + t)
	}
	return false
}

func (s *Sidebar) selectWindow(id string) {
	me := s.snap.Pane(s.self)
	var cmds []string
	if me != nil {
		if t := s.focusTarget(me.Window); t != "" {
			cmds = append(cmds, "select-pane -t "+t)
		}
	}
	cmds = append(cmds, "select-window -t "+id)
	s.ctl.Run(cmds...)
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
	if _, err := s.ctl.Run(cmd); err != nil {
		logf("new-window: %v", err)
	}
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
	if _, err := s.ctl.Run(cmds...); err != nil {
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
	clients := s.snap.RealClients()
	if len(clients) == 0 {
		return
	}
	prompt := fmt.Sprintf("Close window %d (%s)? (y/n)", w.Index, w.Name)
	cmd := "run -b " + tmux.Quote(tmux.EscapeFormat(s.selfCmd("msg", s.sid, "kill", win)))
	s.ctl.Run("confirm-before -c " + tmux.Quote(clients[0].Name) + " -p " + tmux.Quote(tmux.EscapeFormat(prompt)) + " " + tmux.Quote(cmd))
}

func (s *Sidebar) killWindow(win string) {
	if a := s.snap.ActiveWindow(); a != nil && a.ID == win {
		s.killActiveWindow(win, -1)
		return
	}
	s.ctl.Run("kill-window -t " + win)
}

func (s *Sidebar) menu(row, x, y int) {
	clients := s.snap.RealClients()
	if len(clients) == 0 || row < 0 || row >= len(s.rows) {
		return
	}
	r := s.rows[row]
	// Menu commands are format-expanded when the menu is built and again
	// by run-shell, so the shell command is escaped twice.
	esc2 := func(sh string) string { return tmux.EscapeFormat(tmux.EscapeFormat(sh)) }
	act := func(a string) string {
		return tmux.Quote("run -b " + tmux.Quote(esc2(s.selfCmd("msg", s.sid, a, r.ID))))
	}
	autoname := "set -wu -t " + r.ID + " @name_locked ; run -b " +
		tmux.Quote(esc2(s.selfCmd("name", "--window", r.ID, "--force")+" >/dev/null 2>&1 || true"))
	title := tmux.EscapeFormat(fmt.Sprintf(" %d %s ", r.Index, r.Name))
	items := []string{
		"Rename", "r", act("rename"),
		"Close", "x", act("close"),
		"", "", "",
		"Move up", "u", act("up"),
		"Move down", "d", act("down"),
		"", "", "",
		"New window here", "n", act("new"),
		"Re-run auto-name", "a", tmux.Quote(autoname),
	}
	// Not opened from a mouse binding, so -M to take clicks, and -O so the
	// release of the right button that opened it does not close it.
	cmd := []string{"display-menu", "-O", "-M", "-b", "rounded",
		"-s", tmux.Quote("fg=#" + ui.Text + ",bg=#" + ui.Base),
		"-S", tmux.Quote("fg=#" + ui.Surface2 + ",bg=#" + ui.Base),
		"-H", tmux.Quote("fg=#" + ui.Mauve + ",bg=#" + ui.Surface0 + ",bold"),
		"-c", tmux.Quote(clients[0].Name), "-t", s.self,
		"-T", tmux.Quote("#[align=centre]" + title),
		"-x", itoa(x + 1), "-y", itoa(menuBottom(y, len(items)/3, s.h))}
	for i := 0; i < len(items); i += 3 {
		if items[i] == "" {
			cmd = append(cmd, "''")
			continue
		}
		cmd = append(cmd, tmux.Quote(items[i]), tmux.Quote(items[i+1]), items[i+2])
	}
	if _, err := s.ctl.Run(strings.Join(cmd, " ")); err != nil {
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

// menuAction runs an action chosen from the menu or a confirm prompt.
func (s *Sidebar) menuAction(action, win string) {
	if s.snap.Window(win) == nil {
		return
	}
	switch action {
	case "rename":
		s.startEdit(win)
	case "close":
		s.closeWindow(win)
	case "kill":
		s.killWindow(win)
	case "up", "down":
		i := s.rowIndex(win)
		j := i - 1
		if action == "down" {
			j = i + 1
		}
		if i >= 0 && j >= 0 && j < len(s.rows) {
			s.reorder(i, j)
		}
	case "new":
		s.newWindow(win)
	}
}

func (s *Sidebar) startEdit(win string) {
	i := s.rowIndex(win)
	if i < 0 {
		return
	}
	name := []rune(s.rows[i].Name)
	s.edit = &ui.Edit{Row: i, Text: name, Cursor: len(name)}
	s.editWin = win
	s.expanded = true
	s.lastMouse = time.Now()
	// Keys must come to this pane while editing.
	s.ctl.Run("select-pane -t " + s.self)
}

func (s *Sidebar) endEdit(commit bool) {
	e, win := s.edit, s.editWin
	s.edit, s.editWin = nil, ""
	if commit && e != nil {
		name := strings.TrimSpace(string(e.Text))
		if name != "" {
			s.ctl.Run(
				"rename-window -t "+win+" -- "+tmux.Quote(tmux.EscapeFormat(name)),
				"set -w -t "+win+" @name_locked 1",
				"set -w -t "+win+" automatic-rename off",
				"set -wu -t "+win+" @name_fallback",
			)
		}
	}
	s.restoreFocus()
	s.lastMouse = time.Now()
	if !s.pinned {
		s.armCollapse()
	}
}

func (s *Sidebar) onKey(k ui.Key) bool {
	e := s.edit
	if e == nil {
		// Focus landed here without an edit (keyboard pane switch): give
		// it back.
		return s.restoreFocus()
	}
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
	case "left":
		if e.Cursor > 0 {
			e.Cursor--
		}
	case "right":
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
		if k.Rune >= 0x20 && len(e.Text) < 64 {
			e.Text = append(e.Text[:e.Cursor], append([]rune{k.Rune}, e.Text[e.Cursor:]...)...)
			e.Cursor++
		}
	}
	return false
}
