package search

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/fuzzy"
)

// A name match ranks above the same word in content; content alone
// still finds the pane, with a snippet from the best source.
func TestScoreRanking(t *testing.T) {
	terms := fuzzy.Parse("terraform")
	byName, ok1 := Score([]string{"terraform vpc refactor", "infra", ""}, Pane{}, terms)
	byCmd, ok2 := Score([]string{"zsh · infra", "infra", ""}, Pane{Commands: []string{"ls", "terraform plan -out x"}}, terms)
	byScroll, ok3 := Score([]string{"zsh · tmp", "tmp", ""}, Pane{Scrollback: []string{"Terraform will perform the following actions"}}, fuzzy.Parse("terraform"))
	// Smart case: "terraform" folds, so "Terraform" in scrollback matches.
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("matched %v %v %v", ok1, ok2, ok3)
	}
	if !(byName.Score > byCmd.Score && byCmd.Score > byScroll.Score) {
		t.Errorf("ranking name %d cmd %d scroll %d", byName.Score, byCmd.Score, byScroll.Score)
	}
	if byName.Glyph != "" || byCmd.Glyph != GlyphCommand || byCmd.Snippet != "terraform plan -out x" || byScroll.Glyph != GlyphScrollback {
		t.Errorf("snippets %+v %+v %+v", byName, byCmd, byScroll)
	}
	if _, ok := Score([]string{"zsh"}, Pane{Commands: []string{"git status"}}, fuzzy.Parse("terraform")); ok {
		t.Error("no match matched")
	}
	// Every term within one line: split across lines is no hit.
	if _, ok := Score([]string{"zsh"}, Pane{Commands: []string{"kubectl get pods", "helm list"}}, fuzzy.Parse("pods helm")); ok {
		t.Error("terms across lines matched")
	}
	h, _ := Score([]string{"zsh"}, Pane{Desc: "debugging the payments pod", Keywords: "payments k8s"}, fuzzy.Parse("payments"))
	if h.Glyph != GlyphDesc {
		t.Errorf("desc hit %+v", h)
	}
}

func TestClean(t *testing.T) {
	s := Clean("curl -H 'Authorization: Bearer abc.def' https://x\tY2xhdWRlLXNpZGViYXItc2VjcmV0LWJsb2ItMTIzNDU2Nzg5MA==")
	if strings.Contains(s, "abc.def") || strings.Contains(s, "c2VjcmV0") || strings.Contains(s, "\t") {
		t.Errorf("%q", s)
	}
}

const transcript = `{"type":"user","message":{"role":"user","content":"fix the zebra login bug"}}
{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"secret thoughts"},{"type":"text","text":"Looking at the zebra handler"},{"type":"tool_use","name":"Bash","input":{"command":"grep -rn zebra src/"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","content":"tool output zebra"}]}}
{"type":"attachment","attachment":{"content":"attached zebra"}}
{"type":"assistant","isSidechain":true,"message":{"content":[{"type":"text","text":"sidechain zebra"}]}}
{"type":"ai-title","aiTitle":"Zebra login fix"}
{"type":"last-prompt","lastPrompt":"and the token=hunter2 too"}
{"type":"brand-new-kind","message":{"content":"future zebra"}}
not json at all
{"type":"user","message":{"content":{"weird":"shape"}}}
`

// Extraction keeps prompts, text, tool commands and titles; it drops
// tool results, thinking, attachments, side chains, and fails closed on
// records it does not know.
func TestExtract(t *testing.T) {
	var got []string
	for _, l := range strings.Split(transcript, "\n") {
		got = append(got, Extract([]byte(l))...)
	}
	want := []string{"fix the zebra login bug", "Looking at the zebra handler", "Bash grep -rn zebra src/", "Zebra login fix", "and the token=*** too"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("extract\n got %q\nwant %q", got, want)
	}
}

// Deltas: a second read takes only the new records; caps hold.
func TestTranscriptUpdate(t *testing.T) {
	root := t.TempDir()
	setRoot(t, root)
	p := filepath.Join(root, "t.jsonl")
	os.WriteFile(p, []byte(transcript), 0o600)
	tr := &Transcript{Path: p}
	tr.Update()
	if len(tr.Lines) != 5 {
		t.Fatalf("lines %q", tr.Lines)
	}
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"type":"user","message":{"content":"second prompt"}}` + "\n" + `{"type":"user","message":{"content":"half`)
	f.Close()
	tr.Update()
	if len(tr.Lines) != 6 || tr.Lines[5] != "second prompt" {
		t.Errorf("delta %q", tr.Lines)
	}
	var big strings.Builder
	for i := 0; i < 500; i++ {
		big.WriteString(`{"type":"user","message":{"content":"` + strings.Repeat("x", 300) + `"}}` + "\n")
	}
	os.WriteFile(p, []byte(big.String()), 0o600) // replaced: bigger, starts over? no: appended view
	tr2 := &Transcript{Path: p}
	tr2.Update()
	size := 0
	for _, l := range tr2.Lines {
		size += len(l)
	}
	if len(tr2.Lines) > TranscriptLines || size > TranscriptBytes {
		t.Errorf("caps: %d lines %d bytes", len(tr2.Lines), size)
	}
	// A missing file: nothing, no panic.
	(&Transcript{Path: filepath.Join(root, "none")}).Update()
}

func setRoot(t *testing.T, root string) {
	old := TranscriptRoot
	TranscriptRoot = func() string { return root }
	t.Cleanup(func() { TranscriptRoot = old })
}

// Only a regular file under the projects folder is read: not a FIFO (it
// would block), not a symlink, not a file elsewhere. A record over
// RecordMax is skipped and the ones after it still read.
func TestTranscriptGuards(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "projects")
	os.MkdirAll(filepath.Join(root, "p"), 0o700)
	setRoot(t, root)
	rec := `{"type":"user","message":{"content":"hello there"}}` + "\n"
	outside := filepath.Join(base, "outside.jsonl")
	os.WriteFile(outside, []byte(rec), 0o600)
	link := filepath.Join(root, "p", "link.jsonl")
	os.Symlink(outside, link)
	fifo := filepath.Join(root, "p", "fifo.jsonl")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{outside, link, fifo, filepath.Join(root, "p", "..", "..", "outside.jsonl")} {
		done := make(chan *Transcript, 1)
		go func() { tr := &Transcript{Path: p}; tr.Update(); done <- tr }()
		select {
		case tr := <-done:
			if len(tr.Lines) != 0 {
				t.Errorf("%s read: %q", p, tr.Lines)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: Update blocked", p)
		}
	}
	long := filepath.Join(root, "p", "long.jsonl")
	huge := `{"type":"user","message":{"content":"` + strings.Repeat("z", RecordMax+10) + `"}}` + "\n"
	os.WriteFile(long, []byte(rec+huge+`{"type":"user","message":{"content":"after the big one"}}`+"\n"), 0o600)
	tr := &Transcript{Path: long}
	tr.Update()
	if strings.Join(tr.Lines, "|") != "hello there|after the big one" {
		t.Errorf("long record: %q", tr.Lines)
	}
	if st, _ := os.Stat(long); tr.Off != st.Size() {
		t.Errorf("offset %d of %d", tr.Off, st.Size())
	}
}

func TestScrollbackCaps(t *testing.T) {
	text := "a\n\nb\na\n" + strings.Repeat(strings.Repeat("y", 100)+"\n", 2000)
	l := Scrollback(text)
	size := 0
	for _, s := range l {
		size += len(s)
	}
	if size > ScrollPane || l[0] == "" {
		t.Errorf("pane cap %d", size)
	}
	panes := map[string]*Pane{}
	for i := 0; i < 40; i++ {
		var lines []string
		for k := 0; k < 300; k++ {
			lines = append(lines, strings.Repeat("z", 200))
		}
		panes[string(rune('a'+i))] = &Pane{Scrollback: lines}
	}
	CapTotal(panes)
	total := 0
	for _, p := range panes {
		for _, s := range p.Scrollback {
			total += len(s)
		}
	}
	if total > ScrollTotal {
		t.Errorf("total %d", total)
	}
}

// A hit's snippet is redacted once, then served from the cache.
func TestCleanCached(t *testing.T) {
	text := "curl -H 'Authorization: Bearer abcdefghijk' https://x"
	a := CleanCached(GlyphCommand, text)
	if a != Clean(text) || strings.Contains(a, "abcdefghijk") {
		t.Fatalf("%q", a)
	}
	k := GlyphCommand + "\x00" + text
	cleanCache.Lock()
	cleanCache.m[k] = "sentinel"
	cleanCache.Unlock()
	if CleanCached(GlyphCommand, text) != "sentinel" {
		t.Error("not cached")
	}
	if CleanCached(GlyphScrollback, text) != a {
		t.Error("keyed by source")
	}
	for i := 0; i < cleanCacheMax+5; i++ {
		CleanCached("x", strings.Repeat("y", i))
	}
	cleanCache.Lock()
	n := len(cleanCache.m)
	cleanCache.Unlock()
	if n > cleanCacheMax {
		t.Errorf("cache grew to %d", n)
	}
}

// A Claude pane with no transcript is found by its stored prompts (the
// ring and the current preview, a prompt or a reply), marked like the
// transcript; a prompt the transcript already holds is listed once.
func TestPromptSource(t *testing.T) {
	ring := []string{"fix the login redirect bug\nin the auth handler", "now add tests for the session refresh path"}
	p := Pane{Prompts: PromptLines(ring, "now add tests for the session refresh path")}
	if len(p.Prompts) != 3 {
		t.Fatalf("preview repeating the ring kept: %q", p.Prompts)
	}
	for q, want := range map[string]string{
		"redirect": "fix the login redirect bug",
		"refresh":  "now add tests for the session refresh path",
		"auth":     "in the auth handler",
	} {
		h, ok := Score([]string{"claude · api", "api", ""}, p, fuzzy.Parse(q))
		if !ok || h.Glyph != GlyphTranscript || h.Snippet != want {
			t.Errorf("/%s: %v %+v", q, ok, h)
		}
	}
	// Every term within one line of a multi-line prompt.
	if _, ok := Score([]string{"x"}, p, fuzzy.Parse("redirect handler")); ok {
		t.Error("terms across prompt lines matched")
	}
	// A reply preview (cut with …) is searched too.
	r := Pane{Prompts: PromptLines(nil, "I moved the cookie check into middleware…")}
	if h, ok := Score([]string{"x"}, r, fuzzy.Parse("middleware")); !ok || h.Snippet != "I moved the cookie check into middleware…" {
		t.Errorf("reply preview: %v %+v", ok, h)
	}
	// Dedupe: the transcript holds the prompt and the reply (the preview
	// cut short); each is listed once, from the transcript.
	d := Pane{
		Transcript: []string{"fix the login redirect bug", "I moved the cookie check into middleware and added a test"},
		Prompts:    PromptLines([]string{"fix the login redirect bug"}, "I moved the cookie check into   middleware…"),
	}
	for _, q := range []string{"redirect", "middleware"} {
		h, _ := Score([]string{"x"}, d, fuzzy.Parse(q))
		if len(h.Alts) != 1 {
			t.Errorf("/%s listed %d times: %+v", q, len(h.Alts), h.Alts)
		}
	}
	// Redacted: neither the line searched nor the snippet holds the key.
	s := Pane{Prompts: PromptLines([]string{"set aws_access_key_id AKIAIOSFODNN7EXAMPLE for deploy"}, "clone https://ghp_abcdefghijklmnopqrstuvwxyz0123@github.com/x")}
	for _, q := range []string{"deploy", "clone"} {
		h, ok := Score([]string{"x"}, s, fuzzy.Parse(q))
		if !ok || strings.Contains(h.Snippet, "IOSFODNN7") || strings.Contains(h.Snippet, "ghp_abc") || strings.Contains(Clean(h.Snippet), "ghp_abc") {
			t.Errorf("/%s not redacted: %+v", q, h)
		}
	}
	if _, ok := Score([]string{"x"}, s, fuzzy.Parse("IOSFODNN7")); ok {
		t.Error("a redacted secret is searchable")
	}
}
