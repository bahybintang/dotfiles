package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

var now = time.Unix(1_800_000_000, 0)

// sample: a window with three panes (an editor, a running Claude, a
// Claude waiting for a permission), the active window with one Claude
// pane that finished, a plain shell window, and an idle Claude.
func sample(width int) View {
	return View{
		Width: width, Height: 34, Session: "base", Hover: -1, HoverPane: -1, DragFrom: -1, DragTo: -1,
		Clock: "09:41", Now: now, Pinned: true, Collapsed: width == CollapsedWidth, Stale: 2, Attention: 1,
		Rows: []Row{
			{ID: "@1", Index: 1, Name: "dotfiles screen unlock", Status: StatusWait, Panes: []PaneRow{
				{ID: "%1", Name: "nvim · sidebar", Branch: "sidebar-v2", Active: true},
				{ID: "%2", Name: "claude: sidebar search", Branch: "sidebar-v2", Status: StatusBusy, Claude: true, Started: now.Unix() - 425,
					Prompt: "add a search line to the sidebar that filters windows and panes by name or branch"},
				{ID: "%3", Name: "claude: hook tests", Status: StatusWait, Claude: true, Reason: "permission_prompt", Started: now.Unix() - 130, Prompt: "run the hook tests"},
			}},
			{ID: "@2", Index: 2, Name: "testing", Active: true, Status: StatusDone, Panes: []PaneRow{
				{ID: "%4", Label: "claude", Branch: "master", Status: StatusDone, Claude: true, Active: true, Response: true,
					Prompt: "All 42 tests pass; the flaky fixture now waits for the socket."},
			}},
			{ID: "@3", Index: 12, Name: "zsh", Fallback: true, Panes: []PaneRow{{ID: "%5", Folder: "~/infra"}}},
			{ID: "@4", Index: 13, Name: "notes", Status: StatusIdle, Panes: []PaneRow{{ID: "%6", Label: "claude", Status: StatusIdle, Claude: true}}},
		},
	}
}

func golden(t *testing.T, name string, got, want []string) {
	t.Helper()
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			g := ""
			if i < len(got) {
				g = got[i]
			}
			t.Errorf("%s line %d = %q, want %q", name, i, g, want[i])
		}
	}
}

func TestRenderExpanded(t *testing.T) {
	golden(t, "expanded", plain(Render(sample(ExpandedWidth))), []string{
		" ≡4  ●1  ◐1  ✓1  ○1                   ‹ ",
		"  /  search                             ",
		"                                        ",
		"  1  dotfiles screen unlock             ",
		"   ├   nvim · sidebar                   ",
		"   │   \ue0a0 sidebar-v2                     ",
		"   ├ ● claude: sidebar search      7m5s ",
		"   │   \ue0a0 sidebar-v2                     ",
		"   │   add a search line to the sidebar ",
		"   │   that filters windows and panes…  ",
		"   └ ◐ claude: hook tests            2m ",
		"       permission required              ",
		"       run the hook tests               ",
		"                                        ",
		"▎ 2  testing                            ",
		"▎    ✓ claude                           ",
		"▎      \ue0a0 master                         ",
		"       ▷ All 42 tests pass; the flaky   ",
		"         fixture now waits for the soc… ",
		"                                        ",
		" 12  zsh                              ⌁ ",
		"       ~/infra                          ",
		"                                        ",
		" 13  notes                              ",
		"     ○ claude                           ",
		"       waiting for prompt…              ",
		"                                        ",
		"  +  new window                         ",
		"                                        ",
		"                                        ",
		"                                        ",
		"                                        ",
		" ────────────────────────────────────── ",
		" base                   ⚠ 2  ! 1  09:41 ",
	})
}

// The hover overlay (not pinned) spends its last column on an edge; the
// rail's collapsed state shows › on the overlay's button.
func TestOverlayEdgeAndButton(t *testing.T) {
	v := sample(ExpandedWidth)
	v.Pinned, v.Collapsed = false, true
	p := plain(Render(v))
	if p[0] != " ≡4  ●1  ◐1  ✓1  ○1                  › │" {
		t.Errorf("overlay summary %q", p[0])
	}
	for i, l := range p {
		if !strings.HasSuffix(l, "│") || Width(l) != ExpandedWidth {
			t.Errorf("line %d %q", i, l)
		}
	}
}

func TestRenderRail(t *testing.T) {
	golden(t, "rail", plain(Render(sample(CollapsedWidth))), []string{
		" ●1 ◐1        › ",
		"  1 ◐ dotfiles… ",
		"                ",
		"▎ 2 ✓ testing   ",
		"                ",
		" 12   zsh       ",
		"                ",
		" 13 ○ notes     ",
		"                ",
		"  +  new        ",
	})
	// Counts that do not fit are left out whole.
	v := sample(CollapsedWidth)
	for i := range v.Rows[0].Panes {
		v.Rows[0].Panes[i].Status = StatusBusy
	}
	v.Rows[0].Panes = append(v.Rows[0].Panes, make([]PaneRow, 9)...)
	for i := range v.Rows[0].Panes {
		v.Rows[0].Panes[i].Status = StatusWait
	}
	for i := 0; i < 10; i++ {
		v.Rows = append(v.Rows, Row{Index: 20 + i, Panes: []PaneRow{{Status: StatusBusy}}})
	}
	if l := plain(Render(v))[0]; l != " ●10 ◐12      › " {
		t.Errorf("rail counts %q", l)
	}
}

// Space runs out: blank lines go first, then the info lines, then the
// items; blocks that still do not fit are cut.
func TestCrowdedDegradation(t *testing.T) {
	cases := []struct {
		h     int
		level int
		want  []string
	}{
		{29, LevelNoBlanks, []string{
			" ≡4  ●1  ◐1  ✓1  ○1                   ‹ ",
			"  /  search                             ",
			"  1  dotfiles screen unlock             ",
			"   ├   nvim · sidebar                   ",
		}},
		{16, LevelNoDetails, []string{
			" ≡4  ●1  ◐1  ✓1  ○1                   ‹ ",
			"  /  search                             ",
			"  1  dotfiles screen unlock             ",
			"   ├   nvim · sidebar                   ",
			"   ├ ● claude: sidebar search      7m5s ",
			"   └ ◐ claude: hook tests            2m ",
			"▎ 2  testing                            ",
			"▎    ✓ claude                           ",
			" 12  zsh                              ⌁ ",
			" 13  notes                              ",
			"     ○ claude                           ",
			"  +  new window                         ",
		}},
		{10, LevelNoPanes, []string{
			" ≡4  ●1  ◐1  ✓1  ○1                   ‹ ",
			"  /  search                             ",
			"  1  dotfiles screen unlock             ",
			"▎ 2  testing                            ",
			" 12  zsh                              ⌁ ",
			" 13  notes                              ",
			"  +  new window                         ",
		}},
		{6, LevelNoPanes, []string{
			" ≡4  ●1  ◐1  ✓1  ○1                   ‹ ",
			"  /  search                             ",
			"  1  dotfiles screen unlock             ",
			"▎ 2  testing                            ",
			" ────────────────────────────────────── ",
		}},
	}
	for _, c := range cases {
		v := sample(ExpandedWidth)
		v.Height = c.h
		if g := Layout(v); g.Level != c.level {
			t.Errorf("h=%d: level %d, want %d", c.h, g.Level, c.level)
		}
		golden(t, fmt.Sprintf("h=%d", c.h), plain(Render(v)), c.want)
	}
	// The exact fit keeps the airy layout.
	v := sample(ExpandedWidth)
	v.Height = 30 // footer at 28: "+" on the last line before it
	if g := Layout(v); g.Level != LevelAiry || g.PlusY != 27 {
		t.Errorf("exact fit: level %d plus %d", g.Level, g.PlusY)
	}
	v.Height = 29
	if g := Layout(v); g.Level != LevelNoBlanks {
		t.Errorf("one short: level %d", g.Level)
	}
	// The rail gives up its blank lines too.
	v = sample(CollapsedWidth)
	v.Height = 8
	golden(t, "rail crowded", plain(Render(v)), []string{
		" ●1 ◐1        › ",
		"  1 ◐ dotfiles… ",
		"▎ 2 ✓ testing   ",
		" 12   zsh       ",
		" 13 ○ notes     ",
		"  +  new        ",
	})
}

func TestStatusGlyphs(t *testing.T) {
	cases := []struct {
		s     Status
		glyph string
		fg    string
	}{
		{StatusNone, " ", ""},
		{StatusIdle, "○", Overlay2},
		{StatusDone, "✓", Teal},
		{StatusBusy, "●", pulse[1]},
		{StatusWait, "◐", Yellow},
		{StatusError, "✕", Red},
	}
	for _, c := range cases {
		if g, fg := statusGlyph(c.s, 1); g != c.glyph || fg != c.fg {
			t.Errorf("status %d: %q %q, want %q %q", c.s, g, fg, c.glyph, c.fg)
		}
		v := sample(CollapsedWidth)
		v.Rows[2].Status = c.s
		if l := plain(Render(v))[5]; string([]rune(l)[4]) != c.glyph {
			t.Errorf("rail glyph for %d: %q", c.s, l)
		}
	}
	// The running glyph pulses in colour, never in width.
	seen := map[string]bool{}
	for spin := 0; spin < len(pulse); spin++ {
		g, fg := statusGlyph(StatusBusy, spin)
		if g != "●" {
			t.Fatalf("spin %d glyph %q", spin, g)
		}
		seen[fg] = true
	}
	if len(seen) < 3 {
		t.Errorf("pulse has %d colours", len(seen))
	}
}

func TestElapsedAndLabels(t *testing.T) {
	for _, c := range []struct {
		d       time.Duration
		running bool
		want    string
	}{
		{45 * time.Second, true, "45s"},
		{425 * time.Second, true, "7m5s"},
		{425 * time.Second, false, "7m"},
		{62 * time.Minute, true, "1h2m"},
		{62 * time.Minute, false, "1h2m"},
		{2 * time.Hour, true, "2h"},
		{-time.Second, true, "0s"},
	} {
		if got := Elapsed(c.d, c.running); got != c.want {
			t.Errorf("Elapsed(%v,%v) = %q, want %q", c.d, c.running, got, c.want)
		}
	}
	for reason, want := range map[string]string{
		"permission_prompt": "permission required", "elicitation_dialog": "waiting for selection",
		"permission_denied": "permission denied", "rate_limit": "rate limit", "": "needs you", "overloaded": "overloaded",
	} {
		if got := WaitLabel(reason); got != want {
			t.Errorf("WaitLabel(%q) = %q", reason, got)
		}
	}
	// An error shows its reason in red; no elapsed time without a start.
	v := sample(ExpandedWidth)
	v.Rows[3].Panes[0] = PaneRow{ID: "%6", Label: "claude", Status: StatusError, Claude: true, Reason: "rate_limit"}
	g := Layout(v)
	y := g.RowY(3)
	lines := Render(v)
	if p := StripANSI(lines[y+1]); p != "     ✕ claude                           " {
		t.Errorf("error item %q", p)
	}
	if p := StripANSI(lines[y+2]); !strings.HasPrefix(p, "       rate limit") || !strings.Contains(lines[y+2], "243;139;168") {
		t.Errorf("error reason line %q", lines[y+2])
	}
}

// The accent bar marks the active window's header and its current pane's
// status and branch lines; the keyboard cursor is a background over its
// block, and only exists while the sidebar has focus.
func TestAccentAndCursor(t *testing.T) {
	v := sample(ExpandedWidth)
	lines := Render(v)
	const surface0 = "48;2;49;50;68"
	for i, l := range lines {
		if strings.Contains(l, surface0) {
			t.Errorf("line %d has a fill without a cursor: %q", i, StripANSI(l))
		}
	}
	v.Cursor = &Cursor{Row: 0, Pane: 1}
	lines = Render(v)
	for y := 0; y < len(lines); y++ {
		in := y >= 6 && y <= 9 // the running Claude's item block
		if got := strings.Contains(lines[y], surface0); got != in {
			t.Errorf("cursor fill on line %d = %v: %q", y, got, StripANSI(lines[y]))
		}
	}
	v.Cursor = &Cursor{Row: 1, Pane: -1} // a window: its whole block
	lines = Render(v)
	for y := 14; y <= 18; y++ {
		if !strings.Contains(lines[y], surface0) {
			t.Errorf("window cursor misses line %d: %q", y, StripANSI(lines[y]))
		}
	}
	if strings.Contains(lines[19], surface0) || strings.Contains(lines[13], surface0) {
		t.Error("window cursor spills over the blank lines")
	}
}

func TestSearchFilters(t *testing.T) {
	v := sample(ExpandedWidth)
	v.Search = &Search{Query: []rune("HOOK te")}
	golden(t, "search", plain(Render(v)), []string{
		" ≡4  ●1  ◐1  ✓1  ○1                   ‹ ",
		"  /  HOOK te                            ",
		"                                        ",
		"  1  dotfiles screen unlock             ",
		"   └ ◐ claude: hook tests            2m ",
		"       permission required              ",
		"       run the hook tests               ",
		"                                        ",
	})
	// The window is only context: the pane is the one stop.
	if got := fmt.Sprint(Nav(v)); got != fmt.Sprint([]Hit{PaneHit(0, 2)}) {
		t.Errorf("nav %s", got)
	}
	// A lone pane's branch or folder matches its window; all words must.
	v.Search.Query = []rune("master test")
	if got := fmt.Sprint(Nav(v)); got != fmt.Sprint([]Hit{RowHit(1)}) {
		t.Errorf("branch match nav %s", got)
	}
	v.Search.Query = []rune("infra")
	if got := fmt.Sprint(Nav(v)); got != fmt.Sprint([]Hit{RowHit(2)}) {
		t.Errorf("folder match nav %s", got)
	}
	v.Search.Query = []rune("nothing here")
	p := plain(Render(v))
	if len(Nav(v)) != 0 || !strings.Contains(p[3], "no matches") {
		t.Errorf("no match: %q", p[3])
	}
	// An empty query shows everything, without the "+" row.
	v.Search.Query = nil
	if g := Layout(v); g.PlusY != -1 || len(Nav(v)) != 7 {
		t.Errorf("empty query: plus %d nav %v", g.PlusY, Nav(v))
	}
}

func TestNavOrder(t *testing.T) {
	v := sample(ExpandedWidth)
	want := []Hit{RowHit(0), PaneHit(0, 0), PaneHit(0, 1), PaneHit(0, 2), RowHit(1), RowHit(2), RowHit(3)}
	if got := Nav(v); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("nav %v", got)
	}
	v.Height = 10 // headers only: no pane stops
	if got := Nav(v); fmt.Sprint(got) != fmt.Sprint([]Hit{RowHit(0), RowHit(1), RowHit(2), RowHit(3)}) {
		t.Errorf("crowded nav %v", got)
	}
}

func TestHitTest(t *testing.T) {
	none := Hit{}
	plus := Hit{HitPlus, -1, -1}
	search := Hit{HitSearch, -1, -1}
	button := Hit{HitButton, -1, -1}
	v := sample(ExpandedWidth)
	cases := map[int]Hit{
		1: search, 2: none, 3: RowHit(0), 4: PaneHit(0, 0), 5: PaneHit(0, 0), 6: PaneHit(0, 1), 9: PaneHit(0, 1),
		10: PaneHit(0, 2), 12: PaneHit(0, 2), 13: none, 14: RowHit(1), 18: RowHit(1), 19: none,
		20: RowHit(2), 21: RowHit(2), 24: RowHit(3), 27: plus, 28: none, 33: none,
	}
	for y, want := range cases {
		for _, x := range []int{0, 20, 39} {
			if got := HitTest(v, x, y); got != want {
				t.Errorf("y=%d x=%d got %+v want %+v", y, x, got, want)
			}
		}
	}
	// The summary line is the button at its right end, nothing elsewhere.
	if got := HitTest(v, 38, 0); got != button {
		t.Errorf("button %+v", got)
	}
	if got := HitTest(v, 5, 0); got != none {
		t.Errorf("summary %+v", got)
	}
	r := sample(CollapsedWidth)
	for y, want := range map[int]Hit{1: RowHit(0), 2: none, 3: RowHit(1), 5: RowHit(2), 9: plus} {
		if got := HitTest(r, 5, y); got != want {
			t.Errorf("rail y=%d got %+v want %+v", y, got, want)
		}
	}
	if got := HitTest(r, 14, 0); got != button {
		t.Errorf("rail button %+v", got)
	}
	// RenderFrame's geometry is the one hit-tested.
	_, g := RenderFrame(v)
	if g.Hit(20, 6) != PaneHit(0, 1) || g.Width != v.Width || g.Height != v.Height {
		t.Errorf("frame geometry %+v", g.Hit(20, 6))
	}
	if !PaneHit(0, 1).IsPane() || RowHit(0).IsPane() || plus.IsPane() {
		t.Error("IsPane")
	}
}

func TestEditPaneRow(t *testing.T) {
	v := sample(ExpandedWidth)
	v.Edit = &Edit{Row: 0, Pane: 1, Text: []rune("logs"), Cursor: 4}
	p := plain(Render(v))
	y := Layout(v).PaneY(0, 1)
	if !strings.HasPrefix(p[y], "   ├ ● logs") || Width(p[y]) != ExpandedWidth {
		t.Errorf("pane edit %q", p[y])
	}
	if strings.Contains(p[Layout(v).RowY(0)], "logs") {
		t.Error("window row edited too")
	}
}

func TestPinnedHasNoEdge(t *testing.T) {
	for _, l := range plain(Render(sample(ExpandedWidth))) {
		if strings.HasSuffix(l, "│") {
			t.Fatalf("pinned line has overlay edge: %q", l)
		}
	}
}

func TestParseNavKeys(t *testing.T) {
	evs, _ := Parse([]byte("\x1b[A\x1b[B\x1bOA\x0e\x10\x1b[I\x1b[Ojk/G"))
	var names []string
	for _, e := range evs {
		if e.Key.Name != "" {
			names = append(names, e.Key.Name)
		} else {
			names = append(names, string(e.Key.Rune))
		}
	}
	if got := strings.Join(names, ","); got != "up,down,up,ctrl-n,ctrl-p,focus-in,focus-out,j,k,/,G" {
		t.Errorf("got %s", got)
	}
}

// The goldens draw the Nerd Font mark whatever TMUX_SIDEBAR_ASCII says.
func init() { BranchMark = branchMark("") }

// The branch mark is one cell either way, so the fallback keeps every
// column where the golden has it.
func TestBranchMark(t *testing.T) {
	if branchMark("") != "" || branchMark("0") != "" || branchMark("1") != "⎇" {
		t.Fatalf("branchMark: %q %q", branchMark(""), branchMark("1"))
	}
	for _, r := range []rune{0xe000, 0xe0a0, 0xf8ff, 0x2387} {
		if RuneWidth(r) != 1 {
			t.Errorf("RuneWidth(%U) = %d", r, RuneWidth(r))
		}
	}
	defer func() { BranchMark = branchMark("") }()
	BranchMark = branchMark("1")
	got := plain(Render(sample(ExpandedWidth)))
	if got[5] != "   │   ⎇ sidebar-v2                     " {
		t.Errorf("ascii line 5 = %q", got[5])
	}
}

// Zero counts are hidden; the window count always shows.
func TestSummaryHidesZeroCounts(t *testing.T) {
	v := View{Width: ExpandedWidth, Height: 10, Pinned: true, Session: "s",
		Rows: []Row{{ID: "@1", Index: 1, Name: "a"}}}
	got := plain(Render(v))[0]
	if !strings.Contains(got, "≡1") || strings.ContainsAny(got, "●◐✓○✕") {
		t.Errorf("summary %q: want only ≡1", got)
	}
}

// With keyboard focus the footer shows key hints instead of the session,
// keeps "esc" when it has to drop hints, and switches set for search and edit.
func TestKeyHintsFooter(t *testing.T) {
	v := sample(ExpandedWidth)
	v.Cursor = &Cursor{}
	last := func(v View) string { p := plain(Render(v)); return p[len(p)-1] }
	if got := last(v); !strings.Contains(got, "j/k move") || !strings.Contains(got, "esc back") || strings.Contains(got, v.Session+" ") && strings.HasPrefix(got, " "+v.Session) {
		t.Errorf("focused footer %q", got)
	}
	v.Search = &Search{}
	if got := last(v); !strings.Contains(got, "esc clear") {
		t.Errorf("search footer %q", got)
	}
	v.Search, v.Edit = nil, &Edit{}
	if got := last(v); !strings.Contains(got, "⏎ save") || !strings.Contains(got, "esc cancel") {
		t.Errorf("edit footer %q", got)
	}
	v.Edit = nil
	v.Width = CollapsedWidth
	v.Collapsed = true
	if got := last(v); !strings.Contains(got, "esc back") {
		t.Errorf("narrow footer %q lost esc", got)
	}
	for _, l := range plain(Render(v)) {
		if Width(l) != v.Width {
			t.Fatalf("line width %d != %d: %q", Width(l), v.Width, l)
		}
	}
}
