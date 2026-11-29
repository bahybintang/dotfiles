package ui

import (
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
	for _, w := range []int{3, 24} {
		v := sample(w)
		lines := Render(v)
		if len(lines) != v.Height {
			t.Fatalf("w=%d: %d lines", w, len(lines))
		}
		for i, l := range plain(lines) {
			if Width(l) != w {
				t.Errorf("w=%d line %d is %d cells: %q", w, i, Width(l), l)
			}
		}
	}
}

func TestRenderCollapsed(t *testing.T) {
	p := plain(Render(sample(3)))
	if p[1] != "● 1" {
		t.Errorf("active row %q", p[1])
	}
	if !strings.HasPrefix(p[3], "⠋") || !strings.HasSuffix(p[3], " 2") {
		t.Errorf("busy row %q", p[3])
	}
	if p[5] != "!12" {
		t.Errorf("badge row %q", p[5])
	}
	if p[6] != "  ⌁" {
		t.Errorf("fallback marker line %q", p[6])
	}
	if p[2] != "   " || p[4] != "   " {
		t.Errorf("non-fallback second lines %q %q", p[2], p[4])
	}
	foot := strings.Join(p[len(p)-4:], "|")
	if foot != "───| ⚠ |!1 | b " {
		t.Errorf("footer %q", foot)
	}
}

func TestRenderExpanded(t *testing.T) {
	p := plain(Render(sample(24)))
	if !strings.HasPrefix(p[1], "▌  1 ● dotfiles") || !strings.HasSuffix(p[1], "│") {
		t.Errorf("row 1 %q", p[1])
	}
	if !strings.Contains(p[2], " main") {
		t.Errorf("detail %q", p[2])
	}
	if !strings.Contains(p[5], "…") || !strings.Contains(p[5], "⌁") || !strings.Contains(p[5], "!") {
		t.Errorf("truncated fallback row %q", p[5])
	}
	last := p[len(p)-1]
	if !strings.Contains(last, "base") || !strings.Contains(last, "⚠ 2") || !strings.Contains(last, "! 1") || !strings.Contains(last, "09:41") {
		t.Errorf("footer %q", last)
	}
}

func TestPinnedHasNoEdge(t *testing.T) {
	v := sample(24)
	v.Pinned = true
	for _, l := range plain(Render(v)) {
		if strings.HasSuffix(l, "│") {
			t.Fatalf("pinned line has overlay edge: %q", l)
		}
	}
}

func TestRowsKeepTheirLinesWhenExpanding(t *testing.T) {
	a, b := Layout(sample(3)), Layout(sample(24))
	if len(a.RowY) != len(b.RowY) || a.PlusY != b.PlusY {
		t.Fatal("geometry differs")
	}
	for i := range a.RowY {
		if a.RowY[i] != b.RowY[i] {
			t.Fatal("row moved")
		}
	}
}

func TestHitTest(t *testing.T) {
	v := sample(24)
	cases := []struct {
		y    int
		want Hit
	}{
		{0, Hit{}}, {1, Hit{HitRow, 0}}, {2, Hit{HitRow, 0}}, {3, Hit{HitRow, 1}}, {6, Hit{HitRow, 2}}, {7, Hit{HitPlus, -1}}, {15, Hit{}},
	}
	for _, c := range cases {
		if got := HitTest(v, 1, c.y); got != c.want {
			t.Errorf("y=%d got %+v want %+v", c.y, got, c.want)
		}
	}
}

func TestCompactWhenCrowded(t *testing.T) {
	v := sample(24)
	v.Height = 8
	g := Layout(v)
	if g.RowH != 1 {
		t.Fatalf("RowH %d", g.RowH)
	}
}

func TestEditRendersCursor(t *testing.T) {
	v := sample(24)
	v.Edit = &Edit{Row: 1, Text: []rune("abc"), Cursor: 1}
	p := plain(Render(v))
	if !strings.Contains(p[3], "abc") {
		t.Errorf("edit row %q", p[3])
	}
}

func TestSanitizeStripsEscapes(t *testing.T) {
	v := sample(24)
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
