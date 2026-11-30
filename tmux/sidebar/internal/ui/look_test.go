package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/search"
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
		" ≡ 4  ● 1  ◐ 1  ✓ 1  ○ 1          ▤ ⚙ ‹ ",
		"  /  search                             ",
		"                                        ",
		"  1 dotfiles screen unlock              ",
		"   ├   nvim · sidebar                   ",
		"   │   \ue0a0 sidebar-v2                     ",
		"   │                                    ",
		"   ├ ● claude: sidebar search      7m5s ",
		"   │   \ue0a0 sidebar-v2                     ",
		"   │   add a search line to the sidebar ",
		"   │   that filters windows and panes…  ",
		"   │                                    ",
		"   └ ◐ claude: hook tests            2m ",
		"       permission required              ",
		"       run the hook tests               ",
		"                                        ",
		"▎ 2 testing                             ",
		"▎    ✓ claude                           ",
		"▎      \ue0a0 master                         ",
		"       ▷ All 42 tests pass; the flaky   ",
		"         fixture now waits for the soc… ",
		"                                        ",
		" 12 zsh                               ⌁ ",
		"       ~/infra                          ",
		"                                        ",
		" 13 notes                               ",
		"     ○ claude                           ",
		"       waiting for prompt…              ",
		"                                        ",
		"  +  new window                         ",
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
	if p[0] != " ≡ 4  ● 1  ◐ 1  ✓ 1  ○ 1         ▤ ⚙ › │" {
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
		" ● 1  ◐ 1     › ",
		"                ",
		"  1 ◐ dotfiles… ",
		"▎ 2 ✓ testing   ",
		" 12   zsh       ",
		" 13 ○ notes     ",
		"                ",
		"  + new         ",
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
	if l := plain(Render(v))[0]; l != " ● 10  ◐ 12   › " {
		t.Errorf("rail counts %q", l)
	}
}

// Space runs out: nothing is dropped, the list scrolls. ▲ / ▼ say how
// many windows are out of view; the summary, search and footer stay.
func TestScrollNotDegrade(t *testing.T) {
	v := sample(ExpandedWidth)
	v.Height = 16
	g := Layout(v)
	if g.Scroll != 0 || g.MaxScroll != 32-16+0 || g.UpY != -1 || g.DownY != 13 || g.DownN != 3 {
		t.Errorf("top: scroll %d max %d up %d down %d/%d", g.Scroll, g.MaxScroll, g.UpY, g.DownY, g.DownN)
	}
	golden(t, "top", plain(Render(v)), []string{
		" ≡ 4  ● 1  ◐ 1  ✓ 1  ○ 1          ▤ ⚙ ‹ ",
		"  /  search                             ",
		"                                        ",
		"  1 dotfiles screen unlock              ",
		"   ├   nvim · sidebar                   ",
		"   │   \ue0a0 sidebar-v2                     ",
		"   │                                    ",
		"   ├ ● claude: sidebar search      7m5s ",
		"   │   \ue0a0 sidebar-v2                     ",
		"   │   add a search line to the sidebar ",
		"   │   that filters windows and panes…  ",
		"   │                                    ",
		"   └ ◐ claude: hook tests            2m ",
		"    ▼ 3 more                            ",
		" ────────────────────────────────────── ",
	})
	v.Scroll = 13
	golden(t, "middle", plain(Render(v)), []string{
		" ≡ 4  ● 1  ◐ 1  ✓ 1  ○ 1          ▤ ⚙ ‹ ",
		"  /  search                             ",
		"    ▲ 1 more                            ",
		"▎ 2 testing                             ",
		"▎    ✓ claude                           ",
		"▎      \ue0a0 master                         ",
		"       ▷ All 42 tests pass; the flaky   ",
		"         fixture now waits for the soc… ",
		"                                        ",
		" 12 zsh                               ⌁ ",
		"       ~/infra                          ",
		"                                        ",
		" 13 notes                               ",
		"    ▼                                   ",
		" ────────────────────────────────────── ",
	})
	v.Scroll = 999 // clamped to the end: "+" is the last line
	g = Layout(v)
	if g.Scroll != g.MaxScroll || g.DownY != -1 || g.PlusY != 13 || g.UpN != 2 {
		t.Errorf("end: scroll %d up %d/%d plus %d down %d", g.Scroll, g.UpY, g.UpN, g.PlusY, g.DownY)
	}
	// 50 windows on a short pane: nothing is dropped, every one is a stop.
	v = sample(ExpandedWidth)
	v.Height = 12
	for i := 0; i < 50; i++ {
		v.Rows = append(v.Rows, Row{ID: fmt.Sprintf("@%d", 100+i), Index: 20 + i, Name: "w", Panes: []PaneRow{{ID: "%x", Branch: "main"}, {ID: "%y"}}})
	}
	g = Layout(v)
	if n := len(Nav(v)); n != 10+50*3 {
		t.Errorf("nav stops %d", n)
	}
	headers, infos := 0, 0
	for k := range g.Content {
		switch g.cpieces[k].kind {
		case pieceHeader:
			headers++
		case pieceInfo:
			infos++
		}
	}
	if headers != 54 || infos < 50 {
		t.Errorf("content: %d headers %d info lines", headers, infos)
	}
	// The rail scrolls too, with bare arrows.
	r := sample(CollapsedWidth)
	r.Height = 8
	r.Scroll = 2
	golden(t, "rail", plain(Render(r)), []string{
		" ● 1  ◐ 1     › ",
		"    ▲           ",
		" 12   zsh       ",
		" 13 ○ notes     ",
		"                ",
		"  + new         ",
	})
}

// Compact is one line per window and pane item, only when asked for.
func TestCompact(t *testing.T) {
	v := sample(ExpandedWidth)
	v.Compact = true
	golden(t, "compact", plain(Render(v)), []string{
		" ≡ 4  ● 1  ◐ 1  ✓ 1  ○ 1          ▤ ⚙ ‹ ",
		"  /  search                             ",
		"  1 dotfiles screen unlock              ",
		"   ├   nvim · sidebar                   ",
		"   ├ ● claude: sidebar search      7m5s ",
		"   └ ◐ claude: hook tests            2m ",
		"▎ 2 testing                             ",
		"▎    ✓ claude                           ",
		" 12 zsh                               ⌁ ",
		" 13 notes                               ",
		"     ○ claude                           ",
		"  +  new window                         ",
		"                                        ",
	})
	if Width(CompactGlyph) != 1 {
		t.Errorf("compact glyph is %d cells", Width(CompactGlyph))
	}
	g := Layout(v)
	if h := g.Hit(g.CompactX, 0); h.Kind != HitCompact {
		t.Errorf("compact button hit %+v at %d", h, g.CompactX)
	}
	if h := g.Hit(g.ButtonX, 0); h.Kind != HitButton {
		t.Errorf("collapse button hit %+v", h)
	}
}

// Scrolloff: the line shown with two lines of context, moving as little
// as possible, never past either end.
func TestScrollToShow(t *testing.T) {
	v := sample(ExpandedWidth)
	v.Height = 16 // 14 list lines, 32 content lines
	g := Layout(v)
	y := g.ContentY(RowHit(2)) // " 12  zsh" at content 20
	if y != 20 {
		t.Fatalf("content y %d", y)
	}
	sc := g.ScrollToShow(y, 2)
	v.Scroll = sc
	g2 := Layout(v)
	at := -1
	for _, l := range g2.Lines {
		if l.Start && l.Hit == RowHit(2) {
			at = l.Y
		}
	}
	// Two context lines and the ▼ line below it.
	if at != g2.ListTop+g2.ListH-1-1-2 {
		t.Errorf("scroll %d puts it at %d (list %d+%d)", sc, at, g2.ListTop, g2.ListH)
	}
	// Already in view: no move.
	if got := g2.ScrollToShow(g2.ContentY(RowHit(2)), 2); got != sc {
		t.Errorf("in view moved %d -> %d", sc, got)
	}
	// Back to the top: 0, not past it.
	if got := g2.ScrollToShow(1, 2); got != 0 {
		t.Errorf("top %d", got)
	}
	if got := g2.ScrollToShow(len(g2.Content)+5, 2); got != g2.MaxScroll {
		t.Errorf("end %d max %d", got, g2.MaxScroll)
	}
	if g2.Page() != 10 {
		t.Errorf("page %d", g2.Page())
	}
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
		if l := plain(Render(v))[4]; string([]rune(l)[4]) != c.glyph {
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
		in := y >= 7 && y <= 10 // the running Claude's item block, not the spacers
		if got := strings.Contains(lines[y], surface0); got != in {
			t.Errorf("cursor fill on line %d = %v: %q", y, got, StripANSI(lines[y]))
		}
	}
	v.Cursor = &Cursor{Row: 1, Pane: -1} // a window: its whole block
	lines = Render(v)
	for y := 16; y <= 20; y++ {
		if !strings.Contains(lines[y], surface0) {
			t.Errorf("window cursor misses line %d: %q", y, StripANSI(lines[y]))
		}
	}
	if strings.Contains(lines[21], surface0) || strings.Contains(lines[15], surface0) {
		t.Error("window cursor spills over the blank lines")
	}
	v.Cursor = &Cursor{Row: 0, Pane: -1} // its spacers are the window's
	lines = Render(v)
	for _, y := range []int{6, 11} {
		if !strings.Contains(lines[y], surface0) {
			t.Errorf("window cursor misses spacer %d: %q", y, StripANSI(lines[y]))
		}
	}
}

func TestSearchFilters(t *testing.T) {
	v := sample(ExpandedWidth)
	v.Search = &Search{Query: []rune("hook te")}
	golden(t, "search", plain(Render(v)), []string{
		" ≡ 4  ● 1  ◐ 1  ✓ 1  ○ 1          ▤ ⚙ ‹ ",
		"  /  hook te                            ",
		"                                        ",
		"  1 dotfiles screen unlock              ",
		"   └ ◐ claude: hook tests            2m ",
		"       permission required              ",
		"       run the hook tests               ",
		"                                        ",
	})
	// The window is only context: the pane is the one stop.
	if got := fmt.Sprint(Nav(v)); got != fmt.Sprint([]Hit{PaneHit(0, 2)}) {
		t.Errorf("nav %s", got)
	}
	// A lone pane's branch or folder matches its window and the pane
	// (two stops: the header and the pane's line); all words must.
	v.Search.Query = []rune("master test")
	if got := fmt.Sprint(Nav(v)); got != fmt.Sprint([]Hit{RowHit(1), PaneHit(1, 0)}) {
		t.Errorf("branch match nav %s", got)
	}
	v.Search.Query = []rune("infra")
	if got := fmt.Sprint(Nav(v)); got != fmt.Sprint([]Hit{RowHit(2), PaneHit(2, 0)}) {
		t.Errorf("folder match nav %s", got)
	}
	v.Search.Query = []rune("nothing here")
	p := plain(Render(v))
	if len(Nav(v)) != 0 || !strings.Contains(p[3], "no matches") {
		t.Errorf("no match: %q", p[3])
	}
	// An empty query shows everything, without the "+" row.
	v.Search.Query = nil
	if g := Layout(v); g.PlusY != -1 || len(Nav(v)) != 10 {
		t.Errorf("empty query: plus %d nav %v", g.PlusY, Nav(v))
	}
}

func TestNavOrder(t *testing.T) {
	v := sample(ExpandedWidth)
	// A single pane's line is a stop of its own after its window's header.
	want := []Hit{RowHit(0), PaneHit(0, 0), PaneHit(0, 1), PaneHit(0, 2), RowHit(1), PaneHit(1, 0), RowHit(2), PaneHit(2, 0), RowHit(3), PaneHit(3, 0)}
	if got := Nav(v); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("nav %v", got)
	}
	v.Height = 10 // short: the list scrolls, every stop stays
	if got := Nav(v); fmt.Sprint(got) != fmt.Sprint(want) {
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
		1: search, 2: none, 3: RowHit(0), 4: PaneHit(0, 0), 5: PaneHit(0, 0), 6: none, 7: PaneHit(0, 1), 10: PaneHit(0, 1),
		11: none, 12: PaneHit(0, 2), 14: PaneHit(0, 2), 15: none, 16: RowHit(1), 20: PaneHit(1, 0), 21: none,
		22: RowHit(2), 23: PaneHit(2, 0), 25: RowHit(3), 29: plus, 30: none, 33: none,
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
	for y, want := range map[int]Hit{1: none, 2: RowHit(0), 3: RowHit(1), 4: RowHit(2), 5: RowHit(3), 6: none, 7: plus} {
		if got := HitTest(r, 5, y); got != want {
			t.Errorf("rail y=%d got %+v want %+v", y, got, want)
		}
	}
	if got := HitTest(r, 14, 0); got != button {
		t.Errorf("rail button %+v", got)
	}
	// RenderFrame's geometry is the one hit-tested.
	_, g := RenderFrame(v)
	if g.Hit(20, 7) != PaneHit(0, 1) || g.Width != v.Width || g.Height != v.Height {
		t.Errorf("frame geometry %+v", g.Hit(20, 7))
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
	if !strings.Contains(got, "≡ 1") || strings.ContainsAny(got, "●◐✓○✕") {
		t.Errorf("summary %q: want only ≡ 1", got)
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

// A shell pane's name from the local fallback carries the dim ⌁, a model
// name does not.
func TestPaneFallbackMark(t *testing.T) {
	v := sample(ExpandedWidth)
	v.Rows[0].Panes[0].Name, v.Rows[0].Panes[0].Fallback = "dotfiles", true
	v.Rows[0].Panes[1].Fallback = false
	p := plain(Render(v))
	if p[4] != "   ├   dotfiles                       ⌁ " || p[6] != "   │                                    " {
		t.Errorf("fallback pane %q", p[4])
	}
	if strings.Contains(p[7], "⌁") {
		t.Errorf("model pane marked %q", p[7])
	}
}

// The settings menu replaces the search line and the list; its lines are
// hits, the ⚙ button is one.
func TestSettingsMenu(t *testing.T) {
	v := sample(ExpandedWidth)
	v.Settings = &SettingsMenu{Labels: []string{"Auto-name windows", "Width", "Toasts"}, Values: []string{"on", "40", "off"}, Cursor: 1, Hover: -1}
	golden(t, "settings", plain(Render(v)), []string{
		" ≡ 4  ● 1  ◐ 1  ✓ 1  ○ 1          ▤ ⚙ ‹ ",
		"  ⚙  settings                           ",
		"                                        ",
		"   Auto-name windows                 on ",
		"   Width                             40 ",
		"   Toasts                           off ",
		"                                        ",
	})
	p := plain(Render(v))
	if !strings.HasPrefix(p[len(p)-1], " j/k move  ⏎ change  esc close") {
		t.Errorf("hints %q", p[len(p)-1])
	}
	g := Layout(v)
	if h := g.Hit(10, 4); h != (Hit{HitSetting, 1, -1}) {
		t.Errorf("setting hit %+v", h)
	}
	if h := g.Hit(g.SettingsX, 0); h.Kind != HitSettings || Width(SettingsGlyph) != 1 {
		t.Errorf("gear hit %+v width %d", h, Width(SettingsGlyph))
	}
	// A short pane scrolls the menu to the cursor.
	v.Height = 6
	v.Settings.Cursor = 2
	if g := Layout(v); g.Scroll == 0 || g.Lines[len(g.Lines)-1].Hit.Row != 2 {
		t.Errorf("short: scroll %d lines %+v", g.Scroll, g.Lines)
	}
}

// Content search: a word only in a pane's scrollback, command log or
// transcript finds it, ranked by source, with one snippet line under the
// item; the name match is highlighted, not snippeted.
func TestContentSearch(t *testing.T) {
	v := sample(ExpandedWidth)
	v.Search = &Search{Query: []rune("zebra")}
	v.SearchData = &SearchData{Pick: map[string]int{}, Panes: map[string]*search.Pane{
		"%1": {Scrollback: []string{"compiling zebra module token=abcdef1234"}},
		"%3": {Commands: []string{"grep -rn zebra src/"}},
		"%5": {Transcript: []string{"fix the zebra login bug"}},
	}}
	p := plain(Render(v))
	joined := strings.Join(p, "\n")
	for _, want := range []string{"$ grep -rn zebra src/", "› fix the zebra login bug", "≡ compiling zebra module token="} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "abcdef1234") || strings.Contains(joined, "notes") || strings.Contains(joined, "testing") {
		t.Errorf("unredacted or unmatched rows shown:\n%s", joined)
	}
	// Ranking: the command hit (0.6) above the transcript (0.5) above the
	// scrollback (0.4): window 1 (pane %3) before window 12 (pane %5).
	if i, j := strings.Index(joined, "$ grep"), strings.Index(joined, "› fix"); i < 0 || j < 0 || i > j {
		t.Errorf("order:\n%s", joined)
	}
	// Tab picks the next hit of a pane.
	v.SearchData.Panes["%3"].Commands = append(v.SearchData.Panes["%3"].Commands, "zebra deploy")
	v.SearchData.Ver++
	first := strings.Join(plain(Render(v)), "\n")
	v.SearchData.Pick["%3"] = 1
	v.SearchData.Ver++
	second := strings.Join(plain(Render(v)), "\n")
	if first == second {
		t.Error("tab did not change the snippet")
	}
}

// A single-pane window lists its pane's own name, not just what runs in it,
// and a search matches that name.
func TestLonePaneShowsName(t *testing.T) {
	v := sample(ExpandedWidth)
	v.Rows[2].Panes[0].Name = "zsh: terraform plan"
	v.Rows[3].Panes[0].Name = "claude: weekly notes"
	got := strings.Join(plain(Render(v)), "\n")
	for _, want := range []string{"     zsh: terraform plan", "     ○ claude: weekly notes"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	v.Search = &Search{Query: []rune("terraform")}
	if got := strings.Join(plain(Render(v)), "\n"); !strings.Contains(got, "zsh: terraform plan") {
		t.Errorf("search by lone pane name:\n%s", got)
	}
}
