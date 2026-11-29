package hooks

import "testing"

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
