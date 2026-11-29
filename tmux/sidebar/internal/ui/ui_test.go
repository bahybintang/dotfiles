package ui

import (
	"fmt"
	"strings"
	"testing"
)

func sample(width int) View {
	return View{
		Width: width, Height: 16, Session: "base", Hover: -1, DragFrom: -1, DragTo: -1,
		Rows: []Row{
			{ID: "@1", Index: 1, Name: "dotfiles", Branch: "main", Active: true, Dot: DotClaude},
			{ID: "@2", Index: 2, Name: "k9s · prod-eu", Folder: "~/infra", Dot: DotBusy},
			{ID: "@3", Index: 12, Name: "a very long window name indeed", Badge: "attention", Fallback: true, Dot: DotNeedsYou},
			{ID: "@4", Index: 13, Name: "zsh"},
		},
		Attention: 1, Stale: 2, Clock: "09:41",
	}
}

func plain(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = StripANSI(l)
	}
	return out
}

func TestRenderSizes(t *testing.T) {
	for _, w := range []int{CollapsedWidth, ExpandedWidth} {
		for _, pinned := range []bool{false, true} {
			v := sample(w)
			v.Pinned = pinned
			lines := Render(v)
			if len(lines) != v.Height {
				t.Fatalf("w=%d: %d lines", w, len(lines))
			}
			for i, l := range plain(lines) {
				if Width(l) != w {
					t.Errorf("w=%d pinned=%v line %d is %d cells: %q", w, pinned, i, Width(l), l)
				}
			}
		}
	}
}

func TestWidthsPickTheLayout(t *testing.T) {
	if (View{Width: CollapsedWidth}).Expanded() || !(View{Width: ExpandedWidth}).Expanded() {
		t.Fatal("Expanded() does not follow the configured widths")
	}
}

func TestRenderCollapsed(t *testing.T) {
	p := plain(Render(sample(CollapsedWidth)))
	want := []string{
		"                ",
		"▌ 1● dotfiles   ",
		"  2⠋ k9s · prod…",
		" 12● a very lo…!",
		" 13  zsh        ",
		"   + new        ",
	}
	for i, w := range want {
		if p[i] != w {
			t.Errorf("line %d = %q, want %q", i, p[i], w)
		}
	}
	if p[len(p)-2] != " ────────────── " {
		t.Errorf("separator %q", p[len(p)-2])
	}
	// "base ⚠ 2 ! 1 09:41" does not fit in 16: the clock goes first.
	if p[len(p)-1] != " base  ⚠ 2  ! 1 " {
		t.Errorf("footer %q", p[len(p)-1])
	}
}

// The name runs to the last column without a badge, to the one before it
// with one; the fallback marker never shows on the rail.
func TestCollapsedBadgePrecedence(t *testing.T) {
	cases := []struct {
		badge    string
		fallback bool
		want     string
	}{
		{"attention", true, "  2⠋ k9s · pro…!"},
		{"done", true, "  2⠋ k9s · pro…✓"},
		{"attention", false, "  2⠋ k9s · pro…!"},
		{"", true, "  2⠋ k9s · prod…"},
		{"", false, "  2⠋ k9s · prod…"},
	}
	for _, c := range cases {
		v := sample(CollapsedWidth)
		v.Rows[1].Badge, v.Rows[1].Fallback = c.badge, c.fallback
		if l := plain(Render(v))[2]; l != c.want {
			t.Errorf("badge=%q fallback=%v: %q, want %q", c.badge, c.fallback, l, c.want)
		}
	}
	// A short name is padded so the badge stays in the last column.
	v := sample(CollapsedWidth)
	v.Rows[3].Badge = "done"
	if l := plain(Render(v))[4]; l != " 13  zsh       ✓" {
		t.Errorf("short name with badge %q", l)
	}
}

// One position, one glyph per state, in both widths: blank for a shell.
func TestStatusGlyphs(t *testing.T) {
	cases := []struct {
		dot   Dot
		glyph string
		fg    string
	}{
		{DotShell, " ", ""},
		{DotClaude, "●", Lavender},
		{DotNeedsYou, "●", Yellow},
		{DotBusy, "⠙", Peach},
	}
	for _, c := range cases {
		for _, w := range []int{CollapsedWidth, ExpandedWidth} {
			v := sample(w)
			v.Spin = 1
			v.Rows[3].Dot = c.dot
			y := Layout(v).RowY[3]
			l := plain(Render(v))[y]
			if got := string([]rune(l)[3]); got != c.glyph {
				t.Errorf("w=%d dot=%d: column 3 %q, want %q (%q)", w, c.dot, got, c.glyph, l)
			}
		}
		if g, fg := dotGlyph(Row{Dot: c.dot}, 1); g != c.glyph || fg != c.fg {
			t.Errorf("dot=%d: %q %q, want %q %q", c.dot, g, fg, c.glyph, c.fg)
		}
	}
}

// A number of three digits pushes the row instead of being cut.
func TestLongWindowNumber(t *testing.T) {
	for _, w := range []int{CollapsedWidth, ExpandedWidth} {
		v := sample(w)
		v.Rows[3].Index, v.Rows[3].Badge = 104, "done"
		y := Layout(v).RowY[3]
		l := plain(Render(v))[y]
		if !strings.HasPrefix(l, " 104  zsh") || Width(l) != w {
			t.Errorf("w=%d: %q (%d cells)", w, l, Width(l))
		}
	}
	v := sample(CollapsedWidth)
	v.Rows[1].Index = 100
	if l := plain(Render(v))[2]; l != " 100⠋ k9s · pro…" {
		t.Errorf("pushed name %q", l)
	}
}

func TestCollapsedTruncatesWideNames(t *testing.T) {
	v := sample(CollapsedWidth)
	v.Rows[0].Name = "日本語のウィンドウ"
	v.Rows[1].Name = "🚀🚀🚀🚀🚀🚀"
	v.Rows[1].Badge = "done"
	p := plain(Render(v))
	for _, i := range []int{1, 2} {
		if Width(p[i]) != CollapsedWidth || !strings.Contains(p[i], "…") {
			t.Errorf("line %d %q (%d cells)", i, p[i], Width(p[i]))
		}
	}
	if p[1] != "▌ 1● 日本語のウ…" {
		t.Errorf("wide name %q", p[1])
	}
	// A wide character that would straddle the badge column moves out.
	if p[2] != "  2⠋ 🚀🚀🚀🚀… ✓" {
		t.Errorf("wide name with badge %q", p[2])
	}
}

func TestFooterFitting(t *testing.T) {
	cases := []struct {
		w           int
		sess        string
		stale, attn int
		clock, want string
	}{
		{16, "vis", 0, 1, "20:11", " vis  ! 1 20:11 "},
		{16, "base", 0, 0, "20:11", " base     20:11 "},
		{16, "base", 2, 1, "20:11", " base  ⚠ 2  ! 1 "},
		{16, "a-long-session", 0, 1, "20:11", " a-long-se… ! 1 "},
		{16, "a-long-session", 3, 12, "20:11", " a-lo… ⚠ 3 ! 12 "},
		{16, "a-long-session", 13, 12, "20:11", " a-l… ⚠ 13 ! 12 "},
		{31, "base", 2, 1, "09:41", " base          ⚠ 2  ! 1  09:41 "},
	}
	for _, c := range cases {
		v := View{Width: c.w, Session: c.sess, Stale: c.stale, Attention: c.attn, Clock: c.clock}
		got := StripANSI(line(c.w, "", v.footerInfo(c.w)...))
		if Width(got) != c.w {
			t.Errorf("%+v: %d cells %q", c, Width(got), got)
		}
		if strings.TrimRight(got, " ") != strings.TrimRight(c.want, " ") {
			t.Errorf("%+v: got %q want %q", c, got, c.want)
		}
	}
}

// A row takes a second line only for a branch, a folder or the rest of
// its name; no blank lines between rows.
func TestRenderExpanded(t *testing.T) {
	p := plain(Render(sample(ExpandedWidth)))
	want := []string{
		"                               │",
		"▌ 1● dotfiles                  │",
		"▌    on main                   │",
		"  2⠋ k9s · prod-eu             │",
		"     ~/infra                   │",
		// Wrapped at a word boundary; marks right-aligned.
		" 12● a very long window     ⌁ !│",
		"     name indeed               │",
		" 13  zsh                       │",
		"   + new window                │",
		"                               │",
	}
	for i, w := range want {
		if p[i] != w {
			t.Errorf("line %d = %q, want %q", i, p[i], w)
		}
	}
	last := p[len(p)-1]
	if !strings.Contains(last, "base") || !strings.Contains(last, "⚠ 2") || !strings.Contains(last, "! 1") || !strings.Contains(last, "09:41") {
		t.Errorf("footer %q", last)
	}
}

func TestExpandedDetail(t *testing.T) {
	cases := []struct {
		branch, folder string
		lines          int
		want           string
	}{
		{"", "", 1, ""}, // home
		{"feat/x", "", 2, "     on feat/x                 "},
		{"", "/var/log", 2, "     /var/log                  "},
		{"", "~/Documents/Personal/Repositories/knowledge", 2, "     …/Repositories/knowledge  "},
		{"", "~/averyveryveryveryverylongfoldername", 2, "     …eryveryverylongfoldername"},
		{"feature/a-really-long-branch-name", "", 2, "     on feature/a-really-long… "},
	}
	for _, c := range cases {
		v := sample(ExpandedWidth)
		v.Pinned = true
		v.Rows[3].Branch, v.Rows[3].Folder = c.branch, c.folder
		g := Layout(v)
		if g.RowH[3] != c.lines {
			t.Errorf("%+v: %d lines", c, g.RowH[3])
			continue
		}
		p := plain(Render(v))
		if c.lines == 2 && p[g.RowY[3]+1] != c.want+" " {
			t.Errorf("%+v: detail %q, want %q", c, p[g.RowY[3]+1], c.want+" ")
		}
		if g.PlusY != g.RowY[3]+c.lines {
			t.Errorf("%+v: + at %d after row at %d", c, g.PlusY, g.RowY[3])
		}
	}
}

func TestTruncate(t *testing.T) {
	for _, c := range []struct {
		in   string
		w    int
		want string
	}{
		{"payments service", 10, "payments…"},
		{"k9s · prod", 7, "k9s…"},
		{"api-gateway", 5, "api…"},
		{"tmux sidebar", 11, "tmux sideb…"},
		{"src/lib/x", 5, "src…"},
		{"short", 8, "short"},
		{"   x", 3, "…"},
	} {
		if got := Truncate(c.in, c.w); got != c.want {
			t.Errorf("Truncate(%q, %d) = %q, want %q", c.in, c.w, got, c.want)
		}
	}
}

func TestTruncateLeft(t *testing.T) {
	cases := []struct {
		s    string
		w    int
		want string
	}{
		{"~/src", 10, "~/src"},
		{"~/a/b/c/deep", 8, "…/c/deep"},
		{"~/a/b/c/deep", 6, "…/deep"},
		{"~/a/b/c/deep", 4, "…eep"},
		{"/日本語/フォルダ", 10, "…/フォルダ"},
		{"/日本語/フォルダ", 9, "…フォルダ"}, // no room for the "/"
		{"anything", 0, ""},
	}
	for _, c := range cases {
		got := TruncateLeft(c.s, c.w)
		if got != c.want || Width(got) > c.w {
			t.Errorf("TruncateLeft(%q,%d) = %q, want %q", c.s, c.w, got, c.want)
		}
	}
}

func TestWrapName(t *testing.T) {
	cases := []struct {
		s           string
		w1, w2      int
		first, rest string
	}{
		{"dotfiles", 10, 10, "dotfiles", ""},
		{"exactly ten", 11, 10, "exactly ten", ""},
		{"a very long window name that overflows", 22, 25, "a very long window", "name that overflows"},
		{"payments pod debug", 12, 12, "payments pod", "debug"},
		// One word longer than the first line: broken at the cell limit.
		{"supercalifragilistic", 8, 20, "supercal", "ifragilistic"},
		// Still too long for two lines: cut with "…".
		{"one two three four five six seven", 10, 10, "one two", "three fou…"},
		{"averyveryverylongsingleword", 8, 8, "averyver", "yverylo…"},
		// A wide character never straddles the limit.
		{"日本語のウィンドウ名前", 7, 20, "日本語", "のウィンドウ名前"},
		{"build 🚀🚀 release", 7, 12, "build", "🚀🚀 release"},
	}
	for _, c := range cases {
		f, r := WrapName(c.s, c.w1, c.w2)
		if f != c.first || r != c.rest {
			t.Errorf("WrapName(%q,%d,%d) = %q,%q want %q,%q", c.s, c.w1, c.w2, f, r, c.first, c.rest)
		}
		if Width(f) > c.w1 || Width(r) > c.w2 {
			t.Errorf("WrapName(%q) overflows: %q (%d) %q (%d)", c.s, f, Width(f), r, Width(r))
		}
	}
}

func TestExpandedWrapKeepsRightEdge(t *testing.T) {
	for _, name := range []string{
		"a very long window name that overflows into a third line of text",
		"averyveryveryveryveryveryveryveryveryveryveryveryverylongword",
		"日本語のウィンドウ名前がとても長い場合のテストです、もっと長く",
		"🚀 deploy 🚀 pipeline 🚀 for the payments service",
	} {
		for _, pinned := range []bool{false, true} {
			v := sample(ExpandedWidth)
			v.Pinned = pinned
			v.Rows[2].Name = name
			p := plain(Render(v))
			for _, i := range []int{5, 6} {
				if Width(p[i]) != ExpandedWidth {
					t.Errorf("%q pinned=%v line %d is %d cells: %q", name, pinned, i, Width(p[i]), p[i])
				}
			}
			if !strings.Contains(p[6], "…") {
				t.Errorf("%q: second line not cut: %q", name, p[6])
			}
			if !strings.HasSuffix(strings.TrimSuffix(p[5], "│"), "⌁ !") {
				t.Errorf("%q: marks moved: %q", name, p[5])
			}
		}
	}
}

func TestExpandedCrowdedCutsOnOneLine(t *testing.T) {
	v := sample(ExpandedWidth)
	v.Height = 8
	p := plain(Render(v))
	want := []string{
		"▌ 1● dotfiles                  │",
		"  2⠋ k9s · prod-eu             │",
		" 12● a very long window na… ⌁ !│",
		" 13  zsh                       │",
		"   + new window                │",
	}
	for i, w := range want {
		if p[i+1] != w {
			t.Errorf("line %d = %q, want %q", i+1, p[i+1], w)
		}
	}
}

func TestPinnedHasNoEdge(t *testing.T) {
	v := sample(ExpandedWidth)
	v.Pinned = true
	for _, l := range plain(Render(v)) {
		if strings.HasSuffix(l, "│") {
			t.Fatalf("pinned line has overlay edge: %q", l)
		}
	}
}

func TestLayoutRowHeights(t *testing.T) {
	c, e := Layout(sample(CollapsedWidth)), Layout(sample(ExpandedWidth))
	if fmt.Sprint(c.RowY, c.RowH) != "[1 2 3 4] [1 1 1 1]" || c.PlusY != 5 {
		t.Errorf("collapsed %v %v plus %d", c.RowY, c.RowH, c.PlusY)
	}
	if fmt.Sprint(e.RowY, e.RowH) != "[1 3 5 7] [2 2 2 1]" || e.PlusY != 8 {
		t.Errorf("expanded %v %v plus %d", e.RowY, e.RowH, e.PlusY)
	}
	if c.FooterY != 14 || e.FooterY != 14 {
		t.Errorf("footer %d %d", c.FooterY, e.FooterY)
	}
	// Pinned rows are one cell wider: a name that wraps under the overlay
	// edge can fit on one line.
	v := sample(ExpandedWidth)
	v.Rows[3].Name = "exactly twenty-five cells"
	if got := Layout(v).RowH[3]; got != 2 {
		t.Errorf("overlay: %d lines", got)
	}
	v.Pinned = true
	if got := Layout(v).RowH[3]; got != 1 {
		t.Errorf("pinned: %d lines", got)
	}
}

func TestHitTest(t *testing.T) {
	type tc struct {
		y    int
		want Hit
	}
	modes := map[int][]tc{
		CollapsedWidth: {
			{0, Hit{}}, {1, Hit{HitRow, 0}}, {2, Hit{HitRow, 1}}, {3, Hit{HitRow, 2}}, {4, Hit{HitRow, 3}}, {5, Hit{HitPlus, -1}}, {6, Hit{}}, {15, Hit{}},
		},
		// Rows of 2, 2, 2 and 1 lines.
		ExpandedWidth: {
			{0, Hit{}}, {1, Hit{HitRow, 0}}, {2, Hit{HitRow, 0}}, {3, Hit{HitRow, 1}}, {4, Hit{HitRow, 1}}, {6, Hit{HitRow, 2}},
			{7, Hit{HitRow, 3}}, {8, Hit{HitPlus, -1}}, {9, Hit{}}, {15, Hit{}},
		},
	}
	for w, cases := range modes {
		v := sample(w)
		for _, c := range cases {
			for _, x := range []int{0, w / 2, w - 1} {
				if got := HitTest(v, x, c.y); got != c.want {
					t.Errorf("w=%d x=%d y=%d got %+v want %+v", w, x, c.y, got, c.want)
				}
			}
		}
	}
	// A one-line row between two-line ones.
	v := sample(ExpandedWidth)
	v.Rows[1].Folder = ""
	for y, want := range map[int]Hit{2: {HitRow, 0}, 3: {HitRow, 1}, 4: {HitRow, 2}, 5: {HitRow, 2}, 6: {HitRow, 3}, 7: {HitPlus, -1}} {
		if got := HitTest(v, 5, y); got != want {
			t.Errorf("mixed y=%d got %+v want %+v", y, got, want)
		}
	}
}

func TestHitTestCrowded(t *testing.T) {
	v := sample(ExpandedWidth)
	v.Height = 9 // footer at 7: 5 lines for 7 lines of rows: one line each
	g := Layout(v)
	if fmt.Sprint(g.RowY, g.RowH) != "[1 2 3 4] [1 1 1 1]" || g.PlusY != 5 {
		t.Fatalf("geometry %+v", g)
	}
	if got := HitTest(v, 3, 2); got != (Hit{HitRow, 1}) {
		t.Errorf("got %+v", got)
	}
	v.Height = 11 // footer at 9: 7 lines for 2+2+2+1, and "+"
	if g := Layout(v); fmt.Sprint(g.RowH) != "[2 2 2 1]" || g.PlusY != 8 {
		t.Fatalf("exact geometry %+v", g)
	}
	v.Height = 10 // one line short: back to one line each
	if g := Layout(v); fmt.Sprint(g.RowH) != "[1 1 1 1]" {
		t.Fatalf("one short geometry %+v", g)
	}
	v.Height = 5 // footer at 3: rows 0 and 1, no "+"
	g = Layout(v)
	if fmt.Sprint(g.RowY) != "[1 2]" || g.PlusY != -1 {
		t.Fatalf("cut geometry %+v", g)
	}
	if got := HitTest(v, 3, 3); got != (Hit{}) {
		t.Errorf("footer hit %+v", got)
	}
}

func TestEditRendersCursor(t *testing.T) {
	for _, w := range []int{CollapsedWidth, ExpandedWidth} {
		v := sample(w)
		v.Edit = &Edit{Row: 1, Text: []rune("abc"), Cursor: 1}
		p := plain(Render(v))
		y := Layout(v).RowY[1]
		if !strings.Contains(p[y], "abc") || Width(p[y]) != w {
			t.Errorf("w=%d edit row %q", w, p[y])
		}
		// A long name scrolls so the cursor stays on screen.
		v.Edit = &Edit{Row: 1, Text: []rune("a rather long new window name"), Cursor: 29}
		p = plain(Render(v))
		if !strings.Contains(p[y], "name") || Width(p[y]) != w {
			t.Errorf("w=%d scrolled edit row %q", w, p[y])
		}
	}
}

func TestSanitizeStripsEscapes(t *testing.T) {
	v := sample(ExpandedWidth)
	v.Rows[0].Name = "evil\x1b[2Jname"
	p := plain(Render(v))
	if strings.Contains(p[1], "\x1b") || !strings.Contains(p[1], "evil[2Jname") {
		t.Errorf("row %q", p[1])
	}
}

func TestParseMouse(t *testing.T) {
	evs, rest := Parse([]byte("\x1b[<35;3;5M\x1b[<0;2;4M\x1b[<0;2;4m\x1b[<2;1;1M\x1b[<64;1;1M\x1b[<1"))
	if string(rest) != "\x1b[<1" {
		t.Fatalf("rest %q", rest)
	}
	if len(evs) != 5 {
		t.Fatalf("%d events", len(evs))
	}
	m := evs[0].Mouse
	if !m.Motion || m.X != 2 || m.Y != 4 || m.Button != ButtonNone {
		t.Errorf("motion %+v", m)
	}
	if m := evs[1].Mouse; !m.Press || m.Button != ButtonLeft || m.X != 1 || m.Y != 3 {
		t.Errorf("press %+v", m)
	}
	if m := evs[2].Mouse; m.Press || m.Button != ButtonLeft {
		t.Errorf("release %+v", m)
	}
	if m := evs[3].Mouse; m.Button != ButtonRight {
		t.Errorf("right %+v", m)
	}
	if m := evs[4].Mouse; m.Wheel != -1 {
		t.Errorf("wheel %+v", m)
	}
}

func TestParseKeys(t *testing.T) {
	evs, _ := Parse([]byte("aé\r\x7f\x1b[D\x15\x1b"))
	var names []string
	for _, e := range evs {
		if e.Key.Name != "" {
			names = append(names, e.Key.Name)
		} else {
			names = append(names, string(e.Key.Rune))
		}
	}
	if got := strings.Join(names, ","); got != "a,é,enter,backspace,left,ctrl-u,esc" {
		t.Errorf("got %s", got)
	}
}

func TestParseSplitUTF8(t *testing.T) {
	b := []byte("é")
	evs, rest := Parse(b[:1])
	if len(evs) != 0 || len(rest) != 1 {
		t.Fatalf("evs %d rest %q", len(evs), rest)
	}
	evs, _ = Parse(append(rest, b[1:]...))
	if len(evs) != 1 || evs[0].Key.Rune != 'é' {
		t.Fatal("not reassembled")
	}
}

// Every line is exactly the pane width, whatever the names, numbers,
// marks and details, in every mode and with the rows crowded or not.
func TestRenderWidthsStress(t *testing.T) {
	rows := []Row{
		{Index: 7, Name: "🚀🚀🚀🚀🚀🚀🚀🚀🚀🚀🚀🚀🚀🚀", Badge: "done", Fallback: true, Dot: DotBusy, Folder: "~/日本語/フォルダ/とても/長い/パス"},
		{Index: 123, Name: "日本語のウィンドウ名前がとても長い", Badge: "attention", Dot: DotNeedsYou, Branch: "🚀-release/日本"},
		{Index: 42, Name: "x", Active: true, Fallback: true, Dot: DotClaude},
	}
	for _, w := range []int{CollapsedWidth, ExpandedWidth} {
		for _, pinned := range []bool{false, true} {
			for _, h := range []int{4, 7, 16} {
				v := View{Width: w, Height: h, Rows: rows, Session: "s", Hover: 1, DragFrom: -1, DragTo: -1, Pinned: pinned}
				for i, l := range plain(Render(v)) {
					if Width(l) != w {
						t.Errorf("w=%d pinned=%v h=%d line %d is %d cells: %q", w, pinned, h, i, Width(l), l)
					}
				}
			}
		}
	}
}
