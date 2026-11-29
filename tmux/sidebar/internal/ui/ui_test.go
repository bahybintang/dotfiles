package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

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

func TestEditRendersCursor(t *testing.T) {
	for _, w := range []int{CollapsedWidth, ExpandedWidth} {
		v := sample(w)
		v.Edit = &Edit{Row: 1, Pane: -1, Text: []rune("abc"), Cursor: 1}
		p := plain(Render(v))
		y := Layout(v).RowY(1)
		if !strings.Contains(p[y], "abc") || Width(p[y]) != w {
			t.Errorf("w=%d edit row %q", w, p[y])
		}
		// A long name scrolls so the cursor stays on screen.
		v.Edit = &Edit{Row: 1, Pane: -1, Text: []rune("a rather long new window name"), Cursor: 29}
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
	y := Layout(v).RowY(0)
	if strings.Contains(p[y], "\x1b") || !strings.Contains(p[y], "evil[2Jname") {
		t.Errorf("row %q", p[y])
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
		{Index: 7, Name: "🚀🚀🚀🚀🚀🚀🚀🚀🚀🚀🚀🚀🚀🚀", Fallback: true, Status: StatusBusy, Panes: []PaneRow{
			{ID: "%9", Label: "日本語のコマンド名前がとても長い", Status: StatusBusy, Claude: true, Folder: "~/日本語/フォルダ/とても/長い/パス", Started: 1, Prompt: "🚀 日本語 prompt text that goes on and on and on past two lines of the sidebar width surely"},
		}},
		{Index: 123, Name: "日本語のウィンドウ名前がとても長い", Status: StatusError, Panes: []PaneRow{{ID: "%8", Status: StatusError, Claude: true, Reason: "日本語のエラー理由がとても長い場合のテスト", Branch: "🚀-release/日本"}}},
		{Index: 42, Name: "x", Active: true, Fallback: true, Status: StatusWait, Panes: []PaneRow{
			{ID: "%1", Name: "🚀🚀🚀🚀🚀🚀🚀🚀🚀🚀🚀🚀🚀🚀", Status: StatusWait, Active: true, Claude: true, Reason: "permission_prompt", Started: 1},
			{ID: "%2", Name: "日本語のウィンドウ名前がとても長い", Status: StatusDone, Response: true, Prompt: "日本語の返事がとても長い場合のテストです、もっと長く"},
			{ID: "%3", Name: "", Status: StatusIdle, Claude: true},
		}},
		{Index: 1000, Name: "four digits", Panes: []PaneRow{{ID: "%4"}}},
	}
	// Every width a border drag can pass through, 16..80.
	for w := CollapsedWidth; w <= 80; w++ {
		for _, pinned := range []bool{false, true} {
			for _, h := range []int{3, 4, 7, 16, 40} {
				for _, extra := range []func(*View){
					func(*View) {},
					func(v *View) { v.Cursor = &Cursor{Row: 2, Pane: 1} },
					func(v *View) { v.Search = &Search{Query: []rune("日本 🚀")} },
					func(v *View) { v.Edit = &Edit{Row: 2, Pane: 0, Text: []rune("新しい名前 long name"), Cursor: 3} },
					func(v *View) { v.Hover, v.HoverPane = 2, 2 },
					func(v *View) { v.Compact, v.Scroll = true, 3 },
					func(v *View) {
						v.Settings = &SettingsMenu{Labels: []string{"Desktop banner when unfocused", "日本語の設定"}, Values: []string{"claude → local", "on"}, Hover: -1}
					},
				} {
					v := View{Width: w, Height: h, Rows: rows, Session: "s", Hover: 1, HoverPane: -1, DragFrom: -1, DragTo: -1, Pinned: pinned, Now: time.Unix(5000, 0)}
					extra(&v)
					for i, l := range plain(Render(v)) {
						if Width(l) != w {
							t.Errorf("w=%d pinned=%v h=%d line %d is %d cells: %q", w, pinned, h, i, Width(l), l)
						}
					}
				}
			}
		}
	}
}

func TestParsePageKeys(t *testing.T) {
	evs, _ := Parse([]byte("\x1b[5~\x1b[6~\x04\x15\x06\x02\x1b[<64;3;4M\x1b[<65;3;4M"))
	var got []string
	for _, e := range evs {
		if e.Key != nil {
			got = append(got, e.Key.Name)
		} else {
			got = append(got, fmt.Sprintf("wheel%d", e.Mouse.Wheel))
		}
	}
	if fmt.Sprint(got) != "[pgup pgdn ctrl-d ctrl-u ctrl-f ctrl-b wheel-1 wheel1]" {
		t.Errorf("%v", got)
	}
}
