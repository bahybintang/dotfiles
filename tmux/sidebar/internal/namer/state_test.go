package namer

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRecordRoundTrip(t *testing.T) {
	r := Record{Pid: 42, Session: "ab c\n", Body: "line1\nline2"}
	got, ok := ParseRecord(r.Encode())
	if !ok || got.Pid != 42 || got.Session != "abc" || got.Body != "line1\nline2" {
		t.Fatalf("round trip = %+v %v", got, ok)
	}
	for _, bad := range []string{"", "plain old prompt", "#tsn session=x\nbody", "#tsn pid=0\n"} {
		if _, ok := ParseRecord([]byte(bad)); ok {
			t.Errorf("ParseRecord(%q) accepted", bad)
		}
	}
	// the zsh logger's header
	got, ok = ParseRecord([]byte("#tsn pid=7\n1\t/x\tls\n"))
	if !ok || got.Pid != 7 || len(ParseLog(got.Body)) != 1 {
		t.Fatalf("zsh record = %+v %v", got, ok)
	}
}

func TestPidMatches(t *testing.T) {
	me := os.Getpid()
	if !PidMatches(me, me) {
		t.Error("same pid not matched")
	}
	if !PidMatches(me, os.Getppid()) {
		t.Error("child of the pane process not matched")
	}
	if PidMatches(os.Getppid(), me) || PidMatches(0, me) || PidMatches(me, 0) {
		t.Error("unrelated pid matched")
	}
}

func TestWriteFileReplacesSymlink(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	victim := filepath.Join(t.TempDir(), "victim")
	os.WriteFile(victim, []byte("keep"), 0o644)
	p := PromptFile("/tmp/sock", "%3")
	os.MkdirAll(filepath.Dir(p), 0o700)
	if err := os.Symlink(victim, p); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(p, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("symlink followed: victim = %q", b)
	}
	st, err := os.Lstat(p)
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0o600 {
		t.Fatalf("written file: %v %v", st.Mode(), err)
	}
	ents, _ := os.ReadDir(filepath.Dir(p))
	if len(ents) != 1 {
		t.Fatalf("temp file left behind: %v", ents)
	}
}

func TestCleanStale(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	sock := "/tmp/sock"
	for _, p := range []string{CmdLogFile(sock, "%1"), CmdLogFile(sock, "%2"), PromptFile(sock, "%2"), NamedFile(sock, "%9")} {
		if err := WriteFile(p, []byte("#tsn pid=1\n")); err != nil {
			t.Fatal(err)
		}
	}
	other := CmdLogFile("/tmp/other", "%2") // another server: untouched
	WriteFile(other, []byte("x"))
	if n := CleanStale(sock, map[string]bool{"%1": true}); n != 3 {
		t.Fatalf("removed %d, want 3", n)
	}
	if _, err := os.Stat(CmdLogFile(sock, "%1")); err != nil {
		t.Error("live pane's log removed")
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("other server's log removed")
	}
}

func TestChildEnv(t *testing.T) {
	env := childEnv([]string{"HOME=/h", "TMUX=/s,1,0", "TMUX_PANE=%1", "TMUX_SIDEBAR_SOCKET=/s", "TMUX_SIDEBAR_NAMER=0", "TMUXX=keep"})
	want := []string{"HOME=/h", "TMUXX=keep", "TMUX_SIDEBAR_NAMER=1"}
	if !slices.Equal(env, want) {
		t.Fatalf("childEnv = %v, want %v", env, want)
	}
}

func TestGatherIgnoresPromptOfNonClaudePane(t *testing.T) {
	folder := func(p string) (string, string) { return filepath.Base(p), p }
	panes := []PaneInfo{{ID: "%1", Active: true, Cmd: "zsh", Path: "/r/app"}}
	logs := map[string][]LogEntry{"%1": {{Time: 1, Cmd: "make test"}}}
	prompts := map[string]PromptEntry{"%1": {Text: "old claude task"}}
	in := Gather(panes, logs, prompts, folder)
	if in.Prompt != "" || len(in.Commands) != 1 {
		t.Fatalf("stale prompt used: %+v", in)
	}
	panes[0].Claude = true // registry says Claude runs there (shown as node, say)
	if in = Gather(panes, logs, prompts, folder); in.Prompt != "old claude task" || in.PromptPane != "%1" {
		t.Fatalf("claude pane prompt not used: %+v", in)
	}
	prompts["%1"] = PromptEntry{Text: "-----BEGIN PRIVATE KEY----- x"}
	if in = Gather(panes, logs, prompts, folder); in.Prompt != "" || !strings.Contains(in.Text(), "make test") {
		t.Fatalf("dropped prompt not skipped: %+v", in)
	}
}
