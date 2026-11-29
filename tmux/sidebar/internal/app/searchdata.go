package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/jobs"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/namer"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/search"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/tmux"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

// searchEvery is how often an open search re-reads what changed.
const searchEvery = 2 * time.Second

// searchFormat lists what search reads per pane besides the snapshot.
const searchFormat = "#{pane_id}\t#{@tmux_sidebar_role}\t#{" + clean + "@pane_desc}\t#{" + clean + "@pane_keywords}\t#{" + clean + "@claude_transcript}\t."

// loadSearch builds the content a search looks in (SPEC §5b): each pane's
// description and keywords, command log, Claude transcript (delta reads,
// kept between searches) and scrollback (captured now, in one control
// command, freed when the search closes). Called when a search opens,
// every searchEvery while it is open, and on Ctrl-r.
func (s *Sidebar) loadSearch() {
	if s.sdata == nil {
		s.sdata = &ui.SearchData{Pick: map[string]int{}}
	}
	d := s.sdata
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
		if len(f) != 6 || f[1] != "" {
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
		if path := f[4]; path != "" && claudePane && s.cfg.JobOn(jobs.TranscriptIdx) {
			t := s.transcripts[id]
			if t == nil || t.Path != path {
				t = &search.Transcript{Path: path}
				s.transcripts[id] = t
			}
			t.Update()
			p.Transcript = t.Lines
			transcripts[id] = true
		}
		// The transcript covers a Claude pane; a shell pane's scrollback
		// is captured (the visible screen only for full-screen apps).
		if !claudePane && s.cfg.JobOn(jobs.SearchScroll) && s.cfg.SearchDepth > 0 {
			capture = append(capture, fmt.Sprintf("capture-pane -p -J -S -%d -t %s", s.cfg.SearchDepth, id))
			captured = append(captured, id)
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
	if len(capture) > 0 {
		start := time.Now()
		blocks, err := s.tm.Run(capture...)
		if err != nil {
			logf("search capture: %v", err)
		}
		for k, b := range blocks {
			if k < len(captured) {
				d.Panes[captured[k]].Scrollback = search.Scrollback(strings.Join(b, "\n"))
			}
		}
		search.CapTotal(d.Panes)
		s.lastCapture = time.Since(start)
	}
	d.Ver++
}

// closeSearch frees the captured content; the transcript index stays.
func (s *Sidebar) closeSearch() {
	s.search = nil
	if s.sdata != nil {
		s.sdata = nil
	}
	if s.searchT != nil {
		s.searchT.Stop()
		s.searchT = nil
	}
}
