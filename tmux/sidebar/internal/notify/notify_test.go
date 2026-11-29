package notify

import (
	"strings"
	"testing"
)

func clients() []Client {
	return ParseClients([]string{
		"/dev/ttys1\t0\tattached,focused,UTF-8\t@1\t/dev/ttys1\txterm-ghostty",
		"/dev/ttys2\t0\tattached,UTF-8\t@2\t/dev/ttys2\txterm-256color",
		"client-9\t1\tattached,control-mode,focused\t@2\t\t",
	})
}

func TestClients(t *testing.T) {
	cs := clients()
	if len(cs) != 2 {
		t.Fatalf("control client not skipped: %+v", cs)
	}
	if !Watched(cs, "@1") || Watched(cs, "@2") || !AnyFocused(cs) {
		t.Fatal("focus/watched wrong")
	}
	toasts := ToastCmds(cs, "@2", "✓ work · #x finished")
	if len(toasts) != 1 || !strings.Contains(toasts[0], "-c '/dev/ttys1'") || !strings.Contains(toasts[0], "##x") {
		t.Fatalf("toasts: %v", toasts)
	}
	if Banner(cs, "t", "b") != 0 {
		t.Fatal("banner while focused")
	}
}

func TestOSC(t *testing.T) {
	g := string(OSC("xterm-ghostty", "Claude; x", "done\x1b]0;evil\x07"))
	if g != "\x1b]777;notify;Claude, x;done ]0;evil \x07" && g != "\x1b]777;notify;Claude, x;done ]0;evil\x07" {
		t.Fatalf("ghostty: %q", g)
	}
	if strings.Count(g, "\x1b") != 1 || strings.Count(g, "\x07") != 1 {
		t.Fatalf("control chars leaked: %q", g)
	}
	if o := string(OSC("xterm-256color", "T", "B")); o != "\x1b]9;T: B\x07" {
		t.Fatalf("osc9: %q", o)
	}
}
