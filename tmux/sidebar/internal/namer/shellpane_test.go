package namer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func testFolder(p string) (string, string) { return filepath.Base(p), p }

// A shell pane is named from its own last commands and folder only.
func TestShellPaneInput(t *testing.T) {
	panes := []PaneInfo{
		{ID: "%1", Active: true, Cmd: "zsh", Path: "/h/dotfiles"},
		{ID: "%2", Cmd: "kubectl", Path: "/h/infra"},
		{ID: "%3", Cmd: "2.1.0", Path: "/h/api"},
		{ID: "%9", Sidebar: true, Cmd: "zsh"},
	}
	var many []LogEntry
	for i := 0; i < 15; i++ {
		many = append(many, LogEntry{Time: int64(i), Cmd: fmt.Sprintf("make step%d", i)})
	}
	logs := map[string][]LogEntry{
		"%1": {{Time: 1, Cmd: "cd ~/.dotfiles"}, {Time: 3, Cmd: "git status"}},
		"%2": append(many, LogEntry{Time: 20, Cmd: "curl -H 'Authorization: Bearer abcdef' x"}),
		"%3": {{Time: 2, Cmd: "ls"}},
		"%9": {{Time: 2, Cmd: "ls"}},
	}
	in := ShellPaneInput(panes, "%1", logs, testFolder)
	if strings.Join(in.Commands, "|") != "cd ~/.dotfiles|git status" || in.Key != "/h/dotfiles" ||
		len(in.Folders) != 1 || in.Folders[0] != "dotfiles" || in.Fg != "" || in.Prompt != "" {
		t.Errorf("%%1: %+v", in)
	}
	in = ShellPaneInput(panes, "%2", logs, testFolder)
	if len(in.Commands) != MaxCommands || in.Commands[0] != "make step6" || in.Fg != "" || in.Key != "/h/infra" {
		t.Errorf("%%2: %+v", in)
	}
	if strings.Contains(in.Text(), "abcdef") || strings.Contains(in.Text(), "git status") {
		t.Errorf("%%2 text leaks a secret or a sibling's command:\n%s", in.Text())
	}
	for _, id := range []string{"%3", "%9", "%7"} {
		if got := ShellPaneInput(panes, id, logs, testFolder); !got.Empty() {
			t.Errorf("%s: %+v", id, got)
		}
	}
	if got := ShellPaneInput(panes, "%1", map[string][]LogEntry{}, testFolder); !got.Empty() {
		t.Errorf("no commands: %+v", got)
	}
}

// fakeDeps records a run's model calls and the names it sets.
type fakeDeps struct {
	calls  []string // targets the provider chain ran for
	inputs map[string]Input
	result Result
	window *Result
	shell  map[string]Result
	claude map[string]string
	same   []string // targets skipped as unchanged
	check  []string // targets marked checked by a refresh
}

func (f *fakeDeps) deps() deps {
	f.inputs, f.shell, f.claude = map[string]Input{}, map[string]Result{}, map[string]string{}
	return deps{
		name: func(target string, in Input) Result {
			f.calls = append(f.calls, target)
			f.inputs[target] = in
			return f.result
		},
		setWindow: func(res Result, key, hash string) { f.window = &res },
		setInput:  func(string) {},
		setShell:  func(pane string, res Result, key, hash string) { f.shell[pane] = res },
		setClaude: func(pane string, res Result, hash string) { f.claude[pane] = res.Name },
		markNamed: func(string) {},
		refresh:   func() {},
		unchanged: func(target string) { f.same = append(f.same, target) },
		checked:   func(target string) { f.check = append(f.check, target) },
		note:      func(string, string) {},
	}
}

func shellRun(panes []PaneInfo, logs map[string][]LogEntry, spane string) *run {
	opts := map[string]PaneOpts{}
	return &run{win: "@1", spane: spane, auto: true, autoWin: true, autoPane: true, panes: panes, opts: opts, logs: logs,
		prompts: map[string]PromptEntry{}, folder: testFolder}
}

var twoCmds = []LogEntry{{Time: 1, Cmd: "cd ~/.dotfiles"}, {Time: 2, Cmd: "git status"}}

// A single-pane window: the pane is named from its own commands and the
// window takes the pane's name, no second call; a Claude pane's window
// drops the "claude: " prefix.
func TestSinglePaneWindowCopiesPane(t *testing.T) {
	panes := []PaneInfo{{ID: "%1", Active: true, Cmd: "zsh", Path: "/h/dotfiles"}, {ID: "%9", Sidebar: true, Cmd: "tmux-sidebar"}}
	r := shellRun(panes, map[string][]LogEntry{"%1": twoCmds}, "%1")
	f := &fakeDeps{result: Result{Name: "dotfiles git review", Provider: "claude"}}
	r.exec(f.deps())
	if strings.Join(f.calls, ",") != "%1" {
		t.Fatalf("calls %v, want one for the pane", f.calls)
	}
	if f.window == nil || f.window.Name != "dotfiles git review" || f.window.Provider != "pane" || f.shell["%1"].Name != "dotfiles git review" {
		t.Errorf("window %+v pane %+v", f.window, f.shell)
	}
	cpanes := []PaneInfo{{ID: "%1", Active: true, Cmd: "claude", Claude: true, Path: "/h/api"}, {ID: "%9", Sidebar: true}}
	r = &run{win: "@1", winTarget: true, cpane: "%1", autoWin: true, autoPane: true, panes: cpanes, opts: map[string]PaneOpts{},
		logs: map[string][]LogEntry{}, prompts: map[string]PromptEntry{"%1": {Text: "fix the login bug"}}, folder: testFolder}
	f = &fakeDeps{result: Result{Name: "login bug fix", Provider: "claude"}}
	r.exec(f.deps())
	if strings.Join(f.calls, ",") != "%1" || f.claude["%1"] != "login bug fix" || f.window == nil || f.window.Name != "login bug fix" {
		t.Errorf("claude: calls %v pane %v window %+v", f.calls, f.claude, f.window)
	}
}

// A multi-pane window: a shell pane trigger names that pane from its own
// commands, and the window is renewed as a summary of the pane names.
func TestShellPaneInMultiPaneWindow(t *testing.T) {
	panes := []PaneInfo{
		{ID: "%1", Cmd: "2.1.0", Path: "/h/api", Active: true},
		{ID: "%2", Cmd: "zsh", Path: "/h/dotfiles"},
		{ID: "%3", Cmd: "zsh", Path: "/h"},
	}
	logs := map[string][]LogEntry{"%2": twoCmds, "%3": {{Time: 5, Cmd: "kubectl version --client"}, {Time: 6, Cmd: "kubectl get ns"}}}
	r := shellRun(panes, logs, "%3")
	r.hasClaude = true
	r.opts["%1"] = PaneOpts{Name: "claude: api tests"}
	f := &fakeDeps{result: Result{Name: "kubectl checks", Provider: "claude"}}
	r.exec(f.deps())
	if strings.Join(f.calls, ",") != "%3,@1" || f.shell["%3"].Name != "kubectl checks" {
		t.Fatalf("calls %v window %+v shell %+v", f.calls, f.window, f.shell)
	}
	if got := strings.Join(f.inputs["%3"].Commands, "|"); got != "kubectl version --client|kubectl get ns" {
		t.Errorf("pane input %q", got)
	}
	if got := strings.Join(f.inputs["@1"].PaneNames, "|"); got != "claude: api tests|kubectl checks" || len(f.inputs["@1"].Commands) != 0 {
		t.Errorf("window input %+v", f.inputs["@1"])
	}
	// A locked window: only the pane.
	r = shellRun(panes[1:], logs, "%2")
	r.locked = true
	f = &fakeDeps{result: Result{Name: "n", Provider: "claude"}}
	r.exec(f.deps())
	if strings.Join(f.calls, ",") != "%2" || f.window != nil {
		t.Errorf("locked window: calls %v window %+v", f.calls, f.window)
	}
}

// A locked pane, a pane already model-named for its folder, and a pane
// a model named from the same input are left alone. --force renames the
// second, never the third: an unchanged input costs no model call.
func TestShellPaneSkips(t *testing.T) {
	panes := []PaneInfo{{ID: "%2", Cmd: "zsh", Path: "/h/dotfiles"}, {ID: "%3", Cmd: "zsh", Path: "/h"}}
	logs := map[string][]LogEntry{"%2": twoCmds}
	hash := inputHash(ShellPaneInput(panes, "%2", logs, testFolder))
	cases := []struct {
		name   string
		o      PaneOpts
		forced bool // --force calls the model
		same   bool // reported as unchanged
	}{
		{"locked", PaneOpts{Locked: true, Name: "mine"}, false, false},
		{"named", PaneOpts{Name: "dotfiles git", Key: "/h/dotfiles", Input: "older"}, true, false},
		{"same input", PaneOpts{Name: "dotfiles git", Key: "/h/dotfiles", Input: hash}, false, true},
	}
	for _, c := range cases {
		for _, force := range []bool{false, true} {
			r := shellRun(panes, logs, "%2")
			r.locked = true // the window needs nothing
			r.opts["%2"] = c.o
			r.force, r.paneOnly = force, force // the menu's "Re-run auto-name"
			f := &fakeDeps{result: Result{Name: "n", Provider: "claude"}}
			r.exec(f.deps())
			wantCall := force && c.forced
			if (len(f.calls) == 1) != wantCall || (len(f.calls) > 1) {
				t.Errorf("%s force=%v: calls %v", c.name, force, f.calls)
			}
			if c.same && strings.Join(f.same, ",") != "%2" {
				t.Errorf("%s force=%v: not reported unchanged: %v", c.name, force, f.same)
			}
		}
	}
	// A fallback name from the same input: no model name yet, so it tries.
	r := shellRun(panes, logs, "%2")
	r.locked = true
	r.opts["%2"] = PaneOpts{Name: "dotfiles", Fallback: true, Key: "/h/dotfiles", Input: hash}
	f := &fakeDeps{result: Result{Name: "dotfiles", Provider: "local", Fallback: true}}
	r.exec(f.deps())
	if got := f.shell["%2"]; got.Name != "dotfiles" || !got.Fallback {
		t.Errorf("fallback result not passed on: %+v", got)
	}
}

// G1: no provider call when the input is unchanged, for every trigger:
// the window (zsh trigger and --force), a Claude pane (the hook), and the
// periodic refresh.
func TestUnchangedNeverCalls(t *testing.T) {
	panes := []PaneInfo{{ID: "%1", Cmd: "zsh", Path: "/h/dotfiles"}, {ID: "%2", Cmd: "zsh", Path: "/h"}}
	logs := map[string][]LogEntry{"%1": twoCmds}
	named := func(r *run) *run {
		r.winTarget = true
		r.opts["%1"], r.opts["%2"] = PaneOpts{Name: "dotfiles git"}, PaneOpts{Name: "home shell"}
		return r
	}
	whash := inputHash(named(shellRun(panes, logs, "")).windowInput())
	for _, mode := range []string{"auto", "force", "refresh"} {
		r := named(shellRun(panes, logs, ""))
		r.auto, r.force, r.refresh = mode == "auto", mode == "force", mode == "refresh"
		r.lastInput, r.winName, r.nameKey = whash, "dotfiles work", "/other" // folder "changed", input not
		f := &fakeDeps{result: Result{Name: "n", Provider: "claude"}}
		r.exec(f.deps())
		if len(f.calls) != 0 || strings.Join(f.same, ",") != "@1" {
			t.Errorf("window %s: calls %v same %v", mode, f.calls, f.same)
		}
	}
	// The Claude pane hook: the same prompt it was named from.
	cpanes := []PaneInfo{{ID: "%1", Cmd: "claude", Path: "/h/api", Claude: true}, {ID: "%2", Cmd: "zsh", Path: "/h"}}
	prompts := map[string]PromptEntry{"%1": {Text: "fix the login bug"}}
	pin := PaneInput(cpanes, "%1", prompts, testFolder)
	r := &run{win: "@1", cpane: "%1", paneOnly: true, autoWin: true, autoPane: true, panes: cpanes,
		opts: map[string]PaneOpts{"%1": {Name: "claude: login bug", Input: inputHash(pin)}}, logs: map[string][]LogEntry{},
		prompts: prompts, folder: testFolder}
	f := &fakeDeps{result: Result{Name: "n", Provider: "claude"}}
	r.exec(f.deps())
	if len(f.calls) != 0 || strings.Join(f.same, ",") != "%1" {
		t.Errorf("claude pane: calls %v same %v", f.calls, f.same)
	}
	// A new prompt: one call.
	prompts["%1"] = PromptEntry{Text: "now the logout bug"}
	f = &fakeDeps{result: Result{Name: "logout bug", Provider: "claude"}}
	r.exec(f.deps())
	if strings.Join(f.calls, ",") != "%1,@1" || f.claude["%1"] != "logout bug" {
		t.Errorf("new prompt: calls %v %v", f.calls, f.claude)
	}
}

func TestOutcome(t *testing.T) {
	cases := []struct {
		res         Result
		tried       []Attempt
		glyph, text string
	}{
		{Result{Name: "payments pod debug", Provider: "claude"}, nil, GlyphDone, "named %3 “payments pod debug”"},
		{Result{Name: "api", Provider: "local", Fallback: true}, []Attempt{{"claude", ErrBackoff}}, GlyphFallback, "claude unavailable, local “api” %3"},
		{Result{Name: "api", Provider: "local", Fallback: true}, []Attempt{{"claude", errors.New("claude timed out after 10s")}}, GlyphFallback, "claude timeout, local “api” %3"},
		{Result{}, nil, GlyphFail, "naming %3 failed"},
	}
	for _, c := range cases {
		if g, txt := Outcome("%3", c.res, c.tried); g != c.glyph || txt != c.text {
			t.Errorf("%q %q", g, txt)
		}
	}
}

// The activity log: one line each, redacted and cut; capped at start.
func TestActivityLog(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	l := ActivityLine(time.Date(2026, 1, 1, 22, 14, 0, 0, time.Local), GlyphDone, "named %3\n“dotfiles” token=abcdef123 "+strings.Repeat("x", 80))
	if !strings.HasPrefix(l, "22:14 ✓ named %3 “dotfiles” token=***") || len([]rune(l)) != activityMaxLen || strings.Contains(l, "abcdef") {
		t.Errorf("line %q", l)
	}
	for i := 0; i < ActivityKeep+20; i++ {
		LogActivity(GlyphSkip, "line "+strconv.Itoa(i))
	}
	if n := len(ReadActivity(0)); n != ActivityKeep+20 {
		t.Fatalf("%d lines", n)
	}
	CapActivity()
	lines := ReadActivity(0)
	if len(lines) != ActivityKeep || !strings.HasSuffix(lines[0], "line 20") {
		t.Errorf("capped to %d, first %q", len(lines), lines[0])
	}
	if st, _ := os.Stat(ActivityPath()); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	size := ActivitySize()
	LogActivity(GlyphFail, "new one")
	if got := ReadActivity(size); len(got) != 1 || !strings.HasSuffix(got[0], "✕ new one") {
		t.Errorf("new lines %q", got)
	}
	if at, g, txt := ParseActivity(got0(ReadActivity(size))); at == "" || g != GlyphFail || txt != "new one" {
		t.Errorf("parse %q %q %q", at, g, txt)
	}
}

func got0(l []string) string {
	if len(l) == 0 {
		return ""
	}
	return l[0]
}

// The zsh logger starts the namer after the 2nd command, again when the
// pane's repo/folder changes, and never on every command.
func TestZshTriggerCount(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh not installed")
	}
	_, file, _, _ := runtime.Caller(0)
	src := filepath.Join(filepath.Dir(file), "../../../../zsh/.zsh_tmux_namer")
	if _, err := os.Stat(src); err != nil {
		t.Skip("zsh logger not found:", err)
	}
	run := func(conf, want, cooldown string) (string, string) {
		dir := t.TempDir()
		calls := filepath.Join(dir, "calls")
		bin := filepath.Join(dir, "fake-sidebar")
		os.WriteFile(bin, []byte("#!/bin/sh\necho \"$*\" >> "+calls+"\n"), 0o700)
		if conf != "" {
			os.MkdirAll(filepath.Join(dir, "xdg", "tmux-sidebar"), 0o700)
			os.WriteFile(filepath.Join(dir, "xdg", "tmux-sidebar", "config.toml"), []byte(conf), 0o600)
		}
		a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
		os.MkdirAll(filepath.Join(a, ".git"), 0o700)
		os.MkdirAll(b, 0o700)
		// After each command, wait for the backgrounded namer, then print
		// the number of namer runs so far.
		// After each command, wait (up to 5 s: the namer is started in the
		// background) for the number of runs expected so far, plus a
		// moment for an unexpected extra one, then print the count.
		script := `source "$1" || exit 3
cd "$2"
n() { local -a l; local i; for i in {1..50}; do l=(); [[ -f $4 ]] && l=(${(f)"$(<$4)"}); (( $#l >= ${@[-1]} )) && break; sleep 0.1; done; sleep 0.3; l=(); [[ -f $4 ]] && l=(${(f)"$(<$4)"}); print -n "$#l " }
want=(${=5})
_tsn_preexec "ls"; n "$@" $want[1]
_tsn_preexec "git status"; n "$@" $want[2]
_tsn_preexec "make"; n "$@" $want[3]
cd "$2/.git"
_tsn_preexec "ls"; n "$@" $want[4]
cd "$3"
_tsn_preexec "ls"; n "$@" $want[5]
_tsn_preexec "ls -la"; n "$@" $want[6]
_tsn_spawned_at=$(( EPOCHSECONDS - 61 )) # a minute later
_tsn_preexec "pwd"; n "$@" $want[7]`
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, zsh, "-f", "-c", script, "zsh", src, a, b, calls, want)
		cmd.Env = append(os.Environ(), "TMUX=/nonexistent/sock,1,0", "TMUX_PANE=%7", "TMPDIR="+dir, "TMUX_SIDEBAR_BIN="+bin, "XDG_CONFIG_HOME="+filepath.Join(dir, "xdg"), "TMUX_SIDEBAR_NAMER_COOLDOWN="+cooldown)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("zsh: %v", err)
		}
		b2, _ := os.ReadFile(calls)
		return strings.TrimSpace(string(out)), string(b2)
	}
	// 2nd command: first run; cd within the same repo: none; cd to
	// another folder: a second (no cooldown).
	got, calls := run("", "0 1 1 1 2 2 2", "0")
	if got != "0 1 1 1 2 2 2" {
		t.Fatalf("namer runs after each command = %q", got)
	}
	if !strings.Contains(calls, "name --pane %7 --auto") {
		t.Errorf("call %q", calls)
	}
	// The settings' name_after moves the first run.
	if got, _ := run("# x\nname_after = 3 # three\n[t]\nname_after = 1\n", "0 0 1 1 2 2 2", "0"); got != "0 0 1 1 2 2 2" {
		t.Errorf("name_after = 3: runs %q", got)
	}
	// The default one-minute cooldown: the folder change right after the
	// first run waits, and is named by the first command a minute later.
	if got, _ := run("", "0 1 1 1 1 1 2", ""); got != "0 1 1 1 1 1 2" {
		t.Errorf("cooldown: runs %q", got)
	}
}

// The settings turn window or shell pane naming off; --force still names.
func TestNamingSettings(t *testing.T) {
	panes := []PaneInfo{{ID: "%2", Cmd: "zsh", Path: "/h/dotfiles"}, {ID: "%3", Cmd: "zsh", Path: "/h"}}
	logs := map[string][]LogEntry{"%2": twoCmds}
	r := shellRun(panes, logs, "%2")
	r.autoPane = false
	f := &fakeDeps{result: Result{Name: "n", Provider: "claude"}}
	r.exec(f.deps())
	if strings.Join(f.calls, ",") != "@1" {
		t.Errorf("panes off: calls %v", f.calls)
	}
	r = shellRun(panes, logs, "%2")
	r.autoWin = false
	f = &fakeDeps{result: Result{Name: "n", Provider: "claude"}}
	r.exec(f.deps())
	if strings.Join(f.calls, ",") != "%2" {
		t.Errorf("windows off: calls %v", f.calls)
	}
	r = shellRun(panes, logs, "%2")
	r.autoWin, r.autoPane, r.force, r.paneOnly = false, false, true, true
	f = &fakeDeps{result: Result{Name: "n", Provider: "claude"}}
	r.exec(f.deps())
	if strings.Join(f.calls, ",") != "%2" {
		t.Errorf("forced: calls %v", f.calls)
	}
}

// --refresh renames a pane named for this folder when its input is new,
// and leaves it when the input is the one it was named from.
func TestRefresh(t *testing.T) {
	panes := []PaneInfo{{ID: "%2", Cmd: "zsh", Path: "/h/dotfiles"}, {ID: "%3", Cmd: "zsh", Path: "/h"}}
	logs := map[string][]LogEntry{"%2": twoCmds}
	hash := inputHash(ShellPaneInput(panes, "%2", logs, testFolder))
	r := shellRun(panes, logs, "%2")
	r.auto, r.refresh, r.paneOnly = false, true, true
	r.opts["%2"] = PaneOpts{Name: "old", Key: "/h/dotfiles", Input: "different"}
	f := &fakeDeps{result: Result{Name: "new", Provider: "claude"}}
	r.exec(f.deps())
	if f.shell["%2"].Name != "new" {
		t.Errorf("new input not refreshed: %v %+v", f.calls, f.shell)
	}
	r.opts["%2"] = PaneOpts{Name: "old", Key: "/h/dotfiles", Input: hash}
	f = &fakeDeps{result: Result{Name: "new", Provider: "claude"}}
	r.exec(f.deps())
	if len(f.calls) != 0 {
		t.Errorf("same input refreshed: %v", f.calls)
	}
	// A window: refreshed on new input even for the same folder, not when locked.
	r = shellRun(panes, logs, "")
	r.winTarget, r.opts["%2"] = true, PaneOpts{Name: "dotfiles git"}
	r.auto, r.refresh, r.nameKey, r.lastInput = false, true, "/h/dotfiles", "old"
	f = &fakeDeps{result: Result{Name: "new", Provider: "claude"}}
	r.exec(f.deps())
	if strings.Join(f.calls, ",") != "@1" {
		t.Errorf("window refresh calls %v", f.calls)
	}
	r.locked = true
	f = &fakeDeps{result: Result{Name: "new", Provider: "claude"}}
	r.exec(f.deps())
	if len(f.calls) != 0 {
		t.Errorf("locked window refreshed: %v", f.calls)
	}
}

// The describe reply: title, desc and keywords, each checked; plain text
// is the title.
func TestParseReply(t *testing.T) {
	ti, d, k := ParseReply(`{"title": "payments pod debug", "desc": "Debugging the payments pod with token=abc123 in prod\nnext", "keywords": "payments, k8s, Pod, bad_word!, crash-loop"}`)
	if ti != "payments pod debug" || strings.Contains(d, "abc123") || strings.Contains(d, "\n") || k != "payments k8s pod crash-loop" {
		t.Errorf("%q %q %q", ti, d, k)
	}
	if ti, d, k := ParseReply("dotfiles git review"); ti != "dotfiles git review" || d != "" || k != "" {
		t.Errorf("plain %q %q %q", ti, d, k)
	}
	_, d, k = ParseReply(`{"title":"x y","desc":"` + strings.Repeat("long ", 40) + `","keywords":["a","b","c","d","e","f","g","h","i","j"]}`)
	if len([]rune(d)) > MaxDesc || len(strings.Fields(k)) != MaxKeywords {
		t.Errorf("caps %q %q", d, k)
	}
	if got := LocalKeywords(Input{Commands: []string{"kubectl get pods", "helm list"}, Folders: []string{"infra"}}); got != "kubectl helm infra" {
		t.Errorf("local %q", got)
	}
}

// A non-forced run never replaces a model's name with a fallback: the
// result is dropped (a refresh marks the item checked), @name_at stays.
// A fallback name, or --force, still takes it.
func TestFallbackKeepsModelName(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir()) // the namer log
	panes := []PaneInfo{{ID: "%2", Cmd: "zsh", Path: "/h/dotfiles"}, {ID: "%3", Cmd: "zsh", Path: "/h"}}
	logs := map[string][]LogEntry{"%2": twoCmds}
	fb := Result{Name: "dotfiles", Provider: "local", Fallback: true}
	for _, mode := range []string{"refresh", "auto"} {
		r := shellRun(panes, logs, "%2")
		r.auto, r.refresh, r.paneOnly = mode == "auto", mode == "refresh", true
		r.opts["%2"] = PaneOpts{Name: "model name", Key: "/h/other", Input: "old"}
		f := &fakeDeps{result: fb}
		r.exec(f.deps())
		if _, set := f.shell["%2"]; set || len(f.calls) != 1 {
			t.Errorf("pane %s: fallback replaced a model name: %+v calls %v", mode, f.shell, f.calls)
		}
		if want := map[bool]string{true: "%2", false: ""}[mode == "refresh"]; strings.Join(f.check, ",") != want {
			t.Errorf("pane %s: checked %v", mode, f.check)
		}
	}
	// The window, on a refresh.
	r := shellRun(panes, logs, "")
	r.winTarget, r.opts["%2"], r.opts["%3"] = true, PaneOpts{Name: "dotfiles git"}, PaneOpts{Name: "home shell"}
	r.auto, r.refresh, r.nameKey, r.winName, r.lastInput = false, true, "/h/dotfiles", "model window", "old"
	f := &fakeDeps{result: fb}
	r.exec(f.deps())
	if f.window != nil || strings.Join(f.check, ",") != "@1" {
		t.Errorf("window: %+v checked %v", f.window, f.check)
	}
	// A fallback name is replaced by a fallback; --force takes it too.
	r = shellRun(panes, logs, "%2")
	r.auto, r.refresh, r.paneOnly = false, true, true
	r.opts["%2"] = PaneOpts{Name: "old fallback", Fallback: true, Input: "old"}
	f = &fakeDeps{result: fb}
	r.exec(f.deps())
	if f.shell["%2"].Name != "dotfiles" {
		t.Errorf("fallback over fallback: %+v", f.shell)
	}
	r = shellRun(panes, logs, "%2")
	r.auto, r.force, r.paneOnly = false, true, true
	r.opts["%2"] = PaneOpts{Name: "model name", Key: "/h/dotfiles", Input: "old"}
	f = &fakeDeps{result: fb}
	r.exec(f.deps())
	if f.shell["%2"].Name != "dotfiles" {
		t.Errorf("--force: %+v", f.shell)
	}
}

// An unchanged refresh marks the item checked and exits ExitNoCall, so
// the refresh chain goes on to the next due name; a call exits 0.
func TestRefreshUnchangedChecked(t *testing.T) {
	panes := []PaneInfo{{ID: "%2", Cmd: "zsh", Path: "/h/dotfiles"}, {ID: "%3", Cmd: "zsh", Path: "/h"}}
	logs := map[string][]LogEntry{"%2": twoCmds}
	hash := inputHash(ShellPaneInput(panes, "%2", logs, testFolder))
	r := shellRun(panes, logs, "%2")
	r.auto, r.refresh, r.paneOnly, r.locked = false, true, true, true // the window needs nothing
	r.opts["%2"] = PaneOpts{Name: "old", Key: "/h/dotfiles", Input: hash}
	f := &fakeDeps{result: Result{Name: "new", Provider: "claude"}}
	if code := r.exec(f.deps()); code != ExitNoCall || len(f.calls) != 0 || strings.Join(f.check, ",") != "%2" {
		t.Errorf("unchanged: exit %d calls %v checked %v", code, f.calls, f.check)
	}
	r.opts["%2"] = PaneOpts{Name: "old", Key: "/h/dotfiles", Input: "different"}
	f = &fakeDeps{result: Result{Name: "new", Provider: "claude"}}
	if code := r.exec(f.deps()); code != 0 || len(f.calls) != 1 || len(f.check) != 0 {
		t.Errorf("changed: exit %d calls %v checked %v", code, f.calls, f.check)
	}
	// Not a refresh: unchanged is still reported, nothing marked.
	r.refresh, r.auto = false, true
	r.opts["%2"] = PaneOpts{Name: "old", Key: "/h/dotfiles", Input: hash}
	f = &fakeDeps{}
	r.exec(f.deps())
	if len(f.check) != 0 {
		t.Errorf("auto run marked checked: %v", f.check)
	}
}

// @naming is cleared even when the provider chain panics.
func TestNamingClearedOnPanic(t *testing.T) {
	var marks []string
	mark := func(target string, on bool) { marks = append(marks, fmt.Sprint(target, on)) }
	func() {
		defer func() { recover() }()
		namingChain("%1", Input{}, func(Input) (Result, []Attempt, time.Duration) { panic("boom") }, mark, func() {})
	}()
	if strings.Join(marks, ",") != "%1true,%1false" {
		t.Errorf("marks %v", marks)
	}
}
