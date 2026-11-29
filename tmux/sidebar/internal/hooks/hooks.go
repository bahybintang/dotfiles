// Package hooks is the Claude Code hook entrypoint, `tmux-sidebar hook
// <event>`. The hooks own each Claude pane's state in pane options, which
// the sidebar reads in its snapshot. A hook must never slow Claude down:
// two tmux calls at most, and naming runs in a detached process.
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
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/claude"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ipc"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/jobs"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/namer"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/notify"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/settings"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/tmux"
)

// Input is the part of Claude Code's hook JSON (stdin) we use.
type Input struct {
	SessionID            string `json:"session_id"`
	TranscriptPath       string `json:"transcript_path"`
	Cwd                  string `json:"cwd"`
	HookEventName        string `json:"hook_event_name"`
	Prompt               string `json:"prompt"`                 // UserPromptSubmit
	Message              string `json:"message"`                // Notification
	Title                string `json:"title"`                  // Notification
	NotificationType     string `json:"notification_type"`      // Notification
	Source               string `json:"source"`                 // SessionStart
	LastAssistantMessage text   `json:"last_assistant_message"` // Stop
	ErrorType            text   `json:"error_type"`             // StopFailure
	Error                text   `json:"error"`
	ErrorMessage         text   `json:"error_message"`
	ErrorDetails         text   `json:"error_details"`
}

// text is a JSON string, or "" for anything else (an object, a number):
// fields whose shape we do not control must not fail the whole decode.
type text string

func (t *text) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*t = text(s)
	}
	return nil
}

// ParseInput decodes the hook JSON.
func ParseInput(b []byte) (Input, error) {
	var in Input
	err := json.Unmarshal(b, &in)
	return in, err
}

// metaNotifications change nothing: idle_prompt follows a turn Stop has
// already handled, auth_success is not about the task.
var metaNotifications = map[string]bool{"idle_prompt": true, "auth_success": true}

// NeedsAttention reports whether a Notification asks for the user.
func NeedsAttention(in Input) bool { return !metaNotifications[in.NotificationType] }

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

// keepPrompt reports whether a prompt is the user's task: not a slash
// command, not text injected by a tool.
func keepPrompt(prompt string) bool {
	p := strings.TrimSpace(prompt)
	return p != "" && !strings.HasPrefix(p, "/") && !injected(prompt)
}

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
	st := State{Pane: pane}
	switch event {
	case "SessionStart", "SessionEnd":
		if event == "SessionStart" && (in.Source == "clear" || in.Source == "startup") {
			os.Remove(namer.NamedFile(socket, pane))
		}
		if cmds := Plan(event, st, in, nil, time.Now()); len(cmds) > 0 {
			runCmds(cmds)
		}
		ipc.Broadcast(ipc.ServerKey(socket), "refresh")
		return 0
	case "Notification":
		if !NeedsAttention(in) {
			return 0
		}
	case "UserPromptSubmit", "Stop", "StopFailure", "PostToolUse":
	default:
		return 0
	}
	q := []string{"display-message", "-p", "-t", pane, stateFormat}
	if event != "UserPromptSubmit" && event != "PostToolUse" {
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
	st, ok := parseState(lines[0], pane)
	if !ok {
		return 0
	}
	clients := notify.ParseClients(lines[1:])
	toasts, banner := jobOn(st.Toasts, jobs.Toasts), jobOn(st.Banner, jobs.DesktopBanner)
	cmds := Plan(event, st, in, clients, time.Now())
	if !toasts {
		cmds = WithoutToasts(cmds)
	}
	switch event {
	case "UserPromptSubmit":
		namedPath := namer.NamedFile(socket, pane)
		rec, _, have := namer.ReadRecord(namedPath, st.PanePid)
		name, reset := ShouldName(in.Prompt, in.SessionID, rec.Session, have)
		if reset {
			os.Remove(namedPath)
		}
		p := []rune(namer.Redact(strings.TrimSpace(in.Prompt)))
		if len(p) > maxPrompt {
			p = p[:maxPrompt]
		}
		if keepPrompt(in.Prompt) && len(p) > 0 && st.PanePid > 0 {
			// Every prompt goes into the pane's ring of recent prompts (a
			// new session starts it over): the name follows the current
			// task, and a refresh or R sees a new prompt as new input.
			path := namer.PromptFile(socket, pane)
			body := ""
			if old, _, ok := namer.ReadRecord(path, st.PanePid); ok && old.Session == in.SessionID {
				body = old.Body
			}
			namer.WriteFile(path, namer.Record{Pid: st.PanePid, Session: in.SessionID, Body: namer.AddPrompt(body, string(p))}.Encode())
		}
		if name && len(p) > 0 && st.PanePid > 0 && !injected(in.Prompt) {
			if in.SessionID == "" {
				// No id to tell sessions apart: one attempt per pane process.
				namer.WriteFile(namedPath, namer.Record{Pid: st.PanePid}.Encode())
			}
			// The namer writes the named record itself, after a model name.
			// It names this pane ("claude: <task>") and the window.
			spawn("name", "--window", st.Window, "--claude-pane", pane)
		}
	case "StopFailure":
		namer.LogActivity(namer.GlyphFail, "claude "+st.WindowName+" failed: "+string(in.ErrorType))
	case "Stop":
		namer.LogActivity("!", "claude "+st.WindowName+" finished")
		if banner {
			notify.Banner(clients, "Claude · "+st.Session, "✓ "+st.WindowName+" finished")
		}
	case "Notification":
		namer.LogActivity("!", "claude "+st.WindowName+" needs you")
		if banner {
			notify.Banner(clients, "Claude · "+st.Session, NoticeBody(st, in))
		}
	}
	if len(cmds) > 0 {
		runCmds(cmds)
		ipc.Broadcast(ipc.ServerKey(socket), "refresh "+st.Window)
	}
	return 0
}

// WithoutToasts drops the toast commands (notify.ToastCmds) from a plan:
// the settings turned toasts off.
func WithoutToasts(cmds []string) []string {
	out := cmds[:0:0]
	for _, c := range cmds {
		if !strings.HasPrefix(c, "display-message -c ") {
			out = append(out, c)
		}
	}
	return out
}

// stateFormat is what a hook reads about its pane, in one tmux call. The
// window name is last: it may hold anything.
const stateFormat = "#{window_id}\t#{session_name}\t#{@badge}\t#{pane_pid}\t#{@pane_badge}\t#{pane_active}\t#{@pane_status}\t#{@pane_started_at}\t#{@tmux_sidebar_job_toasts_enabled}\t#{@tmux_sidebar_job_desktop_banner_enabled}\t#{window_name}"

// State is the hook's pane and window as tmux reported them.
type State struct {
	Pane, Window, Session, WindowName string
	Badge, PaneBadge                  string // @badge of the window, @pane_badge of the pane
	Status, StartedAt                 string // @pane_status, @pane_started_at
	PanePid                           int
	PaneActive                        bool
	// The toasts and desktop banner job switches as the sidebar mirrored
	// them ("1", "0", or "" when no sidebar did: the settings file).
	Toasts, Banner string
}

// jobOn reads a mirrored job switch, falling back to the settings file.
func jobOn(mirrored, id string) bool {
	if mirrored != "" {
		return mirrored != "0"
	}
	return settings.Load().JobOn(id)
}

func parseState(l, pane string) (State, bool) {
	f := strings.SplitN(l, "\t", 11)
	if len(f) != 11 {
		return State{}, false
	}
	pid, _ := strconv.Atoi(f[3])
	return State{Pane: pane, Window: f[0], Session: f[1], Badge: f[2], PanePid: pid,
		PaneBadge: f[4], PaneActive: f[5] == "1", Status: f[6], StartedAt: f[7],
		Toasts: f[8], Banner: f[9], WindowName: f[10]}, true
}

// maxPreview bounds a prompt or reply kept in @pane_prompt (the sidebar
// shows two lines of it at most).
const maxPreview = 200

// Preview is s redacted, on one line, without "|", cut for @pane_prompt.
func Preview(s string) string {
	p := strings.ReplaceAll(namer.Redact(strings.TrimSpace(s)), "|", " ")
	p = strings.Join(strings.Fields(p), " ")
	if r := []rune(p); len(r) > maxPreview {
		p = string(r[:maxPreview]) + "…"
	}
	return p
}

// NoticeBody is the desktop banner for a Notification. The message is
// redacted like a prompt: it can quote a command or a path with a secret.
func NoticeBody(st State, in Input) string {
	body := "! " + st.WindowName + " needs you"
	if m := Preview(in.Message); m != "" {
		body += ": " + m
	}
	return body
}

// injected reports a prompt Claude Code wrote itself (reminders, task
// notifications), which says nothing about the task. Only a prompt that
// starts with the tag: a user may paste one into a real prompt.
func injected(p string) bool {
	p = strings.TrimSpace(p)
	// Messages Claude Code injects as prompts: harness reminders, background
	// task notices, and messages relayed from subagents or other sessions.
	for _, tag := range []string{"<system-reminder>", "<task-notification>", "<agent-message", "<cross-session-message"} {
		if strings.HasPrefix(p, tag) {
			return true
		}
	}
	return false
}

// Pane options the hooks own; SessionEnd removes them all.
var paneState = []string{"@pane_status", "@pane_attention", "@pane_wait_reason", "@pane_prompt", "@pane_prompt_source", "@pane_started_at", "@pane_badge", "@claude_transcript"}

// Plan is the tmux commands an event runs. Pane state: running from a
// prompt (or a tool use after a wait or an error: no hook fires when a
// permission is granted), waiting on a Notification, idle on Stop and on
// SessionStart other than compact,
// error on StopFailure, gone on SessionEnd. Badges keep their meaning: set
// only where nobody looks (the window when no focused client views it, the
// pane when it is also not the current one), cleared by the next prompt.
func Plan(event string, st State, in Input, clients []notify.Client, now time.Time) []string {
	win, pane := st.Window, st.Pane
	set := func(opt, val string) string { return "set -p -t " + pane + " " + opt + " " + tmux.Quote(val) }
	unset := func(opts ...string) []string {
		var out []string
		for _, o := range opts {
			out = append(out, "set -pu -t "+pane+" "+o)
		}
		return out
	}
	// clearName drops a model's pane name (and the namer's bookkeeping for
	// it); a name the user typed stays.
	clearName := "if -F -t " + pane + " '#{@pane_name_locked}' '' 'set -pu -t " + pane + " @pane_name ; set -pu -t " + pane +
		" @pane_name_fallback ; set -pu -t " + pane + " @pane_name_key ; set -pu -t " + pane + " @pane_name_input'"
	secs := strconv.FormatInt(now.Unix(), 10)
	// The transcript the sidebar's search reads (SPEC §5b): its path as
	// Claude gave it, kept while the session runs.
	transcript := func() []string {
		if p := strings.TrimSpace(in.TranscriptPath); p != "" && filepath.IsAbs(p) && strings.HasSuffix(p, ".jsonl") {
			return []string{set("@claude_transcript", p)}
		}
		return nil
	}
	winWatched := notify.Watched(clients, win)
	paneWatched := winWatched && st.PaneActive
	var cmds []string
	switch event {
	case "SessionStart":
		cmds = append(cmds, transcript()...)
		switch in.Source {
		case "startup", "clear", "": // "": a Claude Code too old to say
			cmds = append(cmds, set("@pane_status", "idle"))
			cmds = append(cmds, unset("@pane_attention", "@pane_wait_reason", "@pane_prompt", "@pane_prompt_source", "@pane_started_at", "@pane_badge")...)
			if in.Source == "startup" {
				// A shell pane's model name is not this session's: the
				// first prompt names it "claude: <task>".
				cmds = append(cmds, clearName)
			}
		case "resume": // a new process on an old conversation: its last prompt still says what it is about
			cmds = append(cmds, set("@pane_status", "idle"))
			cmds = append(cmds, unset("@pane_attention", "@pane_wait_reason", "@pane_started_at", "@pane_badge")...)
		}
		// compact (and anything new) fires mid-turn: the turn's state stands.
	case "SessionEnd":
		cmds = append(cmds, unset(paneState...)...)
		// A model's "claude: <task>" name ends with the session; a name
		// the user typed stays.
		cmds = append(cmds, clearName)
	case "UserPromptSubmit":
		if st.Badge != "" {
			cmds = append(cmds, "set -wu -t "+win+" @badge")
		}
		cmds = append(cmds, set("@pane_status", "running"), set("@pane_started_at", secs))
		cmds = append(cmds, transcript()...)
		cmds = append(cmds, unset("@pane_attention", "@pane_wait_reason", "@pane_badge")...)
		p := strings.TrimSpace(in.Prompt)
		switch {
		case p == "/clear" || strings.HasPrefix(p, "/clear "):
			cmds = append(cmds, unset("@pane_prompt", "@pane_prompt_source")...)
		case p != "" && !strings.HasPrefix(p, "/") && !injected(p):
			if pv := Preview(p); pv != "" {
				cmds = append(cmds, set("@pane_prompt", pv), set("@pane_prompt_source", "user"))
			}
		}
	case "PostToolUse":
		if st.Status == "idle" {
			break // late, after Stop: an attention badge Stop kept stays too
		}
		if st.Badge == "attention" {
			cmds = append(cmds, "set -wu -t "+win+" @badge")
		}
		if st.PaneBadge == "attention" {
			cmds = append(cmds, unset("@pane_badge")...)
		}
		// Only out of a wait (no hook fires when a permission is granted) or
		// an error. A PostToolUse that lands after Stop is late, not a new turn.
		if st.Status == "waiting" || st.Status == "error" || st.Status == "" {
			cmds = append(cmds, set("@pane_status", "running"))
			cmds = append(cmds, unset("@pane_attention", "@pane_wait_reason")...)
			if st.StartedAt == "" {
				cmds = append(cmds, set("@pane_started_at", secs))
			}
		}
	case "Notification":
		cmds = append(cmds, set("@pane_status", "waiting"), set("@pane_attention", "1"))
		if r := Preview(in.NotificationType); r != "" {
			cmds = append(cmds, set("@pane_wait_reason", r))
		} else {
			cmds = append(cmds, unset("@pane_wait_reason")...)
		}
		if !winWatched {
			cmds = append(cmds, "set -w -t "+win+" @badge attention")
		}
		if !paneWatched {
			cmds = append(cmds, set("@pane_badge", "attention"))
		}
		cmds = append(cmds, notify.ToastCmds(clients, win, "! "+st.Session+" · "+st.WindowName+" needs you")...)
	case "Stop":
		cmds = append(cmds, set("@pane_status", "idle"))
		cmds = append(cmds, unset("@pane_attention", "@pane_wait_reason", "@pane_started_at")...)
		if r := Preview(string(in.LastAssistantMessage)); r != "" {
			cmds = append(cmds, set("@pane_prompt", r), set("@pane_prompt_source", "response"))
		}
		// An existing "!" stays: attention outranks done, and the question
		// Claude asked is still unanswered until the next prompt or tool run.
		if !winWatched && st.Badge != "attention" {
			cmds = append(cmds, "set -w -t "+win+" @badge done")
		}
		if !paneWatched && st.PaneBadge != "attention" {
			cmds = append(cmds, set("@pane_badge", "done"))
		}
		cmds = append(cmds, notify.ToastCmds(clients, win, "✓ "+st.Session+" · "+st.WindowName+" finished")...)
	case "StopFailure":
		reason := "error"
		for _, r := range []text{in.ErrorType, in.Error, in.ErrorMessage, in.ErrorDetails} {
			if p := Preview(string(r)); p != "" {
				reason = p
				break
			}
		}
		cmds = append(cmds, set("@pane_status", "error"), set("@pane_wait_reason", reason))
		cmds = append(cmds, unset("@pane_attention", "@pane_started_at")...)
		cmds = append(cmds, notify.ToastCmds(clients, win, "✕ "+st.Session+" · "+st.WindowName+" failed: "+reason)...)
	}
	return cmds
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
