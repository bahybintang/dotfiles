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
	Claude  bool // a Claude Code session runs in it (registry match)
}

// RunsClaude reports whether the pane runs Claude now: only then is its
// stored prompt current.
func (p PaneInfo) RunsClaude() bool { return p.Claude || IsClaudeCmd(p.Cmd) }

// LogEntry is one logged command.
type LogEntry struct {
	Time int64
	Cwd  string
	Cmd  string
}

// PromptEntry is a stored Claude task prompt.
type PromptEntry struct {
	Text    string
	Session string // Claude session id the prompt came from
	Mod     time.Time
	// From the pane's transcript (@claude_transcript), "" when it has
	// none or cannot be read: its latest ai-title and last-prompt.
	Title      string
	LastPrompt string
}

// withSession adds a Claude input's session title and the transcript's
// latest prompt (redacted, on one line) after its prompts. A latest
// prompt already among the prompts is not repeated.
func withSession(in Input, pr PromptEntry) Input {
	one := func(s string) string { return Redact(strings.Join(strings.Fields(s), " ")) }
	in.Title = one(pr.Title)
	if l := one(pr.LastPrompt); l != "" && !strings.Contains(strings.Join(strings.Fields(in.Prompt), " "), l) {
		in.LastPrompt = l
	}
	return in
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
// the Claude prompts win (the active pane's, else the newest), with that
// session's title and latest prompt, if its pane still runs Claude;
// otherwise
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
	redacted := map[string]string{}
	for i, p := range users {
		pr, ok := prompts[p.ID]
		if !ok || !p.RunsClaude() {
			continue
		}
		if redacted[p.ID] = Redact(strings.TrimSpace(pr.Text)); redacted[p.ID] == "" {
			continue
		}
		if best == nil || (p.Active && !best.Active) || (!best.Active && pr.Mod.After(prompts[best.ID].Mod)) {
			best = &users[i]
		}
	}
	if best != nil {
		in.Prompt = redacted[best.ID]
		in.PromptPane = best.ID
		in = withSession(in, prompts[best.ID])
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
			if c := Redact(e.Cmd); c != "" {
				in.Commands = append(in.Commands, c)
			}
		}
		in.Fg = steadyFg(in.Commands, ref.Cmd)
	}
	_, in.Key = folder(ref.Path)
	return in
}

// SummaryInput is what a window is named from: its user panes' names
// (names[pane id]), active pane first, empty ones skipped and each name
// once, and their folders. Empty when no pane has a name.
func SummaryInput(panes []PaneInfo, names map[string]string, folder func(string) (string, string)) Input {
	var users []PaneInfo
	for _, p := range panes {
		if !p.Sidebar {
			users = append(users, p)
		}
	}
	sort.SliceStable(users, func(i, j int) bool { return users[i].Active && !users[j].Active })
	var in Input
	seen, seenF := map[string]bool{}, map[string]bool{}
	for _, p := range users {
		if n := strings.TrimSpace(names[p.ID]); n != "" && !seen[n] {
			seen[n] = true
			in.PaneNames = append(in.PaneNames, n)
		}
	}
	if len(in.PaneNames) == 0 {
		return Input{}
	}
	for _, p := range users {
		if l, _ := folder(p.Path); l != "" && !seenF[l] {
			seenF[l] = true
			in.Folders = append(in.Folders, l)
		}
	}
	_, in.Key = folder(users[0].Path)
	return in
}

// WindowName is a pane's name as a window's: a Claude pane's
// "claude: <task>" label without its prefix.
func WindowName(pane string) string { return strings.TrimPrefix(pane, PaneLabel("")) }

// PaneInput is the input to name one Claude pane from: its own prompts,
// its session's title and latest prompt, and its folder. Empty when the pane has no current prompt.
func PaneInput(panes []PaneInfo, pane string, prompts map[string]PromptEntry, folder func(string) (string, string)) Input {
	for _, p := range panes {
		if p.ID != pane || p.Sidebar || !p.RunsClaude() {
			continue
		}
		pr, ok := prompts[p.ID]
		if !ok {
			break
		}
		in := Input{Prompt: Redact(strings.TrimSpace(pr.Text)), PromptPane: p.ID}
		if in.Prompt == "" {
			return Input{}
		}
		in = withSession(in, pr)
		l, key := folder(p.Path)
		if l != "" {
			in.Folders = []string{l}
		}
		in.Key = key
		return in
	}
	return Input{}
}

// ShellPaneInput is the input to name one shell pane from: its own last
// MaxCommands commands, its foreground command and its folder, never a
// sibling's. Empty for a sidebar pane, a pane running Claude (its prompt
// names it), an unknown pane, or a pane with no logged command.
func ShellPaneInput(panes []PaneInfo, pane string, logs map[string][]LogEntry, folder func(string) (string, string)) Input {
	for _, p := range panes {
		if p.ID != pane || p.Sidebar || p.RunsClaude() {
			continue
		}
		var in Input
		ls := logs[p.ID]
		if len(ls) > MaxCommands {
			ls = ls[len(ls)-MaxCommands:]
		}
		for _, e := range ls {
			if c := Redact(e.Cmd); c != "" {
				in.Commands = append(in.Commands, c)
			}
		}
		if len(in.Commands) == 0 {
			return Input{}
		}
		in.Fg = steadyFg(in.Commands, p.Cmd)
		l, key := folder(p.Path)
		if l != "" {
			in.Folders = []string{l}
		}
		in.Key = key
		return in
	}
	return Input{}
}

// steadyFg is the foreground command worth naming from: only when no
// command was logged (a pane started with a program). With commands
// logged, the program running is the last of them or its child, and
// pane_current_command flips between the shell and whatever a loop or
// script runs right now: in the input, that changed its hash between two
// runs with nothing new, and each run called the model again.
func steadyFg(cmds []string, cmd string) string {
	if len(cmds) > 0 || IsShellCmd(cmd) || IsClaudeCmd(cmd) {
		return ""
	}
	return cmd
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
		f := strings.SplitN(l, "\t", 3) // the record header has no tabs
		if len(f) != 3 || strings.TrimSpace(f[2]) == "" {
			continue
		}
		t, _ := strconv.ParseInt(f[0], 10, 64)
		out = append(out, LogEntry{Time: t, Cwd: f[1], Cmd: f[2]})
	}
	return out
}
