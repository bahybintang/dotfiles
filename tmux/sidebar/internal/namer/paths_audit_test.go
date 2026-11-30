package namer

import (
	"fmt"
	"strings"
	"testing"
)

// world is a window's tmux options and state files as every naming path
// reads them; its deps write back what the real ones set, so a second
// run sees the first one's result (the flip-flop check).
type world struct {
	panes   []PaneInfo
	logs    map[string][]LogEntry
	prompts map[string]PromptEntry
	locked  bool
	key     string // @name_key
	input   string // @name_input
	name    string // window_name
	opts    map[string]PaneOpts
	calls   []string
	sent    map[string]string // target: hash of the input the model got
	n       int
}

func newWorld(panes ...PaneInfo) *world {
	return &world{panes: panes, logs: map[string][]LogEntry{}, prompts: map[string]PromptEntry{}, opts: map[string]PaneOpts{}}
}

// run is one namer invocation shaped by mode, as Main builds it.
func (w *world) run(t *testing.T, mode func(*run)) []string {
	t.Helper()
	r := &run{win: "@1", autoWin: true, autoPane: true, panes: w.panes, logs: w.logs, prompts: w.prompts,
		opts: map[string]PaneOpts{}, folder: testFolder,
		locked: w.locked, nameKey: w.key, lastInput: w.input, winName: w.name}
	for k, v := range w.opts {
		r.opts[k] = v
	}
	mode(r)
	w.calls, w.sent = nil, map[string]string{}
	if r.locked && r.cpane == "" && (r.spane == "" || r.opts[r.spane].Locked) {
		return nil // Main's early exit
	}
	r.exec(deps{
		name: func(target string, in Input) Result {
			w.n++
			w.calls = append(w.calls, target)
			w.sent[target] = inputHash(in)
			return Result{Name: fmt.Sprintf("name %d", w.n), Provider: "claude"}
		},
		setWindow: func(res Result, key, hash string) {
			if w.locked {
				t.Errorf("a locked window was renamed")
			}
			if s, ok := w.sent["@1"]; ok && s != hash {
				t.Errorf("window stored hash %s, sent %s", hash, s)
			}
			w.name, w.key, w.input = res.Name, key, hash
		},
		setInput: func(hash string) { w.input = hash },
		setShell: func(pane string, res Result, key, hash string) {
			if w.opts[pane].Locked {
				t.Errorf("locked pane %s renamed", pane)
			}
			if s, ok := w.sent[pane]; ok && s != hash {
				t.Errorf("pane %s stored hash %s, sent %s", pane, hash, s)
			}
			w.opts[pane] = PaneOpts{Name: res.Name, Key: key, Input: hash, Fallback: res.Fallback}
		},
		setClaude: func(pane string, res Result, hash string) {
			if w.opts[pane].Locked {
				t.Errorf("locked pane %s renamed", pane)
			}
			if s, ok := w.sent[pane]; ok && s != hash {
				t.Errorf("pane %s stored hash %s, sent %s", pane, hash, s)
			}
			w.opts[pane] = PaneOpts{Name: PaneLabel(res.Name), Input: hash}
		},
		markNamed: func(string) {},
		refresh:   func() {},
		unchanged: func(string) {},
		checked:   func(string) {},
		note:      func(string, string) {},
	})
	return w.calls
}

// Every naming path, table-driven: (a) it names the expected targets,
// (b) the same run again makes no model call, (c) after a real input
// change exactly one call, (d) every stored hash is the hash of the input
// the model got (checked in the deps); a locked name is never touched.
func TestNamingPathsAudit(t *testing.T) {
	shell := func(id, path string) PaneInfo { return PaneInfo{ID: id, Cmd: "zsh", Path: path} }
	side := PaneInfo{ID: "%9", Sidebar: true, Cmd: "tmux-sidebar"}
	claude := PaneInfo{ID: "%1", Cmd: "claude", Claude: true, Path: "/h/api"}
	cmds := func(w *world, pane string, n int) {
		for i := 0; i < n; i++ {
			w.logs[pane] = append(w.logs[pane], LogEntry{Time: int64(len(w.logs[pane]) + 1), Cmd: fmt.Sprintf("make %s-%d", pane, len(w.logs[pane]))})
		}
	}
	prompt := func(w *world, pane, p string) {
		e := w.prompts[pane]
		e.Text = PromptText(AddPrompt(strings.ReplaceAll(e.Text, "\n", promptSep), p))
		w.prompts[pane] = e
	}
	type tc struct {
		name   string
		world  func() *world
		mode   func(*run)
		first  string // targets of the first run's calls
		change func(*world)
		again  string // targets after the change
	}
	single := func() *world {
		w := newWorld(shell("%1", "/h/dotfiles"), side)
		cmds(w, "%1", 3)
		return w
	}
	multi := func() *world {
		w := newWorld(shell("%1", "/h/dotfiles"), shell("%2", "/h/infra"), side)
		cmds(w, "%1", 3)
		cmds(w, "%2", 3)
		// Named panes: the window is a summary of their names.
		w.opts["%1"] = PaneOpts{Name: "dotfiles make"}
		w.opts["%2"] = PaneOpts{Name: "infra make"}
		return w
	}
	rename := func(pane, name string) func(*world) {
		return func(w *world) { o := w.opts[pane]; o.Name = name; w.opts[pane] = o }
	}
	claudeOne := func() *world {
		w := newWorld(claude, side)
		prompt(w, "%1", "fix the login bug")
		return w
	}
	for _, c := range []tc{
		// One pane: the pane is named, the window copies its name (no call).
		{"zsh trigger, one pane", single, func(r *run) { r.spane, r.auto = "%1", true }, "%1",
			func(w *world) { w.panes[0].Path = "/h/other" }, "%1"},
		{"zsh trigger, pane of two", multi, func(r *run) { r.spane, r.auto = "%2", true }, "%2,@1",
			func(w *world) { w.panes[1].Path = "/h/elsewhere" }, "%2,@1"},
		{"hook, Claude pane alone", claudeOne, func(r *run) { r.winTarget, r.cpane = true, "%1" }, "%1",
			func(w *world) { prompt(w, "%1", "now the logout bug") }, "%1"},
		{"refresh, one pane", single, func(r *run) { r.spane, r.refresh = "%1", true }, "%1",
			func(w *world) { cmds(w, "%1", 5) }, "%1"},
		{"refresh, window of two", multi, func(r *run) { r.winTarget, r.refresh = true, true }, "@1",
			rename("%2", "infra deploy"), "@1"},
		{"refresh, pane of two", multi, func(r *run) { r.spane, r.refresh, r.paneOnly = "%1", true, true }, "%1,@1",
			func(w *world) { cmds(w, "%1", 5) }, "%1,@1"},
		{"R, pane of two", multi, func(r *run) { r.spane, r.force = "%2", true }, "%2,@1",
			func(w *world) { cmds(w, "%2", 1) }, "%2,@1"},
		{"R, window header of two", multi, func(r *run) { r.winTarget, r.force = true, true }, "@1",
			rename("%1", "dotfiles build"), "@1"},
		{"R, one shell pane", single, func(r *run) { r.spane, r.force = "%1", true }, "%1",
			func(w *world) { cmds(w, "%1", 1) }, "%1"},
		{"R, one Claude pane", claudeOne, func(r *run) { r.winTarget, r.cpane, r.force = true, "%1", true }, "%1",
			func(w *world) { prompt(w, "%1", "and the signup page") }, "%1"},
		{"R, Claude pane of two", func() *world {
			w := newWorld(claude, shell("%2", "/h"), side)
			prompt(w, "%1", "fix the login bug")
			return w
		}, func(r *run) { r.winTarget, r.cpane, r.force, r.paneOnly = true, "%1", true, true }, "%1,@1",
			func(w *world) { prompt(w, "%1", "then the logout bug") }, "%1,@1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := c.world()
			if got := strings.Join(w.run(t, c.mode), ","); got != c.first {
				t.Fatalf("first run called %q, want %q", got, c.first)
			}
			if got := w.run(t, c.mode); len(got) != 0 {
				t.Errorf("second identical run called %v", got)
			}
			c.change(w)
			if got := strings.Join(w.run(t, c.mode), ","); got != c.again {
				t.Errorf("after a change called %q, want %q", got, c.again)
			}
			if got := w.run(t, c.mode); len(got) != 0 {
				t.Errorf("repeat after the change called %v", got)
			}
			// Locked: no call, no rename, by every path.
			w.locked = true
			for id, o := range w.opts {
				o.Locked = true
				w.opts[id] = o
			}
			c.change(w)
			before := w.name
			if got := w.run(t, c.mode); len(got) != 0 || w.name != before {
				t.Errorf("locked: called %v, name %q -> %q", got, before, w.name)
			}
		})
	}
}

// A single-pane window: the window and the pane have separate names and
// locks. The window takes its pane's name without a call; a locked window
// name survives anything aimed at the pane (`a` on the pane line), and a
// locked pane name is what the window copies.
func TestSinglePaneSeparateNames(t *testing.T) {
	w := newWorld(PaneInfo{ID: "%1", Cmd: "zsh", Path: "/h/dotfiles"}, PaneInfo{ID: "%9", Sidebar: true})
	w.logs["%1"] = twoCmds
	paneR := func(r *run) { r.spane, r.force = "%1", true }
	if got := w.run(t, paneR); strings.Join(got, ",") != "%1" || w.opts["%1"].Name == "" || w.name != w.opts["%1"].Name {
		t.Fatalf("calls %v window %q pane %+v", got, w.name, w.opts["%1"])
	}
	// The user names the window by hand (locked); `a` on the pane line
	// forgets the pane's input hash and names the pane again.
	w.locked, w.name = true, "my window"
	o := w.opts["%1"]
	o.Input = ""
	w.opts["%1"] = o
	if got := w.run(t, paneR); strings.Join(got, ",") != "%1" || w.name != "my window" {
		t.Errorf("pane rerun with a locked window: calls %v window %q", got, w.name)
	}
	// R on the header of a locked window: nothing (Main's early exit).
	if got := w.run(t, func(r *run) { r.winTarget, r.force = true, true }); len(got) != 0 || w.name != "my window" {
		t.Errorf("locked header: calls %v window %q", got, w.name)
	}
	// Unlocked, with a hand-made pane name: the window copies it, no call.
	w.locked = false
	w.opts["%1"] = PaneOpts{Name: "my pane", Locked: true}
	if got := w.run(t, func(r *run) { r.winTarget, r.force = true, true }); len(got) != 0 || w.name != "my pane" {
		t.Errorf("header from a locked pane name: calls %v window %q", got, w.name)
	}
}

// A Claude session: the name follows its recent prompts, not the first;
// a rerun with no new prompt makes no call; the pane gets "claude: …"
// and the window the same name without "claude: ", from that one call.
func TestClaudeNameFollowsRecentPrompts(t *testing.T) {
	w := newWorld(PaneInfo{ID: "%3", Cmd: "claude", Claude: true, Path: "/h/dotfiles"}, PaneInfo{ID: "%9", Sidebar: true})
	body := AddPrompt("", "unlock the screen saver")
	w.prompts["%3"] = PromptEntry{Text: PromptText(body)}
	rerun := func(r *run) { r.winTarget, r.cpane, r.force = true, "%3", true }
	var sent Input
	r0 := w.run(t, rerun)
	if len(r0) != 1 || !strings.HasPrefix(w.opts["%3"].Name, "claude: ") || w.name == "" {
		t.Fatalf("first: %v pane %+v window %q", r0, w.opts["%3"], w.name)
	}
	body = AddPrompt(AddPrompt(body, "the sidebar R key renames the wrong thing"), "rerun auto name keeps the old name")
	w.prompts["%3"] = PromptEntry{Text: PromptText(body)}
	sent = PaneInput(w.panes, "%3", w.prompts, testFolder)
	if !strings.HasPrefix(sent.Prompt, "rerun auto name") || !strings.Contains(sent.Prompt, "R key") {
		t.Errorf("input %q: not the recent prompts, newest first", sent.Prompt)
	}
	if got := w.run(t, rerun); len(got) != 1 || w.opts["%3"].Name != PaneLabel(w.name) {
		// The window takes the pane's name without "claude: ".
		t.Errorf("new prompts: %v pane %q window %q", got, w.opts["%3"].Name, w.name)
	}
	if got := w.run(t, rerun); len(got) != 0 {
		t.Errorf("no new prompt: %v", got)
	}
	// Only the last RecentPrompts count.
	for i := 0; i < 5; i++ {
		body = AddPrompt(body, fmt.Sprintf("p%d", i))
	}
	if got := PromptText(body); got != "p4\np3\np2" {
		t.Errorf("ring %q", got)
	}
}

// The live flip-flop: a pane whose foreground command flips between the
// shell and what a loop runs (pane_current_command) gave R a new input
// hash each press, and each press called the model. Only logged commands
// and folders count now.
func TestForegroundFlipIsNotNewInput(t *testing.T) {
	w := newWorld(PaneInfo{ID: "%1", Cmd: "zsh", Path: "/h/k8s"}, PaneInfo{ID: "%9", Sidebar: true})
	w.logs["%1"] = []LogEntry{{Time: 1, Cmd: "while true; do kubectl get pods; sleep 5; done"}}
	for _, mode := range []func(*run){
		func(r *run) { r.winTarget, r.force = true, true }, // R on the header
		func(r *run) { r.spane, r.force = "%1", true },     // R now: --pane
		func(r *run) { r.spane, r.refresh = "%1", true },   // refresh
	} {
		w.run(t, mode)
		for _, fg := range []string{"kubectl", "sleep", "zsh", "kubectl"} {
			w.panes[0].Cmd = fg
			if got := w.run(t, mode); len(got) != 0 {
				t.Errorf("foreground %s: called %v", fg, got)
			}
		}
	}
}
