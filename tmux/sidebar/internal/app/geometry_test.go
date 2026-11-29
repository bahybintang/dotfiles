package app

import (
	"testing"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/tmux"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

// testSidebar is a Sidebar with no tmux behind it: only paths that do not
// talk to tmux may be exercised.
func testSidebar(w int) *Sidebar {
	return &Sidebar{
		w: w, h: 16, hover: -1, dragTo: -1, sessName: "base",
		collapseC: make(chan struct{}, 1),
		rows: []ui.Row{
			// Expanded: two lines, one, two (a line 2 only with a detail).
			{ID: "@1", Index: 1, Name: "dotfiles", Active: true, Branch: "main"},
			{ID: "@2", Index: 2, Name: "payments pod debug"},
			{ID: "@3", Index: 3, Name: "zsh", Folder: "~/src"},
		},
	}
}

func motion(x, y int) ui.Input {
	return ui.Input{Mouse: &ui.Mouse{Button: ui.ButtonNone, Motion: true, X: x, Y: y}}
}

func stop(s *Sidebar) {
	if s.collapseT != nil {
		s.collapseT.Stop()
	}
}

func TestPaneWidths(t *testing.T) {
	s := testSidebar(ui.CollapsedWidth)
	if s.width() != ui.CollapsedWidth || s.spacerWidth() != ui.CollapsedWidth {
		t.Errorf("collapsed %d/%d", s.width(), s.spacerWidth())
	}
	s.expanded = true
	if s.width() != ui.ExpandedWidth || s.spacerWidth() != ui.CollapsedWidth {
		t.Errorf("hover overlay %d/%d", s.width(), s.spacerWidth())
	}
	s.pinned = true
	if s.width() != ui.ExpandedWidth || s.spacerWidth() != ui.ExpandedWidth {
		t.Errorf("pinned %d/%d", s.width(), s.spacerWidth())
	}
}

// Collapsed rows are one line each, expanded rows one or two: hover
// follows the geometry of the width the pane has.
func TestHoverFollowsGeometry(t *testing.T) {
	s := testSidebar(ui.CollapsedWidth)
	defer stop(s)
	if !s.onInput(motion(5, 2)) || !s.expanded {
		t.Fatal("motion over the rail did not expand it")
	}
	if s.hover != 1 {
		t.Errorf("collapsed y=2: hover %d, want 1", s.hover)
	}
	s.onInput(motion(15, 4))
	if s.hover != -1 || !s.hoverPlus {
		t.Errorf("collapsed y=4: hover %d plus %v, want the + row", s.hover, s.hoverPlus)
	}
	s.w = ui.ExpandedWidth
	for y, want := range map[int]int{1: 0, 2: 0, 3: 1, 4: 2, 5: 2} {
		s.onInput(motion(20, y))
		if s.hover != want {
			t.Errorf("expanded y=%d: hover %d, want %d", y, s.hover, want)
		}
	}
	s.onInput(motion(20, 6))
	if !s.hoverPlus {
		t.Error("expanded y=6 is not the + row")
	}
}

func TestHoverRefreshedAfterResize(t *testing.T) {
	s := testSidebar(ui.CollapsedWidth)
	defer stop(s)
	s.onInput(motion(3, 3)) // row 2 on the rail
	if s.hover != 2 {
		t.Fatalf("hover %d", s.hover)
	}
	s.w = ui.ExpandedWidth // SIGWINCH after the expand
	s.refreshHover()
	if s.hover != 1 {
		t.Errorf("after expanding, y=3 is row 1, hover %d", s.hover)
	}
	// Collapsed again (pointer gone): no hover is invented.
	s.expanded, s.hover = false, -1
	s.w = ui.CollapsedWidth
	s.refreshHover()
	if s.hover != -1 {
		t.Errorf("hover %d after collapse", s.hover)
	}
}

func TestReleaseTarget(t *testing.T) {
	p := &press{hit: ui.Hit{Kind: ui.HitRow, Row: 2}, button: ui.ButtonLeft, x: 4, y: 3, width: ui.CollapsedWidth}
	other := ui.Hit{Kind: ui.HitRow, Row: 1}
	// Same cell, pane widened in between: a click on the pressed row.
	if h, d := releaseTarget(p, ui.Mouse{X: 4, Y: 3}, other, -1, ui.ExpandedWidth); h != p.hit || d != -1 {
		t.Errorf("resized click: %+v %d", h, d)
	}
	// Same width: the release is taken as it is.
	if h, d := releaseTarget(p, ui.Mouse{X: 4, Y: 3}, other, 1, ui.CollapsedWidth); h != other || d != 1 {
		t.Errorf("plain release: %+v %d", h, d)
	}
	// Moved after the resize: a real drag in the new geometry.
	if h, d := releaseTarget(p, ui.Mouse{X: 4, Y: 5}, other, 1, ui.ExpandedWidth); h != other || d != 1 {
		t.Errorf("drag: %+v %d", h, d)
	}
}

func TestMenuLineUsesTargetGeometry(t *testing.T) {
	s := testSidebar(ui.CollapsedWidth)
	// Right-click on the rail expands it before the menu opens: row 1 is
	// on line 3 of the overlay (one line), row 2 on lines 4-5.
	s.expanded = true
	if got := s.menuLine(1, 2); got != 3 {
		t.Errorf("expanded menu line %d, want 3", got)
	}
	if got := s.menuLine(2, 3); got != 5 {
		t.Errorf("expanded two-line row menu line %d, want 5", got)
	}
	s.expanded = false
	if got := s.menuLine(1, 2); got != 2 {
		t.Errorf("collapsed menu line %d, want 2", got)
	}
	if got := s.menuLine(9, 7); got != 7 {
		t.Errorf("unknown row keeps the click line, got %d", got)
	}
}

// A left press on a row, then the sidebar follows into another window and
// the mouse-up never arrives: the overlay must still collapse.
func TestCollapseAfterFollowWithoutMouseUp(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	s.onInput(ui.Input{Mouse: &ui.Mouse{Button: ui.ButtonLeft, Press: true, X: 5, Y: 3}})
	if s.pressed == nil || !s.expanded {
		t.Fatal("press not recorded")
	}
	s.onEvent(tmux.Event{Name: "session-window-changed", Args: []string{"$1", "@2"}})
	if s.pressed != nil {
		t.Fatal("press survived the window change")
	}
	s.lastMouse = time.Now().Add(-2 * collapseAfter)
	if !s.onCollapseTimer() || s.expanded {
		t.Error("overlay stayed open")
	}
}

// Same, with no window-changed notification at all (it can be dropped):
// a press with no mouse event for collapseAfter is abandoned.
func TestStalePressDoesNotHoldOverlayOpen(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	s.expanded = true
	s.pressed = &press{hit: ui.Hit{Kind: ui.HitRow, Row: 1}, button: ui.ButtonLeft}
	s.lastMouse = time.Now()
	if s.onCollapseTimer() || !s.expanded {
		t.Fatal("collapsed during a live press")
	}
	s.lastMouse = time.Now().Add(-2 * collapseAfter)
	if !s.onCollapseTimer() || s.expanded || s.pressed != nil {
		t.Error("stale press kept the overlay open")
	}
}

// Mouse activity after the timer was armed re-arms it for the rest of the
// delay rather than dropping it (dropping left the overlay open).
func TestCollapseTimerRearmsAfterLateMotion(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	s.expanded = true
	s.lastMouse = time.Now()
	if s.onCollapseTimer() {
		t.Fatal("collapsed with a recent pointer")
	}
	if s.collapseT == nil {
		t.Fatal("timer not re-armed")
	}
	select {
	case <-s.collapseC:
	case <-time.After(3 * collapseAfter):
		t.Fatal("re-armed timer never fired")
	}
	if !s.onCollapseTimer() || s.expanded {
		t.Error("did not collapse once the pointer had been away")
	}
}

func clickEvent(v string) tmux.Event {
	return tmux.Event{Name: "subscription-changed", Args: []string{clickSub, "$1", "@2", "1", "%3", "-", ":", v}}
}

// A click on a pane that is already active produces only the
// @tmux_sidebar_click subscription change.
func TestOutsideClickCollapses(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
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
	if s.onEvent(tmux.Event{Name: "subscription-changed", Args: []string{"other", ":", "9"}}) {
		t.Error("foreign subscription handled")
	}
}

func TestOutsideClickIgnored(t *testing.T) {
	cases := map[string]func(*Sidebar){
		"pinned":       func(s *Sidebar) { s.pinned = true },
		"editing":      func(s *Sidebar) { s.edit = &ui.Edit{} },
		"pointer back": func(s *Sidebar) { s.lastMouse = time.Now() },
		"collapsed":    func(s *Sidebar) { s.expanded = false },
	}
	for name, setup := range cases {
		s := testSidebar(ui.ExpandedWidth)
		s.expanded = true
		s.lastMouse = time.Now().Add(-time.Second)
		s.onEvent(clickEvent("1"))
		setup(s)
		if s.onEvent(clickEvent("2")) {
			t.Errorf("%s: handled", name)
		}
		if name != "collapsed" && !s.expanded {
			t.Errorf("%s: collapsed", name)
		}
	}
}

// Press and drag land on the right rows when one- and two-line rows mix.
func TestPressAndDragWithMixedRowHeights(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	s.expanded = true
	s.onInput(ui.Input{Mouse: &ui.Mouse{Button: ui.ButtonLeft, Press: true, X: 8, Y: 2}})
	if s.pressed == nil || s.pressed.hit != (ui.Hit{Kind: ui.HitRow, Row: 0}) {
		t.Fatalf("press on row 0's second line: %+v", s.pressed)
	}
	for y, want := range map[int]int{3: 1, 4: 2, 5: 2, 1: 0} {
		s.onInput(ui.Input{Mouse: &ui.Mouse{Button: ui.ButtonLeft, Motion: true, X: 8, Y: y}})
		if s.dragTo != want {
			t.Errorf("drag to y=%d: row %d, want %d", y, s.dragTo, want)
		}
	}
	s.pressed = nil
	s.onInput(ui.Input{Mouse: &ui.Mouse{Button: ui.ButtonLeft, Press: true, X: 8, Y: 6}})
	if s.pressed == nil || s.pressed.hit.Kind != ui.HitPlus {
		t.Errorf("press on the + row: %+v", s.pressed)
	}
}
