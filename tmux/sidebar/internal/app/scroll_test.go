package app

import (
	"fmt"
	"testing"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

// manySidebar is an expanded sidebar with n two-pane windows, the first
// active.
func manySidebar(n int) *Sidebar {
	s := testSidebar(ui.ExpandedWidth)
	s.rows, s.snap.Windows = nil, nil
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("@%d", i+1)
		s.rows = append(s.rows, ui.Row{ID: id, Index: i + 1, Name: fmt.Sprintf("win %d", i+1), Active: i == 0, Panes: []ui.PaneRow{
			{ID: fmt.Sprintf("%%%d", 100+2*i), Name: "zsh · a", Branch: "main", Active: true},
			{ID: fmt.Sprintf("%%%d", 101+2*i), Name: "zsh · b"},
		}})
		s.snap.Windows = append(s.snap.Windows, Window{ID: id, Index: i + 1, Active: i == 0})
	}
	return s
}

func wheel(d, x, y int) ui.Input {
	return ui.Input{Mouse: &ui.Mouse{Button: ui.ButtonNone, Wheel: d, X: x, Y: y}}
}

// The wheel scrolls three lines and never takes focus.
func TestWheelScrollsWithoutFocus(t *testing.T) {
	s := manySidebar(30)
	defer stop(s)
	s.onInput(wheel(1, 10, 5))
	if s.scroll != 3 || s.kbd || cmds(s).has("select-pane -t %9") {
		t.Fatalf("scroll %d kbd %v cmds %v", s.scroll, s.kbd, cmds(s).cmds)
	}
	s.onInput(wheel(-1, 10, 5))
	s.onInput(wheel(-1, 10, 5))
	if s.scroll != 0 {
		t.Errorf("clamped at the top: %d", s.scroll)
	}
	for i := 0; i < 100; i++ {
		s.onInput(wheel(1, 10, 5))
	}
	if g := s.layout(); s.scroll != g.MaxScroll || g.MaxScroll == 0 {
		t.Errorf("clamped at the end: %d of %d", s.scroll, g.MaxScroll)
	}
}

// The cursor stays in view with two lines of context; page keys move it
// with the page; gg / G go to the ends.
func TestKeyboardScroll(t *testing.T) {
	s := manySidebar(30)
	defer stop(s)
	s.kbd = true
	s.curWin = "@1"
	visible := func(what string) {
		t.Helper()
		v := s.view()
		g := ui.Layout(v)
		h := ui.Hit{Kind: ui.HitRow, Row: v.Cursor.Row, Pane: v.Cursor.Pane}
		y := g.ContentY(h) - g.Scroll + g.ListTop
		lo, hi := g.ListTop+scrollOff, g.ListTop+g.ListH-1-scrollOff
		if g.UpY >= 0 {
			lo++
		}
		if g.DownY >= 0 {
			hi--
		}
		if g.Scroll > 0 && g.Scroll < g.MaxScroll && (y < lo || y > hi) {
			t.Errorf("%s: cursor line %d outside %d..%d (scroll %d)", what, y, lo, hi, g.Scroll)
		}
	}
	for i := 0; i < 40; i++ {
		s.onKey(ui.Key{Rune: 'j'})
		visible(fmt.Sprintf("j %d", i))
	}
	if s.scroll == 0 {
		t.Fatal("j never scrolled")
	}
	before := s.curWin
	s.onKey(ui.Key{Name: "ctrl-d"})
	visible("ctrl-d")
	if s.curWin == before {
		t.Error("ctrl-d left the cursor")
	}
	sc := s.scroll
	s.onKey(ui.Key{Name: "pgdn"})
	visible("pgdn")
	if s.scroll <= sc {
		t.Errorf("pgdn %d -> %d", sc, s.scroll)
	}
	s.onKey(ui.Key{Name: "ctrl-b"})
	visible("ctrl-b")
	s.onKey(ui.Key{Rune: 'G'})
	if g := s.layout(); s.scroll != g.MaxScroll || s.curWin != "@30" {
		t.Errorf("G: scroll %d/%d cursor %s", s.scroll, g.MaxScroll, s.curWin)
	}
	s.onKey(ui.Key{Rune: 'g'})
	s.onKey(ui.Key{Rune: 'g'})
	if s.scroll != 0 || s.curWin != "@1" || s.curPane != "" {
		t.Errorf("gg: scroll %d cursor %s/%s", s.scroll, s.curWin, s.curPane)
	}
}

// The ▼ indicator pages down on click; the list follows a new active
// window unless the user just scrolled.
func TestIndicatorsAndFollow(t *testing.T) {
	s := manySidebar(30)
	defer stop(s)
	s.render()
	g := s.layout()
	if g.DownY < 0 || g.UpY >= 0 {
		t.Fatalf("indicators up %d down %d", g.UpY, g.DownY)
	}
	s.onInput(lpress(8, g.DownY))
	s.onInput(release(8, g.DownY))
	if s.scroll != g.Page() || s.kbd {
		t.Errorf("▼ click: scroll %d want %d, kbd %v", s.scroll, g.Page(), s.kbd)
	}
	// The user scrolled just now: a window switch does not move the list.
	s.rows[0].Active, s.rows[25].Active = false, true
	s.followActive()
	if s.scroll != g.Page() {
		t.Errorf("followed despite a fresh scroll: %d", s.scroll)
	}
	s.scrolledAt = s.scrolledAt.Add(-2 * scrollFollowAfter)
	s.rows[25].Active, s.rows[26].Active = false, true
	s.followActive()
	if y := s.layout().ContentY(ui.RowHit(26)); y < s.scroll || y >= s.scroll+s.layout().ListH {
		t.Errorf("active window not in view: line %d scroll %d", y, s.scroll)
	}
}

// c and the ▤ button toggle compact, kept in a global option.
func TestCompactToggle(t *testing.T) {
	s := manySidebar(3)
	defer stop(s)
	s.kbd = true
	s.onKey(ui.Key{Rune: 'c'})
	if !s.compact || !cmds(s).has("set -g @tmux_sidebar_compact 1") {
		t.Fatalf("c: compact %v %v", s.compact, cmds(s).cmds)
	}
	g := s.layout()
	s.onInput(lpress(g.CompactX, 0))
	s.onInput(release(g.CompactX, 0))
	if s.compact || !cmds(s).has("set -gu @tmux_sidebar_compact") {
		t.Errorf("click: compact %v %v", s.compact, cmds(s).cmds)
	}
	s.applyOpts([]string{"\t\t1"}) // another sidebar turned it on
	if !s.compact {
		t.Error("option not applied")
	}
}
