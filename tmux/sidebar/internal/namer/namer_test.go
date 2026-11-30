package namer

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSanitize(t *testing.T) {
	cases := map[string]string{
		"tmux sidebar design":                 "tmux sidebar design",
		"  \"Payments Pod Debug\".\n":         "payments pod debug",
		"`eks upgrade plan`":                  "eks upgrade plan",
		"🚀 eks upgrade plan 🚀":                "eks upgrade plan",
		"Name: thesis latency charts":         "thesis latency charts",
		"debug":                               "",                     // one word
		"one two three four five":             "",                     // five words
		"a very long window name for this":    "",                     // > 4 words
		"payments api billing tests":          "payments api billing", // > 24 chars: last word dropped
		"supercalifragilistic expialidocious": "",                     // 2 words, still > 24
		"fix: the (sidebar)":                  "",                     // stray punctuation
		"here is a label\nmore":               "here is a label",
		"terraform vpc refactor":              "terraform vpc refactor",
		"k8s · prod-eu":                       "k8s · prod-eu",
		"eks upgrade for production":          "eks upgrade", // cut to fit, then "for" dropped
		"login bug and":                       "login bug",
		"payments of the":                     "", // one word left
		"the sidebar":                         "the sidebar",
	}
	for in, want := range cases {
		if got := Sanitize(in); got != want {
			t.Errorf("Sanitize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRedact(t *testing.T) {
	cases := []struct{ in, leak string }{
		{"export GITHUB_TOKEN=abc123def", "abc123def"},
		{"export MY_SECRET=hunter2", "hunter2"},
		{"AWS_SECRET_ACCESS_KEY=wJalrXUtnFEMI aws s3 ls", "wJalrXUtnFEMI"},
		{"DB_PASSWORD=pa55 ./run", "pa55"},
		{"mysql -uroot -psup3rs3cret db", "sup3rs3cret"},
		{"psql --password=letmein", "letmein"},
		{"login --password letmein", "letmein"},
		{`curl -H "Authorization: token zzz999" https://x`, "zzz999"},
		{`curl -H 'Authorization: Basic dXNlcjpwYXNz'`, "dXNlcjpwYXNz"},
		{"http get x Bearer eyJhbGciOi.payload", "eyJhbGciOi"},
		{"aws configure set aws_access_key_id AKIAIOSFODNN7EXAMPLE", "IOSFODNN7EXAMPLE"},
		{"OPENAI=sk-proj-abcdefghijklmnop", "abcdefghijklmnop"},
		{"git clone https://ghp_abcdefghijklmnopqrstuvwxyz0123@github.com/x", "abcdefghijklmnopqrstuvwxyz0123"},
		{"curl -d token=xoxb-1234-5678-abcdef slack", "1234-5678-abcdef"},
	}
	for _, c := range cases {
		got := Redact(c.in)
		if strings.Contains(got, c.leak) {
			t.Errorf("Redact(%q) = %q, still contains %q", c.in, got, c.leak)
		}
	}
	for _, keep := range []string{"mkdir -p /tmp/x", "kubectl port-forward -p 8080", "ls -la", "git push origin main"} {
		if got := Redact(keep); got != keep {
			t.Errorf("Redact(%q) = %q, want unchanged", keep, got)
		}
	}
}

func TestParseProviders(t *testing.T) {
	cases := []struct {
		text string
		want []string
	}{
		{"", DefaultProviders},
		{`providers = ["local"]`, []string{"local"}},
		{"# names\nproviders = [\n  \"claude\", # model\n  'local',\n]\n", []string{"claude", "local"}},
		{"[other]\nproviders = [\"x\"]", DefaultProviders},
		{"providers = []", DefaultProviders},
		{"timeout = 3\nproviders=[\"ollama\",\"local\"]", []string{"ollama", "local"}},
	}
	for _, c := range cases {
		got := ParseProviders(c.text)
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("ParseProviders(%q) = %v, want %v", c.text, got, c.want)
		}
	}
	if got := LoadProviders(filepath.Join(t.TempDir(), "missing.toml")); strings.Join(got, ",") != "claude,local" {
		t.Errorf("missing config: %v", got)
	}
}

func TestParseClaudeJSON(t *testing.T) {
	got, err := ParseClaudeJSON([]byte(`{"type":"result","subtype":"success","is_error":false,"result":"tmux sidebar design"}`))
	if err != nil || got != "tmux sidebar design" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := ParseClaudeJSON([]byte(`{"type":"result","subtype":"error_max_turns","is_error":true}`)); err == nil {
		t.Error("error result accepted")
	}
	if _, err := ParseClaudeJSON([]byte(`not json`)); err == nil {
		t.Error("bad json accepted")
	}
}

type fakeNamer struct {
	out string
	err error
}

func (f fakeNamer) Name(context.Context, Input) (string, error) { return f.out, f.err }

func TestChainFallbackAndBackoff(t *testing.T) {
	calls := 0
	Register(Provider{ID: "t-model", Model: true, New: func() Namer {
		calls++
		return fakeNamer{err: errors.New("down")}
	}})
	Register(Provider{ID: "t-good", Model: true, New: func() Namer { return fakeNamer{out: "\"Payments Pod Debug\""} }})
	Register(Provider{ID: "t-noisy", Model: true, New: func() Namer { return fakeNamer{out: "Sure! Here is a name for your window"} }})
	dir := t.TempDir()
	bo := func(id string) *Backoff { return &Backoff{Path: filepath.Join(dir, id)} }
	now := time.Unix(1_000_000, 0)
	clock := func() time.Time { return now }
	in := Input{Folders: []string{"dotfiles"}}

	res, tried := Chain(context.Background(), []string{"t-model", "local"}, in, bo, clock)
	if res.Name != "dotfiles" || !res.Fallback || res.Provider != "local" || len(tried) != 1 {
		t.Fatalf("fallback: %+v %v", res, tried)
	}
	// Within 5 minutes the model is skipped without a call.
	now = now.Add(4 * time.Minute)
	res, tried = Chain(context.Background(), []string{"t-model", "local"}, in, bo, clock)
	if calls != 1 || !errors.Is(tried[0].Err, ErrBackoff) || res.Provider != "local" {
		t.Fatalf("backoff not honoured: calls=%d tried=%v", calls, tried)
	}
	// Delays double: 5, 10, 20, 40, 60, 60 minutes.
	want := []time.Duration{10, 20, 40, 60, 60}
	for _, w := range want {
		now = now.Add(2 * time.Hour / 3) // past any delay < 40 min
		b := Backoff{Path: filepath.Join(dir, "t-model")}
		for b.Active(now) {
			now = now.Add(time.Minute)
		}
		Chain(context.Background(), []string{"t-model", "local"}, in, bo, clock)
		_, d := b.read()
		if d != w*time.Minute {
			t.Fatalf("delay = %v, want %v", d, w*time.Minute)
		}
	}
	// A model answer is sanitized; a chatty one falls through.
	res, _ = Chain(context.Background(), []string{"t-noisy", "t-good", "local"}, in, bo, clock)
	if res.Name != "payments pod debug" || res.Fallback {
		t.Fatalf("sanitize chain: %+v", res)
	}
	// Unknown providers are skipped.
	res, _ = Chain(context.Background(), []string{"nope", "local"}, in, bo, clock)
	if res.Provider != "local" {
		t.Fatalf("unknown provider: %+v", res)
	}
}

func TestLocalNamer(t *testing.T) {
	cases := []struct {
		in   Input
		want string
	}{
		{Input{Fg: "k9s", Folders: []string{"prod-eu"}}, "k9s · prod-eu"},
		{Input{ClaudeName: "fix-login", Folders: []string{"app"}}, "fix-login"},
		{Input{Folders: []string{"dotfiles", "x"}}, "dotfiles"},
	}
	for _, c := range cases {
		got, _ := localNamer{}.Name(context.Background(), c.in)
		if got != c.want {
			t.Errorf("local(%+v) = %q, want %q", c.in, got, c.want)
		}
	}
	if _, err := (localNamer{}).Name(context.Background(), Input{}); err == nil {
		t.Error("empty input named")
	}
}

func folderFake(p string) (string, string) { return filepath.Base(p), p }

func TestGatherCommandsAcrossPanes(t *testing.T) {
	panes := []PaneInfo{
		{ID: "%1", Sidebar: true, Cmd: "tmux-sidebar", Path: "/"},
		{ID: "%2", Cmd: "zsh", Path: "/w/api"},
		{ID: "%3", Active: true, Cmd: "k9s", Path: "/w/infra"},
	}
	logs := map[string][]LogEntry{
		"%1": {{Time: 99, Cmd: "never"}},
		"%2": {{Time: 1, Cmd: "a1"}, {Time: 5, Cmd: "a5"}},
		"%3": {{Time: 3, Cmd: "b3"}, {Time: 7, Cmd: "export X_TOKEN=s3cr3t"}},
	}
	for i := 10; i < 20; i++ {
		logs["%2"] = append(logs["%2"], LogEntry{Time: int64(i), Cmd: "c"})
	}
	in := Gather(panes, logs, nil, folderFake)
	if len(in.Commands) != MaxCommands || in.Commands[len(in.Commands)-1] != "c" {
		t.Fatalf("commands: %v", in.Commands)
	}
	in = Gather(panes, map[string][]LogEntry{"%2": logs["%2"][:2], "%3": logs["%3"]}, nil, folderFake)
	if got := strings.Join(in.Commands, "|"); got != "a1|b3|a5|export X_TOKEN=***" {
		t.Fatalf("merge order/redaction: %q", got)
	}
	// Commands logged: the foreground program (volatile) is left out.
	if strings.Join(in.Folders, ",") != "infra,api" || in.Fg != "" || in.Key != "/w/infra" {
		t.Fatalf("folders/fg/key: %+v", in)
	}
	// Nothing logged: a pane started with a program is named from it.
	if in = Gather(panes, nil, nil, folderFake); in.Fg != "k9s" {
		t.Fatalf("no commands: fg %q", in.Fg)
	}
	if strings.Contains(in.Text(), "never") || in.Prompt != "" {
		t.Fatal("sidebar pane leaked into input")
	}
}

func TestGatherClaudePromptWins(t *testing.T) {
	t0 := time.Unix(100, 0)
	panes := []PaneInfo{
		{ID: "%2", Cmd: "2.1.0", Path: "/w/old"},
		{ID: "%3", Cmd: "claude", Path: "/w/new"},
		{ID: "%4", Active: true, Cmd: "zsh", Path: "/w/shell"},
	}
	prompts := map[string]PromptEntry{
		"%2": {Text: "old task", Mod: t0},
		"%3": {Text: "fix the payments pod crash", Mod: t0.Add(time.Minute)},
	}
	in := Gather(panes, map[string][]LogEntry{"%4": {{Time: 1, Cmd: "ls"}}}, prompts, folderFake)
	if in.Prompt != "fix the payments pod crash" || in.Key != "/w/new" || in.Folders[0] != "new" || len(in.Commands) != 0 {
		t.Fatalf("newest prompt should win: %+v", in)
	}
	// The active Claude pane wins over a newer prompt elsewhere.
	panes[0].Active, panes[2].Active = true, false
	in = Gather(panes, nil, prompts, folderFake)
	if in.Prompt != "old task" {
		t.Fatalf("active claude pane should win: %+v", in)
	}
	if !strings.HasPrefix(in.Text(), "Task prompt:") {
		t.Fatalf("text: %q", in.Text())
	}
}

func TestParseLog(t *testing.T) {
	got := ParseLog("1700000000\t/w\tls -la\nbad line\n1700000001\t/w\t\n1700000002\t/x\tgit status\twith tab\n")
	if len(got) != 2 || got[1].Cmd != "git status\twith tab" || got[0].Cwd != "/w" {
		t.Fatalf("%+v", got)
	}
}

func TestTextNeverStartsWithDash(t *testing.T) {
	for _, in := range []Input{{Prompt: "--help"}, {Commands: []string{"-x"}}} {
		if strings.HasPrefix(in.Text(), "-") {
			t.Errorf("text starts with dash: %q", in.Text())
		}
	}
}

// A Claude pane is named from its own prompt and folder, never from a
// sibling's or from a pane that no longer runs Claude.
func TestPaneInput(t *testing.T) {
	panes := []PaneInfo{
		{ID: "%1", Active: true, Cmd: "zsh", Path: "/h/a"},
		{ID: "%2", Cmd: "claude", Path: "/h/api"},
		{ID: "%3", Cmd: "zsh", Path: "/h/b"},
		{ID: "%9", Sidebar: true, Cmd: "claude"},
	}
	prompts := map[string]PromptEntry{
		"%2": {Text: "fix the login bug with token ghp_abcdefghijklmnopqrstuvwxyz0123456789"},
		"%3": {Text: "stale prompt"},
		"%9": {Text: "never"},
	}
	folder := func(p string) (string, string) { return p[len(p)-1:], p }
	in := PaneInput(panes, "%2", prompts, folder)
	if in.PromptPane != "%2" || in.Key != "/h/api" || len(in.Folders) != 1 || in.Folders[0] != "i" {
		t.Errorf("%+v", in)
	}
	if strings.Contains(in.Prompt, "ghp_") || !strings.HasPrefix(in.Prompt, "fix the login bug") {
		t.Errorf("prompt %q", in.Prompt)
	}
	for _, id := range []string{"%3", "%9", "%1", "%7"} {
		if got := PaneInput(panes, id, prompts, folder); got.Prompt != "" {
			t.Errorf("%s: %+v", id, got)
		}
	}
	if PaneLabel("eks upgrade plan") != "claude: eks upgrade plan" {
		t.Error("PaneLabel")
	}
}

// A window's input is a summary of its panes' names: active pane first,
// empty names skipped, each name once; the model sees the names, the
// local fallback takes the first (without "claude: ").
func TestSummaryInput(t *testing.T) {
	panes := []PaneInfo{
		{ID: "%1", Path: "/h/dotfiles"},
		{ID: "%2", Path: "/h/infra", Active: true},
		{ID: "%3", Path: "/h/dotfiles"},
		{ID: "%4", Path: "/h"},
		{ID: "%9", Sidebar: true},
	}
	names := map[string]string{"%1": "dotfiles git", "%2": "claude: eks upgrade", "%3": "dotfiles git", "%9": "sidebar"}
	in := SummaryInput(panes, names, testFolder)
	if got := strings.Join(in.PaneNames, "|"); got != "claude: eks upgrade|dotfiles git" {
		t.Errorf("names %q", got)
	}
	if in.Key != "/h/infra" || len(in.Folders) != 3 || in.Folders[0] != "infra" {
		t.Errorf("key %q folders %v", in.Key, in.Folders)
	}
	if txt := in.Text(); !strings.Contains(txt, "- claude: eks upgrade\n- dotfiles git\n") || strings.Contains(txt, "$ ") {
		t.Errorf("text:\n%s", txt)
	}
	if got, _ := (localNamer{}).Name(context.Background(), in); got != "eks upgrade" {
		t.Errorf("local %q", got)
	}
	if !SummaryInput(panes, map[string]string{}, testFolder).Empty() {
		t.Error("no names: not empty")
	}
	if WindowName("claude: login bug") != "login bug" || WindowName("dotfiles git") != "dotfiles git" {
		t.Error("WindowName")
	}
}
