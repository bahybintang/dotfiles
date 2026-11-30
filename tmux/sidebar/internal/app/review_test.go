package app

import (
	"strings"
	"testing"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

func (r *rec) hasPrefix(p string) string {
	for _, c := range r.cmds {
		if strings.HasPrefix(c, p) {
			return c
		}
	}
	return ""
}

func (r *rec) selects() bool { return r.hasPrefix("select-pane") != "" }

// Two clients on the session: ttys1 (focused) and ttys2.
func twoClients(s *Sidebar) {
	s.snap.Clients = []Client{
		{Name: "/dev/ttys1", Flags: "attached,focused", Window: "@1"},
		{Name: "/dev/ttys2", Flags: "attached", Window: "@1"},
	}
}

// In a zoomed window the keys must not select the sidebar (that unzooms
// it): prefix+e says so, prefix+, and prefix+. use tmux's prompt.
func TestZoomedWindowKeepsFocus(t *testing.T) {
	s := testSidebar(ui.CollapsedWidth)
	defer stop(s)
	twoClients(s)
	s.snap.Windows[0].Zoomed = true

	s.onMessage("msg focus @1 /dev/ttys2")
	if s.kbd || cmds(s).selects() || cmds(s).hasPrefix("display-message -c '/dev/ttys2' ") == "" {
		t.Errorf("focus while zoomed: kbd %v %v", s.kbd, cmds(s).cmds)
	}
	cmds(s).reset()
	s.onMessage("msg rename-window @1 /dev/ttys2")
	if s.kbd || s.edit != nil || cmds(s).selects() || cmds(s).hasPrefix("command-prompt -b -t '/dev/ttys2' ") == "" {
		t.Errorf("rename-window while zoomed: %v", cmds(s).cmds)
	}
	// A window with two user panes edits inline unless zoomed.
	s.snap.Windows[0].Active, s.snap.Windows[1].Active = false, true
	s.snap.Windows[1].Zoomed = true
	cmds(s).reset()
	s.onMessage("msg rename-pane %3 /dev/ttys2")
	if s.kbd || s.edit != nil || cmds(s).selects() || cmds(s).hasPrefix("command-prompt -b -t '/dev/ttys2' ") == "" {
		t.Errorf("rename-pane while zoomed: %v", cmds(s).cmds)
	}
	s.snap.Windows[1].Zoomed = false
	cmds(s).reset()
	s.onMessage("msg rename-pane %3 /dev/ttys2")
	if s.edit == nil || !s.kbd {
		t.Errorf("rename-pane unzoomed is inline: %v", cmds(s).cmds)
	}
}

// Prompts go to the client that asked; without a name, to the focused
// client showing the sidebar's window; an unknown name falls back too.
func TestPromptsTargetActingClient(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	twoClients(s)
	s.snap.Window("@3").Zoomed = true // %4's window: tmux's prompt, not inline
	s.onMessage("msg rename-pane %4 /dev/ttys2")
	if cmds(s).hasPrefix("command-prompt -b -t '/dev/ttys2' ") == "" {
		t.Errorf("named client: %v", cmds(s).cmds)
	}
	if s.reqClient != "" {
		t.Error("reqClient outlived its message")
	}
	cmds(s).reset()
	s.onMessage("msg rename-pane %4 /dev/gone")
	if cmds(s).hasPrefix("command-prompt -b -t '/dev/ttys1' ") == "" {
		t.Errorf("unknown client: %v", cmds(s).cmds)
	}
	// A middle click (no msg) confirms on the focused client of @1.
	s.snap.Clients[0].Flags, s.snap.Clients[1].Flags = "attached", "attached,focused"
	cmds(s).reset()
	s.closePane("%3") // k9s: asks first
	if cmds(s).hasPrefix("confirm-before -b -t '/dev/ttys2' ") == "" {
		t.Errorf("mouse confirm: %v", cmds(s).cmds)
	}
	// A client on another window is a last resort.
	s.snap.Clients = []Client{{Name: "/dev/other", Window: "@3"}, {Name: "/dev/here", Window: "@1"}}
	if c := s.client(); c != "/dev/here" {
		t.Errorf("client() = %q", c)
	}
	// The menu opens on that client and its items name it.
	cmds(s).reset()
	s.menu(ui.RowHit(1), 2, 2)
	m := cmds(s).hasPrefix("display-menu")
	if !strings.Contains(m, "-c '/dev/here'") || !strings.Contains(m, "/dev/here") || strings.Count(m, "/dev/here") < 3 {
		t.Errorf("menu: %s", m)
	}
}

func TestPromptTemplates(t *testing.T) {
	for id, want := range map[string]string{"%1": "%01", "%12": "%012", "%7": "%07"} {
		tm := renamePaneTmpl(id)
		if strings.Contains(strings.ReplaceAll(tm, want, ""), "%1") || !strings.Contains(tm, "-t "+want+" ") {
			t.Errorf("%s: %s", id, tm)
		}
		if strings.Count(tm, "%%") != 1 || !strings.Contains(tm, `"%%%"`) {
			t.Errorf("%s: reply placeholder: %s", id, tm)
		}
		if !strings.Contains(tm, `#{!=:#{@pane_name_new},}`) {
			t.Errorf("%s: no empty guard: %s", id, tm)
		}
	}
	w := renameWindowTmpl("@3")
	if strings.Count(w, "%%") != 1 || !strings.Contains(w, `#{!=:#{@name_new},}`) || !strings.Contains(w, `rename-window -t @3 -- "#{@name_new}"`) {
		t.Errorf("window: %s", w)
	}
}

// removeWindow drops win from the rows and the snapshot, as a reload
// after it closed would.
func removeWindow(s *Sidebar, win string) {
	var rows []ui.Row
	for _, r := range s.rows {
		if r.ID != win {
			rows = append(rows, r)
		}
	}
	s.rows = rows
	var ws []Window
	for _, w := range s.snap.Windows {
		if w.ID != win {
			ws = append(ws, w)
		}
	}
	var ps []Pane
	for _, p := range s.snap.Panes {
		if p.Window != win {
			ps = append(ps, p)
		}
	}
	s.snap.Windows, s.snap.Panes = ws, ps
}

// A cursor whose row vanished is gone: x and r do nothing (they must not
// hit the row that slid into its place) until j/k/gg/G.
func TestCursorVanishes(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	s.onMessage("msg focus")
	s.setCursor(ui.RowHit(2))
	removeWindow(s, "@3")
	s.dropVanished()
	if _, ok := s.cursorHit(); ok {
		t.Fatal("cursor survived its window")
	}
	cmds(s).reset()
	s.onInput(key('x'))
	s.onInput(key('r'))
	if len(cmds(s).cmds) != 0 || s.edit != nil {
		t.Errorf("x/r acted without a cursor: %v edit %+v", cmds(s).cmds, s.edit)
	}
	s.onInput(key('j'))
	if h, ok := s.cursorHit(); !ok || h.Row != 0 {
		t.Errorf("j from no cursor: %+v %v", h, ok)
	}
	// A vanished pane row too.
	s.setCursor(ui.Hit{Kind: ui.HitRow, Row: 1, Pane: 1})
	s.rows[1].Panes = s.rows[1].Panes[:1]
	s.snap.Panes = s.snap.Panes[:len(s.snap.Panes)-1] // %3
	s.dropVanished()
	if _, ok := s.cursorHit(); ok {
		t.Error("cursor survived its pane")
	}
	s.onInput(key('G'))
	if _, ok := s.cursorHit(); !ok {
		t.Error("G did not bring the cursor back")
	}
}

// An edit whose target vanished ends as Esc would: from a key binding,
// keyboard mode ends and focus goes back.
func TestEditTargetVanishes(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	s.onMessage("msg rename-window @2")
	if s.edit == nil || !s.editReturn {
		t.Fatal("no edit")
	}
	s.snap.Windows[0].Active = false // @2 closes; @1 keeps the sidebar
	removeWindow(s, "@2")
	cmds(s).reset()
	s.dropVanished()
	if s.edit != nil || s.editReturn || s.kbd {
		t.Errorf("edit %+v return %v kbd %v", s.edit, s.editReturn, s.kbd)
	}
	if !cmds(s).has("select-pane -t %1") {
		t.Errorf("focus not returned: %v", cmds(s).cmds)
	}
	for _, c := range cmds(s).cmds {
		if strings.HasPrefix(c, "rename-window") {
			t.Errorf("vanished edit wrote %q", c)
		}
	}
	// Started by a click (no return): keyboard mode stays, like Esc.
	s.onMessage("msg focus")
	s.startEditWindow("@3", false)
	removeWindow(s, "@3")
	s.dropVanished()
	if s.edit != nil || !s.kbd {
		t.Errorf("click edit: edit %+v kbd %v", s.edit, s.kbd)
	}
}

// DEL and C1 controls never reach a name or a query.
func TestInputRejectsControls(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	s.onMessage("msg rename-window @2")
	before := string(s.edit.Text)
	for _, r := range []rune{0x7f, 0x85, 0x9b, 0x1b, 0x00} {
		s.onInput(key(r))
	}
	s.onInput(key('é'))
	if got := string(s.edit.Text); got != before+"é" {
		t.Errorf("edit text %q", got)
	}
	s.onInput(named("esc"))
	s.onMessage("msg focus")
	s.openSearch()
	for _, r := range []rune{0x7f, 0x9b, 'a'} {
		s.onInput(key(r))
	}
	if q := string(s.search.Query); q != "a" {
		t.Errorf("query %q", q)
	}
}
