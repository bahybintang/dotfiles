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
			"@1\t1\t1\t0\t100\t30\t0\t\t\t1\tdotfiles\t\t\t\t\t1\t.",
			"@2\t2\t0\t1\t100\t30\t0\tdone\t1\t\tname with tabs\t\t\t\t\t1\t.",
			"@3\t3\t0\t0\t100\t30\t0\t\t\t\tlogs\t\t\t\t\t0\t.",
		},
		[]string{
			"@1\t%1\t0\tspacer\t0\t0\t0\t3\t30\t0\t0\tzsh\t/" + noState + "\t.",
			"@1\t%2\t1\t\t0\t4\t0\t96\t30\t100\t0\tclaude\t/home/u/dotfiles" + noState + "\t.",
			"@1\t%9\t0\tsidebar\t1\t0\t0\t3\t30\t900\t0\ttmux-sidebar\t/" + noState + "\t.",
			"@2\t%3\t0\t\t0\t4\t0\t48\t30\t200\t0\tzsh\t/tmp" + noState + "\t.",
			"@2\t%4\t1\t\t0\t53\t0\t47\t30\t300\t0\tzsh\t/home/u" + noState + "\t.",
			"@3\t%5\t1\t\t0\t4\t0\t96\t30\t400\t0\ttail\t/var/log" + noState + "\t.",
		},
		[]string{"/dev/ttys1\t0\tattached,focused,UTF-8\t@1\t.", "client-1\t1\tattached,control-mode\t@1\t."}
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

// noState is a pane record's hook-owned fields, all empty: name, badge,
// status, attention, wait reason, prompt, prompt source, started at,
// name fallback.
const noState = "\t\t\t\t\t\t\t\t\t\t\t\t\t"

func TestBuildRows(t *testing.T) {
	s := snapshot()
	m := map[string][]claude.Session{
		"%2": {{Status: "busy", Name: "fix login"}},
		"%5": {{Status: "idle"}},
	}
	rows := BuildRows(s, m, map[string]string{"@2": "%3"}, "/home/u")
	if len(rows) != 3 {
		t.Fatal(len(rows))
	}
	// @1: one user pane, a busy Claude (the registry says so, no hook yet).
	if r := rows[0]; r.Status != ui.StatusBusy || !r.Active || len(r.Panes) != 1 || r.Panes[0].Label != "claude" || !r.Panes[0].Claude {
		t.Errorf("row 1 %+v", r)
	}
	// @2: two shells; the last-active pane wins over tmux's active one;
	// the window's "done" badge belongs to no pane's Claude, so the
	// current pane carries it.
	r := rows[1]
	if len(r.Panes) != 2 || !r.Panes[0].Active || r.Panes[1].Active || r.Badge != "done" || !r.Fallback {
		t.Errorf("row 2 %+v", r)
	}
	if r.Panes[0].Name != "zsh · tmp" || r.Panes[0].Folder != "/tmp" || r.Panes[1].Name != "zsh · ~" {
		t.Errorf("row 2 panes %+v", r.Panes)
	}
	if r.Panes[0].Status != ui.StatusNone {
		t.Errorf("a shell has no Claude status: %v", r.Panes[0].Status)
	}
	if r := rows[2]; r.Status != ui.StatusIdle || r.Panes[0].Label != "claude" || r.Panes[0].Folder != "/var/log" {
		t.Errorf("row 3 %+v", r)
	}
}

func TestPaneStatusPrecedence(t *testing.T) {
	idle := []claude.Session{{Status: "idle"}}
	busy := []claude.Session{{Status: "busy"}}
	cases := []struct {
		name  string
		p     Pane
		badge string
		cs    []claude.Session
		want  ui.Status
	}{
		{"no claude: leftovers ignored", Pane{State: "running", Attention: true}, "done", nil, ui.StatusNone},
		{"error first", Pane{State: "error", Attention: true}, "attention", busy, ui.StatusError},
		{"attention flag", Pane{State: "running", Attention: true}, "", busy, ui.StatusWait},
		{"waiting", Pane{State: "waiting"}, "", idle, ui.StatusWait},
		{"attention badge (older hook)", Pane{}, "attention", busy, ui.StatusWait},
		{"registry busy", Pane{State: "idle"}, "", busy, ui.StatusBusy},
		{"hook running, registry unknown", Pane{State: "running"}, "", []claude.Session{{}}, ui.StatusBusy},
		{"hook running, registry idle (Esc interrupt)", Pane{State: "running"}, "", idle, ui.StatusIdle},
		{"done", Pane{State: "idle"}, "done", idle, ui.StatusDone},
		{"busy outranks done", Pane{State: "running"}, "done", busy, ui.StatusBusy},
		{"idle", Pane{}, "", idle, ui.StatusIdle},
	}
	for _, c := range cases {
		if got := PaneStatus(c.p, c.badge, c.cs); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestPaneStateParsed(t *testing.T) {
	w, p, c := snapshotLines()
	p[1] = "@1\t%2\t1\t\t0\t4\t0\t96\t30\t100\t0\tclaude\t/home/u/dotfiles\tclaude: login\tdone\twaiting\t1\tpermission_prompt\tfix the login\tuser\t1800000000\t\t\t\t\t\t."
	s, err := ParseSnapshot(w, p, c)
	if err != nil {
		t.Fatal(err)
	}
	got := *s.Pane("%2")
	if got.Name != "claude: login" || got.Badge != "done" || got.State != "waiting" || !got.Attention || got.Reason != "permission_prompt" ||
		got.Prompt != "fix the login" || got.Response || got.Started != 1800000000 {
		t.Errorf("%+v", got)
	}
	rows := BuildRows(s, map[string][]claude.Session{"%2": {{Status: "busy"}}}, nil, "/home/u")
	pr := rows[0].Panes[0]
	if pr.Status != ui.StatusWait || pr.Reason != "permission_prompt" || pr.Prompt != "fix the login" || pr.Started != 1800000000 || pr.Name != "claude: login" {
		t.Errorf("row %+v", pr)
	}
	// Without a live Claude the hook state is not shown.
	rows = BuildRows(s, nil, nil, "/home/u")
	if pr := rows[0].Panes[0]; pr.Prompt != "" || pr.Started != 0 || pr.Status != ui.StatusNone {
		t.Errorf("stale state shown %+v", pr)
	}
}

func TestPaneName(t *testing.T) {
	cases := []struct {
		p    Pane
		cs   []claude.Session
		want string
	}{
		{Pane{Name: "editor", Cmd: "nvim", Path: "/h/x"}, nil, "editor"},
		{Pane{Cmd: "nvim", Path: "/h/dotfiles"}, nil, "nvim · dotfiles"},
		{Pane{Cmd: "-zsh", Path: "/h"}, nil, "zsh · ~"},
		{Pane{Cmd: "2.1.0", Path: "/h/api"}, []claude.Session{{Name: "fix bug"}}, "claude: fix bug"},
		{Pane{Cmd: "2.1.0", Path: "/h/api"}, []claude.Session{{}}, "claude · api"},
	}
	for _, c := range cases {
		if got := PaneName(c.p, c.cs, "/h"); got != c.want {
			t.Errorf("PaneName(%+v) = %q, want %q", c.p, got, c.want)
		}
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

// A shell pane's @pane_name shows on its row, with the fallback flag.
func TestShellPaneNameRow(t *testing.T) {
	w, p, c := snapshotLines()
	p[3] = "@2\t%3\t0\t\t0\t4\t0\t48\t30\t200\t0\tzsh\t/tmp\ttmp scratch\t\t\t\t\t\t\t\t1\t\t\t1\t\t."
	p[4] = "@2\t%4\t1\t\t0\t53\t0\t47\t30\t300\t0\tkubectl\t/home/u\tkubectl checks\t\t\t\t\t\t\t\t\t\t\t\t\t."
	s, err := ParseSnapshot(w, p, c)
	if err != nil {
		t.Fatal(err)
	}
	rows := BuildRows(s, nil, nil, "/home/u")
	a, b := rows[1].Panes[0], rows[1].Panes[1]
	if a.Name != "tmp scratch" || !a.Fallback || !a.Naming || b.Name != "kubectl checks" || b.Fallback || b.Naming {
		t.Errorf("rows %+v %+v", a, b)
	}
	// Without a name: the live "cmd · folder" label, no mark.
	s.Panes[3].Name = ""
	if pr := BuildRows(s, nil, nil, "/home/u")[1].Panes[0]; pr.Name != "zsh · tmp" || pr.Fallback {
		t.Errorf("unnamed %+v", pr)
	}
}

func TestParseSubscription(t *testing.T) {
	cases := []struct {
		args              []string
		name, pane, value string
		ok                bool
	}{
		{[]string{PaneSub, "$1", "@2", "3", "%7", ":", "/home/u/my", "dir|zsh"}, PaneSub, "%7", "/home/u/my dir|zsh", true},
		{[]string{PaneSub, "$1", "@2", "3", "%7", "future", ":", "/x|vim"}, PaneSub, "%7", "/x|vim", true},
		{[]string{"tmux_sidebar_click", "$1", "-", "-", "-", ":", "4"}, "tmux_sidebar_click", "-", "4", true},
		{[]string{PaneSub, "$1", "@2", "3", "%7", ":"}, PaneSub, "%7", "", true},
		{[]string{PaneSub, "$1"}, PaneSub, "", "", false},
		{nil, "", "", "", false},
	}
	for _, c := range cases {
		n, p, v, ok := ParseSubscription(c.args)
		if n != c.name || p != c.pane || v != c.value || ok != c.ok {
			t.Errorf("%q: %q %q %q %v", c.args, n, p, v, ok)
		}
	}
}

func TestHeadFiles(t *testing.T) {
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "repo", ".git"), 0o755)
	os.MkdirAll(filepath.Join(d, "repo", "sub"), 0o755)
	os.MkdirAll(filepath.Join(d, "repo", ".git", "worktrees", "wt"), 0o755)
	os.MkdirAll(filepath.Join(d, "wt"), 0o755)
	os.WriteFile(filepath.Join(d, "wt", ".git"), []byte("gitdir: "+filepath.Join(d, "repo", ".git", "worktrees", "wt")+"\n"), 0o644)
	os.MkdirAll(filepath.Join(d, "plain"), 0o755)
	s := Snapshot{Panes: []Pane{
		{ID: "%1", Path: filepath.Join(d, "repo")},
		{ID: "%2", Path: filepath.Join(d, "repo", "sub")}, // same repo: once
		{ID: "%3", Path: filepath.Join(d, "wt")},          // a worktree's own HEAD
		{ID: "%4", Path: filepath.Join(d, "plain")},       // no repo
		{ID: "%5", Path: filepath.Join(d, "repo"), Role: RoleSidebar},
		{ID: "%6", Path: ""},
	}}
	got := HeadFiles(s)
	want := []string{filepath.Join(d, "repo", ".git", "HEAD"), filepath.Join(d, "repo", ".git", "worktrees", "wt", "HEAD")}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("HeadFiles = %v, want %v", got, want)
	}
}
