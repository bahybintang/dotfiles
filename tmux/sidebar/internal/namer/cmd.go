package namer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/claude"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ipc"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/jobs"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/settings"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/tmux"
)

const usage = "usage: tmux-sidebar name (--window @N | --pane %N) [--claude-pane %N] [--pane-only] [--force] [--auto] [--refresh] [--print]"

// Main is `tmux-sidebar name`. It runs in the foreground; callers (Claude
// hooks, the zsh logger, the sidebar menu) start it in the background.
//
//	--pane %N  the pane that asked (the zsh logger): a shell pane is named
//	         (@pane_name) from its own recent commands and folder, unless
//	         @pane_name_locked; in a single-pane window one model call
//	         names the pane and the window
//	--force  a manual trigger (R, the menu): name even if named for this
//	         folder already, and say why when nothing is called. Never a
//	         locked (hand-made) name: only the menu's "Unlock & auto-name"
//	         clears a lock, before it runs this
//	--auto   shell trigger: skip Claude windows and windows already named
//	         by a model for the same repo/folder
//	--print  print the name and the providers tried; change nothing
//	--claude-pane %N  also name that pane ("claude: <task>", @pane_name)
//	         from its own prompt, unless @pane_name_locked
//	--pane-only  leave the window's name alone
//	--refresh  the sidebar's periodic refresh: rename what changed since it
//	         was named, even for the same folder, unless the input is the
//	         same; never a locked name
//
// The settings file can turn window and shell pane naming off; --force
// (R, the menu's "Unlock & auto-name") still names.
func Main(args []string) int {
	var win, pane, cpane string
	var force, auto, print, paneOnly, refresh bool
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--window", "--pane":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, usage)
				return 2
			}
			if args[i] == "--window" {
				win = args[i+1]
			} else {
				pane = args[i+1]
			}
			i++
		case "--claude-pane":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, usage)
				return 2
			}
			cpane = args[i+1]
			i++
		case "--pane-only":
			paneOnly = true
		case "--force":
			force = true
		case "--auto":
			auto = true
		case "--print":
			print = true
		case "--refresh":
			refresh = true
		default:
			fmt.Fprintln(os.Stderr, usage)
			return 2
		}
	}
	socket := tmux.SocketPath()
	if socket == "" || (win == "" && pane == "") {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	if win == "" {
		w, err := tmux.Run("display-message", "-p", "-t", pane, "#{window_id}")
		if err != nil || w == "" {
			return 1
		}
		win = w
	}
	unlock, waited, ok := lockWindow(socket, win, lockWait)
	if !ok {
		// The holder outlived a full model call plus slack: it is stuck, and
		// a later trigger will name the window.
		return 0
	}
	defer unlock()

	out, err := tmux.Run("display-message", "-p", "-t", win, "#{@name_locked}\t#{@name_key}\t#{@name_fallback}\t#{@name_input}\t#{@tmux_sidebar_job_window_naming_enabled}\t#{@tmux_sidebar_job_pane_naming_enabled}\t#{@tmux_sidebar_job_pane_describe_enabled}\t#{"+clean+"window_name}",
		";", "list-panes", "-t", win, "-F", "#{pane_id}\t#{pane_active}\t#{@tmux_sidebar}\t#{pane_pid}\t#{@pane_name_locked}\t#{pane_current_command}\t#{@pane_name_fallback}\t#{"+clean+"@pane_name_key}\t#{@pane_name_input}\t#{"+clean+"@pane_name}\t#{pane_current_path}\t#{"+clean+"@claude_transcript}",
		";", "list-panes", "-a", "-F", "live\t#{pane_id}")
	if err != nil {
		logf("%s: %v", win, err)
		return 1
	}
	lines := tmux.Lines(out)
	if len(lines) == 0 {
		return 1
	}
	opt := strings.SplitN(lines[0], "\t", 8)
	for len(opt) < 8 {
		opt = append(opt, "")
	}
	// The job switches as the sidebar mirrored them into tmux; the
	// settings file when no sidebar did.
	autoWin, autoPane, describe := opt[4] != "0", opt[5] != "0", opt[6] != "0"
	if opt[4] == "" || opt[5] == "" || opt[6] == "" {
		cfg := settings.Load()
		autoWin, autoPane, describe = cfg.JobOn(jobs.WindowNaming), cfg.JobOn(jobs.PaneNaming), cfg.JobOn(jobs.PaneDescribe)
	}
	r := run{win: win, cpane: cpane, spane: pane, force: force, auto: auto, paneOnly: paneOnly, waited: waited, refresh: refresh,
		autoWin: autoWin, autoPane: autoPane,
		locked: opt[0] == "1", nameKey: opt[1], fallback: opt[2] == "1", lastInput: opt[3], winName: opt[7], describe: describe,
		opts: map[string]PaneOpts{}, logs: map[string][]LogEntry{}, prompts: map[string]PromptEntry{}}
	live := map[string]bool{}
	transcripts := map[string]string{} // pane: @claude_transcript
	for _, l := range lines[1:] {
		if id, ok := strings.CutPrefix(l, "live\t"); ok {
			live[id] = true
			continue
		}
		f := strings.SplitN(l, "\t", 12)
		if len(f) != 12 {
			continue
		}
		pid, _ := strconv.Atoi(f[3])
		r.opts[f[0]] = PaneOpts{Locked: f[4] == "1", Fallback: f[6] == "1", Key: f[7], Input: f[8], Name: f[9]}
		r.panes = append(r.panes, PaneInfo{ID: f[0], Active: f[1] == "1", Sidebar: f[2] == "1", Pid: pid, Cmd: f[5], Path: f[10]})
		transcripts[f[0]] = f[11]
	}
	if r.locked && !print && cpane == "" && (pane == "" || r.opts[pane].Locked) {
		if force {
			LogActivity(GlyphSkip, win+" locked, kept")
		}
		return ExitNoCall
	}
	if len(r.panes) > 0 && live[r.panes[0].ID] {
		CleanStale(socket, live)
	}
	r.claudeName = markClaudePanes(r.panes)
	r.hasClaude = r.claudeName != ""
	for _, p := range r.panes {
		if p.Sidebar {
			continue
		}
		if rec, _, ok := ReadRecord(CmdLogFile(socket, p.ID), p.Pid); ok {
			r.logs[p.ID] = ParseLog(rec.Body)
		}
		if !p.RunsClaude() {
			continue // a prompt stored for an earlier Claude run in this pane is stale
		}
		r.hasClaude = true
		if rec, st, ok := ReadRecord(PromptFile(socket, p.ID), p.Pid); ok {
			e := PromptEntry{Text: PromptText(rec.Body), Session: rec.Session, Mod: st.ModTime()}
			e.Title, e.LastPrompt = SessionTitles(transcripts[p.ID])
			r.prompts[p.ID] = e
		}
	}
	home, _ := os.UserHomeDir()
	r.folder = func(p string) (string, string) { return Folder(p, home) }
	ids := LoadProviders(ConfigPath())
	chain := func(in Input) (Result, []Attempt, time.Duration) {
		start := time.Now()
		res, tried := Chain(context.Background(), ids, in,
			func(id string) *Backoff { return &Backoff{Path: filepath.Join(ipc.Dir(), "backoff-"+id)} },
			time.Now)
		return res, tried, time.Since(start).Round(time.Millisecond)
	}
	if print {
		show := func(what string, in Input) {
			res, tried, took := chain(in)
			fmt.Print(what + " input:\n" + in.Text())
			for _, a := range tried {
				fmt.Printf("skipped %s: %v\n", a.Provider, a.Err)
			}
			fmt.Printf("name: %q provider=%s fallback=%v (%s)\n", res.Name, res.Provider, res.Fallback, took)
		}
		show("window", r.windowInput())
		if sin := ShellPaneInput(r.panes, pane, r.logs, r.folder); !sin.Empty() {
			show("pane "+pane, sin)
		}
		return 0
	}
	return r.exec(deps{
		name: func(target string, in Input) Result {
			res, tried, took := namingChain(target, in, chain, setNaming, func() { ipc.Broadcast(ipc.ServerKey(socket), "refresh "+win) })
			for _, a := range tried {
				logf("%s: %s skipped: %v", target, a.Provider, a.Err)
			}
			why := ""
			if refresh {
				why = " (refresh)"
			}
			if res.Name != "" {
				logf("%s: %q by %s in %s%s", target, res.Name, res.Provider, took, why)
			}
			glyph, text := Outcome(target, res, tried)
			LogActivity(glyph, text)
			ipc.Broadcast(ipc.ServerKey(socket), "refresh "+win)
			return res
		},
		unchanged: func(target string) {
			switch {
			case force: // a manual trigger: say why nothing happened
				LogActivity(GlyphSkip, target+" unchanged, no call")
			case refresh:
				logSkip(socket, target)
			}
		},
		checked:   markChecked,
		setWindow: func(res Result, key, hash string) { apply(win, res, key, hash) },
		setInput:  func(hash string) { tmux.Run("set", "-w", "-t", win, "@name_input", hash) },
		setShell:  applyShellPane,
		setClaude: applyPane,
		markNamed: func(p string) { markNamed(socket, r.panes, p, r.prompts) },
		refresh:   func() { ipc.Broadcast(ipc.ServerKey(socket), "refresh "+win) },
	})
}

// namingChain runs the provider chain with target's @naming set (the
// row's spinner) and cleared by a defer, so a panic cannot leave it set.
func namingChain(target string, in Input, chain func(Input) (Result, []Attempt, time.Duration),
	mark func(target string, on bool), redraw func()) (Result, []Attempt, time.Duration) {
	mark(target, true)
	defer func() {
		mark(target, false)
		redraw()
	}()
	redraw()
	return chain(in)
}

// ExitNoCall is the namer's exit status when it called no provider: the
// refresh chain then tries the next due name in the same minute.
const ExitNoCall = 3

// clean replaces control characters in a format's value (see app.clean).
const clean = "s/[[#:cntrl#:]]/ /:"

// PaneOpts are the namer's pane options as tmux reports them.
type PaneOpts struct {
	Locked   bool   // @pane_name_locked: the user named it
	Fallback bool   // @pane_name_fallback: the name came from the local fallback
	Key      string // @pane_name_key: the folder a shell pane was named for
	Input    string // @pane_name_input: hash of the input it was last named from
	Name     string // @pane_name
}

// run is one namer invocation, after tmux and the state files were read.
type run struct {
	win      string
	cpane    string // --claude-pane: a Claude pane to name from its prompt
	spane    string // --pane: the pane that asked; a shell pane is named from its own commands
	force    bool
	auto     bool
	paneOnly bool
	refresh  bool // --refresh: rename on new input only, whatever the folder
	waited   bool // another run held the window's lock first
	autoWin  bool // settings: auto-name windows (and Claude panes)
	autoPane bool // settings: auto-name shell panes
	describe bool // settings: pane_describe, ask for desc + keywords

	// The window's options.
	locked    bool
	nameKey   string
	fallback  bool
	lastInput string
	winName   string

	panes      []PaneInfo
	opts       map[string]PaneOpts
	logs       map[string][]LogEntry
	prompts    map[string]PromptEntry
	claudeName string
	hasClaude  bool
	folder     func(string) (string, string)
}

// deps are a run's side effects; tests replace them.
type deps struct {
	name      func(target string, in Input) Result // the provider chain
	setWindow func(res Result, key, hash string)
	setInput  func(hash string) // a window input that produced no name
	setShell  func(pane string, res Result, key, hash string)
	setClaude func(pane string, res Result, hash string)
	markNamed func(pane string)
	refresh   func()
	// unchanged: a name was due but its input is the one it was last
	// named from by a model, so no model call was made.
	unchanged func(target string)
	// checked records that a refresh looked at target and kept its name
	// (@name_checked / @pane_name_checked), so it is not due again for
	// another interval.
	checked func(target string)
}

func (r *run) windowInput() Input {
	in := Gather(r.panes, r.logs, r.prompts, r.folder)
	in.ClaudeName = r.claudeName
	in.Describe = r.describe
	return in
}

// shellInput is the input to name the --pane shell pane from, empty when
// it needs no name: locked, running Claude, nothing logged, already named
// by a model for this folder (the zsh trigger), or named by a model from
// this very input (unchanged: never a model call, --force included).
func (r *run) shellInput() (in Input, unchanged bool) {
	if r.spane == "" || r.opts[r.spane].Locked || (!r.autoPane && !r.force) {
		return Input{}, false
	}
	o := r.opts[r.spane]
	sin := ShellPaneInput(r.panes, r.spane, r.logs, r.folder)
	sin.Describe = r.describe
	if sin.Empty() {
		return sin, false
	}
	if o.Input == inputHash(sin) && o.Name != "" && !o.Fallback {
		return Input{}, true
	}
	if !r.force && !r.refresh && o.Name != "" && !o.Fallback && o.Key == sin.Key {
		return Input{}, false
	}
	return sin, false
}

// onlyUser reports whether pane is the window's only user pane: then the
// window's name and the pane's are one name.
func (r *run) onlyUser(pane string) bool {
	n, found := 0, false
	for _, p := range r.panes {
		if !p.Sidebar {
			n++
			found = found || p.ID == pane
		}
	}
	return n == 1 && found
}

// exec decides which names this run sets and sets them, with at most one
// model call per name and one call for a single-pane window's two names.
func (r *run) exec(d deps) int {
	called := false
	name := d.name
	d.name = func(target string, in Input) Result {
		called = true
		return name(target, in)
	}
	// keep reports whether a non-forced run must drop res: a fallback
	// never replaces a model's name (the model was only unavailable).
	keep := func(target string, res Result, modelNamed bool) bool {
		if !r.force && res.Fallback && modelNamed {
			logf("%s: fallback %q dropped, model name kept", target, res.Name)
			if r.refresh {
				d.checked(target)
			}
			return true
		}
		return false
	}
	in := r.windowInput()
	var pin Input
	if r.cpane != "" && !r.opts[r.cpane].Locked && (r.autoWin || r.force) {
		pin = PaneInput(r.panes, r.cpane, r.prompts, r.folder)
		pin.Describe = r.describe
		if pin.Prompt != "" && r.opts[r.cpane].Input == inputHash(pin) && r.opts[r.cpane].Name != "" {
			pin = Input{} // named by a model from this very prompt
			d.unchanged(r.cpane)
			if r.refresh {
				d.checked(r.cpane)
			}
		}
	}
	sin, same := r.shellInput()
	if same {
		d.unchanged(r.spane)
		if r.refresh {
			d.checked(r.spane)
		}
	}
	// A locked (hand-made) name is never replaced, --force included.
	nameWindow := !r.locked && !r.paneOnly && (r.autoWin || r.force)
	if r.auto && !r.force {
		if r.hasClaude {
			nameWindow = false // Claude windows are named from the prompt, by the hook
		}
		if r.nameKey != "" && r.nameKey == in.Key && !r.fallback {
			nameWindow = false // named by a model already, and the folder has not changed
		}
	}
	hash := inputHash(in)
	if r.refresh && !r.force {
		// Due by the clock: only new input counts, the folder may be the same.
		nameWindow = !r.locked && !r.paneOnly && r.autoWin
	}
	if in.Empty() {
		nameWindow = false // nothing to name from
	}
	if nameWindow && hash == r.lastInput && !r.fallback && r.winName != "" {
		// Named by a model from this very input (the run we waited for,
		// or any earlier one): no model call, --force included.
		nameWindow = false
		d.unchanged(r.win)
		if r.refresh {
			d.checked(r.win)
		}
		if pin.Prompt != "" && in.PromptPane == r.cpane && r.opts[r.cpane].Name == "" {
			// The window was named from this pane's very prompt: the pane
			// takes that name too, no call.
			d.setClaude(r.cpane, Result{Name: r.winName, Provider: "window"}, inputHash(pin))
			pin = Input{}
		}
	}
	if nameWindow && !r.force && hash == r.lastInput && !r.fallback && pin.Prompt != "" && in.PromptPane != r.cpane {
		nameWindow = false // the window's own input is unchanged: only the pane is new
	}
	refresh := false
	if pin.Prompt != "" && (!nameWindow || in.PromptPane != r.cpane) {
		if res := d.name(r.cpane, pin); res.Name != "" && !res.Fallback {
			d.setClaude(r.cpane, res, inputHash(pin))
			d.markNamed(r.cpane)
			refresh = true
		}
	}
	// A single-pane window: the pane takes the window's name. Named by a
	// model for this folder already: copy it, no call. Being named now:
	// one call below sets both.
	shared := false
	if !sin.Empty() && r.onlyUser(r.spane) {
		switch {
		case nameWindow:
			shared = true
		case !r.force && !r.locked && !r.fallback && r.winName != "" && r.nameKey == sin.Key:
			d.setShell(r.spane, Result{Name: r.winName, Provider: "window"}, sin.Key, inputHash(sin))
			refresh = true
			sin = Input{}
		}
	}
	paneNamed := func() bool { o := r.opts[r.spane]; return o.Name != "" && !o.Fallback }
	if !sin.Empty() && !shared {
		if res := d.name(r.spane, sin); !keep(r.spane, res, paneNamed()) {
			d.setShell(r.spane, res, sin.Key, inputHash(sin))
			refresh = refresh || res.Name != ""
		}
	}
	if nameWindow {
		res := d.name(r.win, in)
		if res.Name == "" {
			d.setInput(hash)
			if shared {
				d.setShell(r.spane, res, sin.Key, inputHash(sin))
			}
			if refresh {
				d.refresh()
			}
			return 1
		}
		if shared && !keep(r.spane, res, paneNamed()) {
			d.setShell(r.spane, res, sin.Key, inputHash(sin))
		}
		if keep(r.win, res, !r.fallback && r.nameKey != "" && r.winName != "") {
			if refresh {
				d.refresh()
			}
			return 0
		}
		d.setWindow(res, in.Key, hash)
		if !res.Fallback && in.PromptPane != "" {
			// Only a model name ends naming for this session; after a fallback
			// the next prompt tries again.
			d.markNamed(in.PromptPane)
			if in.PromptPane == r.cpane && pin.Prompt != "" {
				d.setClaude(r.cpane, res, inputHash(pin))
			}
		}
		refresh = true
	}
	if refresh {
		d.refresh()
	}
	if !called {
		return ExitNoCall
	}
	return 0
}

// markChecked records when a refresh last looked at a window (@N) or pane
// (%N) and kept its name.
func markChecked(target string) {
	if strings.HasPrefix(target, "@") {
		tmux.Run("set", "-w", "-t", target, "@name_checked", now())
		return
	}
	tmux.Run("set", "-p", "-t", target, "@pane_name_checked", now())
}

// applyShellPane names a shell pane unless someone locked it meanwhile,
// and records what it was named from. An empty name records the input
// only, so the same input is not tried again.
func applyShellPane(pane string, res Result, key, hash string) {
	input := "set -p -t " + pane + " @pane_name_input " + tmux.Quote(hash)
	if res.Name == "" {
		tmux.Run("if-shell", "-F", "1", input)
		return
	}
	cmds := []string{
		"set -p -t " + pane + " @pane_name " + tmux.Quote(res.Name),
		"set -p -t " + pane + " @pane_name_key " + tmux.Quote(key),
		"set -p -t " + pane + " @pane_name_at " + now(),
	}
	if res.Fallback {
		cmds = append(cmds, "set -p -t "+pane+" @pane_name_fallback 1")
	} else {
		cmds = append(cmds, "set -pu -t "+pane+" @pane_name_fallback")
	}
	cmds = append(cmds, searchOpts("-p", pane, "@pane", res)...)
	tmux.Run("if-shell", "-F", "1", input, ";", "if-shell", "-F", "-t", pane, "#{@pane_name_locked}", "", joinTmux(cmds))
}

// apply renames the window unless someone locked it meanwhile (the model
// call takes seconds), in one tmux command.
func apply(win string, res Result, key, hash string) {
	input := "set -w -t " + win + " @name_input " + tmux.Quote(hash)
	cmds := []string{
		"set -w -t " + win + " @name_at " + now(),
		"rename-window -t " + win + " -- " + tmux.Quote(tmux.EscapeFormat(res.Name)),
		// What the namer applied: a window name that differs from it was
		// set by hand outside the sidebar, and the sidebar locks it.
		"set -w -t " + win + " @name_applied " + tmux.Quote(res.Name),
		"set -w -t " + win + " automatic-rename off",
		"set -w -t " + win + " @name_key " + tmux.Quote(key),
	}
	if res.Fallback {
		cmds = append(cmds, "set -w -t "+win+" @name_fallback 1")
	} else {
		cmds = append(cmds, "set -wu -t "+win+" @name_fallback")
	}
	cmds = append(cmds, searchOpts("-w", win, "@name", res)...)
	tmux.Run("if-shell", "-F", "1", input, ";", "if-shell", "-F", "-t", win, "#{@name_locked}", "", joinTmux(cmds))
}

// applyPane sets a Claude pane's name unless someone locked it meanwhile,
// and records the prompt it came from and when (for the refresh). A model
// named it, so a shell name's bookkeeping goes.
func applyPane(pane string, res Result, hash string) {
	tmux.Run("if-shell", "-F", "-t", pane, "#{@pane_name_locked}", "", joinTmux(append([]string{
		"set -p -t " + pane + " @pane_name " + tmux.Quote(PaneLabel(res.Name)),
		"set -pu -t " + pane + " @pane_name_fallback",
		"set -pu -t " + pane + " @pane_name_key",
		"set -p -t " + pane + " @pane_name_input " + tmux.Quote(hash),
		"set -p -t " + pane + " @pane_name_at " + now(),
	}, searchOpts("-p", pane, "@pane", res)...)))
}

// searchOpts store a result's description and keywords for search
// (@pane_desc / @pane_keywords, @name_desc / @name_keywords for a window),
// in the same batch as the name. A result without them leaves the old.
func searchOpts(scope, target, prefix string, res Result) []string {
	var out []string
	if res.Desc != "" {
		out = append(out, "set "+scope+" -t "+target+" "+prefix+"_desc "+tmux.Quote(res.Desc))
	}
	if res.Keywords != "" {
		out = append(out, "set "+scope+" -t "+target+" "+prefix+"_keywords "+tmux.Quote(res.Keywords))
	}
	return out
}

// setNaming marks a window (@N) or pane (%N) as being named (@naming,
// the unix time it started), for the sidebar's spinner. The sidebar
// ignores and clears a mark older than NamingStale: a namer killed
// before its defer ran.
func setNaming(target string, on bool) {
	scope := "-p"
	if strings.HasPrefix(target, "@") {
		scope = "-w"
	}
	if on {
		tmux.Run("set", scope, "-t", target, "@naming", now())
	} else {
		tmux.Run("set", scope+"u", "-t", target, "@naming")
	}
}

// Outcome is the activity line for a naming result.
func Outcome(target string, res Result, tried []Attempt) (glyph, text string) {
	switch {
	case res.Name == "":
		return GlyphFail, "naming " + target + " failed"
	case res.Fallback && len(tried) > 0:
		why := "unavailable"
		if !errors.Is(tried[0].Err, ErrBackoff) && strings.Contains(tried[0].Err.Error(), "timed out") {
			why = "timeout"
		}
		return GlyphFallback, tried[0].Provider + " " + why + ", local “" + res.Name + "” " + target
	}
	return GlyphDone, "named " + target + " “" + res.Name + "”"
}

// NamingStale is the age at which an @naming mark is a leftover: no run
// holds it that long (one provider call is bounded by ClaudeTimeout).
const NamingStale = 2 * ClaudeTimeout

// skipLogEvery bounds the "unchanged" log lines: one per item per hour.
const skipLogEvery = time.Hour

// logSkip logs that a due name was skipped as unchanged, at most once per
// item per skipLogEvery (a marker file's time says when it last did).
func logSkip(socket, target string) {
	dir, err := ipc.EnsureDir()
	if err != nil {
		return
	}
	mark := filepath.Join(dir, "skiplog-"+ipc.ServerKey(socket)+"-"+strings.NewReplacer("@", "w", "%", "p").Replace(target))
	if st, err := os.Stat(mark); err == nil && time.Since(st.ModTime()) < skipLogEvery {
		return
	}
	WriteFile(mark, nil)
	logf("%s: refresh skipped: unchanged", target)
	LogActivity(GlyphSkip, target+" unchanged, no call")
}

// now is the time a name is recorded at (@name_at, @pane_name_at).
func now() string { return strconv.FormatInt(time.Now().Unix(), 10) }

// PaneLabel is a Claude pane's name for a task name.
func PaneLabel(task string) string { return "claude: " + task }

// markNamed records that a model named pane's Claude session.
func markNamed(socket string, panes []PaneInfo, pane string, prompts map[string]PromptEntry) {
	for _, p := range panes {
		if p.ID == pane {
			WriteFile(NamedFile(socket, p.ID), Record{Pid: p.Pid, Session: prompts[p.ID].Session}.Encode())
		}
	}
}

// joinTmux joins commands into one tmux command string.
func joinTmux(cmds []string) string { return strings.Join(cmds, " ; ") }

// markClaudePanes sets Claude on the panes running a Claude Code session
// and returns the first session's name. The pane id in the registry is
// trusted only when the pane's process is Claude or its parent (pane ids
// are per server).
func markClaudePanes(panes []PaneInfo) string {
	byPid := map[int]int{}
	for i, p := range panes {
		if !p.Sidebar {
			byPid[p.Pid] = i + 1
		}
	}
	name := ""
	for _, s := range claude.Load(claude.Dir()) {
		i := byPid[s.Pid]
		if i == 0 {
			i = byPid[claude.Ppid(s.Pid)]
		}
		if i == 0 {
			continue
		}
		panes[i-1].Claude = true
		if name == "" {
			name = s.Name
		}
	}
	return name
}

// inputHash identifies what a window was last named from (@name_input).
func inputHash(in Input) string {
	h := sha256.Sum256([]byte(in.Key + "\x00" + in.Text()))
	return hex.EncodeToString(h[:8])
}

// lockWait is how long a run waits for another run on the same window. The
// holder started first, so it has the OLDER input; the waiter must outlast a
// whole model call rather than be dropped. Once it has the lock it re-reads
// @name_input and proceeds only if its own input differs (or --force). Runs
// are detached background processes, so waiting costs nothing.
const lockWait = ClaudeTimeout + 3*time.Second

// lockWindow takes the per-window lock, waiting up to wait for a running
// namer. waited reports that another run held it (it may have named from
// the same input already).
func lockWindow(socket, win string, wait time.Duration) (unlock func(), waited, ok bool) {
	dir, err := ipc.EnsureDir()
	if err != nil {
		return nil, false, false
	}
	p := filepath.Join(dir, "namer-"+ipc.ServerKey(socket)+"-"+strings.TrimPrefix(win, "@")+".lock")
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, false, false
	}
	deadline := time.Now().Add(wait)
	for syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		waited = true
		if time.Now().After(deadline) {
			f.Close()
			return nil, true, false
		}
		time.Sleep(100 * time.Millisecond)
	}
	return func() { syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }, waited, true
}

// logf appends one line to namer.log, keeping the file small.
func logf(format string, a ...any) {
	f, err := ipc.OpenLog("namer.log", 64<<10, 32<<10)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().Format(time.RFC3339), fmt.Sprintf(format, a...))
}
