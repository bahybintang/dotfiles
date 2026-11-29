package app

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/settings"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

func TestDragWidth(t *testing.T) {
	cases := []struct {
		pinned  bool
		dragged int
		want    bool
		width   int
	}{
		{true, 52, true, 52},
		{true, 26, true, 26}, // live under minWidth: clamped when it settles
		{true, 24, true, 24}, // in the band: stays expanded
		{true, 23, false, 0}, // collapses
		{true, 200, true, maxWidth},
		{false, 18, false, 0},
		{false, 25, false, 0}, // in the band: stays collapsed
		{false, 26, false, 0},
		{false, 27, true, minWidth}, // expands at least minWidth
		{false, 50, true, 50},
	}
	for _, c := range cases {
		p, w := DragWidth(c.pinned, c.dragged)
		if p != c.want || w != c.width {
			t.Errorf("DragWidth(%v, %d) = %v %d, want %v %d", c.pinned, c.dragged, p, w, c.want, c.width)
		}
	}
}

// dragSnap is window @1 at width 200 whose spacer is w wide.
func dragSnap(s *Sidebar, winW, w int) {
	s.snap.Windows[0].Width = winW
	for i := range s.snap.Panes {
		if s.snap.Panes[i].Role == RoleSpacer {
			s.snap.Panes[i].Width = w
			return
		}
	}
	s.snap.Panes = append(s.snap.Panes, Pane{Window: "@1", ID: "%50", Role: RoleSpacer, Width: w})
}

// A drag is adopted live; a client resize is not; the width is saved
// once the drag settles; narrow enough collapses.
func TestAdoptDrag(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	s.dragC = make(chan struct{}, 1)
	s.cfg = settings.Default()
	s.expW = 40
	dragSnap(s, 200, 40)
	s.adoptDrag() // first sight of the window: remembered, nothing adopted
	// The width setting changed here: the spacer has not moved, so it is
	// not a drag (it would undo the setting).
	s.expW = 44
	s.adoptDrag()
	if s.expW != 44 || s.dragging {
		t.Fatalf("own width change taken for a drag: %d", s.expW)
	}
	dragSnap(s, 200, 44) // reconcile resized the spacer
	s.adoptDrag()
	s.expW = 40
	dragSnap(s, 200, 40)
	s.adoptDrag()
	dragSnap(s, 200, 46)
	s.adoptDrag()
	if s.expW != 46 || !s.dragging || !s.pinned {
		t.Fatalf("live width %d dragging %v", s.expW, s.dragging)
	}
	// The option the next reload reads does not undo the live width.
	s.applyOpts([]string{"\t40"})
	if s.expW != 46 {
		t.Errorf("reload reset the dragged width to %d", s.expW)
	}
	select {
	case <-s.dragC:
	case <-time.After(time.Second):
		t.Fatal("drag never settled")
	}
	s.onDragSettled()
	if s.dragging || s.cfg.Width != 46 || !cmds(s).has("set -g @tmux_sidebar_width 46") {
		t.Errorf("settle: %v %d %v", s.dragging, s.cfg.Width, cmds(s).cmds)
	}
	if b, _ := os.ReadFile(settings.Path()); !strings.Contains(string(b), "width = 46") {
		t.Errorf("not saved: %s", b)
	}
	// A client resize changes the window too: not a drag.
	dragSnap(s, 180, 30)
	s.adoptDrag()
	if s.expW != 46 || s.dragging {
		t.Errorf("window resize adopted: %d", s.expW)
	}
	// Narrower than collapseBelow: the rail.
	dragSnap(s, 180, 20)
	s.adoptDrag()
	if s.pinned || !cmds(s).has("set -g @tmux_sidebar_collapsed 1") || s.spacerWidth() != ui.CollapsedWidth {
		t.Errorf("not collapsed: pinned %v", s.pinned)
	}
	// Wider than expandAbove from the rail: expanded at least minWidth.
	dragSnap(s, 180, 27)
	s.adoptDrag()
	if !s.pinned || s.expW != minWidth {
		t.Errorf("not expanded: pinned %v width %d", s.pinned, s.expW)
	}
}

func mouse(s *Sidebar, m ui.Mouse) bool { return s.onInput(ui.Input{Mouse: &m}) }

// On the rail, the pointer on its last column (next to the border) opens
// no hover overlay: it would cover the border a widening drag starts on.
func TestRailEdgeNoHover(t *testing.T) {
	s := testSidebar(ui.CollapsedWidth)
	defer stop(s)
	mouse(s, ui.Mouse{Motion: true, Button: ui.ButtonNone, X: ui.CollapsedWidth - 1, Y: 3})
	if s.expanded {
		t.Fatal("hover on the edge column opened the overlay")
	}
	mouse(s, ui.Mouse{Motion: true, Button: ui.ButtonNone, X: 5, Y: 3})
	if !s.expanded {
		t.Error("hover inside the rail did not open the overlay")
	}
}

// A drag from the hover overlay's right edge resizes like the border: a
// release past expandAbove pins the sidebar at that width; a narrow one
// or a click without movement leaves the rail; a plain press elsewhere,
// or on a pinned sidebar's edge, is an ordinary press.
func TestOverlayEdgeDrag(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // the width is saved
	overlay := func() *Sidebar {
		s := testSidebar(ui.CollapsedWidth)
		s.w, s.expanded = 40, true // the hover overlay is open
		return s
	}
	s := overlay()
	defer stop(s)
	mouse(s, ui.Mouse{Press: true, Button: ui.ButtonLeft, X: 39, Y: 5})
	if s.edge == nil || s.kbd || s.pressed != nil {
		t.Fatalf("edge press: edge %v kbd %v pressed %v", s.edge, s.kbd, s.pressed)
	}
	mouse(s, ui.Mouse{Press: true, Motion: true, Button: ui.ButtonLeft, X: 45, Y: 5})
	mouse(s, ui.Mouse{Button: ui.ButtonLeft, X: 49, Y: 5})
	got := strings.Join(cmds(s).cmds, "\n")
	if !s.pinned || !s.expanded || s.expW != 50 || s.edge != nil ||
		!strings.Contains(got, "set -gu @tmux_sidebar_collapsed") || !strings.Contains(got, "set -g @tmux_sidebar_width 50") {
		t.Errorf("drag to 50: pinned %v expW %d\n%s", s.pinned, s.expW, got)
	}
	// Narrower than expandAbove: still the rail.
	s2 := overlay()
	defer stop(s2)
	mouse(s2, ui.Mouse{Press: true, Button: ui.ButtonLeft, X: 38, Y: 5})
	mouse(s2, ui.Mouse{Press: true, Motion: true, Button: ui.ButtonLeft, X: 30, Y: 5})
	mouse(s2, ui.Mouse{Button: ui.ButtonLeft, X: expandAbove - 2, Y: 5})
	if s2.pinned || s2.edge != nil {
		t.Errorf("narrow drag pinned %v", s2.pinned)
	}
	// No movement: nothing.
	s3 := overlay()
	defer stop(s3)
	mouse(s3, ui.Mouse{Press: true, Button: ui.ButtonLeft, X: 39, Y: 5})
	mouse(s3, ui.Mouse{Button: ui.ButtonLeft, X: 39, Y: 5})
	if s3.pinned || s3.edge != nil {
		t.Error("edge click pinned")
	}
	// Away from the edge: an ordinary press.
	mouse(s3, ui.Mouse{Press: true, Button: ui.ButtonLeft, X: 10, Y: 5})
	if s3.edge != nil || s3.pressed == nil {
		t.Error("inner press taken as an edge drag")
	}
	// Pinned and tiled: its edge is an ordinary press; tmux's border
	// drag (adoptDrag) resizes it.
	s4 := testSidebar(ui.ExpandedWidth)
	defer stop(s4)
	mouse(s4, ui.Mouse{Press: true, Button: ui.ButtonLeft, X: ui.ExpandedWidth - 1, Y: 5})
	if s4.edge != nil {
		t.Error("pinned edge press taken as an edge drag")
	}
}
