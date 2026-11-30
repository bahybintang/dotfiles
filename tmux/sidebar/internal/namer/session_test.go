package namer

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// transcriptAt makes a TranscriptRoot for the test and returns a path in it.
func transcriptAt(t *testing.T, lines ...string) string {
	t.Helper()
	root := t.TempDir()
	old := TranscriptRoot
	TranscriptRoot = func() string { return root }
	t.Cleanup(func() { TranscriptRoot = old })
	dir := filepath.Join(root, "-h-dotfiles")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "s1.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "")), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// SessionTitles: the latest ai-title and last-prompt; side chains, other
// records, malformed lines and a record still being written give nothing.
func TestSessionTitles(t *testing.T) {
	p := transcriptAt(t,
		`{"type":"ai-title","aiTitle":"Old title","sessionId":"s1"}`+"\n",
		`{"type":"user","message":{"content":"aiTitle \"ai-title\" in a prompt"}}`+"\n",
		`{"type":"ai-title","aiTitle":"  Sidebar unlock naming  "}`+"\n",
		`{"type":"last-prompt","lastPrompt":"make unlock refresh the name"}`+"\n",
		`{"type":"ai-title","aiTitle":"side chain","isSidechain":true}`+"\n",
		`{"type":"ai-title","aiTitle":`+"\n",                  // malformed
		`{"type":"ai-title","aiTitle":"still being written"}`, // no newline yet
	)
	title, last := SessionTitles(p)
	if title != "Sidebar unlock naming" || last != "make unlock refresh the name" {
		t.Errorf("got %q, %q", title, last)
	}
}

// Fail closed: no path, a missing file, a file outside TranscriptRoot, a
// symlink, a FIFO: nothing, and nothing blocks.
func TestSessionTitlesFailClosed(t *testing.T) {
	p := transcriptAt(t, `{"type":"ai-title","aiTitle":"inside"}`+"\n")
	outside := filepath.Join(t.TempDir(), "x.jsonl")
	os.WriteFile(outside, []byte(`{"type":"ai-title","aiTitle":"outside"}`+"\n"), 0o600)
	link := filepath.Join(filepath.Dir(p), "link.jsonl")
	os.Symlink(outside, link)
	fifo := filepath.Join(filepath.Dir(p), "fifo.jsonl")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"", filepath.Join(filepath.Dir(p), "missing.jsonl"), outside, link, fifo,
		filepath.Join(filepath.Dir(p), "..", "..", filepath.Base(filepath.Dir(outside)), "x.jsonl")} {
		if a, b := SessionTitles(q); a != "" || b != "" {
			t.Errorf("%q: got %q, %q", q, a, b)
		}
	}
	if a, _ := SessionTitles(p); a != "inside" {
		t.Errorf("inside: %q", a)
	}
}

// Only the tail of a big transcript is read; a record cut by the tail's
// start is skipped, and a record over the size cap is passed over.
func TestSessionTitlesTail(t *testing.T) {
	big := `{"type":"user","message":{"content":"` + strings.Repeat("x", transcriptRecordMax*2) + `"}}` + "\n"
	p := transcriptAt(t,
		`{"type":"ai-title","aiTitle":"before the tail"}`+"\n",
		strings.Repeat(big, transcriptTail/len(big)+2),
		`{"type":"ai-title","aiTitle":"in the tail"}`+"\n",
		big,
	)
	if a, _ := SessionTitles(p); a != "in the tail" {
		t.Errorf("got %q", a)
	}
}

// The Claude input carries the session title and the latest prompt after
// the prompts, redacted, and its hash follows them; with no transcript the
// input is exactly what it was before.
func TestClaudeInputSession(t *testing.T) {
	panes := []PaneInfo{{ID: "%1", Cmd: "claude", Claude: true, Active: true, Path: "/h/dotfiles"}, {ID: "%9", Sidebar: true}}
	pr := PromptEntry{Text: "fix the unlock\nadd the title"}
	plain := map[string]PromptEntry{"%1": pr}
	before := "Task prompt:\nfix the unlock\nadd the title\nFolder: dotfiles\n"
	for _, in := range []Input{PaneInput(panes, "%1", plain, testFolder), Gather(panes, nil, plain, testFolder)} {
		if in.Text() != before {
			t.Errorf("no transcript: input changed:\n%s", in.Text())
		}
	}
	// Missing / unreadable transcript: the same input as before.
	transcriptAt(t)
	pr.Title, pr.LastPrompt = SessionTitles(filepath.Join(TranscriptRoot(), "nope", "x.jsonl"))
	if in := PaneInput(panes, "%1", map[string]PromptEntry{"%1": pr}, testFolder); in.Text() != before {
		t.Errorf("unreadable transcript changed the input:\n%s", in.Text())
	}

	pr.Title, pr.LastPrompt = "Sidebar unlock naming", "use token=ghp_abcdefghijklmnopqrstuvwxyz0123\nplease"
	with := map[string]PromptEntry{"%1": pr}
	for _, in := range []Input{PaneInput(panes, "%1", with, testFolder), Gather(panes, nil, with, testFolder)} {
		txt := in.Text()
		want := "Task prompt:\nfix the unlock\nadd the title\nSession title: Sidebar unlock naming\nLatest prompt: use token=*** please\nFolder: dotfiles\n"
		if txt != want {
			t.Errorf("input:\n%s\nwant:\n%s", txt, want)
		}
	}
	h1 := inputHash(PaneInput(panes, "%1", with, testFolder))
	if h1 == inputHash(PaneInput(panes, "%1", plain, testFolder)) {
		t.Error("the title is not in the hash")
	}
	pr.Title = "Sidebar unlock and transcript titles"
	if inputHash(PaneInput(panes, "%1", map[string]PromptEntry{"%1": pr}, testFolder)) == h1 {
		t.Error("a new ai-title did not change the hash")
	}
	// A latest prompt already among the prompts is not repeated.
	pr.LastPrompt = "add the title"
	if txt := PaneInput(panes, "%1", map[string]PromptEntry{"%1": pr}, testFolder).Text(); strings.Contains(txt, "Latest prompt") {
		t.Errorf("repeated: %s", txt)
	}
	// A shell input never carries them.
	if in := ShellPaneInput([]PaneInfo{{ID: "%2", Cmd: "zsh", Path: "/h"}}, "%2",
		map[string][]LogEntry{"%2": {{Cmd: "ls"}}}, testFolder); in.Title != "" || strings.Contains(in.Text(), "Session") {
		t.Errorf("shell input %+v", in)
	}
}

// The whole Claude input stays within maxInput bytes, whatever the sizes.
func TestClaudeInputBounded(t *testing.T) {
	for _, r := range []string{"a", "é", "漢", "🙂"} {
		in := Input{Prompt: strings.Repeat(r, 5000), Title: strings.Repeat(r, 500), LastPrompt: strings.Repeat(r, 900),
			Folders: []string{strings.Repeat(r, 400)}}
		txt := in.Text()
		if len(txt) > maxInput {
			t.Errorf("%s: %d bytes", r, len(txt))
		}
		if !strings.Contains(txt, "Session title: ") || !strings.Contains(txt, "Latest prompt: ") || !strings.Contains(txt, "Folder: ") {
			t.Errorf("%s: a part was dropped", r)
		}
		if !strings.HasSuffix(strings.SplitN(txt, "\n", 3)[1], "…") {
			t.Errorf("%s: cut prompt not marked", r)
		}
	}
	// An ordinary prompt is not cut.
	if in := (Input{Prompt: strings.Repeat("a", maxPrompt)}); strings.Contains(in.Text(), "…") {
		t.Error("a 1500-rune prompt was cut")
	}
}

// U on a hand-made name: the lock and the input hash go, so the next
// naming replaces the name: a pane, or a window of several panes, with
// exactly one model call on an unchanged input; a single pane's window by
// copying its pane's name, no call. R afterwards, with nothing new, makes
// none. Without clearing the hash (the old U), a name made by a model
// call stayed.
func TestUnlockGivesFreshName(t *testing.T) {
	shell := func(id, path string) PaneInfo { return PaneInfo{ID: id, Cmd: "zsh", Path: path} }
	side := PaneInfo{ID: "%9", Sidebar: true}
	two := func() *world {
		w := newWorld(shell("%1", "/h/dotfiles"), shell("%2", "/h/infra"), side)
		w.logs["%1"], w.logs["%2"] = twoCmds, twoCmds
		w.opts["%1"], w.opts["%2"] = PaneOpts{Name: "dotfiles git"}, PaneOpts{Name: "infra git"}
		return w
	}
	for _, c := range []struct {
		name      string
		world     func() *world
		mode      func(*run)
		first, u  string // the calls of the first R, and of the run after U
		window    bool   // the name U unlocks is the window's (@name_input cleared)
		pane      string // ...or that pane's (@pane_name_input cleared)
		oldUKeeps bool   // the old U (hash kept) left the hand-made name
	}{
		{"one shell pane", func() *world {
			w := newWorld(shell("%1", "/h/dotfiles"), side)
			w.logs["%1"] = twoCmds
			return w
		}, func(r *run) { r.spane, r.force = "%1", true }, "%1", "%1", false, "%1", true},
		{"one Claude pane", func() *world {
			w := newWorld(PaneInfo{ID: "%1", Cmd: "claude", Claude: true, Path: "/h/api"}, side)
			w.prompts["%1"] = PromptEntry{Text: "fix the login bug", Title: "Login bug"}
			return w
		}, func(r *run) { r.winTarget, r.cpane, r.force = true, "%1", true }, "%1", "%1", false, "%1", true},
		{"window header of one", func() *world {
			w := newWorld(shell("%1", "/h/dotfiles"), side)
			w.opts["%1"] = PaneOpts{Name: "dotfiles git"}
			return w
		}, func(r *run) { r.winTarget, r.force = true, true }, "", "", true, "", false},
		{"window header of two", two, func(r *run) { r.winTarget, r.force = true, true }, "@1", "@1", true, "", true},
		{"pane of two", two, func(r *run) { r.spane, r.force, r.paneOnly = "%2", true, true }, "%2,@1", "%2,@1", false, "%2", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := c.world()
			if got := strings.Join(w.run(t, c.mode), ","); got != c.first {
				t.Fatalf("first R: %q, want %q", got, c.first)
			}
			// The user renames it by hand: a lock, the old input hash kept.
			handMade := func() {
				if c.window {
					w.name, w.locked = "my own name", true
				}
				if c.pane != "" {
					o := w.opts[c.pane]
					o.Name, o.Locked = "my own name", true
					w.opts[c.pane] = o
				}
			}
			name := func() string {
				if c.window {
					return w.name
				}
				return w.opts[c.pane].Name
			}
			unlock := func(clearInput bool) {
				if c.window {
					w.locked = false
					if clearInput {
						w.input = ""
					}
				}
				if c.pane != "" {
					o := w.opts[c.pane]
					o.Locked = false
					if clearInput {
						o.Input = ""
					}
					w.opts[c.pane] = o
				}
			}
			handMade()
			if got := w.run(t, c.mode); len(got) != 0 || name() != "my own name" {
				t.Fatalf("R on the locked name: %v %q", got, name())
			}
			if c.oldUKeeps {
				unlock(false) // the old U: the hand-made name stays
				if got := w.run(t, c.mode); len(got) != 0 || name() != "my own name" {
					t.Fatalf("old U: %v %q", got, name())
				}
				handMade()
			}
			unlock(true) // U now
			if got := strings.Join(w.run(t, c.mode), ","); got != c.u || name() == "my own name" {
				t.Errorf("U: calls %q (want %q), name %q", got, c.u, name())
			}
			if got := w.run(t, c.mode); len(got) != 0 {
				t.Errorf("R after U with nothing new: %v", got)
			}
		})
	}
}
