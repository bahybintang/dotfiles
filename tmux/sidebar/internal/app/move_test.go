package app

import (
	"strings"
	"testing"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

// J/K move the cursor's row (SPEC §4): a window swaps with its neighbour;
// a pane swaps inside its window, joins the next window past its ends, and
// breaks out past the last window; a lone pane at the list's end stays.
func TestMoveKeys(t *testing.T) {
	for _, c := range []struct {
		win, pane string
		key       rune
		want      string // "" = no tmux move at all
		curWin    string
	}{
		{"@2", "", 'K', "swap-window -d -s @2 -t @1", "@2"},
		{"@2", "", 'J', "swap-window -d -s @2 -t @3", "@2"},
		{"@1", "", 'K', "", "@1"},
		{"@2", "%2", 'J', "swap-pane -d -s %2 -t %3", "@2"},
		{"@2", "%3", 'K', "swap-pane -d -s %3 -t %2", "@2"},
		{"@2", "%2", 'K', "join-pane -dh -s %2 -t %1", "@1"},  // after @1's last pane
		{"@2", "%3", 'J', "join-pane -dbh -s %3 -t %4", "@3"}, // before @3's first
		{"@3", "%4", 'J', "", "@3"},                           // alone, last window
		{"@1", "%1", 'K', "", "@1"},                           // alone, first window
	} {
		s := testSidebar(ui.ExpandedWidth)
		got := rPress(s, c.win, c.pane, c.key)
		moved := strings.Contains(got, "swap-") || strings.Contains(got, "join-") || strings.Contains(got, "break-")
		switch {
		case c.want == "" && moved:
			t.Errorf("%c on %s/%s moved: %s", c.key, c.win, c.pane, got)
		case c.want != "" && !cmds(s).has(c.want):
			t.Errorf("%c on %s/%s: want %q, got:\n%s", c.key, c.win, c.pane, c.want, got)
		}
		if s.curWin != c.curWin || (c.pane != "" && c.want != "" && s.curPane != c.pane) {
			t.Errorf("%c on %s/%s: cursor %s/%s", c.key, c.win, c.pane, s.curWin, s.curPane)
		}
		stop(s)
	}
}

// The active window's only pane leaving: the client goes with it, or the
// window would close under the user.
func TestMoveLastPaneOfActiveWindow(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	rPress(s, "@1", "%1", 'J')
	for _, want := range []string{"join-pane -dbh -s %1 -t %2", "select-window -t @2", "select-pane -t %1"} {
		if !cmds(s).has(want) {
			t.Errorf("missing %q in %v", want, cmds(s).cmds)
		}
	}
	// Leaving a window with other panes does not switch windows.
	s = testSidebar(ui.ExpandedWidth)
	defer stop(s)
	rPress(s, "@2", "%3", 'J')
	if cmds(s).hasPrefix("select-window") != "" {
		t.Errorf("switched windows: %v", cmds(s).cmds)
	}
}

// b breaks a pane out after its window; a lone pane stays.
func TestBreakPane(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	got := rPress(s, "@2", "%3", 'b')
	if !strings.Contains(got, "break-pane -d -a -s %3 -t @2") {
		t.Errorf("b on %%3: %s", got)
	}
	if got := rPress(s, "@3", "%4", 'b'); strings.Contains(got, "break-pane") {
		t.Errorf("b on a lone pane: %s", got)
	}
	// On a window header, nothing.
	if got := rPress(s, "@2", "", 'b'); strings.Contains(got, "break-pane") {
		t.Errorf("b on a header: %s", got)
	}
}

// The pane menu carries the moves; "Move to window…" opens a chooser of
// the other windows plus a new one, whose items join or break.
func TestMoveMenu(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	h := ui.Hit{Kind: ui.HitRow, Row: 1, Pane: 1}
	s.menu(h, 1, 1)
	m := strings.Join(cmds(s).cmds, "\n")
	for _, w := range []string{"Move up", "pup", "Move down", "pdown", "Move to window…", "pmove", "Break to new window", "pbreak"} {
		if !strings.Contains(m, w) {
			t.Errorf("pane menu lacks %q", w)
		}
	}
	cmds(s).reset()
	s.menuAction("pmove", "%3")
	if s.menuReq == nil || !s.menuReq.move || s.menuReq.hit != h {
		t.Fatalf("pmove: %+v", s.menuReq)
	}
	s.moveMenu(s.menuReq.hit, 1, 1)
	m = strings.Join(cmds(s).cmds, "\n")
	if !strings.Contains(m, "pjoin:@1") || !strings.Contains(m, "pjoin:@3") || strings.Contains(m, "pjoin:@2") || !strings.Contains(m, "pbreak") {
		t.Errorf("chooser: %s", m)
	}
	cmds(s).reset()
	s.menuAction("pjoin:@3", "%2")
	if !cmds(s).has("join-pane -dh -s %2 -t %4") {
		t.Errorf("pjoin: %v", cmds(s).cmds)
	}
	cmds(s).reset()
	s.menuAction("pjoin:@9", "%2") // a window gone since the menu opened
	if len(cmds(s).cmds) != 0 {
		t.Errorf("pjoin to a gone window: %v", cmds(s).cmds)
	}
}

// Dropping a pane on a sibling swaps them; on its own window's header,
// nothing.
func TestDropPane(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	s.dropPane(ui.Hit{Kind: ui.HitRow, Row: 1, Pane: 0}, ui.Hit{Kind: ui.HitRow, Row: 1, Pane: 1})
	if !cmds(s).has("swap-pane -d -s %2 -t %3") {
		t.Errorf("drop on sibling: %v", cmds(s).cmds)
	}
	cmds(s).reset()
	s.dropPane(ui.Hit{Kind: ui.HitRow, Row: 1, Pane: 0}, ui.RowHit(1))
	if len(cmds(s).cmds) != 0 {
		t.Errorf("drop on own header: %v", cmds(s).cmds)
	}
}

// reconcileSnap gives every window of the test sidebar a spacer at its
// left edge, so reconcile has nothing of its own to create.
func reconcileSnap(s *Sidebar) {
	for i, w := range []string{"@1", "@2", "@3"} {
		s.snap.Windows[i].Height = 50
		s.snap.Panes = append(s.snap.Panes, Pane{Window: w, ID: "%5" + itoa(i), Role: RoleSpacer, Height: 50, Width: s.spacerWidth()})
	}
	s.snap.Panes[1].Width, s.snap.Panes[1].Height = s.width(), 50 // the sidebar
}

// tmux's own swap-pane (prefix+{ / }) and rotate-window move the spacer
// and the sidebar like any pane: reconcile puts them back.
func TestReconcileRepairsSwaps(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	reconcileSnap(s)
	s.reconcile()
	if c := strings.Join(cmds(s).cmds, "\n"); strings.Contains(c, "kill-pane") || strings.Contains(c, "swap-pane") {
		t.Fatalf("a sound layout changed: %s", c)
	}
	// The spacer swapped into the user's panes: recreated.
	s = testSidebar(ui.ExpandedWidth)
	defer stop(s)
	reconcileSnap(s)
	for i := range s.snap.Panes {
		if s.snap.Panes[i].ID == "%51" {
			s.snap.Panes[i].Left = 120
		}
	}
	s.reconcile()
	if !cmds(s).has("kill-pane -t %51") {
		t.Errorf("misplaced spacer kept: %v", cmds(s).cmds)
	}
	// The sidebar tiled, the user's pane floating in its cell: swapped back.
	s = testSidebar(ui.ExpandedWidth)
	defer stop(s)
	reconcileSnap(s)
	s.snap.Panes[1].Floating = false
	s.snap.Panes[0].Floating = true
	s.reconcile()
	if !cmds(s).has("swap-pane -d -s %9 -t %1") {
		t.Errorf("tiled sidebar not swapped back: %v", cmds(s).cmds)
	}
}

// A drag shows itself while held (SPEC §3): the footer says what the
// release does, and the target carries the peach bar.
func TestDragShowsDrop(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	g := s.layout()
	foot := func() string {
		l := ui.Render(s.view())
		return ui.StripANSI(l[len(l)-1])
	}
	drag := func(y int) {
		s.onInput(ui.Input{Mouse: &ui.Mouse{Button: ui.ButtonLeft, Motion: true, X: 8, Y: y}})
	}
	// A pane line: nothing until it moves; its own line says how to drop.
	s.onInput(lpress(8, g.PaneY(1, 1)))
	if f := foot(); strings.Contains(f, "drag") {
		t.Errorf("hint before any motion: %q", f)
	}
	drag(g.PaneY(1, 1))
	if f := foot(); !strings.Contains(f, "⇄ drag onto a pane or window") {
		t.Errorf("on itself: %q", f)
	}
	drag(g.PaneY(1, 0))
	if f := foot(); !strings.Contains(f, "⇄ swap with zsh · api") {
		t.Errorf("on its sibling: %q", f)
	}
	if r, p, d := s.view().DropTarget(); d != ui.DropSwap || r != 1 || p != 0 {
		t.Errorf("swap target %d/%d %v", r, p, d)
	}
	drag(g.RowY(2))
	if f := foot(); !strings.Contains(f, "→ join 3 zsh") {
		t.Errorf("on @3: %q", f)
	}
	lines := ui.Render(s.view())
	if l := lines[g.RowY(2)]; !strings.HasPrefix(ui.StripANSI(l), "▎") {
		t.Errorf("join target has no bar: %q", ui.StripANSI(l))
	}
	s.onInput(release(8, g.RowY(2)))
	if f := foot(); strings.Contains(f, "join") {
		t.Errorf("hint after release: %q", f)
	}
	// A window header.
	s.onInput(lpress(8, g.RowY(0)))
	drag(g.RowY(2))
	if f := foot(); !strings.Contains(f, "⇅ move to 3 zsh") {
		t.Errorf("window onto @3: %q", f)
	}
}
