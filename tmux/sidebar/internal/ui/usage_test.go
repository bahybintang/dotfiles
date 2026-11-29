package ui

import (
	"strings"
	"testing"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/usage"
)

func fixtureAccounts(t *testing.T) []usage.Account {
	a, err := usage.Parse([]byte(`{"accounts": [
	 {"number": 1, "email": "someone@example.com", "active": true, "usageStatus": "ok",
	  "usage": {"fiveHour": {"pct": 19, "countdown": "3h 34m"}, "sevenDay": {"pct": 12, "countdown": "5d 13h"},
	            "spend": {"pct": 92.94}}},
	 {"number": 2, "email": "other@example.com", "active": false, "usageStatus": "relogin_required", "usage": null}]}`))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// Golden: SPEC §0 spacing, one space between a glyph and what it labels,
// two between items; the dead account aligned with the active row.
func TestUsageLineGolden(t *testing.T) {
	a := fixtureAccounts(t)
	for _, c := range []struct {
		w    int
		want []string
	}{
		{60, []string{
			" ● 1  5h ▰▱▱▱ 19%  7d ▱▱▱▱ 12%  $ 93%  3h34m",
			"   2  re-login",
		}},
		{40, []string{
			" ● 1  5h ▰▱▱▱ 19%  7d ▱▱▱▱ 12%  $ 93%",
			"   2  re-login",
		}},
		{28, []string{
			" ● 1  5h 19%  7d 12%  $ 93%",
			"   2  re-login",
		}},
	} {
		for i, acct := range a {
			if got := StripANSI(line(c.w, "", UsageLine(acct, c.w)...)); got != pad(c.want[i], c.w) {
				t.Errorf("w%d account %d:\n got %q\nwant %q", c.w, acct.Number, got, pad(c.want[i], c.w))
			}
		}
	}
}

// Every width 16..80: each line exactly the width; expanded one line per
// account above the separator, the rail the active 5h only; no email.
func TestUsageBlockWidths(t *testing.T) {
	a := fixtureAccounts(t)
	for w := 16; w <= 80; w++ {
		v := View{Width: w, Height: 30, Pinned: true, Usage: a, Session: "base"}
		lines := Render(v)
		for i, l := range lines {
			s := StripANSI(l)
			if Width(s) != w {
				t.Fatalf("w%d line %d width %d: %q", w, i, Width(s), s)
			}
			if strings.Contains(s, "@") || strings.Contains(s, "example") {
				t.Fatalf("w%d: email shown: %q", w, s)
			}
		}
		sep := StripANSI(lines[len(lines)-2])
		if !strings.Contains(sep, "──") {
			t.Fatalf("w%d: no separator above the footer: %q", w, sep)
		}
		above := []string{StripANSI(lines[len(lines)-4]), StripANSI(lines[len(lines)-3])}
		if v.Expanded() {
			if !strings.HasPrefix(above[0], " ● 1  5h") || !strings.HasPrefix(above[1], "   2  re-login") {
				t.Errorf("w%d expanded block %q", w, above)
			}
		} else if !strings.HasPrefix(above[1], " 5h ▰▱▱▱ 19%") || strings.Contains(above[0], "re-login") {
			t.Errorf("w%d rail block %q", w, above)
		}
	}
	// Hidden: no data, or too short a pane.
	if l := Render(View{Width: 40, Height: 30, Pinned: true, Session: "base"}); strings.Contains(StripANSI(l[27]), "5h") {
		t.Error("block without data")
	}
	if v := (View{Width: 40, Height: 9, Pinned: true, Usage: a}); len(v.usageLines()) != 0 {
		t.Error("block on a short pane")
	}
}

func TestUsageLevels(t *testing.T) {
	for _, c := range []struct {
		p    float64
		want string
	}{{0, Green}, {59.4, Green}, {60, Yellow}, {84.9, Yellow}, {85, Red}, {120, Red}} {
		if level(c.p) != c.want {
			t.Errorf("%v: %s", c.p, level(c.p))
		}
	}
	// Ahead of pace: a peach ↑ after the 7d percent.
	acct := usage.Account{Number: 1, Seven: &usage.Window{Pct: 40, Ahead: true}}
	if got := StripANSI(line(40, "", UsageLine(acct, 40)...)); !strings.Contains(got, "7d ▰▰▱▱ 40% ↑") {
		t.Errorf("ahead: %q", got)
	}
}
