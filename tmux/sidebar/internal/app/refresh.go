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
				switch {
				case len(users) != 1:
					consider(w.NameAt, "--window", w.ID, "--refresh")
				case hasClaude(users):
					// One pane: one call names the window and the pane.
					consider(w.NameAt, "--window", w.ID, "--claude-pane", users[0].ID, "--refresh")
				default:
					consider(w.NameAt, "--pane", users[0].ID, "--refresh")
				}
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

// nameArgs are the `tmux-sidebar name` arguments that name one row now
// (R, U, the menu, Refresh all). A pane row names that pane alone; a
// window with one user pane names the pane and the window in one call
// (SPEC §5), whichever row the cursor is on; a window header with
// several panes names the window. --force only says this is manual: the
// namer still skips a locked name and an unchanged input.
func (s *Sidebar) nameArgs(win, pane string) []string {
	single := false
	if users := s.snap.UserPanes(win); len(users) == 1 && (pane == "" || pane == users[0].ID) {
		pane, single = users[0].ID, true
	}
	if pane == "" {
		return []string{"name", "--window", win, "--force"}
	}
	var args []string
	p := s.snap.Pane(pane)
	if len(s.byPane[pane]) > 0 || (p != nil && namer.IsClaudeCmd(p.Cmd)) {
		args = []string{"name", "--window", win, "--claude-pane", pane}
	} else {
		args = []string{"name", "--pane", pane}
	}
	if !single {
		args = append(args, "--pane-only")
	}
	return append(args, "--force")
}

// rowLocks are the lock options a row's name is protected by: what R
// leaves alone and U clears. A single-pane window's row is its window
// and its pane. unset also forgets each locked name's input hash
// (@name_input, @pane_name_input): a hand-made name was not made from
// that input, so after U the next naming calls the model once even when
// nothing new was logged, and replaces it.
func (s *Sidebar) rowLocks(win, pane string) (locked bool, unset []string) {
	users := s.snap.UserPanes(win)
	if pane == "" && len(users) == 1 {
		pane = users[0].ID
	}
	winLocked, paneLocked := false, false
	if w := s.snap.Window(win); w != nil && (pane == "" || len(users) == 1) {
		winLocked = w.Locked
		if winLocked {
			unset = append(unset, unlockWindow(win)...)
		}
	}
	if p := s.snap.Pane(pane); p != nil {
		paneLocked = p.NameLocked
		if paneLocked {
			unset = append(unset, unlockPane(pane)...)
		}
	}
	switch {
	case pane == "": // a window header with several panes
		return winLocked, unset
	case len(users) == 1: // the window and its pane: kept only when both are
		return winLocked && paneLocked, unset
	}
	return paneLocked, unset
}

// hintFor is how long the footer leads with "U unlock" after R on a
// locked row.
const hintFor = 3 * time.Second

// renameNow is R and the menu's "Re-run auto-name" on a row: a locked
// (hand-made) name is kept, no call, and the footer shows the key that
// unlocks it.
func (s *Sidebar) renameNow(win, pane string) {
	if locked, _ := s.rowLocks(win, pane); locked {
		id := win
		if pane != "" {
			id = pane
		}
		s.act(namer.GlyphSkip, id+" locked, kept")
		s.hintUnlockAt = time.Now()
		if s.actC != nil {
			time.AfterFunc(hintFor+50*time.Millisecond, func() { signal1(s.actC) })
		}
		return
	}
	s.runBackground(s.nameArgs(win, pane)...)
}

// unlockWindow and unlockPane clear a lock and the input hash behind the
// name (see rowLocks). An unlocked window's name becomes its applied
// name: otherwise the sync the unset triggers sees a hand-made name and
// locks it again before the namer runs ("unlocked", then "locked, kept").
func unlockWindow(win string) []string {
	return []string{"set -wu -t " + win + " @name_locked", "set -wu -t " + win + " @name_input",
		"set -wF -t " + win + ` @name_applied "#{window_name}"`}
}

func unlockPane(pane string) []string {
	return []string{"set -pu -t " + pane + " @pane_name_locked", "set -pu -t " + pane + " @pane_name_input"}
}

// unlockRename is U and the menu's "Unlock & auto-name": the row's lock
// and the input hash behind its hand-made name go, then it is named like
// R. With the hash gone, an unchanged input still makes exactly one model
// call and the hand-made name is replaced; R afterwards skips again until
// the input changes. An unlocked row is just R.
func (s *Sidebar) unlockRename(win, pane string) { s.unlockAndName(win, pane, false) }

// rerunName is `a`, "re-run auto-name" for real: U, and the input hash of
// an unlocked name goes too, so the row makes exactly one model call even
// when nothing new was logged (R would log "unchanged, no call"). The
// targets are the ones nameArgs names: a multi-pane header its window, a
// pane of a multi-pane window that pane, a single-pane window both.
func (s *Sidebar) rerunName(win, pane string) { s.unlockAndName(win, pane, true) }

func (s *Sidebar) unlockAndName(win, pane string, fresh bool) {
	locked, unset := s.rowLocks(win, pane)
	id := win
	if pane != "" {
		id = pane
	}
	if fresh {
		users := s.snap.UserPanes(win)
		p := pane
		if p == "" && len(users) == 1 {
			p = users[0].ID
		}
		if p == "" || len(users) == 1 {
			unset = append(unset, "set -wu -t "+win+" @name_input")
		}
		if p != "" {
			unset = append(unset, "set -pu -t "+p+" @pane_name_input")
		}
	}
	if len(unset) > 0 {
		if _, err := s.tm.Run(unset...); err != nil {
			s.act(namer.GlyphFail, "unlock "+id+": "+err.Error())
			return
		}
		if locked {
			s.logAct(namer.GlyphDone, "unlocked "+id)
		}
	}
	s.hintUnlockAt = time.Time{}
	s.runBackground(s.nameArgs(win, pane)...)
}

// unlockAll is the settings action "Unlock all & refresh names" after its
// confirmation: every lock in the session goes, with the input hash behind
// each locked name (so each gets a fresh model name), then Refresh all.
// Names that were not locked keep their hash and skip when unchanged.
func (s *Sidebar) unlockAll() {
	var unset []string
	n := 0
	for _, w := range s.snap.Windows {
		if w.Locked {
			unset = append(unset, unlockWindow(w.ID)...)
			n++
		}
	}
	for _, p := range s.snap.Panes {
		if p.Role == "" && p.NameLocked {
			unset = append(unset, unlockPane(p.ID)...)
			n++
		}
	}
	if len(unset) > 0 {
		if _, err := s.tm.Run(unset...); err != nil {
			s.act(namer.GlyphFail, "unlock all: "+err.Error())
			return
		}
		for i := range s.snap.Windows {
			s.snap.Windows[i].Locked = false
		}
		for i := range s.snap.Panes {
			s.snap.Panes[i].NameLocked = false
		}
	}
	s.logAct(namer.GlyphDone, "unlocked "+strconv.Itoa(n)+" names")
	s.refreshAll()
}

// lockHandRenamed locks a window named by hand outside the sidebar
// (rename-window, new-window -n): tmux turned its automatic-rename off and
// its name is not the one the namer applied (@name_applied, set in the
// same command as the namer's rename, so a namer rename never shows up
// here). A window tmux still names itself ("zsh") is not hand-named. A
// window the namer named before @name_applied existed adopts its name.
func (s *Sidebar) lockHandRenamed() {
	var cmds []string
	for i, w := range s.snap.Windows {
		if w.Locked || w.Naming || w.AutoRename || w.Name == w.Applied {
			continue
		}
		if w.Applied == "" && w.NameAt > 0 {
			cmds = append(cmds, "set -w -t "+w.ID+" @name_applied "+tmux.Quote(w.Name))
			s.snap.Windows[i].Applied = w.Name
			continue
		}
		cmds = append(cmds, "set -w -t "+w.ID+" @name_locked 1")
		s.snap.Windows[i].Locked = true
	}
	if len(cmds) > 0 {
		if _, err := s.tm.Run(cmds...); err != nil {
			logf("lock renamed: %v", err)
		}
	}
}

// refreshAll is the settings action "Refresh all names now": every
// unlocked window and pane (locked ones are kept), one after another in one background job; the
// namer skips those whose input is unchanged without a model call.
func (s *Sidebar) refreshAll() {
	var calls []string
	n := 0
	for _, w := range s.snap.Windows {
		users := s.snap.UserPanes(w.ID)
		if locked, _ := s.rowLocks(w.ID, ""); !locked {
			calls = append(calls, s.selfCmd(s.nameArgs(w.ID, "")...))
			n++
		}
		if len(users) < 2 {
			continue // the window's call named its only pane too
		}
		for _, p := range users {
			if !p.NameLocked {
				calls = append(calls, s.selfCmd(s.nameArgs(w.ID, p.ID)...))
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
