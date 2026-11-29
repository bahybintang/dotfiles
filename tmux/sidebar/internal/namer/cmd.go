package namer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/claude"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ipc"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/tmux"
)

const usage = "usage: tmux-sidebar name (--window @N | --pane %N) [--claude-pane %N [--pane-only]] [--force] [--auto] [--print]"

// Main is `tmux-sidebar name`. It runs in the foreground; callers (Claude
// hooks, the zsh logger, the sidebar menu) start it in the background.
//
//	--force  also name a locked window, and unlock it
//	--auto   shell trigger: skip Claude windows and windows already named
//	         by a model for the same repo/folder
//	--print  print the name and the providers tried; change nothing
//	--claude-pane %N  also name that pane ("claude: <task>", @pane_name)
//	         from its own prompt, unless @pane_name_locked
//	--pane-only  with --claude-pane: leave the window's name alone
func Main(args []string) int {
	var win, pane, cpane string
	var force, auto, print, paneOnly bool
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

	out, err := tmux.Run("display-message", "-p", "-t", win, "#{@name_locked}\t#{@name_key}\t#{@name_fallback}\t#{@name_input}",
		";", "list-panes", "-t", win, "-F", "#{pane_id}\t#{pane_active}\t#{@tmux_sidebar}\t#{pane_pid}\t#{@pane_name_locked}\t#{pane_current_command}\t#{pane_current_path}",
		";", "list-panes", "-a", "-F", "live\t#{pane_id}")
	if err != nil {
		logf("%s: %v", win, err)
		return 1
	}
	lines := tmux.Lines(out)
	if len(lines) == 0 {
		return 1
	}
	opt := strings.Split(lines[0], "\t")
	for len(opt) < 4 {
		opt = append(opt, "")
	}
	locked, nameKey, fallback, lastInput := opt[0] == "1", opt[1], opt[2] == "1", opt[3]
	if locked && !force && !print && cpane == "" {
		return 0
	}
	var panes []PaneInfo
	paneLocked := map[string]bool{}
	live := map[string]bool{}
	for _, l := range lines[1:] {
		if id, ok := strings.CutPrefix(l, "live\t"); ok {
			live[id] = true
			continue
		}
		f := strings.SplitN(l, "\t", 7)
		if len(f) != 7 {
			continue
		}
		pid, _ := strconv.Atoi(f[3])
		paneLocked[f[0]] = f[4] == "1"
		panes = append(panes, PaneInfo{ID: f[0], Active: f[1] == "1", Sidebar: f[2] == "1", Pid: pid, Cmd: f[5], Path: f[6]})
	}
	if len(panes) > 0 && live[panes[0].ID] {
		CleanStale(socket, live)
	}
	claudeName := markClaudePanes(panes)
	logs := map[string][]LogEntry{}
	prompts := map[string]PromptEntry{}
	hasClaude := claudeName != ""
	for _, p := range panes {
		if p.Sidebar {
			continue
		}
		if r, _, ok := ReadRecord(CmdLogFile(socket, p.ID), p.Pid); ok {
			logs[p.ID] = ParseLog(r.Body)
		}
		if !p.RunsClaude() {
			continue // a prompt stored for an earlier Claude run in this pane is stale
		}
		hasClaude = true
		if r, st, ok := ReadRecord(PromptFile(socket, p.ID), p.Pid); ok {
			prompts[p.ID] = PromptEntry{Text: r.Body, Session: r.Session, Mod: st.ModTime()}
		}
	}
	home, _ := os.UserHomeDir()
	in := Gather(panes, logs, prompts, func(p string) (string, string) { return Folder(p, home) })
	in.ClaudeName = claudeName
	ids := LoadProviders(ConfigPath())
	// The pane named "claude: <task>" from its own prompt. When the window
	// is named from that same prompt below, one model call serves both.
	var pin Input
	if cpane != "" && !paneLocked[cpane] {
		pin = PaneInput(panes, cpane, prompts, func(p string) (string, string) { return Folder(p, home) })
	}
	nameWindow := !(locked && !force) && !paneOnly
	if auto && !force {
		if hasClaude {
			nameWindow = false // Claude windows are named from the prompt, by the hook
		}
		if nameKey != "" && nameKey == in.Key && !fallback {
			nameWindow = false // named by a model already, and the folder has not changed
		}
	}
	hash := inputHash(in)
	if in.Empty() || (waited && hash == lastInput && !force && !print) {
		nameWindow = false // nothing to name from, or the run we waited for used this input
	}
	if nameWindow && !force && !print && hash == lastInput && !fallback && pin.Prompt != "" && in.PromptPane != cpane {
		nameWindow = false // the window's own input is unchanged: only the pane is new
	}
	if pin.Prompt != "" && (!nameWindow || in.PromptPane != cpane) && !print {
		res, tried := Chain(context.Background(), ids, pin,
			func(id string) *Backoff { return &Backoff{Path: filepath.Join(ipc.Dir(), "backoff-"+id)} },
			time.Now)
		for _, a := range tried {
			logf("%s: %s skipped: %v", cpane, a.Provider, a.Err)
		}
		if res.Name != "" && !res.Fallback {
			logf("%s: %q by %s", cpane, res.Name, res.Provider)
			applyPane(cpane, res.Name)
			markNamed(socket, panes, cpane, prompts)
			ipc.Broadcast(ipc.ServerKey(socket), "refresh "+win)
		}
	}
	if !nameWindow && !print {
		return 0
	}
	start := time.Now()
	res, tried := Chain(context.Background(), ids, in,
		func(id string) *Backoff { return &Backoff{Path: filepath.Join(ipc.Dir(), "backoff-"+id)} },
		time.Now)
	took := time.Since(start).Round(time.Millisecond)
	if print {
		fmt.Print("input:\n" + in.Text())
		for _, a := range tried {
			fmt.Printf("skipped %s: %v\n", a.Provider, a.Err)
		}
		fmt.Printf("name: %q provider=%s fallback=%v (%s)\n", res.Name, res.Provider, res.Fallback, took)
		return 0
	}
	for _, a := range tried {
		logf("%s: %s skipped: %v", win, a.Provider, a.Err)
	}
	if res.Name == "" {
		tmux.Run("set", "-w", "-t", win, "@name_input", hash)
		return 1
	}
	logf("%s: %q by %s in %s", win, res.Name, res.Provider, took)
	apply(win, res, in.Key, hash, force)
	if !res.Fallback && in.PromptPane != "" {
		// Only a model name ends naming for this session; after a fallback
		// the next prompt tries again.
		markNamed(socket, panes, in.PromptPane, prompts)
		if in.PromptPane == cpane && pin.Prompt != "" {
			applyPane(cpane, res.Name)
		}
	}
	ipc.Broadcast(ipc.ServerKey(socket), "refresh "+win)
	return 0
}

// apply renames the window unless someone locked it meanwhile (the model
// call takes seconds), in one tmux command.
func apply(win string, res Result, key, hash string, force bool) {
	input := "set -w -t " + win + " @name_input " + tmux.Quote(hash)
	cmds := []string{
		"rename-window -t " + win + " -- " + tmux.Quote(tmux.EscapeFormat(res.Name)),
		"set -w -t " + win + " automatic-rename off",
		"set -w -t " + win + " @name_key " + tmux.Quote(key),
	}
	if res.Fallback {
		cmds = append(cmds, "set -w -t "+win+" @name_fallback 1")
	} else {
		cmds = append(cmds, "set -wu -t "+win+" @name_fallback")
	}
	if force {
		cmds = append([]string{"set -wu -t " + win + " @name_locked", input}, cmds...)
		tmux.Run("if-shell", "-F", "1", joinTmux(cmds))
		return
	}
	tmux.Run("if-shell", "-F", "1", input, ";", "if-shell", "-F", "-t", win, "#{@name_locked}", "", joinTmux(cmds))
}

// applyPane sets a pane's name unless someone locked it meanwhile.
func applyPane(pane, name string) {
	tmux.Run("if-shell", "-F", "-t", pane, "#{@pane_name_locked}", "",
		"set -p -t "+pane+" @pane_name "+tmux.Quote(PaneLabel(name)))
}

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
