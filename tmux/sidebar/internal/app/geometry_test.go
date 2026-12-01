package app

import (
	"strings"
	"testing"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/settings"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/tmux"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

// rec records the tmux commands the sidebar runs.
type rec struct{ cmds []string }

func (r *rec) Run(c ...string) ([][]string, error) {
	r.cmds = append(r.cmds, c...)
	return nil, nil
}

func (r *rec) has(cmd string) bool {
	for _, c := range r.cmds {
		if c == cmd {
			return true
		}
	}
	return false
}

func (r *rec) reset() { r.cmds = nil }

// testSidebar is a Sidebar with a recorder for tmux, collapsed to the
// rail (w = ui.CollapsedWidth) or expanded and tiled. Windows: @1 (active,
// one Claude pane %1, branch main), @2 (two shell panes %2, %3), @3 (one
// idle shell in ~/src). The sidebar is %9 in @1.
func testSidebar(w int) *Sidebar {
	s := &Sidebar{
		w: w, h: 24, hover: -1, hoverPane: -1, dragTo: -1, sessName: "base", self: "%9", sid: "$1",
		pinned: w != ui.CollapsedWidth, expanded: w != ui.CollapsedWidth, expW: ui.ExpandedWidth,
		collapseC: make(chan struct{}, 1), focusC: make(chan struct{}, 1),
		lastActive: map[string]string{"@1": "%1", "@2": "%2", "@3": "%4"},
		tm:         &rec{},
		cfg:        settings.Default(),
		rows: []ui.Row{
			{ID: "@1", Index: 1, Name: "dotfiles", Active: true, Status: ui.StatusIdle, Panes: []ui.PaneRow{
				{ID: "%1", Label: "claude", Branch: "main", Status: ui.StatusIdle, Claude: true, Active: true},
			}},
			{ID: "@2", Index: 2, Name: "payments pod debug", Panes: []ui.PaneRow{
				{ID: "%2", Name: "zsh · api", Active: true}, {ID: "%3", Name: "k9s · prod"},
			}},
			{ID: "@3", Index: 3, Name: "zsh", Panes: []ui.PaneRow{{ID: "%4", Folder: "~/src"}}},
		},
		snap: Snapshot{
			Windows: []Window{{ID: "@1", Index: 1, Active: true}, {ID: "@2", Index: 2}, {ID: "@3", Index: 3}},
			Panes: []Pane{
				{Window: "@1", ID: "%1", Active: true, Cmd: "claude"},
				{Window: "@1", ID: "%9", Role: RoleSidebar, Floating: true},
				{Window: "@2", ID: "%2", Active: true, Cmd: "zsh"},
				{Window: "@2", ID: "%3", Cmd: "k9s"},
				{Window: "@3", ID: "%4", Active: true, Cmd: "zsh"},
			},
			Clients: []Client{{Name: "/dev/ttys1", Flags: "attached,focused"}},
		},
	}
	return s
}

func cmds(s *Sidebar) *rec { return s.tm.(*rec) }

func motion(x, y int) ui.Input {
	return ui.Input{Mouse: &ui.Mouse{Button: ui.ButtonNone, Motion: true, X: x, Y: y}}
}

func lpress(x, y int) ui.Input {
	return ui.Input{Mouse: &ui.Mouse{Button: ui.ButtonLeft, Press: true, X: x, Y: y}}
}

func release(x, y int) ui.Input {
	return ui.Input{Mouse: &ui.Mouse{Button: ui.ButtonLeft, X: x, Y: y}}
}

func key(r rune) ui.Input     { return ui.Input{Key: &ui.Key{Rune: r}} }
func named(n string) ui.Input { return ui.Input{Key: &ui.Key{Name: n}} }

func stop(s *Sidebar) {
	if s.collapseT != nil {
		s.collapseT.Stop()
	}
}

func TestPaneWidths(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth) // the default: expanded and tiled
	if s.width() != ui.ExpandedWidth || s.spacerWidth() != ui.ExpandedWidth {
		t.Errorf("default %d/%d", s.width(), s.spacerWidth())
	}
	s = testSidebar(ui.CollapsedWidth)
	if s.width() != ui.CollapsedWidth || s.spacerWidth() != ui.CollapsedWidth {
		t.Errorf("collapsed %d/%d", s.width(), s.spacerWidth())
	}
	s.expanded = true // peeking over the rail
	if s.width() != ui.ExpandedWidth || s.spacerWidth() != ui.CollapsedWidth {
		t.Errorf("hover overlay %d/%d", s.width(), s.spacerWidth())
	}
	s.expW = 52
	if s.width() != 52 {
		t.Errorf("configured width %d", s.width())
	}
	for opt, want := range map[string]int{"": ui.ExpandedWidth, "x": ui.ExpandedWidth, "-3": ui.ExpandedWidth, "20": minWidth, "100": maxWidth, " 50 ": 50} {
		if got := ExpandedWidth(opt); got != want {
			t.Errorf("ExpandedWidth(%q) = %d, want %d", opt, got, want)
		}
	}
}

// The collapsed choice is a global option: read on every reload (another
// sidebar may have toggled it), written by prefix+W and the button.
func TestCollapsedOption(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	s.pinned, s.expanded, s.expW = false, false, 0
	s.applyOpts([]string{"\t"}) // unset: the default, expanded and tiled
	if !s.pinned || !s.expanded || s.expW != ui.ExpandedWidth {
		t.Fatalf("default: pinned %v expanded %v width %d", s.pinned, s.expanded, s.expW)
	}
	s.applyOpts([]string{"1\t60"})
	if s.pinned || s.expanded || s.expW != 60 {
		t.Fatalf("collapsed by another sidebar: pinned %v expanded %v width %d", s.pinned, s.expanded, s.expW)
	}
	s.toggleCollapsed()
	if !s.pinned || !s.expanded || !cmds(s).has("set -gu @tmux_sidebar_collapsed") {
		t.Errorf("expand: %v %v %v", s.pinned, s.expanded, cmds(s).cmds)
	}
	s.toggleCollapsed()
	if s.pinned || s.expanded || !cmds(s).has("set -g @tmux_sidebar_collapsed 1") {
		t.Errorf("collapse: %v %v %v", s.pinned, s.expanded, cmds(s).cmds)
	}
	// Collapsing while focused keeps the overlay until focus leaves.
	s.toggleCollapsed()
	s.kbd = true
	s.toggleCollapsed()
	if !s.expanded {
		t.Error("focused sidebar collapsed under the keyboard")
	}
}

// A click on ‹ collapses without taking focus; on the rail's peek it is ›.
func TestButtonClick(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	x := ui.ExpandedWidth - 2
	s.onInput(lpress(x, 0))
	s.onInput(release(x, 0))
	if s.pinned || s.kbd || !cmds(s).has("set -g @tmux_sidebar_collapsed 1") {
		t.Errorf("collapse click: pinned %v kbd %v %v", s.pinned, s.kbd, cmds(s).cmds)
	}
	if cmds(s).has("select-pane -t %9") {
		t.Error("the button took focus")
	}
}

// Rail rows sit one per line with blank lines between them; expanded
// blocks span their item and info lines. Hover follows the frame on screen.
func TestHoverFollowsGeometry(t *testing.T) {
	s := testSidebar(ui.CollapsedWidth)
	defer stop(s)
	if !s.onInput(motion(5, 3)) || !s.expanded {
		t.Fatal("motion over the rail did not expand it")
	}
	if s.hover != 1 {
		t.Errorf("rail y=3: hover %d, want 1", s.hover)
	}
	s.onInput(motion(5, 1))
	if s.hover != -1 {
		t.Errorf("rail blank line: hover %d", s.hover)
	}
	s.w = ui.ExpandedWidth
	s.geomOK = false
	// 0 summary, 1 search, 2 blank, 3-6 @1 (header, claude, + main,
	// waiting for prompt…), 7 blank, 8 @2, 9 %2, 10 spacer, 11 %3,
	// 12 blank, 13-14 @3 (header, ~/src), 15 blank, 16 "+". A single
	// pane's lines are its own (pane 0), the header the window's.
	for y, want := range map[int][2]int{3: {0, -1}, 6: {0, 0}, 7: {-1, -1}, 8: {1, -1}, 9: {1, 0}, 10: {-1, -1}, 11: {1, 1}, 13: {2, -1}, 14: {2, 0}} {
		s.onInput(motion(20, y))
		if s.hover != want[0] || s.hoverPane != want[1] {
			t.Errorf("expanded y=%d: hover %d/%d, want %v", y, s.hover, s.hoverPane, want)
		}
	}
	s.onInput(motion(20, 16))
	if !s.hoverPlus {
		t.Error("expanded y=16 is not the + row")
	}
	s.onInput(motion(20, 1))
	if !s.hoverSearch {
		t.Error("y=1 is not the search line")
	}
}

// Clicks are hit-tested in the frame render drew, while it matches the
// pane size.
func TestClicksUseRenderedGeometry(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	_, s.geom = ui.RenderFrame(s.view())
	s.geomOK = true
	if h := s.hitAt(20, 11); h != ui.PaneHit(1, 1) {
		t.Errorf("recorded frame hit %+v", h)
	}
	s.rows = s.rows[1:] // the model moved on; the screen has not
	if h := s.hitAt(20, 11); h != ui.PaneHit(1, 1) {
		t.Errorf("hit drifted from the frame on screen: %+v", h)
	}
	s.w = ui.CollapsedWidth // resized: the recorded frame is stale
	if h := s.hitAt(5, 2); h != ui.RowHit(0) {
		t.Errorf("fresh layout hit %+v", h)
	}
}

func TestReleaseTarget(t *testing.T) {
	p := &press{hit: ui.RowHit(2), button: ui.ButtonLeft, x: 4, y: 3, width: ui.CollapsedWidth}
	other := ui.RowHit(1)
	if h, d := releaseTarget(p, ui.Mouse{X: 4, Y: 3}, other, -1, ui.ExpandedWidth); h != p.hit || d != -1 {
		t.Errorf("resized click: %+v %d", h, d)
	}
	if h, d := releaseTarget(p, ui.Mouse{X: 4, Y: 3}, other, 1, ui.CollapsedWidth); h != other || d != 1 {
		t.Errorf("plain release: %+v %d", h, d)
	}
	if h, d := releaseTarget(p, ui.Mouse{X: 4, Y: 5}, other, 1, ui.ExpandedWidth); h != other || d != 1 {
		t.Errorf("drag: %+v %d", h, d)
	}
}

func TestMenuLineUsesTargetGeometry(t *testing.T) {
	s := testSidebar(ui.CollapsedWidth)
	// A right-click on the rail expands it before the menu opens.
	s.expanded = true
	if got := s.menuLine(ui.RowHit(1), 3); got != 8 {
		t.Errorf("window menu line %d, want its header at 8", got)
	}
	if got := s.menuLine(ui.PaneHit(1, 1), 3); got != 11 {
		t.Errorf("pane menu line %d, want 11", got)
	}
	s.expanded = false
	if got := s.menuLine(ui.RowHit(1), 9); got != 3 {
		t.Errorf("rail menu line %d, want 3", got)
	}
	if got := s.menuLine(ui.RowHit(9), 7); got != 7 {
		t.Errorf("unknown row keeps the click line, got %d", got)
	}
}

// A left press on a row, then the sidebar follows into another window and
// the mouse-up never arrives: the overlay must still collapse.
func TestCollapseAfterFollowWithoutMouseUp(t *testing.T) {
	s := testSidebar(ui.CollapsedWidth)
	defer stop(s)
	s.expanded = true
	s.w = ui.ExpandedWidth
	s.pressed = &press{hit: ui.RowHit(1), button: ui.ButtonLeft}
	s.onEvent(tmux.Event{Name: "session-window-changed", Args: []string{"$1", "@2"}})
	if s.pressed != nil {
		t.Fatal("press survived the window change")
	}
	s.lastMouse = time.Now().Add(-2 * collapseAfter)
	if !s.onCollapseTimer() || s.expanded {
		t.Error("overlay stayed open")
	}
}

func TestStalePressDoesNotHoldOverlayOpen(t *testing.T) {
	s := testSidebar(ui.CollapsedWidth)
	defer stop(s)
	s.expanded = true
	s.pressed = &press{hit: ui.RowHit(1), button: ui.ButtonLeft}
	s.lastMouse = time.Now()
	if s.onCollapseTimer() || !s.expanded {
		t.Fatal("collapsed during a live press")
	}
	s.lastMouse = time.Now().Add(-2 * collapseAfter)
	if !s.onCollapseTimer() || s.expanded || s.pressed != nil {
		t.Error("stale press kept the overlay open")
	}
}

func TestCollapseTimerRearmsAfterLateMotion(t *testing.T) {
	s := testSidebar(ui.CollapsedWidth)
	defer stop(s)
	s.expanded = true
	s.lastMouse = time.Now()
	if s.onCollapseTimer() {
		t.Fatal("collapsed with a recent pointer")
	}
	select {
	case <-s.collapseC:
	case <-time.After(3 * collapseAfter):
		t.Fatal("re-armed timer never fired")
	}
	if !s.onCollapseTimer() || s.expanded {
		t.Error("did not collapse once the pointer had been away")
	}
	// Keyboard focus and the tiled default never collapse on a timer.
	for _, setup := range []func(*Sidebar){func(s *Sidebar) { s.kbd = true }, func(s *Sidebar) { s.pinned = true }} {
		s := testSidebar(ui.CollapsedWidth)
		s.expanded = true
		s.lastMouse = time.Now().Add(-time.Minute)
		setup(s)
		if s.onCollapseTimer() || !s.expanded {
			t.Error("collapsed on a timer")
		}
	}
}

func clickEvent(v string) tmux.Event {
	return tmux.Event{Name: "subscription-changed", Args: []string{clickSub, "$1", "@2", "1", "%3", "-", ":", v}}
}

func TestOutsideClickCollapses(t *testing.T) {
	s := testSidebar(ui.CollapsedWidth)
	s.expanded = true
	s.lastMouse = time.Now().Add(-time.Second)
	if s.onEvent(clickEvent("4")) || !s.expanded {
		t.Fatal("the first report (value at subscription) collapsed")
	}
	if s.onEvent(clickEvent("4")) || !s.expanded {
		t.Fatal("an unchanged value collapsed")
	}
	s.pressed = &press{button: ui.ButtonLeft}
	if !s.onEvent(clickEvent("5")) || s.expanded || s.pressed != nil {
		t.Error("outside click did not collapse")
	}
	// Focused: an outside click ends keyboard mode, unless it is a late
	// report of a click from before the sidebar took focus.
	s.kbd, s.kbdAt, s.expanded = true, time.Now(), true
	if s.onEvent(clickEvent("6")) || !s.kbd {
		t.Error("a click from before focus ended keyboard mode")
	}
	s.kbdAt = time.Now().Add(-2 * kbdClickGrace)
	if !s.onEvent(clickEvent("7")) || s.kbd || s.expanded {
		t.Error("outside click kept keyboard mode")
	}
}

func TestOutsideClickIgnored(t *testing.T) {
	cases := map[string]func(*Sidebar){
		"pinned":       func(s *Sidebar) { s.pinned = true },
		"pointer back": func(s *Sidebar) { s.lastMouse = time.Now() },
		"collapsed":    func(s *Sidebar) { s.expanded = false },
	}
	for name, setup := range cases {
		s := testSidebar(ui.CollapsedWidth)
		s.expanded = true
		s.lastMouse = time.Now().Add(-time.Second)
		s.onEvent(clickEvent("1"))
		setup(s)
		if s.onEvent(clickEvent("2")) {
			t.Errorf("%s: handled", name)
		}
	}
}

// A window drag reorders; blank lines and pane items under the pointer
// count as the window they belong to (or nothing).
func TestDragAcrossBlocks(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	s.onInput(lpress(8, 3))
	if s.pressed == nil || s.pressed.hit != ui.RowHit(0) {
		t.Fatalf("press on @1's header: %+v", s.pressed)
	}
	// In order: the release takes the last motion's row (a map's order is random).
	for _, c := range []struct{ y, want int }{{8, 1}, {10, 1}, {11, 1}, {13, 2}} {
		y, want := c.y, c.want
		s.onInput(ui.Input{Mouse: &ui.Mouse{Button: ui.ButtonLeft, Motion: true, X: 8, Y: y}})
		if s.dragTo != want {
			t.Errorf("drag to y=%d: row %d, want %d", y, s.dragTo, want)
		}
	}
	s.onInput(release(8, 13))
	if !cmds(s).has("swap-window -d -s @1 -t @2") || !cmds(s).has("swap-window -d -s @1 -t @3") {
		t.Errorf("reorder %v", cmds(s).cmds)
	}
	// A pane item drags too: onto another window it joins it (SPEC §3).
	cmds(s).reset()
	g := s.layout()
	py, wy := g.PaneY(1, 1), g.RowY(2)
	s.onInput(lpress(8, py))
	s.onInput(ui.Input{Mouse: &ui.Mouse{Button: ui.ButtonLeft, Motion: true, X: 8, Y: wy}})
	if s.dragTo != 2 {
		t.Errorf("pane drag to %d, want 2", s.dragTo)
	}
	s.onInput(release(8, wy))
	if c := strings.Join(cmds(s).cmds, "\n"); !strings.Contains(c, "join-pane") || !strings.Contains(c, "-s %3 -t %4") {
		t.Errorf("pane drop on @3: %s", c)
	}
}

// A press focuses the sidebar; a click on a pane line switches to that
// pane and leaves focus there (keyboard mode ends, so neither the same
// window nor following into another hands focus back to the sidebar).
func TestClickFocusesAndSelects(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	// A press on a pane line does not enter keyboard mode: its cursor
	// fill would flash over the window until the release.
	s.onInput(lpress(8, 11))
	if s.kbd || cmds(s).has("select-pane -t %9") {
		t.Fatalf("press on a pane line focused the sidebar: kbd %v %v", s.kbd, cmds(s).cmds)
	}
	s.onInput(lpress(8, 8)) // the window header still does
	if !s.kbd || !cmds(s).has("select-pane -t %9") {
		t.Fatalf("press on a header did not focus: kbd %v %v", s.kbd, cmds(s).cmds)
	}
	s.onInput(release(8, 8))
	s.kbd, s.lastClick = false, click{}
	s.onInput(lpress(8, 11))
	cmds(s).reset()
	s.onInput(release(8, 11))
	c := strings.Join(cmds(s).cmds, " ; ")
	if c != "select-pane -t %1 ; select-window -t @2 ; select-pane -t %3" || s.kbd || s.lastActive["@2"] != "%3" {
		t.Errorf("click on %%3: %q kbd %v", c, s.kbd)
	}
	// A pane in the sidebar's own window: clicked, it keeps focus.
	cmds(s).reset()
	s.rows[0].Panes = append(s.rows[0].Panes, ui.PaneRow{ID: "%5", Name: "logs"})
	s.snap.Panes = append(s.snap.Panes, Pane{Window: "@1", ID: "%5", Cmd: "zsh"})
	s.kbd = true // pressed
	s.lastClick = click{}
	s.selectHit(ui.PaneHit(0, 1), true)
	if c := strings.Join(cmds(s).cmds, " ; "); c != "select-window -t @1 ; select-pane -t %5" {
		t.Errorf("same-window pane click: %q", c)
	}
	// Keyboard Enter on it (not a click): the sidebar keeps focus.
	cmds(s).reset()
	s.selectHit(ui.PaneHit(0, 1), false)
	if c := strings.Join(cmds(s).cmds, " ; "); c != "select-window -t @1 ; select-pane -t %5 ; select-pane -t %9" {
		t.Errorf("same-window pane, keyboard: %q", c)
	}
}

// The keyboard: j/k and arrows move among stops, gg/G jump, h goes to
// the window, Enter goes there and gives focus back, Esc just gives it back.
func TestKeyboardNavigation(t *testing.T) {
	s := testSidebar(ui.CollapsedWidth)
	s.onMessage("msg focus")
	if !s.kbd || !s.expanded || !cmds(s).has("select-pane -t %9") {
		t.Fatalf("prefix+e: kbd %v expanded %v %v", s.kbd, s.expanded, cmds(s).cmds)
	}
	s.w = ui.ExpandedWidth // the overlay
	at := func() string { return s.curWin + "/" + s.curPane }
	steps := []struct {
		in   ui.Input
		want string
	}{
		// prefix+e lands on the active pane's line, a single pane's too;
		// a single pane's line is a stop of its own after its header.
		{key('k'), "@1/"},
		{key('j'), "@1/%1"},
		{key('j'), "@2/"},
		{named("down"), "@2/%2"},
		{key('j'), "@2/%3"},
		{key('h'), "@2/"},
		{named("ctrl-n"), "@2/%2"},
		{key('G'), "@3/%4"},
		{key('j'), "@3/%4"}, // stops at the end
		{key('k'), "@3/"},
		{key('g'), "@3/"}, // waits for the second g
		{key('g'), "@1/"},
		{named("up"), "@1/"},
		{key('k'), "@1/"},
		{named("ctrl-p"), "@1/"},
	}
	s.resolveCursor(s.view())
	for i, st := range steps {
		s.onInput(st.in)
		if at() != st.want {
			t.Errorf("step %d: cursor %s, want %s", i, at(), st.want)
		}
	}
	// Enter on a pane: go there and hand it focus.
	s.onInput(key('j'))
	s.onInput(key('j'))
	cmds(s).reset()
	s.onInput(named("enter"))
	// @1 is left with its user pane current, not the sidebar.
	if s.kbd || s.expanded || strings.Join(cmds(s).cmds, " ; ") != "select-pane -t %1 ; select-window -t @2 ; select-pane -t %2" {
		t.Errorf("enter: kbd %v expanded %v %v", s.kbd, s.expanded, cmds(s).cmds)
	}
	// Esc: back to the pane that had focus, collapsed again.
	s.onMessage("msg focus")
	cmds(s).reset()
	s.onInput(named("esc"))
	if s.kbd || s.expanded || !cmds(s).has("select-pane -t %1") {
		t.Errorf("esc: kbd %v expanded %v %v", s.kbd, s.expanded, cmds(s).cmds)
	}
	for _, k := range []ui.Input{key('q'), named("ctrl-c")} {
		s.onMessage("msg focus")
		s.onInput(k)
		if s.kbd {
			t.Errorf("%+v did not leave", k.Key)
		}
	}
	// n opens a window and leaves keyboard mode.
	s.onMessage("msg focus")
	cmds(s).reset()
	s.onInput(key('n'))
	if s.kbd || len(cmds(s).cmds) == 0 || !strings.HasPrefix(cmds(s).cmds[0], "new-window") {
		t.Errorf("n: kbd %v %v", s.kbd, cmds(s).cmds)
	}
}

func TestKeyboardSearch(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	s.onMessage("msg focus")
	s.onInput(key('/'))
	if s.search == nil {
		t.Fatal("/ did not open the search")
	}
	for _, r := range "k9s" {
		s.onInput(key(r)) // letters, j and k included, type
	}
	if string(s.search.Query) != "k9s" || s.curWin != "@2" || s.curPane != "%3" {
		t.Fatalf("query %q cursor %s/%s", string(s.search.Query), s.curWin, s.curPane)
	}
	s.onInput(named("backspace"))
	s.onInput(named("backspace"))
	s.onInput(named("backspace"))
	s.onInput(key('z'))
	// "z" matches @3 (zsh) and @2's "zsh · api": the first stop is %2.
	if s.curWin != "@2" || s.curPane != "%2" {
		t.Errorf("z: cursor %s/%s", s.curWin, s.curPane)
	}
	s.onInput(named("down"))
	if s.curWin != "@3" {
		t.Errorf("down among matches: %s/%s", s.curWin, s.curPane)
	}
	s.onInput(named("esc"))
	if s.search != nil || !s.kbd {
		t.Error("first Esc should only close the search")
	}
	s.onInput(named("esc"))
	if s.kbd {
		t.Error("second Esc should leave")
	}
	// Enter jumps to the match and returns focus.
	s.onMessage("msg focus")
	s.onInput(key('/'))
	for _, r := range "prod" {
		s.onInput(key(r))
	}
	cmds(s).reset()
	s.onInput(named("enter"))
	if s.kbd || s.search != nil || strings.Join(cmds(s).cmds, " ; ") != "select-pane -t %1 ; select-window -t @2 ; select-pane -t %3" {
		t.Errorf("search enter: %v", cmds(s).cmds)
	}
}

func TestKeyboardRename(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	s.onMessage("msg focus") // @1/%1, the active pane
	s.onInput(key('j'))      // @2
	s.onInput(key('r'))
	if s.edit == nil || s.editWin != "@2" || s.editPane != "" {
		t.Fatalf("r: edit %+v", s.edit)
	}
	s.onInput(named("ctrl-u"))
	for _, r := range "pay" {
		s.onInput(key(r))
	}
	cmds(s).reset()
	s.onInput(named("enter"))
	if !cmds(s).has("rename-window -t @2 -- 'pay'") || !cmds(s).has("set -w -t @2 @name_locked 1") || !s.kbd {
		t.Errorf("rename: kbd %v %v", s.kbd, cmds(s).cmds)
	}
	// prefix+. on a pane of a window with several: inline, saved with a
	// lock, and focus goes back after.
	cmds(s).reset()
	s.kbd = false
	s.onMessage("msg rename-pane %3")
	if s.edit == nil || s.editPane != "%3" || !s.kbd || string(s.edit.Text) != "k9s · prod" {
		t.Fatalf("rename-pane: %+v kbd %v", s.edit, s.kbd)
	}
	s.onInput(named("ctrl-u"))
	s.onInput(key('x'))
	s.onInput(named("enter"))
	if !cmds(s).has("set -p -t %3 @pane_name 'x'") || !cmds(s).has("set -p -t %3 @pane_name_locked 1") || s.kbd {
		t.Errorf("pane rename: kbd %v %v", s.kbd, cmds(s).cmds)
	}
	// Esc cancels without writing.
	cmds(s).reset()
	s.onMessage("msg rename-window @1")
	s.onInput(key('z'))
	s.onInput(named("esc"))
	for _, c := range cmds(s).cmds {
		if strings.HasPrefix(c, "rename-window") {
			t.Errorf("cancelled edit wrote %q", c)
		}
	}
	if s.edit != nil || s.kbd {
		t.Error("prefix+, edit did not end with focus back")
	}
	// A lone pane is renamed inline on its own line, like any pane.
	cmds(s).reset()
	s.onMessage("msg rename-pane %4")
	if s.edit == nil || s.editPane != "%4" || s.edit.Pane != 0 {
		t.Errorf("lone pane: edit %+v %v", s.edit, cmds(s).cmds)
	}
	s.onInput(named("esc"))
	// The sidebar's own pane id (prefix+. pressed while it has focus)
	// means the current pane.
	s.kbd = false
	s.onMessage("msg rename-pane %9")
	if s.editPane != "%1" || s.edit == nil {
		t.Errorf("self resolves to the lone current pane %%1, got %q %+v", s.editPane, s.edit)
	}
}

// Focus leaving the sidebar (a click on a pane, a pane key) ends keyboard
// mode; the sidebar's own select-pane does not.
func TestFocusLeaves(t *testing.T) {
	s := testSidebar(ui.CollapsedWidth)
	s.onMessage("msg focus")
	s.onEvent(tmux.Event{Name: "window-pane-changed", Args: []string{"@1", "%1"}})
	if !s.kbd {
		t.Fatal("own select-pane ended keyboard mode")
	}
	s.ownSelect = time.Now().Add(-time.Second)
	s.onEvent(tmux.Event{Name: "window-pane-changed", Args: []string{"@1", "%1"}})
	if s.kbd || s.expanded {
		t.Error("focus left but keyboard mode stayed")
	}
	// Keys without focus mode hand focus back.
	cmds(s).reset()
	s.onInput(key('j'))
	if !cmds(s).has("select-pane -t %1") {
		t.Errorf("stray key: %v", cmds(s).cmds)
	}
}

func TestFocusInWaitsForClick(t *testing.T) {
	s := testSidebar(ui.CollapsedWidth)
	s.onInput(named("focus-in"))
	if s.focusInAt.IsZero() {
		t.Fatal("focus-in not recorded")
	}
	select {
	case <-s.focusC:
	case <-time.After(3 * focusGrace):
		t.Fatal("no focus check after focus-in")
	}
	// A click right after it explains it: keyboard mode.
	s.onInput(lpress(5, 1))
	if !s.kbd {
		t.Error("click after focus-in did not focus")
	}
}
