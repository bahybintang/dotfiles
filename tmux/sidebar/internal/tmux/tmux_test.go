package tmux

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestResolveSocket(t *testing.T) {
	cases := []struct {
		tmux, override string
		unsetOverride  bool
		want           string
		ok             bool
	}{
		{tmux: "/s/main,1,0", unsetOverride: true, want: "/s/main", ok: true},
		{tmux: "/s/main,1,0", override: "/s/test", want: "/s/test", ok: true},
		{tmux: "/s/main,1,0", override: "", ok: false}, // set but empty: refuse, never fall back
		{tmux: "", unsetOverride: true, ok: false},
		{tmux: ",1,0", unsetOverride: true, ok: false},
	}
	for _, c := range cases {
		t.Setenv("TMUX", c.tmux)
		t.Setenv("TMUX_SIDEBAR_SOCKET", c.override)
		if c.unsetOverride {
			os.Unsetenv("TMUX_SIDEBAR_SOCKET")
		}
		got, err := ResolveSocket()
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("TMUX=%q override=%q unset=%v: got %q, %v", c.tmux, c.override, c.unsetOverride, got, err)
		}
	}
}

func TestRunAndDialRefuseWithoutServer(t *testing.T) {
	old := Bin
	Bin = "/nonexistent/tmux-must-not-run"
	defer func() { Bin = old }()
	os.Unsetenv("TMUX")
	t.Setenv("TMUX_SIDEBAR_SOCKET", "")
	if _, err := Run("list-sessions"); err == nil || strings.Contains(err.Error(), "nonexistent") {
		t.Errorf("Run: %v", err)
	}
	if _, err := Dial("$0"); err == nil || strings.Contains(err.Error(), "nonexistent") {
		t.Errorf("Dial: %v", err)
	}
	os.Unsetenv("TMUX_SIDEBAR_SOCKET")
	if _, err := Run("list-sessions"); !errors.Is(err, ErrNoServer) {
		t.Errorf("Run with no env: %v", err)
	}
}

// fakeServer returns a Control wired to pipes standing in for tmux -C.
func fakeServer(t *testing.T) (*Control, *io.PipeReader, *io.PipeWriter) {
	inR, inW := io.Pipe()   // Control writes commands to inW
	outR, outW := io.Pipe() // the "server" writes replies to outW
	c := newControl(inW, outR)
	c.timeout = 100 * time.Millisecond
	t.Cleanup(func() { outW.Close(); inR.Close() })
	return c, inR, outW
}

func TestControlTimeoutKillsClient(t *testing.T) {
	c, inR, _ := fakeServer(t)
	go io.Copy(io.Discard, inR) // swallow commands; never reply
	if _, err := c.Run("list-windows"); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err %v", err)
	}
	// The stdin pipe is closed by the kill: later commands fail fast
	// instead of reading the late reply as theirs.
	if _, err := c.Run("list-panes"); err == nil {
		t.Error("command after timeout succeeded")
	}
}

// serve answers each command line with reply(line) and each sentinel line
// with the sentinel's block, like tmux -C. All replies go out in one write,
// as tmux sends them, so the reader runs ahead of Run.
func serve(inR io.Reader, outW io.Writer, reply func(line string) string) {
	sc := bufio.NewScanner(inR)
	n := 100
	var pending strings.Builder
	for sc.Scan() {
		line := sc.Text()
		if tok, ok := strings.CutPrefix(line, "display -p tmux-sidebar-sync-"); ok {
			n++
			fmt.Fprintf(&pending, "%%begin 1 %d 1\ntmux-sidebar-sync-%s\n%%end 1 %d 1\n", n, tok, n)
			io.WriteString(outW, pending.String())
			pending.Reset()
			continue
		}
		pending.WriteString(reply(line))
	}
}

func TestControlRunMatchesReplies(t *testing.T) {
	c, inR, outW := fakeServer(t)
	go serve(inR, outW, func(line string) string {
		if line != "a ; b" {
			return ""
		}
		return "%begin 1 10 0\n%end 1 10 0\n%window-add @3\n%begin 1 11 1\nA\n%end 1 11 1\n%begin 1 12 1\nB1\nB2\n%end 1 12 1\n"
	})
	out, err := c.Run("a", "b")
	if err != nil || len(out) != 2 || out[0][0] != "A" || len(out[1]) != 2 {
		t.Fatalf("out %v err %v", out, err)
	}
	if ev := <-c.Events; ev.Name != "window-add" || ev.Args[0] != "@3" {
		t.Errorf("event %+v", ev)
	}
}

// A ";"-joined line gets one block per command. More blocks than the reply
// queue holds, sent in one burst, used to kill the client (the sidebar
// restarted on every pin toggle with ~17+ windows to resize).
func TestControlRunManyCommands(t *testing.T) {
	c, inR, outW := fakeServer(t)
	go serve(inR, outW, func(line string) string {
		var b strings.Builder
		for i, cmd := range strings.Split(line, " ; ") {
			fmt.Fprintf(&b, "%%begin 1 %d 1\n%s\n%%end 1 %d 1\n", i, cmd, i)
		}
		return b.String()
	})
	cmds := make([]string, 100)
	for i := range cmds {
		cmds[i] = "resize-pane -t %" + strconv.Itoa(i)
	}
	for round := 0; round < 3; round++ {
		out, err := c.Run(cmds...)
		if err != nil || len(out) != len(cmds) || out[99][0] != cmds[99] {
			t.Fatalf("round %d: %d replies, err %v", round, len(out), err)
		}
	}
	select {
	case <-c.Done:
		t.Fatal("client killed")
	default:
	}
}

// tmux stops a line at its first failing command; the sentinel still ends
// the reply, and the next Run is not handed stale blocks.
func TestControlRunErrorStopsLine(t *testing.T) {
	c, inR, outW := fakeServer(t)
	go serve(inR, outW, func(line string) string {
		if strings.HasPrefix(line, "bad") {
			return "%begin 1 1 1\nok\n%end 1 1 1\n%begin 1 2 1\ncan't find pane: %9\n%error 1 2 1\n"
		}
		return "%begin 1 3 1\nfresh\n%end 1 3 1\n"
	})
	out, err := c.Run("bad", "x", "y")
	if err == nil || !strings.Contains(err.Error(), "can't find pane") || len(out) != 2 {
		t.Fatalf("out %v err %v", out, err)
	}
	out, err = c.Run("good")
	if err != nil || len(out) != 1 || out[0][0] != "fresh" {
		t.Fatalf("after error: out %v err %v", out, err)
	}
}

// Replies nobody waits for are dropped, not fatal, and do not wedge the
// reader: events keep flowing.
func TestControlReaderNeverBlocks(t *testing.T) {
	c, _, outW := fakeServer(t)
	go func() {
		for i := 0; i < 40; i++ {
			io.WriteString(outW, "%begin 1 1 1\n%end 1 1 1\n")
		}
		io.WriteString(outW, "%window-add @7\n")
	}()
	select {
	case ev := <-c.Events:
		if ev.Name != "window-add" {
			t.Errorf("event %+v", ev)
		}
	case <-c.Done:
		t.Fatal("client killed by unsolicited replies")
	case <-time.After(2 * time.Second):
		t.Fatal("reader wedged on unsolicited replies")
	}
}

func TestControlRejectsNewline(t *testing.T) {
	c, _, _ := fakeServer(t)
	if _, err := c.Run("display -p 'a\nb'"); err == nil {
		t.Error("newline accepted")
	}
}
