package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/fuzzy"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/namer"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/search"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/settings"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/tmux"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

// searchTM answers loadSearch's commands: list-panes with each pane's
// history stamp, and one block per capture-pane. It records each call.
type searchTM struct {
	stamps map[string]string // pane: history_size:pane_activity
	calls  [][]string
}

func (f *searchTM) Run(cmds ...string) ([][]string, error) {
	f.calls = append(f.calls, cmds)
	var out [][]string
	for _, c := range cmds {
		switch {
		case strings.HasPrefix(c, "list-panes"):
			var ls []string
			for i := 0; i < len(f.stamps); i++ {
				id := fmt.Sprintf("%%%d", 100+i)
				ls = append(ls, id+"\t\t\t\t\t"+f.stamps[id]+"\t.")
			}
			out = append(out, ls)
		case strings.HasPrefix(c, "capture-pane"):
			out = append(out, []string{"output of " + c[strings.LastIndex(c, " ")+1:]})
		default:
			out = append(out, nil)
		}
	}
	return out, nil
}

// captures lists the panes captured by the calls since from, and how many
// control commands carried them.
func (f *searchTM) captures(from int) (panes []string, batches int) {
	for _, c := range f.calls[from:] {
		n := 0
		for _, cmd := range c {
			if strings.HasPrefix(cmd, "capture-pane") {
				panes = append(panes, cmd[strings.LastIndex(cmd, " ")+1:])
				n++
			}
		}
		if n > 0 {
			batches++
		}
	}
	return panes, batches
}

// Opening a search captures every shell pane, in batches of at most
// captureBatch per control command, at no more than MaxSearchDepth
// lines; the periodic refresh re-captures only the panes whose history
// changed; Ctrl-r captures all again.
func TestSearchCaptureIncremental(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	s.cfg = settings.Default()
	s.cfg.SearchDepth = 5000 // a value the file parse would have clamped
	f := &searchTM{stamps: map[string]string{}}
	s.snap.Panes = nil
	for i := 0; i < 12; i++ {
		id := fmt.Sprintf("%%%d", 100+i)
		f.stamps[id] = "10:1000"
		s.snap.Panes = append(s.snap.Panes, Pane{Window: "@1", ID: id, Cmd: "zsh"})
	}
	s.tm = f
	s.openSearch()
	defer s.closeSearch()
	panes, batches := f.captures(0)
	if len(panes) != 12 || batches != 2 {
		t.Errorf("open: %d panes in %d batches", len(panes), batches)
	}
	for _, c := range f.calls {
		for _, cmd := range c {
			if strings.HasPrefix(cmd, "capture-pane") && !strings.Contains(cmd, "-S -1000 ") {
				t.Fatalf("depth not clamped: %s", cmd)
			}
		}
		if len(c) > captureBatch+2 {
			t.Errorf("one control command carries %d commands", len(c))
		}
	}
	if sb := s.sdata.Panes["%105"].Scrollback; len(sb) == 0 {
		t.Fatal("no scrollback")
	}
	// Nothing changed: nothing captured, the scrollback kept.
	n := len(f.calls)
	s.loadSearch(false)
	if panes, _ := f.captures(n); len(panes) != 0 || len(s.sdata.Panes["%105"].Scrollback) == 0 {
		t.Errorf("unchanged: captured %v", panes)
	}
	// One pane printed something.
	f.stamps["%103"] = "11:1002"
	n = len(f.calls)
	s.loadSearch(false)
	if panes, _ := f.captures(n); strings.Join(panes, ",") != "%103" {
		t.Errorf("changed: captured %v", panes)
	}
	// No focused client: the tick reads nothing at all.
	f.stamps["%104"] = "12:1003"
	s.snap.Clients = []Client{{Name: "/dev/ttys1", Flags: "attached"}}
	n = len(f.calls)
	s.onSearchTick()
	if len(f.calls) != n {
		t.Errorf("unfocused tick ran %v", f.calls[n:])
	}
	s.snap.Clients = []Client{{Name: "/dev/ttys1", Flags: "attached,focused"}}
	s.onSearchTick()
	if panes, _ := f.captures(n); strings.Join(panes, ",") != "%104" {
		t.Errorf("focused tick: captured %v", panes)
	}
	// Ctrl-r: everything.
	n = len(f.calls)
	s.onKey(ui.Key{Name: "ctrl-r"})
	if panes, _ := f.captures(n); len(panes) != 12 {
		t.Errorf("ctrl-r: captured %d", len(panes))
	}
}

// A transcript's first read happens off the event loop and arrives on
// transcriptC; the open search then shows it. A read superseded by a
// newer path for the same pane is dropped.
func TestTranscriptFirstReadAsync(t *testing.T) {
	root := t.TempDir()
	old := search.TranscriptRoot
	search.TranscriptRoot = func() string { return root }
	defer func() { search.TranscriptRoot = old }()
	path := filepath.Join(root, "a.jsonl")
	os.WriteFile(path, []byte(`{"type":"user","message":{"content":"deploy the payments api"}}`+"\n"), 0o600)
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	s.transcriptC = make(chan *search.Transcript, 1)
	s.sdata = &ui.SearchData{Panes: map[string]*search.Pane{"%1": {}}}
	s.loadTranscript("%1", path)
	s.loadTranscript("%1", path) // already loading: no second read
	if s.transcripts["%1"] != nil {
		t.Fatal("read on the event loop")
	}
	select {
	case tr := <-s.transcriptC:
		s.onTranscript(tr)
	case <-time.After(2 * time.Second):
		t.Fatal("no delivery")
	}
	if got := strings.Join(s.sdata.Panes["%1"].Transcript, "|"); got != "deploy the payments api" || s.transcripts["%1"] == nil {
		t.Errorf("search got %q", got)
	}
	select {
	case <-s.transcriptC:
		t.Error("a second read was started")
	case <-time.After(100 * time.Millisecond):
	}
	// Superseded.
	s.tLoading["%2"] = "/new"
	s.onTranscript(&search.Transcript{Pane: "%2", Path: "/old"})
	if s.transcripts["%2"] != nil {
		t.Error("superseded read kept")
	}
}

// A Claude pane without a readable transcript is searchable by the
// prompts the hooks stored: the ring (older prompt) and the preview.
func TestSearchClaudePromptsWithoutTranscript(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("TMUX_SIDEBAR_SOCKET", filepath.Join(t.TempDir(), "sock"))
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	pid := os.Getpid()
	s.snap.Panes = []Pane{{Window: "@1", ID: "%1", Cmd: "claude", Pid: pid,
		Prompt: "now add tests for the session refresh path"}}
	s.tm = &listTM{panes: []string{"%1\t\t\t\t\t1:1\t."}}
	body := namer.AddPrompt(namer.AddPrompt("", "fix the login redirect bug in the auth flow"), "now add tests for the session refresh path")
	if err := namer.WriteFile(namer.PromptFile(tmux.SocketPath(), "%1"), namer.Record{Pid: pid, Session: "s1", Body: body}.Encode()); err != nil {
		t.Fatal(err)
	}
	s.loadSearch(true)
	p := s.sdata.Panes["%1"]
	if p == nil {
		t.Fatal("no pane")
	}
	for q, want := range map[string]string{"redirect": "fix the login redirect bug in the auth flow", "refresh": "now add tests for the session refresh path"} {
		h, ok := search.Score([]string{"claude", "", ""}, *p, fuzzy.Parse(q))
		if !ok || h.Glyph != search.GlyphTranscript || h.Snippet != want || len(h.Alts) != 1 {
			t.Errorf("/%s: %v %+v", q, ok, h)
		}
	}
	// A reply preview: the response is searched too.
	s.snap.Panes[0].Prompt, s.snap.Panes[0].Response = "the redirect now keeps the return URL", true
	s.loadSearch(true)
	if h, ok := search.Score([]string{"claude"}, *s.sdata.Panes["%1"], fuzzy.Parse("return url")); !ok || h.Snippet != "the redirect now keeps the return URL" {
		t.Errorf("reply: %v %+v", ok, h)
	}
}

// listTM answers list-panes with fixed lines and everything else empty.
type listTM struct{ panes []string }

func (f *listTM) Run(cmds ...string) ([][]string, error) {
	out := make([][]string, len(cmds))
	for i, c := range cmds {
		if strings.HasPrefix(c, "list-panes") {
			out[i] = f.panes
		}
	}
	return out, nil
}
