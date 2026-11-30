package ui

import "testing"

// The OSC 11 reply (BEL or ST, split across reads) becomes Bg; a colour
// scheme report (DSR 997) becomes Theme; keys around them still parse.
func TestParseBgReply(t *testing.T) {
	evs, rest := Parse([]byte("a\x1b]11;rgb:1e1e/1e1e/2e2e\x1b\\b"))
	if len(rest) != 0 || len(evs) != 3 || evs[0].Key.Rune != 'a' || evs[1].Bg != "1e1e2e" || evs[2].Key.Rune != 'b' {
		t.Fatalf("ST: %+v rest %q", evs, rest)
	}
	evs, rest = Parse([]byte("\x1b]11;rgb:ff/80/0\x07"))
	if len(evs) != 1 || evs[0].Bg != "ff8000" {
		t.Errorf("BEL, short channels: %+v", evs)
	}
	evs, rest = Parse([]byte("\x1b]11;rgb:1e1e/1e"))
	if len(evs) != 0 || string(rest) != "\x1b]11;rgb:1e1e/1e" {
		t.Fatalf("partial: %+v rest %q", evs, rest)
	}
	evs, rest = Parse(append(rest, []byte("1e/2e2e\x1b\\")...))
	if len(evs) != 1 || evs[0].Bg != "1e1e2e" || len(rest) != 0 {
		t.Errorf("completed: %+v rest %q", evs, rest)
	}
	if evs, _ := Parse([]byte("\x1b]10;rgb:cdcd/d6d6/f4f4\x1b\\")); len(evs) != 0 {
		t.Errorf("another OSC: %+v", evs)
	}
	for _, r := range []string{"\x1b[?997;1n", "\x1b[?997;2n"} {
		if evs, _ := Parse([]byte(r)); len(evs) != 1 || !evs[0].Theme {
			t.Errorf("%q: %+v", r, evs)
		}
	}
}

func TestDarken(t *testing.T) {
	if got := Darken("1e1e2e", SidebarShade); got != "181825" {
		t.Errorf("mocha base: %q, want mantle-ish 181825", got)
	}
	if got := Darken("ffffff", 0.5); got != "808080" {
		t.Errorf("white half: %q", got)
	}
	if Darken("", SidebarShade) != "" || Darken("xyz", SidebarShade) != "" {
		t.Error("bad input")
	}
	v := View{Bg: "181825"}
	if v.baseBg() != "181825" {
		t.Error("Bg not used")
	}
	v.Flash = "done"
	if v.baseBg() != flashDoneBg {
		t.Error("flash lost")
	}
}
