package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/jobs"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/namer"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/search"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/settings"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/tmux"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

// searchEvery is how often an open search re-reads what changed.
const searchEvery = 2 * time.Second

// captureBatch is how many capture-pane commands go in one control
// command: 8 panes of MaxSearchDepth lines take tens of milliseconds,
// far from the control connection's 3 s timeout.
const captureBatch = 8

// searchFormat lists what search reads per pane besides the snapshot;
// history_size and pane_activity tell whether its scrollback changed.
const searchFormat = "#{pane_id}\t#{@tmux_sidebar_role}\t#{" + clean + "@pane_desc}\t#{" + clean + "@pane_keywords}\t#{" + clean + "@claude_transcript}\t#{history_size}:#{pane_activity}\t."

// loadSearch builds the content a search looks in (SPEC §5b): each pane's
// description and keywords, command log, Claude transcript (delta reads,
// kept between searches), stored Claude prompts and scrollback (freed
// when the search closes).
// full (search opened, Ctrl-r) captures every pane's scrollback; the
// periodic refresh re-captures only the panes whose history size or
// last activity changed since their capture.
func (s *Sidebar) loadSearch(full bool) {
	if s.sdata == nil {
		s.sdata = &ui.SearchData{Pick: map[string]int{}}
	}
	if s.capStamp == nil || full {
		s.capStamp = map[string]string{}
	}
	d := s.sdata
	prev := d.Panes
	d.Panes, d.Wins = map[string]*search.Pane{}, map[string]*search.Pane{}
	out, err := s.tm.Run(
		"list-panes -s -t "+s.sid+" -F "+tmux.Quote(searchFormat),
		"list-windows -t "+s.sid+" -F "+tmux.Quote("#{window_id}\t#{"+clean+"@name_desc}\t#{"+clean+"@name_keywords}\t."),
	)
	if err != nil || len(out) < 2 {
		logf("search: %v", err)
		return
	}
	sock := tmux.SocketPath()
	transcripts := map[string]bool{}
	var capture []string
	var captured []string
	for _, l := range out[0] {
		f := strings.Split(l, "\t")
		if len(f) != 7 || f[1] != "" {
			continue // our own panes
		}
		id := f[0]
		p := &search.Pane{Desc: f[2], Keywords: f[3]}
		d.Panes[id] = p
		sp := s.snap.Pane(id)
		if sp == nil {
			continue
		}
		if r, _, ok := namer.ReadRecord(namer.CmdLogFile(sock, id), sp.Pid); ok {
			for _, e := range namer.ParseLog(r.Body) {
				p.Commands = append(p.Commands, e.Cmd)
			}
		}
		claudePane := len(s.byPane[id]) > 0 || namer.IsClaudeCmd(sp.Cmd)
		if claudePane {
			// The hooks' prompts: searchable even with no readable transcript.
			var ring []string
			if r, _, ok := namer.ReadRecord(namer.PromptFile(sock, id), sp.Pid); ok {
				ring = namer.Prompts(r.Body)
			}
			p.Prompts = search.PromptLines(ring, sp.Prompt)
		}
		if path := f[4]; path != "" && claudePane && s.cfg.JobOn(jobs.TranscriptIdx) {
			transcripts[id] = true
			if t := s.transcripts[id]; t != nil && t.Path == path {
				t.Update() // a delta: what it gained since
				p.Transcript = t.Lines
			} else {
				s.loadTranscript(id, path)
			}
		}
		// The transcript covers a Claude pane; a shell pane's scrollback
		// is captured (the visible screen only for full-screen apps).
		depth := min(s.cfg.SearchDepth, settings.MaxSearchDepth)
		if !claudePane && s.cfg.JobOn(jobs.SearchScroll) && depth > 0 {
			old, ok := prev[id]
			if ok {
				// Unchanged since its capture, or shown until the new one
				// arrives.
				p.Scrollback = old.Scrollback
			}
			if ok && s.capStamp[id] == f[5] {
				continue
			}
			if s.capRun != nil && !full {
				continue // a capture is under way: the next tick sees it
			}
			capture = append(capture, fmt.Sprintf("capture-pane -p -J -S -%d -t %s", depth, id))
			captured = append(captured, id)
			s.capStamp[id] = f[5]
		}
	}
	for id := range s.transcripts {
		if !transcripts[id] && d.Panes[id] == nil {
			delete(s.transcripts, id) // the pane is gone
		}
	}
	for _, l := range out[1] {
		if f := strings.Split(l, "\t"); len(f) == 4 && (f[1] != "" || f[2] != "") {
			d.Wins[f[0]] = &search.Pane{Desc: f[1], Keywords: f[2]}
		}
	}
	for id := range s.capStamp {
		if d.Panes[id] == nil {
			delete(s.capStamp, id)
		}
	}
	if len(capture) > 0 {
		s.startCapture(full, captured, capture)
	}
	search.CapTotal(d.Panes)
	d.Ver++
}

// loadTranscript reads a transcript for the first time (its last 8 MB)
// off the event loop; onTranscript takes the result. Without the channel
// (tests) it reads in place.
func (s *Sidebar) loadTranscript(id, path string) {
	if s.tLoading == nil {
		s.tLoading = map[string]string{}
	}
	if s.tLoading[id] == path {
		return
	}
	t := &search.Transcript{Path: path, Pane: id}
	if s.transcriptC == nil {
		t.Update()
		s.onTranscript(t)
		return
	}
	s.tLoading[id] = path
	go func(c chan<- *search.Transcript) {
		t.Update()
		c <- t
	}(s.transcriptC)
}

// onTranscript keeps a transcript read off the loop, unless its pane now
// has another one, and shows it in an open search.
func (s *Sidebar) onTranscript(t *search.Transcript) {
	if p, ok := s.tLoading[t.Pane]; ok && p != t.Path {
		return // superseded: the newer read arrives next
	}
	delete(s.tLoading, t.Pane)
	if s.transcripts == nil {
		s.transcripts = map[string]*search.Transcript{}
	}
	s.transcripts[t.Pane] = t
	if d := s.sdata; d != nil && d.Panes[t.Pane] != nil {
		d.Panes[t.Pane].Transcript = t.Lines
		d.Ver++
	}
}

// onSearchTick is the open search's periodic refresh. Nobody is looking
// while no real client has focus: then it reads and captures nothing.
func (s *Sidebar) onSearchTick() {
	if s.search != nil && s.snap.Focused() {
		s.loadSearch(false)
	}
}

// closeSearch frees the captured content; the transcript index stays.
// A capture under way is dropped when it arrives.
func (s *Sidebar) closeSearch() {
	s.search, s.sdata, s.capStamp, s.curTop = nil, nil, nil, false
	if s.capRun != nil {
		s.capRun = nil
		s.updateSpin()
	}
	if s.searchT != nil {
		s.searchT.Stop()
		s.searchT = nil
	}
}

// slowCapture is how long a capture runs before the footer shows it:
// an open or Ctrl-r capture spins from its start, a 2 s refresh only
// past this, and an outcome glyph follows only a capture that took
// longer (most refreshes take a few milliseconds and leave the footer
// alone).
const slowCapture = 150 * time.Millisecond

// capJob is a scrollback capture under way, off the event loop.
type capJob struct {
	full  bool // search opened, Ctrl-r: logged in the activity log
	start time.Time
	ids   []string // pane per command
	cmds  []string
}

// capResult is what a capture brought back.
type capResult struct {
	job    *capJob
	lines  map[string][]string // pane: its scrollback lines
	failed []string            // panes to capture again next time
	n      int                 // panes captured
	err    error               // the first error that was not a pane gone meanwhile
	took   time.Duration
}

// startCapture captures panes' scrollback, at most captureBatch per
// control command, off the event loop; onCapture takes the result.
// Without the channel (tests) it captures in place.
func (s *Sidebar) startCapture(full bool, ids, cmds []string) {
	j := &capJob{full: full, start: time.Now(), ids: ids, cmds: cmds}
	s.capRun = j
	s.updateSpin()
	if s.captureC == nil {
		s.onCapture(runCapture(s.tm, j))
		return
	}
	go func(tm runner, c chan<- *capResult) { c <- runCapture(tm, j) }(s.tm, s.captureC)
}

func runCapture(tm runner, j *capJob) *capResult {
	r := &capResult{job: j, lines: map[string][]string{}}
	for i := 0; i < len(j.cmds); i += captureBatch {
		k := min(i+captureBatch, len(j.cmds))
		blocks, err := tm.Run(j.cmds[i:k]...)
		if err != nil {
			// tmux stops the line at the failing command: its block is
			// the error, the panes after it were not captured.
			if len(blocks) > 0 {
				blocks = blocks[:len(blocks)-1]
			}
			r.failed = append(r.failed, j.ids[i+len(blocks):k]...)
			if r.err == nil && !strings.Contains(err.Error(), "can't find pane") {
				r.err = err
			}
		}
		for n, b := range blocks {
			if i+n < k {
				r.lines[j.ids[i+n]] = search.Scrollback(strings.Join(b, "\n"))
				r.n++
			}
		}
	}
	r.took = time.Since(j.start)
	return r
}

// onCapture puts a capture's lines into the open search and reports it
// (SPEC §6): an error always (footer and log); a capture that took
// longer than slowCapture shows ✓ (· when a refresh changed nothing);
// an open or Ctrl-r capture gets a log line. A capture superseded (a
// newer full one) or outlived by its search is dropped.
func (s *Sidebar) onCapture(r *capResult) {
	if r.job != s.capRun {
		return
	}
	s.capRun = nil
	s.updateSpin()
	d := s.sdata
	if d == nil {
		return
	}
	changed := false
	for id, lines := range r.lines {
		if p := d.Panes[id]; p != nil {
			changed = changed || !slices.Equal(p.Scrollback, lines)
			p.Scrollback = lines
		}
	}
	for _, id := range r.failed {
		delete(s.capStamp, id) // try again next time
	}
	search.CapTotal(d.Panes)
	d.Ver++
	if r.err != nil {
		logf("search capture: %v", r.err)
		s.act(namer.GlyphFail, "search capture failed: "+r.err.Error())
		return
	}
	glyph := namer.GlyphDone
	if !r.job.full && !changed {
		glyph = namer.GlyphSkip
	}
	if r.job.full {
		s.logAct(glyph, fmt.Sprintf("search: captured %d panes in %d ms", r.n, r.took.Milliseconds()))
	}
	if r.took > slowCapture {
		s.outcome(glyph)
	}
}

// capturing reports whether the footer shows a capture as running.
func (s *Sidebar) capturing(now time.Time) bool {
	j := s.capRun
	return j != nil && (j.full || now.Sub(j.start) > slowCapture)
}
