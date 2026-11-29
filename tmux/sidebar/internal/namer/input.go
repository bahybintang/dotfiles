package namer

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// MaxCommands is how many recent commands go to the model.
const MaxCommands = 10

// PaneInfo is one pane of the window as tmux reports it.
type PaneInfo struct {
	ID      string
	Active  bool
	Sidebar bool // owned by tmux-sidebar (@tmux_sidebar): never input
	Cmd     string
	Path    string
	Pid     int
}

// LogEntry is one logged command.
type LogEntry struct {
	Time int64
	Cwd  string
	Cmd  string
}

// PromptEntry is a stored Claude task prompt.
type PromptEntry struct {
	Text string
	Mod  time.Time
}

var shells = map[string]bool{"zsh": true, "bash": true, "sh": true, "fish": true, "dash": true, "ksh": true, "tcsh": true, "csh": true, "nu": true, "login": true}

var semver = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+`)

// IsClaudeCmd reports whether a pane's foreground command is Claude Code
// (it shows as "claude" or as its version number).
func IsClaudeCmd(cmd string) bool { return cmd == "claude" || semver.MatchString(cmd) }

// IsShellCmd reports whether cmd is an idle shell.
func IsShellCmd(cmd string) bool { return shells[strings.TrimPrefix(cmd, "-")] }

// Folder returns a display label and a stable key for path: the repository
// root's name and path when inside a git repo, else the folder.
func Folder(path, home string) (label, key string) {
	if path == "" {
		return "", ""
	}
	for d := path; ; {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return filepath.Base(d), d
		}
		p := filepath.Dir(d)
		if p == d {
			break
		}
		d = p
	}
	if path == home {
		return "~", path
	}
	return filepath.Base(path), path
}

// Gather merges what is known about a window's panes into one Input:
// the Claude prompt wins (the active pane's, else the newest); otherwise
// the last MaxCommands commands across all panes plus each pane's folder.
func Gather(panes []PaneInfo, logs map[string][]LogEntry, prompts map[string]PromptEntry, folder func(string) (string, string)) Input {
	var users []PaneInfo
	for _, p := range panes {
		if !p.Sidebar {
			users = append(users, p)
		}
	}
	// Active pane first; the rest keep tmux's order.
	sort.SliceStable(users, func(i, j int) bool { return users[i].Active && !users[j].Active })
	var in Input
	if len(users) == 0 {
		return in
	}
	seen := map[string]bool{}
	for _, p := range users {
		if l, _ := folder(p.Path); l != "" && !seen[l] {
			seen[l] = true
			in.Folders = append(in.Folders, l)
		}
	}
	ref := users[0]
	var best *PaneInfo
	for i, p := range users {
		pr, ok := prompts[p.ID]
		if !ok || strings.TrimSpace(pr.Text) == "" {
			continue
		}
		if best == nil || (p.Active && !best.Active) || (!best.Active && pr.Mod.After(prompts[best.ID].Mod)) {
			best = &users[i]
		}
	}
	if best != nil {
		in.Prompt = Redact(strings.TrimSpace(prompts[best.ID].Text))
		ref = *best
		if l, _ := folder(ref.Path); l != "" {
			in.Folders = append([]string{l}, without(in.Folders, l)...)
		}
	} else {
		var all []LogEntry
		for _, p := range users {
			all = append(all, logs[p.ID]...)
		}
		sort.SliceStable(all, func(i, j int) bool { return all[i].Time < all[j].Time })
		if len(all) > MaxCommands {
			all = all[len(all)-MaxCommands:]
		}
		for _, e := range all {
			in.Commands = append(in.Commands, Redact(e.Cmd))
		}
		if !IsShellCmd(ref.Cmd) && !IsClaudeCmd(ref.Cmd) {
			in.Fg = ref.Cmd
		}
	}
	_, in.Key = folder(ref.Path)
	return in
}

func without(xs []string, x string) []string {
	var out []string
	for _, v := range xs {
		if v != x {
			out = append(out, v)
		}
	}
	return out
}

// ParseLog reads a pane's command log ("<epoch>\t<cwd>\t<command>").
func ParseLog(text string) []LogEntry {
	var out []LogEntry
	for _, l := range strings.Split(text, "\n") {
		f := strings.SplitN(l, "\t", 3)
		if len(f) != 3 || strings.TrimSpace(f[2]) == "" {
			continue
		}
		t, _ := strconv.ParseInt(f[0], 10, 64)
		out = append(out, LogEntry{Time: t, Cwd: f[1], Cmd: f[2]})
	}
	return out
}
