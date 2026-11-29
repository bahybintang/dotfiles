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
			{ID: "@1", Index: 1, Name: "dotfiles", Detail: " main", Active: true, Dot: DotClaude},
			{ID: "@2", Index: 2, Name: "k9s · prod-eu", Detail: "infra", Dot: DotBusy},
			{ID: "@3", Index: 12, Name: "a very long window name indeed", Badge: "attention", Fallback: true, Dot: DotNeedsYou},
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
		"▌1 ● dotfiles   ",
		" 2 ⠋ k9s · pr…  ",
		"12 ● a very l… !",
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

func TestCollapsedBadgePrecedence(t *testing.T) {
	cases := []struct {
		badge    string
		fallback bool
		want     string
	}{
		{"attention", true, "!"},
		{"done", true, "✓"},
		{"attention", false, "!"},
		{"", true, "⌁"},
		{"", false, " "},
	}
	for _, c := range cases {
		v := sample(CollapsedWidth)
		v.Rows[1].Badge, v.Rows[1].Fallback = c.badge, c.fallback
		l := plain(Render(v))[2]
		if !strings.HasSuffix(l, " "+c.want) || Width(l) != CollapsedWidth {
			t.Errorf("badge=%q fallback=%v: %q, want mark %q", c.badge, c.fallback, l, c.want)
		}
	}
}

func TestCollapsedTruncatesWideNames(t *testing.T) {
	v := sample(CollapsedWidth)
	v.Rows[0].Name = "日本語のウィンドウ"
	v.Rows[1].Name = "🚀🚀🚀🚀🚀🚀"
	p := plain(Render(v))
	for _, i := range []int{1, 2} {
		if Width(p[i]) != CollapsedWidth || !strings.Contains(p[i], "…") {
			t.Errorf("line %d %q (%d cells)", i, p[i], Width(p[i]))
		}
	}
	if p[1] != "▌1 ● 日本語の…  " {
		t.Errorf("wide name %q", p[1])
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

func TestRenderExpanded(t *testing.T) {
	p := plain(Render(sample(ExpandedWidth)))
	want := map[int]string{
		1: "▌1 ● dotfiles                  │",
		2: "▌    \ue0a0 main                    │",
		3: " 2 ⠋ k9s · prod-eu             │",
		4: "     infra                     │",
		// Wrapped at a word boundary; marks right-aligned.
		5: "12 ● a very long window     ⌁ !│",
		6: "     name indeed               │",
		7: "   + new window                │",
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
	if !strings.HasPrefix(p[3], "12 ● a very long window na…") {
		t.Errorf("crowded row %q", p[3])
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
	if c.RowH != 1 || e.RowH != 2 {
		t.Fatalf("RowH collapsed %d expanded %d", c.RowH, e.RowH)
	}
	if fmt.Sprint(c.RowY) != "[1 2 3]" || c.PlusY != 4 {
		t.Errorf("collapsed %v plus %d", c.RowY, c.PlusY)
	}
	if fmt.Sprint(e.RowY) != "[1 3 5]" || e.PlusY != 7 {
		t.Errorf("expanded %v plus %d", e.RowY, e.PlusY)
	}
	if c.FooterY != 14 || e.FooterY != 14 {
		t.Errorf("footer %d %d", c.FooterY, e.FooterY)
	}
}

func TestHitTest(t *testing.T) {
	type tc struct {
		y    int
		want Hit
	}
	modes := map[int][]tc{
		CollapsedWidth: {
			{0, Hit{}}, {1, Hit{HitRow, 0}}, {2, Hit{HitRow, 1}}, {3, Hit{HitRow, 2}}, {4, Hit{HitPlus, -1}}, {5, Hit{}}, {15, Hit{}},
		},
		ExpandedWidth: {
			{0, Hit{}}, {1, Hit{HitRow, 0}}, {2, Hit{HitRow, 0}}, {3, Hit{HitRow, 1}}, {4, Hit{HitRow, 1}}, {6, Hit{HitRow, 2}}, {7, Hit{HitPlus, -1}}, {8, Hit{}}, {15, Hit{}},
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
}

func TestHitTestCrowded(t *testing.T) {
	v := sample(ExpandedWidth)
	v.Height = 8 // footer at 6: 4 lines for 3 rows and "+", one line each
	g := Layout(v)
	if g.RowH != 1 || fmt.Sprint(g.RowY) != "[1 2 3]" || g.PlusY != 4 {
		t.Fatalf("geometry %+v", g)
	}
	if got := HitTest(v, 3, 2); got != (Hit{HitRow, 1}) {
		t.Errorf("got %+v", got)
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
