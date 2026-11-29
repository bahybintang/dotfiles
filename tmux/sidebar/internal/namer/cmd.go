package namer

import (
	"context"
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

const usage = "usage: tmux-sidebar name (--window @N | --pane %N) [--force] [--auto] [--print]"

// Main is `tmux-sidebar name`. It runs in the foreground; callers (Claude
// hooks, the zsh logger, the sidebar menu) start it in the background.
//
//	--force  also name a locked window, and unlock it
//	--auto   shell trigger: skip Claude windows and windows already named
//	         by a model for the same repo/folder
//	--print  print the name and the providers tried; change nothing
func Main(args []string) int {
	var win, pane string
	var force, auto, print bool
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
	unlock, ok := lockWindow(socket, win)
	if !ok {
		return 0 // a run for this window is already going
	}
	defer unlock()

	out, err := tmux.Run("display-message", "-p", "-t", win, "#{@name_locked}\t#{@name_key}\t#{@name_fallback}",
		";", "list-panes", "-t", win, "-F", "#{pane_id}\t#{pane_active}\t#{@tmux_sidebar}\t#{pane_pid}\t#{pane_current_command}\t#{pane_current_path}")
	if err != nil {
		logf("%s: %v", win, err)
		return 1
	}
	lines := tmux.Lines(out)
	if len(lines) == 0 {
		return 1
	}
	opt := strings.Split(lines[0], "\t")
	for len(opt) < 3 {
		opt = append(opt, "")
	}
	locked, nameKey, fallback := opt[0] == "1", opt[1], opt[2] == "1"
	if locked && !force && !print {
		return 0
	}
	var panes []PaneInfo
	for _, l := range lines[1:] {
		f := strings.SplitN(l, "\t", 6)
		if len(f) != 6 {
			continue
		}
		pid, _ := strconv.Atoi(f[3])
		panes = append(panes, PaneInfo{ID: f[0], Active: f[1] == "1", Sidebar: f[2] == "1", Pid: pid, Cmd: f[4], Path: f[5]})
	}
	logs := map[string][]LogEntry{}
	prompts := map[string]PromptEntry{}
	hasClaude := false
	for _, p := range panes {
		if p.Sidebar {
			continue
		}
		if b, err := os.ReadFile(CmdLogFile(socket, p.ID)); err == nil {
			logs[p.ID] = ParseLog(string(b))
		}
		if st, err := os.Stat(PromptFile(socket, p.ID)); err == nil {
			b, _ := os.ReadFile(PromptFile(socket, p.ID))
			prompts[p.ID] = PromptEntry{Text: string(b), Mod: st.ModTime()}
		}
		if IsClaudeCmd(p.Cmd) {
			hasClaude = true
		}
	}
	home, _ := os.UserHomeDir()
	in := Gather(panes, logs, prompts, func(p string) (string, string) { return Folder(p, home) })
	if name, ok := claudeSession(panes); ok {
		hasClaude = true
		in.ClaudeName = name
	}
	if auto && !force {
		if hasClaude {
			return 0 // Claude windows are named from the prompt, by the hook
		}
		if nameKey != "" && nameKey == in.Key && !fallback {
			return 0 // named by a model already, and the folder has not changed
		}
	}
	if in.Empty() {
		return 0
	}
	ids := LoadProviders(ConfigPath())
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
		return 1
	}
	logf("%s: %q by %s in %s", win, res.Name, res.Provider, took)
	apply(win, res, in.Key, force)
	ipc.Broadcast(ipc.ServerKey(socket), "refresh "+win)
	return 0
}

// apply renames the window unless someone locked it meanwhile (the model
// call takes seconds), in one tmux command.
func apply(win string, res Result, key string, force bool) {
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
		cmds = append([]string{"set -wu -t " + win + " @name_locked"}, cmds...)
		tmux.Run("if-shell", "-F", "1", joinTmux(cmds))
		return
	}
	tmux.Run("if-shell", "-F", "-t", win, "#{@name_locked}", "", joinTmux(cmds))
}

// joinTmux joins commands into one tmux command string.
func joinTmux(cmds []string) string { return strings.Join(cmds, " ; ") }

// claudeSession finds the session name of a Claude Code process running in one of
// the panes. The pane id in the registry is trusted only when the pane's
// process is Claude or its parent (pane ids are per server).
func claudeSession(panes []PaneInfo) (string, bool) {
	byPid := map[int]bool{}
	for _, p := range panes {
		if !p.Sidebar {
			byPid[p.Pid] = true
		}
	}
	for _, s := range claude.Load(claude.Dir()) {
		if byPid[s.Pid] || byPid[claude.Ppid(s.Pid)] {
			return s.Name, true
		}
	}
	return "", false
}

// lockWindow takes a non-blocking per-window lock.
func lockWindow(socket, win string) (func(), bool) {
	os.MkdirAll(ipc.Dir(), 0o700)
	p := filepath.Join(ipc.Dir(), "namer-"+ipc.ServerKey(socket)+"-"+strings.TrimPrefix(win, "@")+".lock")
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return func() {}, true
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return nil, false
	}
	return func() { syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }, true
}

// logf appends one line to namer.log, keeping the file small.
func logf(format string, a ...any) {
	p := filepath.Join(ipc.Dir(), "namer.log")
	if st, err := os.Stat(p); err == nil && st.Size() > 64<<10 {
		os.Rename(p, p+".1")
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().Format(time.RFC3339), fmt.Sprintf(format, a...))
}
