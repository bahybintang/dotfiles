// Package hooks is the Claude Code hook entrypoint, `tmux-sidebar hook
// <event>`, for UserPromptSubmit, Stop, Notification, SessionStart and
// PostToolUse. It must never slow Claude down: two tmux calls at most, and
// naming runs in a detached process.
package hooks

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/claude"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ipc"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/namer"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/notify"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/tmux"
)

// Input is the part of Claude Code's hook JSON (stdin) we use.
type Input struct {
	SessionID        string `json:"session_id"`
	TranscriptPath   string `json:"transcript_path"`
	Cwd              string `json:"cwd"`
	HookEventName    string `json:"hook_event_name"`
	Prompt           string `json:"prompt"`            // UserPromptSubmit
	Message          string `json:"message"`           // Notification
	Title            string `json:"title"`             // Notification
	NotificationType string `json:"notification_type"` // Notification
	Source           string `json:"source"`            // SessionStart
}

// ParseInput decodes the hook JSON.
func ParseInput(b []byte) (Input, error) {
	var in Input
	err := json.Unmarshal(b, &in)
	return in, err
}

// attentionTypes are the Notification types that mean Claude is waiting
// on the user (a permission prompt or a question). idle_prompt is not one:
// it follows a finished turn, which Stop already marked done.
var attentionTypes = map[string]bool{
	"permission_prompt":      true,
	"elicitation_dialog":     true,
	"elicitation_url_dialog": true,
	"agent_needs_input":      true,
}

// NeedsAttention reports whether a Notification asks for the user.
func NeedsAttention(in Input) bool { return attentionTypes[in.NotificationType] }

// ShouldName decides whether a prompt names the window: the first real
// prompt of a session in this pane. named is the session id a model already
// named this pane for, have whether there is such a record (an empty
// session id counts once, so a hook input without one does not name on
// every prompt). Slash commands never name; /clear resets.
func ShouldName(prompt, sessionID, named string, have bool) (name, reset bool) {
	p := strings.TrimSpace(prompt)
	switch {
	case p == "/clear" || strings.HasPrefix(p, "/clear "):
		return false, true
	case p == "" || strings.HasPrefix(p, "/"):
		return false, false
	}
	return !have || named != sessionID, false
}

const maxPrompt = 4000

// Main is `tmux-sidebar hook [event]`. It always exits 0 and prints
// nothing (UserPromptSubmit stdout would be added to Claude's context).
func Main(args []string) int {
	if os.Getenv("TMUX_SIDEBAR_NAMER") == "1" || os.Getenv("TMUX") == "" {
		return 0
	}
	var event string
	if len(args) > 0 {
		event = args[0]
	}
	// PostToolUse runs after every tool call and its stdin carries the whole
	// tool output: it is never read (Claude does not need it drained).
	var in Input
	if event != "PostToolUse" {
		b, _ := io.ReadAll(io.LimitReader(os.Stdin, 8<<20))
		in, _ = ParseInput(b)
		if event == "" {
			event = in.HookEventName
		}
	}
	pane := os.Getenv("TMUX_PANE")
	if pane == "" {
		pane = paneFromRegistry()
	}
	if pane == "" {
		return 0
	}
	socket := tmux.SocketPath()
	switch event {
	case "SessionStart":
		if in.Source == "clear" || in.Source == "startup" {
			os.Remove(namer.NamedFile(socket, pane))
		}
		return 0
	case "PostToolUse":
		postToolUse(socket, pane)
		return 0
	case "Notification":
		if !NeedsAttention(in) {
			return 0
		}
	case "UserPromptSubmit", "Stop":
	default:
		return 0
	}
	q := []string{"display-message", "-p", "-t", pane, "#{window_id}\t#{session_name}\t#{@badge}\t#{pane_pid}\t#{window_name}"}
	if event != "UserPromptSubmit" {
		q = append(q, ";", "list-clients", "-F", notify.ClientFormat)
	}
	out, err := tmux.Run(q...)
	if err != nil {
		return 0
	}
	lines := tmux.Lines(out)
	if len(lines) == 0 {
		return 0
	}
	w := strings.SplitN(lines[0], "\t", 5)
	if len(w) != 5 {
		return 0
	}
	win, sess, badge, wname := w[0], w[1], w[2], w[4]
	panePid, _ := strconv.Atoi(w[3])
	clients := notify.ParseClients(lines[1:])
	var cmds []string
	switch event {
	case "UserPromptSubmit":
		if badge != "" {
			cmds = append(cmds, "set -wu -t "+win+" @badge")
		}
		namedPath := namer.NamedFile(socket, pane)
		rec, _, have := namer.ReadRecord(namedPath, panePid)
		name, reset := ShouldName(in.Prompt, in.SessionID, rec.Session, have)
		if reset {
			os.Remove(namedPath)
		}
		p := []rune(namer.Redact(strings.TrimSpace(in.Prompt)))
		if name && len(p) > 0 && panePid > 0 {
			if len(p) > maxPrompt {
				p = p[:maxPrompt]
			}
			namer.WriteFile(namer.PromptFile(socket, pane), namer.Record{Pid: panePid, Session: in.SessionID, Body: string(p)}.Encode())
			if in.SessionID == "" {
				// No id to tell sessions apart: one attempt per pane process.
				namer.WriteFile(namedPath, namer.Record{Pid: panePid}.Encode())
			}
			// The namer writes the named record itself, after a model name.
			spawn("name", "--window", win)
		}
	case "Stop":
		// An existing "!" stays: attention outranks done, and the question
		// Claude asked is still unanswered until the next prompt or tool run.
		if !notify.Watched(clients, win) && badge != "attention" {
			cmds = append(cmds, "set -w -t "+win+" @badge done")
		}
		cmds = append(cmds, notify.ToastCmds(clients, win, "✓ "+sess+" · "+wname+" finished")...)
		notify.Banner(clients, "Claude · "+sess, "✓ "+wname+" finished")
	case "Notification":
		if !notify.Watched(clients, win) {
			cmds = append(cmds, "set -w -t "+win+" @badge attention")
		}
		cmds = append(cmds, notify.ToastCmds(clients, win, "! "+sess+" · "+wname+" needs you")...)
		body := "! " + wname + " needs you"
		if in.Message != "" {
			body += ": " + in.Message
		}
		notify.Banner(clients, "Claude · "+sess, body)
	default:
		return 0
	}
	if len(cmds) > 0 {
		runCmds(cmds)
		ipc.Broadcast(ipc.ServerKey(socket), "refresh "+win)
	}
	return 0
}

// runCmds runs tmux command strings in one invocation through
// `if-shell -F 1`, so each string is parsed by tmux itself.
func runCmds(cmds []string) {
	var a []string
	for i, c := range cmds {
		if i > 0 {
			a = append(a, ";")
		}
		a = append(a, "if-shell", "-F", "1", c)
	}
	tmux.Run(a...)
}

// postToolUse clears the attention badge of the pane's window: Claude
// moved on after a permission prompt. One tmux call in the common case.
func postToolUse(socket, pane string) {
	out, err := tmux.Run("display-message", "-p", "-t", pane, "#{window_id}\t#{@badge}")
	if err != nil {
		return
	}
	win, badge, _ := strings.Cut(strings.TrimSpace(out), "\t")
	if badge != "attention" || win == "" {
		return
	}
	tmux.Run("set", "-wu", "-t", win, "@badge")
	ipc.Broadcast(ipc.ServerKey(socket), "refresh "+win)
}

// spawn starts `tmux-sidebar <args>` detached: its own session, no stdio,
// not waited for.
func spawn(args ...string) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if cmd.Start() == nil {
		cmd.Process.Release()
	}
}

// paneFromRegistry finds the pane through Claude's session file when
// $TMUX_PANE is missing: the hook's parent (or the shell's parent) is
// Claude, and ~/.claude/sessions/<pid>.json records "<sess>:@w.%p".
func paneFromRegistry() string {
	pid := os.Getppid()
	for i := 0; i < 3 && pid > 1; i++ {
		b, err := os.ReadFile(filepath.Join(claude.Dir(), strconv.Itoa(pid)+".json"))
		if err == nil {
			var s claude.Session
			if json.Unmarshal(b, &s) == nil && s.Pane() != "" {
				return s.Pane()
			}
		}
		pid = claude.Ppid(pid)
	}
	return ""
}
