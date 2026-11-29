package app

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/claude"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/jobs"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/namer"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/tmux"
)

// refreshMinCommands is how many commands logged since a shell name make
// it worth refreshing.
const refreshMinCommands = 5

// RefreshCtx is what RefreshPick needs besides the snapshot.
type RefreshCtx struct {
	Now      time.Time
	Every    time.Duration // the settings' refresh interval; 0 is off
	Windows  bool          // settings: auto-name windows (and Claude panes)
	Panes    bool          // settings: auto-name shell panes
	Logs     func(p Pane) []namer.LogEntry
	PromptAt func(p Pane) time.Time // when its Claude prompt was stored; zero none
}

// RefreshPick lists the names the minute's refresh may renew, oldest
// first, each as the arguments of `tmux-sidebar name`. A window or pane is
// due when a namer named it at least Every ago, no refresh kept its name
// (@name_checked) within Every, nobody locked it, and there is new
// context since it was named: refreshMinCommands commands for shell
// names, a newer prompt for Claude ones. The namer still skips an input
// it named from already, and marks it checked.
func RefreshPick(s Snapshot, byPane map[string][]claude.Session, c RefreshCtx) [][]string {
	if c.Every <= 0 {
		return nil
	}
	type cand struct {
		at   int64
		args []string
	}
	var picks []cand
	consider := func(at int64, args ...string) { picks = append(picks, cand{at, args}) }
	ago := func(at int64) time.Duration { return c.Now.Sub(time.Unix(at, 0)) }
	due := func(at, checked int64) bool {
		return at > 0 && ago(at) >= c.Every && (checked <= 0 || ago(checked) >= c.Every)
	}
	newCmds := func(ps []Pane, since int64) int {
		n := 0
		for _, p := range ps {
			for _, e := range c.Logs(p) {
				if e.Time > since {
					n++
				}
			}
		}
		return n
	}
	newPrompt := func(ps []Pane, since int64) bool {
		for _, p := range ps {
			if len(byPane[p.ID]) == 0 {
				continue
			}
			if t := c.PromptAt(p); !t.IsZero() && t.Unix() > since {
				return true
			}
		}
		return false
	}
	hasClaude := func(ps []Pane) bool {
		for _, p := range ps {
			if len(byPane[p.ID]) > 0 {
				return true
			}
		}
		return false
	}
	for _, w := range s.Windows {
		users := s.UserPanes(w.ID)
		if c.Windows && !w.Locked && due(w.NameAt, w.CheckedAt) {
			if (hasClaude(users) && newPrompt(users, w.NameAt)) || (!hasClaude(users) && newCmds(users, w.NameAt) >= refreshMinCommands) {
				consider(w.NameAt, "--window", w.ID, "--refresh")
			}
		}
		if len(users) < 2 {
			continue // a lone pane's name is the window's
		}
		for _, p := range users {
			if p.NameLocked || !due(p.NameAt, p.CheckedAt) {
				continue
			}
			one := []Pane{p}
			switch {
			case len(byPane[p.ID]) > 0:
				if c.Windows && newPrompt(one, p.NameAt) {
					consider(p.NameAt, "--window", w.ID, "--claude-pane", p.ID, "--pane-only", "--refresh")
				}
			case c.Panes && newCmds(one, p.NameAt) >= refreshMinCommands:
				consider(p.NameAt, "--pane", p.ID, "--pane-only", "--refresh")
			}
		}
	}
	sort.SliceStable(picks, func(i, j int) bool { return picks[i].at < picks[j].at })
	out := make([][]string, len(picks))
	for i, p := range picks {
		out[i] = p.args
	}
	return out
}

// refreshChain is how many due names one minute's refresh may look at.
// The namer exits namer.ExitNoCall when it made no model call (the input
// was unchanged), and only then does the chain go on: one model call a
// minute at most, and an unchanged name does not use up the minute.
const refreshChain = 4

// maybeRefresh is the name_refresh job, on the minute tick: the oldest
// due names, one after another until one makes a model call, and only
// when the model budget allows a call. every is how old a name must be.
func (s *Sidebar) maybeRefresh(now time.Time, every time.Duration, budget bool) jobs.Result {
	if !budget || every <= 0 {
		return jobs.Result{}
	}
	sock := tmux.SocketPath()
	picks := RefreshPick(s.snap, s.byPane, RefreshCtx{
		Now: now, Every: every,
		Windows: s.cfg.JobOn(jobs.WindowNaming), Panes: s.cfg.JobOn(jobs.PaneNaming),
		Logs: func(p Pane) []namer.LogEntry {
			if r, _, ok := namer.ReadRecord(namer.CmdLogFile(sock, p.ID), p.Pid); ok {
				return namer.ParseLog(r.Body)
			}
			return nil
		},
		PromptAt: func(p Pane) time.Time {
			if _, st, ok := namer.ReadRecord(namer.PromptFile(sock, p.ID), p.Pid); ok {
				return st.ModTime()
			}
			return time.Time{}
		},
	})
	if len(picks) == 0 {
		return jobs.Result{}
	}
	picks = picks[:min(len(picks), refreshChain)]
	logf("refresh: name %v", picks)
	s.tm.Run("run -b " + tmux.Quote(tmux.EscapeFormat(s.refreshCmd(picks))))
	// The namer logs the outcome; the budget counts the call it may make.
	return jobs.Result{Model: true}
}

// refreshCmd is the shell command that runs the picks in turn, going on
// past a pick only when it exited namer.ExitNoCall.
func (s *Sidebar) refreshCmd(picks [][]string) string {
	var b strings.Builder
	for i, args := range picks {
		b.WriteString(s.selfCmd(append([]string{"name"}, args...)...) + " >/dev/null 2>&1")
		if i < len(picks)-1 {
			b.WriteString("; [ $? -eq " + strconv.Itoa(namer.ExitNoCall) + " ] || exit 0; ")
		}
	}
	return b.String() + " || true"
}

// renameArgs are the `tmux-sidebar name` arguments that rename one row
// now (R, the menu's "Re-run auto-name"), and the tmux commands to run
// first: a locked (hand-made) name is unlocked and its input forgotten,
// so the model replaces it. An unlocked name keeps its input: when that
// is unchanged the namer makes no call and says so.
func (s *Sidebar) renameArgs(win, pane string) (pre, args []string) {
	w := s.snap.Window(win)
	if pane == "" {
		if w != nil && w.Locked {
			pre = []string{"set -wu -t " + win + " @name_locked", "set -wu -t " + win + " @name_input"}
		}
		return pre, []string{"name", "--window", win, "--force"}
	}
	p := s.snap.Pane(pane)
	if p != nil && p.NameLocked {
		pre = []string{"set -pu -t " + pane + " @pane_name_locked", "set -pu -t " + pane + " @pane_name_input"}
	}
	if len(s.byPane[pane]) > 0 || (p != nil && namer.IsClaudeCmd(p.Cmd)) {
		return pre, []string{"name", "--window", win, "--claude-pane", pane, "--pane-only", "--force"}
	}
	return pre, []string{"name", "--pane", pane, "--pane-only", "--force"}
}

// renameNow is R and the menu's "Re-run auto-name" on a row.
func (s *Sidebar) renameNow(win, pane string) {
	pre, args := s.renameArgs(win, pane)
	if len(pre) > 0 {
		if _, err := s.tm.Run(pre...); err != nil {
			s.act(namer.GlyphFail, "unlock "+win+pane+": "+err.Error())
			return
		}
	}
	s.runBackground(args...)
}

// refreshAll is the settings action "Refresh all names now": every
// unlocked window and pane, one after another in one background job; the
// namer skips those whose input is unchanged without a model call.
func (s *Sidebar) refreshAll() {
	var calls []string
	n := 0
	for _, w := range s.snap.Windows {
		if !w.Locked {
			_, args := s.renameArgs(w.ID, "")
			calls = append(calls, s.selfCmd(args...))
			n++
		}
		users := s.snap.UserPanes(w.ID)
		if len(users) < 2 {
			continue
		}
		for _, p := range users {
			if !p.NameLocked {
				_, args := s.renameArgs(w.ID, p.ID)
				calls = append(calls, s.selfCmd(args...))
				n++
			}
		}
	}
	if n == 0 {
		s.act(namer.GlyphSkip, "refresh all: nothing unlocked")
		return
	}
	s.tm.Run("run -b " + tmux.Quote(tmux.EscapeFormat(strings.Join(calls, " >/dev/null 2>&1 ; ")+" >/dev/null 2>&1 || true")))
	s.act(namer.GlyphDone, "refresh all: "+strconv.Itoa(n)+" queued")
}

// runBackground starts `tmux-sidebar <args>` as a tmux job: it outlives
// nothing of ours and its output goes nowhere.
func (s *Sidebar) runBackground(args ...string) {
	s.tm.Run("run -b " + tmux.Quote(tmux.EscapeFormat(s.selfCmd(args...)+" >/dev/null 2>&1 || true")))
}
