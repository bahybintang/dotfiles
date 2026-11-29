package hooks

import (
	"strings"
	"testing"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/notify"
)

func TestParseInput(t *testing.T) {
	in, err := ParseInput([]byte(`{"session_id":"abc123","transcript_path":"/t.jsonl","cwd":"/w","permission_mode":"default","hook_event_name":"UserPromptSubmit","prompt":"Write a function"}`))
	if err != nil || in.SessionID != "abc123" || in.Prompt != "Write a function" || in.HookEventName != "UserPromptSubmit" || in.Cwd != "/w" {
		t.Fatalf("%+v %v", in, err)
	}
	in, _ = ParseInput([]byte(`{"session_id":"abc123","hook_event_name":"Notification","message":"Claude needs your permission","notification_type":"permission_prompt"}`))
	if !NeedsAttention(in) || in.Message != "Claude needs your permission" {
		t.Fatalf("%+v", in)
	}
	in, _ = ParseInput([]byte(`{"hook_event_name":"Notification","notification_type":"idle_prompt"}`))
	if NeedsAttention(in) {
		t.Fatal("idle_prompt is not attention")
	}
	in, _ = ParseInput([]byte(`{"hook_event_name":"Stop","stop_hook_active":true,"last_assistant_message":"done","background_tasks":[]}`))
	if in.HookEventName != "Stop" {
		t.Fatalf("%+v", in)
	}
	in, _ = ParseInput([]byte(`{"hook_event_name":"SessionStart","source":"clear"}`))
	if in.Source != "clear" {
		t.Fatalf("%+v", in)
	}
	if _, err := ParseInput([]byte(`{`)); err == nil {
		t.Fatal("bad json accepted")
	}
}

func TestShouldName(t *testing.T) {
	cases := []struct {
		prompt, sid, named string
		have               bool
		name, reset        bool
	}{
		{"fix the login bug", "s1", "", false, true, false},
		{"and also the tests", "s1", "s1", true, false, false},
		{"new session prompt", "s2", "s1", true, true, false},
		{"/clear", "s1", "s1", true, false, true},
		{"/model haiku", "s1", "", false, false, false},
		{"   ", "s1", "", false, false, false},
		// no session id: the first prompt names, later ones do not
		{"first prompt", "", "", false, true, false},
		{"second prompt", "", "", true, false, false},
	}
	for _, c := range cases {
		n, r := ShouldName(c.prompt, c.sid, c.named, c.have)
		if n != c.name || r != c.reset {
			t.Errorf("ShouldName(%q,%q,%q,%v) = %v,%v want %v,%v", c.prompt, c.sid, c.named, c.have, n, r, c.name, c.reset)
		}
	}
}

func plan(event string, st State, in Input, cs []notify.Client) string {
	return strings.Join(Plan(event, st, in, cs, time.Unix(1800000000, 0)), "\n")
}

func TestPlanPaneState(t *testing.T) {
	st := State{Pane: "%5", Window: "@2", Session: "base", WindowName: "api"}
	away := []notify.Client{{Name: "c", Flags: "focused", Window: "@1"}}
	here := []notify.Client{{Name: "c", Flags: "focused", Window: "@2"}}
	cases := []struct {
		name, event string
		st          State
		in          Input
		cs          []notify.Client
		has, hasNot []string
	}{
		{"prompt starts running", "UserPromptSubmit", State{Pane: "%5", Window: "@2", Badge: "done", PaneBadge: "attention"}, Input{Prompt: "fix the  login\nbug | now"}, nil,
			[]string{"set -wu -t @2 @badge", "set -p -t %5 @pane_status 'running'", "set -p -t %5 @pane_started_at '1800000000'",
				"set -pu -t %5 @pane_attention", "set -pu -t %5 @pane_wait_reason", "set -pu -t %5 @pane_badge",
				"set -p -t %5 @pane_prompt 'fix the login bug now'", "set -p -t %5 @pane_prompt_source 'user'"}, nil},
		{"injected prompt not stored", "UserPromptSubmit", st, Input{Prompt: "<task-notification>done</task-notification>"}, nil,
			[]string{"set -p -t %5 @pane_status 'running'"}, []string{"@pane_prompt '"}},
		{"slash command keeps the prompt", "UserPromptSubmit", st, Input{Prompt: "/model haiku"}, nil, nil, []string{"@pane_prompt"}},
		{"clear drops the prompt", "UserPromptSubmit", st, Input{Prompt: "/clear"}, nil, []string{"set -pu -t %5 @pane_prompt"}, nil},
		{"secrets are redacted", "UserPromptSubmit", st, Input{Prompt: "use token ghp_abcdefghijklmnopqrstuvwxyz0123456789"}, nil, nil, []string{"ghp_abcdefghijklmnopqrstuvwxyz0123456789"}},
		{"permission prompt waits", "Notification", st, Input{NotificationType: "permission_prompt"}, away,
			[]string{"set -p -t %5 @pane_status 'waiting'", "set -p -t %5 @pane_attention '1'", "set -p -t %5 @pane_wait_reason 'permission_prompt'",
				"set -w -t @2 @badge attention", "set -p -t %5 @pane_badge 'attention'"}, nil},
		{"watched pane gets no badge", "Notification", State{Pane: "%5", Window: "@2", PaneActive: true}, Input{NotificationType: "permission_prompt"}, here,
			[]string{"set -p -t %5 @pane_status 'waiting'"}, []string{"@badge attention", "@pane_badge"}},
		{"other pane of a watched window gets one", "Notification", st, Input{NotificationType: "elicitation_dialog"}, here,
			[]string{"set -p -t %5 @pane_badge 'attention'"}, []string{"@badge attention"}},
		{"stop goes idle and keeps the reply", "Stop", st, Input{LastAssistantMessage: "All tests pass."}, away,
			[]string{"set -p -t %5 @pane_status 'idle'", "set -pu -t %5 @pane_started_at", "set -p -t %5 @pane_prompt 'All tests pass.'",
				"set -p -t %5 @pane_prompt_source 'response'", "set -w -t @2 @badge done", "set -p -t %5 @pane_badge 'done'"}, nil},
		{"stop keeps an attention badge", "Stop", State{Pane: "%5", Window: "@2", Badge: "attention", PaneBadge: "attention"}, Input{}, away,
			nil, []string{"@badge done", "@pane_badge done"}},
		{"tool use after a wait runs again", "PostToolUse", State{Pane: "%5", Window: "@2", Status: "waiting", Badge: "attention", PaneBadge: "attention"}, Input{}, nil,
			[]string{"set -p -t %5 @pane_status 'running'", "set -pu -t %5 @pane_attention", "set -pu -t %5 @pane_wait_reason",
				"set -p -t %5 @pane_started_at '1800000000'", "set -wu -t @2 @badge", "set -pu -t %5 @pane_badge"}, nil},
		{"tool use while running writes nothing", "PostToolUse", State{Pane: "%5", Window: "@2", Status: "running", StartedAt: "1"}, Input{}, nil, nil, []string{"set"}},
		{"failure", "StopFailure", st, Input{ErrorType: "rate_limit"}, away,
			[]string{"set -p -t %5 @pane_status 'error'", "set -p -t %5 @pane_wait_reason 'rate_limit'", "set -pu -t %5 @pane_started_at"}, nil},
		{"session start resets", "SessionStart", State{Pane: "%5"}, Input{Source: "startup"}, nil,
			[]string{"set -p -t %5 @pane_status 'idle'", "set -pu -t %5 @pane_prompt", "set -pu -t %5 @pane_started_at", "set -pu -t %5 @pane_badge",
				"if -F -t %5 '#{@pane_name_locked}' '' 'set -pu -t %5 @pane_name ; set -pu -t %5 @pane_name_fallback ; set -pu -t %5 @pane_name_key ; set -pu -t %5 @pane_name_input'"}, nil},
		{"clear resets", "SessionStart", State{Pane: "%5"}, Input{Source: "clear"}, nil,
			[]string{"set -p -t %5 @pane_status 'idle'", "set -pu -t %5 @pane_prompt", "set -pu -t %5 @pane_prompt_source"}, nil},
		{"resume goes idle and keeps the prompt", "SessionStart", State{Pane: "%5"}, Input{Source: "resume"}, nil,
			[]string{"set -p -t %5 @pane_status 'idle'", "set -pu -t %5 @pane_started_at", "set -pu -t %5 @pane_badge"}, []string{"@pane_prompt"}},
		{"compact changes nothing", "SessionStart", State{Pane: "%5", Status: "running"}, Input{Source: "compact"}, nil, nil, []string{"set"}},
		{"late tool use after stop changes nothing", "PostToolUse", State{Pane: "%5", Window: "@2", Status: "idle", Badge: "attention", PaneBadge: "attention"}, Input{}, nil, nil, []string{"set"}},
		{"tool use after an error runs again", "PostToolUse", State{Pane: "%5", Window: "@2", Status: "error"}, Input{}, nil,
			[]string{"set -p -t %5 @pane_status 'running'", "set -pu -t %5 @pane_wait_reason"}, nil},
		{"tool use with no state yet runs", "PostToolUse", State{Pane: "%5", Window: "@2"}, Input{}, nil,
			[]string{"set -p -t %5 @pane_status 'running'"}, nil},
		{"tag inside a real prompt is kept", "UserPromptSubmit", st, Input{Prompt: "why does <system-reminder> show up"}, nil,
			[]string{"set -p -t %5 @pane_prompt 'why does <system-reminder> show up'"}, nil},
		{"indented reminder is injected", "UserPromptSubmit", st, Input{Prompt: "\n  <system-reminder>x</system-reminder>"}, nil, nil, []string{"@pane_prompt '"}},
		{"other task- tags are user text", "UserPromptSubmit", st, Input{Prompt: "<task-list> tidy"}, nil,
			[]string{"set -p -t %5 @pane_prompt '<task-list> tidy'"}, nil},
		{"session end tears down", "SessionEnd", State{Pane: "%5"}, Input{}, nil,
			[]string{"set -pu -t %5 @pane_status", "set -pu -t %5 @pane_prompt_source", "if -F -t %5 '#{@pane_name_locked}' '' 'set -pu -t %5 @pane_name ; set -pu -t %5 @pane_name_fallback ; set -pu -t %5 @pane_name_key ; set -pu -t %5 @pane_name_input'"}, []string{"@pane_name_locked\n"}},
	}
	for _, c := range cases {
		got := plan(c.event, c.st, c.in, c.cs)
		lines := map[string]bool{}
		for _, l := range strings.Split(got, "\n") {
			lines[l] = true
		}
		for _, h := range c.has {
			if !lines[h] {
				t.Errorf("%s: missing %q in\n%s", c.name, h, got)
			}
		}
		for _, h := range c.hasNot {
			if strings.Contains(got, h) {
				t.Errorf("%s: unexpected %q in\n%s", c.name, h, got)
			}
		}
	}
	if NeedsAttention(Input{NotificationType: "idle_prompt"}) || NeedsAttention(Input{NotificationType: "auth_success"}) || !NeedsAttention(Input{NotificationType: "permission_prompt"}) {
		t.Error("meta notifications")
	}
}

func TestStateAndInputParsing(t *testing.T) {
	st, ok := parseState("@2\tbase\tdone\t123\tattention\t1\twaiting\t1700\t0\t\tname\twith tab", "%5")
	if !ok || st.Window != "@2" || st.PanePid != 123 || st.PaneBadge != "attention" || !st.PaneActive || st.Status != "waiting" || st.StartedAt != "1700" || st.WindowName != "name\twith tab" ||
		st.Toasts != "0" || st.Banner != "" || jobOn(st.Toasts, "toasts") {
		t.Errorf("%+v %v", st, ok)
	}
	in, err := ParseInput([]byte(`{"hook_event_name":"StopFailure","error":{"code":1},"error_type":"overloaded","last_assistant_message":"x"}`))
	if err != nil || in.ErrorType != "overloaded" || in.Error != "" || in.LastAssistantMessage != "x" {
		t.Errorf("%+v %v", in, err)
	}
	if p := Preview(strings.Repeat("a ", 300)); len([]rune(p)) != maxPreview+1 || !strings.HasSuffix(p, "…") {
		t.Errorf("preview %d", len([]rune(p)))
	}
}

func TestNoticeBodyRedacts(t *testing.T) {
	st := State{WindowName: "api"}
	got := NoticeBody(st, Input{Message: "Claude needs permission to run\ncurl -H 'Authorization: token ghp_abcdefghijklmnopqrstuvwxyz0123456789'"})
	if strings.Contains(got, "ghp_abcdefghijklmnopqrstuvwxyz0123456789") || strings.Contains(got, "\n") {
		t.Errorf("banner %q", got)
	}
	if !strings.HasPrefix(got, "! api needs you: Claude needs permission to run curl") {
		t.Errorf("banner %q", got)
	}
	if got := NoticeBody(st, Input{}); got != "! api needs you" {
		t.Errorf("empty message: %q", got)
	}
}

func TestWithoutToasts(t *testing.T) {
	cs := []notify.Client{{Name: "/dev/ttys1", Window: "@1"}}
	cmds := Plan("Stop", State{Pane: "%5", Window: "@2", Status: "running", Session: "s", WindowName: "w"}, Input{}, cs, time.Unix(1800000000, 0))
	has := func(cmds []string) bool {
		for _, c := range cmds {
			if strings.HasPrefix(c, "display-message -c ") {
				return true
			}
		}
		return false
	}
	if !has(cmds) {
		t.Fatalf("no toast in %v", cmds)
	}
	rest := WithoutToasts(cmds)
	if has(rest) || len(rest) == 0 || len(rest) >= len(cmds) {
		t.Errorf("%v", rest)
	}
}

// Relayed agent and cross-session messages are not the user's prompt.
func TestInjectedRelayedMessages(t *testing.T) {
	for _, p := range []string{`<agent-message from="a1">done</agent-message>`, "  <cross-session-message from=\"x\">hi", "<system-reminder>x", "<task-notification>y"} {
		if !injected(p) {
			t.Errorf("injected(%q) = false", p)
		}
	}
	for _, p := range []string{"fix the <agent-message> parser", "add a search line"} {
		if injected(p) {
			t.Errorf("injected(%q) = true", p)
		}
	}
}
