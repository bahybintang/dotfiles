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

// R targets the cursor's row, window and pane names being separate: a
// window header names the window (a summary of its panes), a pane line
// that pane, in a single-pane window too. The same in compact view and
// on a search result.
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
			{"@2", "%3", []string{"name", "--pane", "%3", "--force"}, "--window"},
			{"@2", "", []string{"name", "--window", "@2", "--force"}, "--pane"},
			{"@3", "", []string{"name", "--window", "@3", "--force"}, "--pane"},
			{"@3", "%4", []string{"name", "--pane", "%4", "--force"}, "--window"},
			{"@1", "", []string{"name", "--window", "@1", "--force"}, "--claude-pane"},
			{"@1", "%1", []string{"name", "--window", "@1", "--claude-pane", "%1", "--pane-only", "--force"}, "@name_input"},
		} {
			if view == "search" && c.win != "@3" && c.pane != "%3" {
				continue // not a result
			}
			if view == "compact" && c.pane == "%4" {
				continue // an idle unnamed lone shell: no line of its own in compact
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
	// A one-pane window locked but its pane not: R on the pane line names
	// the pane, on the header nothing.
	s.snap.Panes[4].NameLocked = false
	if got := rPress(s, "@3", "%4", 'R'); !hasArgs(got, "--pane", "%4", "--force") {
		t.Errorf("half-locked one-pane window, pane line: %s", got)
	}
	if got := rPress(s, "@3", "", 'R'); strings.Contains(got, "name") {
		t.Errorf("half-locked one-pane window, header: %s", got)
	}
	// U on the header unlocks the window alone, never its pane.
	s.snap.Panes[4].NameLocked = true
	got := rPress(s, "@3", "", 'U')
	if !strings.Contains(got, "set -wu -t @3 @name_locked") || !strings.Contains(got, "set -wu -t @3 @name_input") ||
		strings.Contains(got, "%4") || !hasArgs(got, "name", "--window", "@3", "--force") {
		t.Errorf("U on a locked one-pane window's header:\n%s", got)
	}
	// U on an unlocked row: no unset, just a name run.
	if got := rPress(s, "@2", "%2", 'U'); strings.Contains(got, "set -") || !hasArgs(got, "--pane", "%2", "--force") {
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

// Who named a window, by tmux state: plain rename-window and new-window
// -n (automatic-rename off, not the namer's name) lock on the next sync;
// a window tmux names itself, or the namer's own rename, does not; a
// window the namer named before @name_applied existed adopts its name.
func TestHandRenameRule(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	s.snap.Windows = []Window{
		{ID: "@1", Name: "my manual name", Applied: "dotfiles work"}, // rename-window outside
		{ID: "@2", Name: "scratch"},                                  // new-window -n scratch
		{ID: "@3", Name: "zsh", AutoRename: true},                    // tmux's own name
		{ID: "@4", Name: "api refactor", Applied: "api refactor"},    // the namer's rename
		{ID: "@5", Name: "old model name", NameAt: 100},              // named before @name_applied
		{ID: "@6", Name: "mid naming", Naming: true},
	}
	cmds(s).reset()
	s.lockHandRenamed()
	got := strings.Join(cmds(s).cmds, "\n")
	want := "set -w -t @1 @name_locked 1\nset -w -t @2 @name_locked 1\nset -w -t @5 @name_applied 'old model name'"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	for i, locked := range []bool{true, true, false, false, false, false} {
		if s.snap.Windows[i].Locked != locked {
			t.Errorf("%s locked=%v", s.snap.Windows[i].ID, s.snap.Windows[i].Locked)
		}
	}
	// Only once: the next sync changes nothing.
	cmds(s).reset()
	s.lockHandRenamed()
	if len(cmds(s).cmds) != 0 {
		t.Errorf("second sync ran %v", cmds(s).cmds)
	}
}

// applyUnlock plays the option commands an unlock ran onto the snapshot,
// as tmux would, and returns the index of the first namer run.
func applyUnlock(s *Sidebar, cmds []string) (firstRun, lastSet int) {
	firstRun, lastSet = -1, -1
	for i, c := range cmds {
		f := strings.Fields(c)
		switch {
		case strings.HasPrefix(c, "run -b") && firstRun < 0:
			firstRun = i
		case len(f) >= 5 && f[0] == "set":
			lastSet = i
			switch {
			case f[1] == "-wu" && f[4] == "@name_locked":
				s.snap.Window(f[3]).Locked = false
			case f[1] == "-wF" && f[4] == "@name_applied":
				w := s.snap.Window(f[3])
				w.Applied = w.Name
			case f[1] == "-pu" && f[4] == "@pane_name_locked":
				s.snap.Pane(f[3]).NameLocked = false
			}
		}
	}
	return firstRun, lastSet
}

// U, the menu's "Unlock & auto-name" and unlock all leave a hand-named
// window unlocked: the sync their unset triggers must not lock it again
// before the namer (started after the unset) renames it. This was the
// 3-pane header case: "unlocked @0", then "@0 locked, kept".
func TestUnlockSurvivesSync(t *testing.T) {
	setup := func() *Sidebar {
		s := testSidebar(ui.ExpandedWidth)
		s.snap.Panes = append(s.snap.Panes, Pane{Window: "@2", ID: "%5", Cmd: "zsh"}) // @2: 3 panes
		// Inline-renamed windows: tmux turned automatic-rename off; @2's
		// @name_applied is the namer's earlier name, @3 never had one.
		s.snap.Windows[1].Name, s.snap.Windows[1].Applied, s.snap.Windows[1].Locked = "my manual name", "payments pod debug", true
		s.snap.Windows[2].Name, s.snap.Windows[2].Locked = "hand", true
		s.snap.Panes[4].NameLocked = true // %4, @3's only pane
		s.snap.Panes[2].NameLocked = true // %2 in @2
		return s
	}
	for _, c := range []struct {
		what string
		do   func(s *Sidebar)
		win  string
	}{
		{"U on a 3-pane window header", func(s *Sidebar) { rPress(s, "@2", "", 'U') }, "@2"},
		{"U on a one-pane window", func(s *Sidebar) { rPress(s, "@3", "", 'U') }, "@3"},
		{"menu Unlock & auto-name", func(s *Sidebar) { cmds(s).reset(); s.menuAction("unlock", "@2") }, "@2"},
		{"unlock all", func(s *Sidebar) { cmds(s).reset(); s.unlockAll() }, ""},
		{"U on a pane row", func(s *Sidebar) { rPress(s, "@2", "%2", 'U') }, ""},
	} {
		s := setup()
		c.do(s)
		run, set := applyUnlock(s, cmds(s).cmds)
		if run < 0 || run < set {
			t.Errorf("%s: namer at %d, last set at %d:\n%s", c.what, run, set, strings.Join(cmds(s).cmds, "\n"))
		}
		s.lockHandRenamed()
		if c.win != "" && s.snap.Window(c.win).Locked {
			t.Errorf("%s: %s locked again", c.what, c.win)
		}
		if c.what == "unlock all" && (s.snap.Window("@2").Locked || s.snap.Window("@3").Locked || s.snap.Pane("%2").NameLocked) {
			t.Errorf("unlock all: still locked")
		}
		if c.what == "U on a pane row" && (s.snap.Pane("%2").NameLocked || !s.snap.Window("@2").Locked) {
			t.Errorf("pane row: pane %v window %v", s.snap.Pane("%2").NameLocked, s.snap.Window("@2").Locked)
		}
		stop(s)
	}
}

// prefix+e puts the cursor on what the user is looking at: the active
// window's row, or its active pane's row in a multi-pane window; back
// where it was only when focus returns within refocusGrace, or while the
// sidebar still has focus.
func TestFocusCursor(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	activate := func(win string) {
		for i := range s.snap.Windows {
			s.snap.Windows[i].Active = s.snap.Windows[i].ID == win
		}
	}
	cur := func() string { return s.curWin + "/" + s.curPane }
	activate("@2") // %2 active in @2
	s.menuAction("focus", "")
	if !s.kbd || cur() != "@2/%2" {
		t.Fatalf("multi-pane window: kbd %v cursor %s", s.kbd, cur())
	}
	// The sidebar has focus there: prefix+e again keeps the cursor.
	s.curWin, s.curPane = "@3", ""
	s.snap.Pane("%9").Active = true
	s.menuAction("focus", "")
	if cur() != "@3/" {
		t.Errorf("again while focused: %s", cur())
	}
	s.snap.Pane("%9").Active = false
	// Still in keyboard mode but the user moved on (another window).
	activate("@1")
	s.menuAction("focus", "")
	if cur() != "@1/%1" { // a single pane's line, like any pane
		t.Errorf("single-pane window: %s", cur())
	}
	// Left and back within the grace: where it was.
	s.curWin, s.curPane = "@2", "%3"
	s.exitKbd(false)
	s.menuAction("focus", "")
	if cur() != "@2/%3" {
		t.Errorf("quick refocus: %s", cur())
	}
	// Later: the active window again; the sidebar's own focus makes the
	// window's last active pane the target.
	s.exitKbd(false)
	s.kbdLeft = time.Now().Add(-3 * time.Second)
	activate("@2")
	s.snap.Pane("%2").Active = false
	s.lastActive["@2"] = "%3"
	s.menuAction("focus", "")
	if cur() != "@2/%3" {
		t.Errorf("late refocus: %s", cur())
	}
	s.exitKbd(false)
	s.kbdLeft = time.Now().Add(-3 * time.Second)
	activate("@3")
	s.menuAction("focus", "")
	if cur() != "@3/%4" {
		t.Errorf("late refocus @3: %s", cur())
	}
}
