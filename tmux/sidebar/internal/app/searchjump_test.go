package app

import (
	"strings"
	"testing"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/namer"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/search"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

// searchWith opens a search on testSidebar's rows with the given
// scrollback per pane, and types q through the input parser.
func searchWith(t *testing.T, sb map[string][]string, q string) (*Sidebar, *rec) {
	t.Helper()
	s := testSidebar(ui.ExpandedWidth)
	r := &rec{}
	s.tm = r
	s.openSearch()
	for id, lines := range sb {
		s.sdata.Panes[id] = &search.Pane{Scrollback: lines}
	}
	s.sdata.Ver++
	feed(s, q)
	return s, r
}

// feed sends raw terminal bytes through the parser, as the loop does.
func feed(s *Sidebar, b string) {
	evs, rest := ui.Parse([]byte(b))
	if len(rest) > 0 {
		panic("incomplete input")
	}
	for _, e := range evs {
		s.onInput(e)
	}
}

// Enter on a scrollback hit selects the pane, then lands on the matched
// text in copy mode: one control command, the text quoted for tmux's
// parser (quotes, '#', ';' and spaces kept literal, '#' not doubled:
// a search string is not format-expanded).
func TestEnterScrollbackHit(t *testing.T) {
	line := `run it's #1; done now`
	s, r := searchWith(t, map[string][]string{"%4": {"older line", line}}, "it's #1; do")
	defer stop(s)
	v := s.view()
	if v.Cursor == nil || v.Cursor.Row != 2 {
		t.Fatalf("cursor %+v, want the @3 result", v.Cursor)
	}
	r.reset()
	feed(s, "\r")
	want := []string{
		"select-pane -t %1", // leaves @1 with its user pane current, as today
		"select-window -t @3",
		"select-pane -t %4",
		"copy-mode -t %4",
		"send-keys -t %4 -X history-bottom",
		`send-keys -t %4 -X search-backward-text 'it'\''s #1; do'`,
	}
	if strings.Join(r.cmds, "\n") != strings.Join(want, "\n") {
		t.Errorf("commands:\n%s\nwant:\n%s", strings.Join(r.cmds, "\n"), strings.Join(want, "\n"))
	}
	if s.search != nil || s.kbd {
		t.Error("search still open after Enter")
	}
}

// Tab picks a pane's other hit: Enter uses the one picked. A name hit,
// or a command hit, only goes there.
func TestEnterPickedAndOtherHits(t *testing.T) {
	s, r := searchWith(t, map[string][]string{"%3": {"k9s alpha view"}}, "alpha")
	defer stop(s)
	s.sdata.Panes["%3"].Commands = []string{"echo alpha"}
	s.sdata.Ver++
	feed(s, "\x1b[A\x1b[B") // re-resolve on the pane
	if s.curPane != "%3" {
		t.Fatalf("cursor on %q", s.curPane)
	}
	// Best hit is the command ($, weight 0.6): Enter just goes there.
	r.reset()
	h, _ := s.cursorHit()
	if got := s.view().SearchHit(h.Row, h.Pane); got == nil || got.Glyph != search.GlyphCommand {
		t.Fatalf("best hit %+v", got)
	}
	if f := s.scrollbackFind(h); f != nil {
		t.Errorf("command hit enters copy mode: %v", f)
	}
	// Tab: the scrollback hit.
	feed(s, "\t")
	if f := s.scrollbackFind(h); len(f) != 3 || !strings.HasSuffix(f[2], "search-backward-text 'alpha'") {
		t.Errorf("after Tab: %v", f)
	}
	feed(s, "\r")
	if !r.has("copy-mode -t %3") {
		t.Errorf("Enter after Tab: %v", r.cmds)
	}

	// A name hit: no copy mode.
	s, r = searchWith(t, map[string][]string{"%4": {"payments"}}, "payments")
	defer stop(s)
	r.reset()
	feed(s, "\r")
	for _, c := range r.cmds {
		if strings.Contains(c, "copy-mode") || strings.Contains(c, "send-keys") {
			t.Errorf("name hit ran %q", c)
		}
	}
	if !r.has("select-window -t @2") {
		t.Errorf("name hit: %v", r.cmds)
	}
}

func TestMatchedText(t *testing.T) {
	for _, c := range []struct {
		line string
		pos  []int
		want string
	}{
		{"payments-api pod", []int{0, 1, 2, 13, 14, 15}, "payments-api pod"},
		{"x a.b) y", []int{2, 3, 4, 5}, "a.b)"},
		{"abc", nil, ""},
		{"abc", []int{9}, ""},
		{"ab" + strings.Repeat(" ", 200) + "longest", append([]int{0, 1}, 202, 203, 204, 205, 206, 207, 208), "longest"},
	} {
		if got := matchedText(c.line, c.pos); got != c.want {
			t.Errorf("%q %v: %q, want %q", c.line, c.pos, got, c.want)
		}
	}
}

// The arrows (normal and application cursor mode) and Ctrl-n/Ctrl-p move
// the cursor among results while the query stays open, also over items
// matched only by their content (the cursor used to resolve against the
// rows without the search's content, so it vanished); the cursor fill
// follows on screen.
func TestSearchArrowsMoveAmongResults(t *testing.T) {
	s, _ := searchWith(t, map[string][]string{"%3": {"zeta-alpha"}, "%4": {"zeta-beta"}}, "zeta")
	defer stop(s)
	fill := func() []int {
		v := s.view()
		var rows []int
		for i, l := range ui.Render(v) {
			if strings.Contains(l, "48;2;49;50;68") && i < v.Height-2 {
				rows = append(rows, i)
			}
		}
		return rows
	}
	at := func() string { return s.curWin + "/" + s.curPane }
	if at() != "@2/%3" || len(fill()) == 0 {
		t.Fatalf("first result not selected: %s, fill %v", at(), fill())
	}
	first := fill()
	for _, step := range []struct{ keys, want string }{
		{"\x1b[B", "@3/"}, {"\x1b[A", "@2/%3"},
		{"\x1bOB", "@3/"}, {"\x1bOA", "@2/%3"},
		{"\x0e", "@3/"}, {"\x10", "@2/%3"},
	} {
		feed(s, step.keys)
		if at() != step.want {
			t.Errorf("%q: cursor %s, want %s", step.keys, at(), step.want)
		}
		if f := fill(); len(f) == 0 || (step.want == "@3/") == (f[0] == first[0]) {
			t.Errorf("%q: fill on %v (first result %v)", step.keys, f, first)
		}
	}
	if string(s.search.Query) != "zeta" {
		t.Errorf("query %q", string(s.search.Query))
	}
	// A refresh re-ranks: the cursor stays on its item, not its index.
	feed(s, "\x1b[B")
	s.sdata.Panes["%4"].Scrollback = []string{"zeta zeta-beta zeta"}
	s.sdata.Panes["%3"].Scrollback = nil
	s.sdata.Ver++
	if at() != "@3/" {
		t.Errorf("after re-rank: %s", at())
	}
	if v := s.view(); v.Cursor == nil || v.Cursor.Row != 2 {
		t.Errorf("after re-rank: %+v", v.Cursor)
	}
}

// A query with no results yet: the first result to appear takes the
// cursor.
func TestSearchFirstResultWhenItAppears(t *testing.T) {
	s, _ := searchWith(t, nil, "qqq")
	defer stop(s)
	if s.view().Cursor != nil {
		t.Fatal("cursor without results")
	}
	s.sdata.Panes["%4"] = &search.Pane{Scrollback: []string{"qqq"}}
	s.sdata.Ver++
	if v := s.view(); v.Cursor == nil || v.Cursor.Row != 2 {
		t.Errorf("cursor %+v", v.Cursor)
	}
}

// The capture indicator: an open (full) capture shows the spinner from
// its start; a refresh only once it ran past slowCapture. The outcome
// glyph follows only a capture slower than slowCapture; a log line only
// for a full capture or an error.
func TestCaptureIndicator(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	s.sdata = &ui.SearchData{Pick: map[string]int{}, Panes: map[string]*search.Pane{"%4": {}}}
	s.search = &ui.Search{}
	now := time.Now()
	logged := func(f func()) []string {
		off := namer.ActivitySize()
		f()
		return namer.ReadActivity(off)
	}
	for _, c := range []struct {
		name      string
		full      bool
		age, took time.Duration
		lines     []string
		err       error
		spin      bool
		glyph     string
		log       bool
	}{
		{"open, quick", true, 0, 20 * time.Millisecond, []string{"a"}, nil, true, "", true},
		{"open, slow", true, 0, 400 * time.Millisecond, []string{"a"}, nil, true, namer.GlyphDone, true},
		{"tick, quick", false, 10 * time.Millisecond, 10 * time.Millisecond, []string{"b"}, nil, false, "", false},
		{"tick, slow, changed", false, 200 * time.Millisecond, 200 * time.Millisecond, []string{"c"}, nil, true, namer.GlyphDone, false},
		{"tick, slow, same", false, 200 * time.Millisecond, 200 * time.Millisecond, []string{"c"}, nil, true, namer.GlyphSkip, false},
		{"tick, error", false, 0, 5 * time.Millisecond, nil, errTest, false, namer.GlyphFail, true},
	} {
		s.ind = indicator{}
		j := &capJob{full: c.full, start: now.Add(-c.age)}
		s.capRun = j
		if got := s.capturing(now); got != c.spin {
			t.Errorf("%s: capturing %v", c.name, got)
		}
		if s.updateSpin(); s.spinT == nil {
			t.Errorf("%s: no spinner tick while capturing", c.name)
		}
		r := &capResult{job: j, lines: map[string][]string{}, err: c.err, took: c.took}
		if c.lines != nil {
			r.lines["%4"] = c.lines
		}
		lines := logged(func() { s.onCapture(r) })
		if g := s.ind.current(time.Now()); g != c.glyph {
			t.Errorf("%s: footer %q, want %q", c.name, g, c.glyph)
		}
		if (len(lines) > 0) != c.log {
			t.Errorf("%s: log %q", c.name, lines)
		}
		if s.capRun != nil || s.running() != 0 || s.spinT != nil {
			t.Errorf("%s: still running", c.name)
		}
	}
	// A capture superseded or outlived by its search is dropped.
	old := &capJob{full: true, start: now}
	s.capRun = &capJob{full: true, start: now}
	s.onCapture(&capResult{job: old, lines: map[string][]string{"%4": {"stale"}}})
	if s.capRun == nil || len(s.sdata.Panes["%4"].Scrollback) == 1 && s.sdata.Panes["%4"].Scrollback[0] == "stale" {
		t.Error("stale capture applied")
	}
	s.closeSearch()
	if s.capRun != nil {
		t.Error("close kept the capture")
	}
}

type testErr string

func (e testErr) Error() string { return string(e) }

const errTest = testErr("tmux: server exited")

// A pane gone between list-panes and its capture is not an error: tmux
// stops the line there, the panes after it are tried again next time.
func TestRunCapturePaneGone(t *testing.T) {
	j := &capJob{start: time.Now(), ids: []string{"%1", "%2", "%3"}, cmds: []string{"c1", "c2", "c3"}}
	r := runCapture(goneTM{}, j)
	if r.err != nil || len(r.lines) != 1 || r.lines["%1"] == nil || strings.Join(r.failed, ",") != "%2,%3" {
		t.Errorf("err %v lines %v failed %v", r.err, r.lines, r.failed)
	}
}

type goneTM struct{}

func (goneTM) Run(c ...string) ([][]string, error) {
	return [][]string{{"out"}, {"can't find pane: %2"}}, testErr("tmux: can't find pane: %2")
}
