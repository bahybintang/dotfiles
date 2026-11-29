package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/claude"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

func snapshotLines() (w, p, c []string) {
	return []string{
			"@1\t1\t1\t0\t100\t30\t0\t\t\t1\tdotfiles\t.",
			"@2\t2\t0\t1\t100\t30\t0\tdone\t1\t\tname with tabs\t.",
			"@3\t3\t0\t0\t100\t30\t0\t\t\t\tlogs\t.",
		},
		[]string{
			"@1\t%1\t0\tspacer\t0\t0\t0\t3\t30\t0\t0\tzsh\t/\t.",
			"@1\t%2\t1\t\t0\t4\t0\t96\t30\t100\t0\tclaude\t/home/u/dotfiles\t.",
			"@1\t%9\t0\tsidebar\t1\t0\t0\t3\t30\t900\t0\ttmux-sidebar\t/\t.",
			"@2\t%3\t0\t\t0\t4\t0\t48\t30\t200\t0\tzsh\t/tmp\t.",
			"@2\t%4\t1\t\t0\t53\t0\t47\t30\t300\t0\tzsh\t/home/u\t.",
			"@3\t%5\t1\t\t0\t4\t0\t96\t30\t400\t0\ttail\t/var/log\t.",
		},
		[]string{"/dev/ttys1\t0\tattached,focused,UTF-8\t.", "client-1\t1\tattached,control-mode\t."}
}

func snapshot() Snapshot {
	s, err := ParseSnapshot(snapshotLines())
	if err != nil {
		panic(err)
	}
	return s
}

func TestParseSnapshot(t *testing.T) {
	s := snapshot()
	if len(s.Windows) != 3 || len(s.Panes) != 6 || len(s.Clients) != 2 {
		t.Fatalf("parsed %d/%d/%d", len(s.Windows), len(s.Panes), len(s.Clients))
	}
	if w := s.Windows[1]; w.Name != "name with tabs" || w.Badge != "done" || !w.Fallback || !w.Last {
		t.Errorf("window 2 %+v", w)
	}
	if !s.Windows[0].Locked {
		t.Error("locked not parsed")
	}
	if len(s.UserPanes("@1")) != 1 || len(s.RolePanes("@1", RoleSpacer)) != 1 {
		t.Error("role split")
	}
	if len(s.RealClients()) != 1 || !s.Focused() {
		t.Error("clients")
	}
}

func TestClaudeByPaneVerifiesProcess(t *testing.T) {
	s := snapshot()
	ppids := map[int]int{1000: 100, 2000: 777, 3000: 400}
	sessions := []claude.Session{
		{Pid: 1000, Status: "busy", Tmux: "base:@1.%2"},  // child of pane %2's shell
		{Pid: 2000, Status: "idle", Tmux: "other:@1.%3"}, // another server's %3
		{Pid: 3000, Status: "idle", Tmux: "base:@9.%99"}, // stale pane id, found by parent pid
	}
	m := ClaudeByPane(s, sessions, func(p int) int { return ppids[p] })
	if len(m["%2"]) != 1 || len(m["%3"]) != 0 || len(m["%5"]) != 1 {
		t.Fatalf("mapping %v", m)
	}
}

func TestBuildRows(t *testing.T) {
	s := snapshot()
	m := map[string][]claude.Session{
		"%2": {{Status: "busy"}},
		"%5": {{Status: "idle"}},
	}
	rows := BuildRows(s, m, map[string]string{"@2": "%3"}, "/home/u")
	if len(rows) != 3 {
		t.Fatal(len(rows))
	}
	if rows[0].Dot != ui.DotBusy || !rows[0].Active {
		t.Errorf("row 1 %+v", rows[0])
	}
	if rows[1].Dot != ui.DotShell || rows[1].Folder != "/tmp" || rows[1].Branch != "" || rows[1].Badge != "done" || !rows[1].Fallback {
		t.Errorf("row 2 %+v (last-active pane should win over the active one)", rows[1])
	}
	if rows[2].Dot != ui.DotNeedsYou || rows[2].Folder != "/var/log" {
		t.Errorf("row 3 %+v", rows[2])
	}
}

func TestGitBranch(t *testing.T) {
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "repo", ".git"), 0o755)
	os.MkdirAll(filepath.Join(d, "repo", "sub"), 0o755)
	os.WriteFile(filepath.Join(d, "repo", ".git", "HEAD"), []byte("ref: refs/heads/feat/x\n"), 0o644)
	if b := GitBranch(filepath.Join(d, "repo", "sub")); b != "feat/x" {
		t.Errorf("branch %q", b)
	}
	// worktree: .git is a file
	os.MkdirAll(filepath.Join(d, "wt"), 0o755)
	os.MkdirAll(filepath.Join(d, "gd"), 0o755)
	os.WriteFile(filepath.Join(d, "wt", ".git"), []byte("gitdir: ../gd\n"), 0o644)
	os.WriteFile(filepath.Join(d, "gd", "HEAD"), []byte("0123456789abcdef\n"), 0o644)
	if b := GitBranch(filepath.Join(d, "wt")); b != "0123456" {
		t.Errorf("detached %q", b)
	}
}

func TestDetail(t *testing.T) {
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "repo", ".git"), 0o755)
	os.MkdirAll(filepath.Join(d, "src", "app"), 0o755)
	os.WriteFile(filepath.Join(d, "repo", ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644)
	cases := []struct{ path, branch, folder string }{
		{"", "", ""},
		{d, "", ""}, // home: nothing worth a line
		{filepath.Join(d, "repo"), "main", ""},
		{filepath.Join(d, "src", "app"), "", "~/src/app"},
		{d + "x", "", d + "x"}, // shares the prefix, not under home
	}
	for _, c := range cases {
		if b, f := Detail(c.path, d); b != c.branch || f != c.folder {
			t.Errorf("Detail(%q) = %q,%q want %q,%q", c.path, b, f, c.branch, c.folder)
		}
	}
}

func TestMenuBottom(t *testing.T) {
	if got := menuBottom(2, 8, 40); got != 12 {
		t.Errorf("below: %d", got)
	}
	if got := menuBottom(35, 8, 40); got != 35 {
		t.Errorf("above: %d", got)
	}
}
