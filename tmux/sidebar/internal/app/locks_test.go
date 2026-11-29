package app

import (
	"strings"
	"testing"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/search"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/settings"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

// rPress puts the cursor on win/pane and presses key; it returns the
// commands that ran.
func rPress(s *Sidebar, win, pane string, key rune) string {
	cmds(s).reset()
	s.kbd, s.curWin, s.curPane = true, win, pane
	s.onKey(ui.Key{Rune: key})
	return strings.Join(cmds(s).cmds, "\n")
}

// R targets the cursor's row: a pane of a multi-pane window names that
// pane alone; a window header with several panes the window; a window
// with one pane (its row is the pane's item) both names in one call. The
// same in compact view and on a search result.
func TestRTargets(t *testing.T) {
	for _, view := range []string{"normal", "compact", "search"} {
		s := testSidebar(ui.ExpandedWidth)
		s.compact = view == "compact"
		if view == "search" {
			s.tm = &rec{}
			s.openSearch()
			s.sdata.Panes["%3"] = &search.Pane{Scrollback: []string{"k9s alpha"}}
			s.sdata.Panes["%4"] = &search.Pane{Scrollback: []string{"alpha"}}
			s.search.Query = []rune("alpha")
			s.sdata.Ver++
		}
		for _, c := range []struct {
			win, pane string
			want      []string
			not       string
		}{
			{"@2", "%3", []string{"name", "--pane", "%3", "--pane-only", "--force"}, "--window"},
			{"@2", "", []string{"name", "--window", "@2", "--force"}, "--pane"},
			{"@3", "", []string{"name", "--pane", "%4", "--force"}, "--pane-only"},
			{"@1", "", []string{"name", "--window", "@1", "--claude-pane", "%1", "--force"}, "--pane-only"},
		} {
			if view == "search" && (c.win != "@3" && c.pane != "%3") {
				continue // not a result
			}
			var c0 string
			if view == "search" {
				// Letters go into the query: a result is renamed from its
				// menu, which carries the row's own id.
				cmds(s).reset()
				r := s.rowIndex(c.win)
				h := ui.Hit{Kind: ui.HitRow, Row: r, Pane: paneIndex(s.rows[r], c.pane)}
				s.menu(h, 1, 1)
				id := c.win
				if c.pane != "" {
					id = c.pane
				}
				if m := strings.Join(cmds(s).cmds, "\n"); !hasArgs(m, "Re-run auto-name", "rerun", id) {
					t.Errorf("search: menu on %s: %s", id, m)
				}
				cmds(s).reset()
				s.menuAction("rerun", id)
				c0 = strings.Join(cmds(s).cmds, "\n")
			} else {
				c0 = rPress(s, c.win, c.pane, 'R')
			}
			if !hasArgs(c0, c.want...) || strings.Contains(c0, c.not) {
				t.Errorf("%s: R on %s/%s:\n%s", view, c.win, c.pane, c0)
			}
		}
		stop(s)
	}
}

// Locked rows: R keeps them (no call); U unlocks, forgets the input hash
// behind the hand-made name, then names; the menu
// offers "Unlock & auto-name" only on a locked row.
func TestLockedRows(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	s.snap.Windows[2].Locked, s.snap.Panes[4].NameLocked = true, true // @3 and its only pane %4
	s.snap.Windows[1].Locked = true                                   // @2's header
	for _, c := range []struct{ win, pane string }{{"@3", ""}, {"@2", ""}} {
		if got := rPress(s, c.win, c.pane, 'R'); strings.Contains(got, "name") {
			t.Errorf("R on locked %s ran %s", c.win, got)
		}
	}
	// A one-pane window locked but its pane not: R names the pane.
	s.snap.Panes[4].NameLocked = false
	if got := rPress(s, "@3", "", 'R'); !hasArgs(got, "--pane", "%4", "--force") {
		t.Errorf("half-locked one-pane window: %s", got)
	}
	s.snap.Panes[4].NameLocked = true
	got := rPress(s, "@3", "", 'U')
	if !strings.Contains(got, "set -wu -t @3 @name_locked") || !strings.Contains(got, "set -pu -t %4 @pane_name_locked") ||
		!strings.Contains(got, "set -wu -t @3 @name_input") || !strings.Contains(got, "set -pu -t %4 @pane_name_input") ||
		!hasArgs(got, "name", "--pane", "%4", "--force") {
		t.Errorf("U on a locked one-pane window:\n%s", got)
	}
	// U on an unlocked row: no unset, just a name run.
	if got := rPress(s, "@2", "%2", 'U'); strings.Contains(got, "set -") || !hasArgs(got, "--pane", "%2", "--pane-only") {
		t.Errorf("U on unlocked pane: %s", got)
	}
	// Menu labels by lock state.
	s.kbd = false
	menu := func(h ui.Hit) string {
		cmds(s).reset()
		s.menu(h, 1, 1)
		return strings.Join(cmds(s).cmds, "\n")
	}
	if m := menu(ui.Hit{Kind: ui.HitRow, Row: 1, Pane: -1}); !strings.Contains(m, "Unlock & auto-name") || strings.Contains(m, "Re-run auto-name") {
		t.Errorf("locked window menu: %s", m)
	}
	if m := menu(ui.Hit{Kind: ui.HitRow, Row: 1, Pane: 0}); !strings.Contains(m, "Re-run auto-name") || strings.Contains(m, "Unlock") {
		t.Errorf("unlocked pane menu: %s", m)
	}
	s.snap.Panes[2].NameLocked = true // %2
	if m := menu(ui.Hit{Kind: ui.HitRow, Row: 1, Pane: 0}); !strings.Contains(m, "Unlock & auto-name pane") {
		t.Errorf("locked pane menu: %s", m)
	}
	cmds(s).reset()
	s.menuAction("unlock", "%2")
	if got := strings.Join(cmds(s).cmds, "\n"); !strings.Contains(got, "set -pu -t %2 @pane_name_locked") ||
		!strings.Contains(got, "set -pu -t %2 @pane_name_input") || strings.Contains(got, "@name_input") || !hasArgs(got, "--pane", "%2") {
		t.Errorf("menu unlock: %s", got)
	}
}

// "Unlock all & refresh names" asks for a second Enter within 3 s, then
// clears every lock (and the input hash behind each locked name) and
// refreshes all.
func TestUnlockAllConfirm(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	s.snap.Windows[0].Locked, s.snap.Panes[3].NameLocked = true, true
	s.openSettings()
	row := -1
	for i, r := range settingsRows() {
		if r == "action:unlock_all" {
			row = i
		}
	}
	cmds(s).reset()
	s.changeSetting(row, 1)
	if len(cmds(s).cmds) != 0 {
		t.Fatalf("first Enter ran %v", cmds(s).cmds)
	}
	if v := s.view(); !strings.Contains(strings.Join(v.Settings.Labels, "|"), "press Enter again to confirm") {
		t.Error("no confirmation prompt")
	}
	s.changeSetting(row, 1)
	got := strings.Join(cmds(s).cmds, "\n")
	if !strings.Contains(got, "set -wu -t @1 @name_locked") || !strings.Contains(got, "set -pu -t %3 @pane_name_locked") || !strings.Contains(got, "run -b") {
		t.Errorf("second Enter: %s", got)
	}
	// The locked names lose their input hash (a fresh model name each);
	// unlocked ones keep theirs (unchanged ones still skip).
	if !strings.Contains(got, "set -wu -t @1 @name_input") || !strings.Contains(got, "set -pu -t %3 @pane_name_input") ||
		strings.Count(got, "_input") != 2 {
		t.Errorf("second Enter, input hashes: %s", got)
	}
	// Expired: the next Enter asks again.
	cmds(s).reset()
	s.unlockAsk = time.Now().Add(-4 * time.Second)
	s.changeSetting(row, 1)
	if len(cmds(s).cmds) != 0 {
		t.Errorf("late Enter ran %v", cmds(s).cmds)
	}
}

// A window renamed with plain tmux (its name differs from the one the
// namer applied) is locked on the next sync; a namer's own name is not.
func TestHandRenameLocks(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	s.snap.Windows[0].Name, s.snap.Windows[0].Applied = "my name", "dotfiles work"
	s.snap.Windows[1].Name, s.snap.Windows[1].Applied = "payments", "payments"
	s.lockHandRenamed()
	got := strings.Join(cmds(s).cmds, "\n")
	if got != "set -w -t @1 @name_locked 1" || !s.snap.Windows[0].Locked || s.snap.Windows[1].Locked {
		t.Errorf("got %q", got)
	}
}

// The pin after a hand-made name: one cell, dim, in the mark column; not
// on the rail; every line the pane's width.
func TestPinMark(t *testing.T) {
	if ui.Width(ui.PinMark) != 1 {
		t.Fatalf("pin is %d cells", ui.Width(ui.PinMark))
	}
	for _, w := range []int{ui.CollapsedWidth, 28, 40, 80} {
		s := testSidebar(w)
		s.snap.Windows[1].Locked, s.snap.Panes[2].NameLocked = true, true
		s.snap.Panes[2].Name = "api work"
		s.buildRows()
		v := s.view()
		lines := ui.Render(v)
		n := 0
		for _, l := range lines {
			if ui.Width(ui.StripANSI(l)) != w {
				t.Errorf("width %d: line %q", w, ui.StripANSI(l))
			}
			n += strings.Count(ui.StripANSI(l), ui.PinMark)
		}
		if want := 2; w == ui.CollapsedWidth && n != 0 || w != ui.CollapsedWidth && n != want {
			t.Errorf("width %d: %d pins", w, n)
		}
		stop(s)
	}
}

func settingsRows() []string {
	var out []string
	for _, r := range settings.Rows() {
		out = append(out, r.Key)
	}
	return out
}
