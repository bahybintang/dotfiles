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
