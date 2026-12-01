package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/jobs"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/tmux"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

// Rearranging (SPEC §3, §4): windows swap with swap-window, panes swap with
// swap-pane inside a window, join another with join-pane, or leave for a
// new window with break-pane. Only user panes are moved; the spacer and the
// sidebar are put right by the next reconcile, which also closes a window
// left with no user pane.

// moveRow moves the cursor's row one step: d < 0 up, d > 0 down.
func (s *Sidebar) moveRow(h ui.Hit, d int) {
	if h.Kind != ui.HitRow || h.Row < 0 || h.Row >= len(s.rows) {
		return
	}
	if h.IsPane() {
		s.movePane(s.hitID(h), d)
		return
	}
	if j := h.Row + d; j >= 0 && j < len(s.rows) {
		s.reorder(h.Row, j)
	}
}

// movePane moves pane one place in its window's order; past the first or
// last pane it joins the window above (as its last pane) or below (as its
// first), and past the first or last window it breaks out into a new one
// on that side. The cursor stays on the pane.
func (s *Sidebar) movePane(pane string, d int) {
	p := s.snap.Pane(pane)
	if p == nil || p.Role != "" {
		return
	}
	users := s.snap.UserPanes(p.Window)
	i := -1
	for k, u := range users {
		if u.ID == pane {
			i = k
		}
	}
	if j := i + d; i >= 0 && j >= 0 && j < len(users) {
		s.swapPanes(pane, users[j].ID)
		return
	}
	r := s.rowIndex(p.Window)
	if j := r + d; r >= 0 && j >= 0 && j < len(s.rows) {
		s.joinPane(pane, s.rows[j].ID, d > 0)
		return
	}
	s.breakPane(pane, d < 0)
}

// swapPanes swaps two user panes of one window; focus stays where it is.
// Every move marks ownSelect: tmux reports the window's active pane as
// changed, which would otherwise end keyboard mode.
func (s *Sidebar) swapPanes(a, b string) {
	s.ownSelect = time.Now()
	_, err := s.tm.Run("swap-pane -d -s " + a + " -t " + b)
	s.actErr(err, "moved pane "+a)
	if p := s.snap.Pane(a); p != nil {
		s.curWin, s.curPane, s.curLost = p.Window, a, false
	}
}

// joinPane moves pane into win, after its last user pane or, with front,
// before its first. The split follows the target pane's shape: side by
// side when it is wide (cells are about twice as tall as wide).
func (s *Sidebar) joinPane(pane, win string, front bool) {
	p := s.snap.Pane(pane)
	users := s.snap.UserPanes(win)
	if p == nil || p.Role != "" || p.Window == win || len(users) == 0 {
		return
	}
	t := users[len(users)-1]
	flags := "-d"
	if front {
		t, flags = users[0], "-db"
	}
	if t.Width >= 2*t.Height {
		flags += "h"
	} else {
		flags += "v"
	}
	src := p.Window
	cmds := []string{"join-pane " + flags + " -s " + pane + " -t " + t.ID}
	// The active window's last pane leaving would close the window under
	// the user: go where the pane went.
	if a := s.snap.ActiveWindow(); a != nil && a.ID == src && len(s.snap.UserPanes(src)) == 1 {
		cmds = append(cmds, "select-window -t "+win, "select-pane -t "+pane)
		s.lastActive[win] = pane
	}
	s.ownSelect = time.Now()
	_, err := s.tm.Run(cmds...)
	s.actErr(err, "moved pane "+pane+" to "+win)
	if err != nil {
		return
	}
	s.curWin, s.curPane, s.curLost = win, pane, false
	s.renameAfterMove(src, win)
}

// breakPane moves pane into a new window right after its own (before it
// with front). A window's only pane stays: it already is a window.
func (s *Sidebar) breakPane(pane string, front bool) {
	p := s.snap.Pane(pane)
	if p == nil || p.Role != "" {
		return
	}
	if len(s.snap.UserPanes(p.Window)) <= 1 {
		s.display("already the window's only pane")
		return
	}
	side := "-a"
	if front {
		side = "-b"
	}
	s.ownSelect = time.Now()
	out, err := s.tm.Run("break-pane -d " + side + " -s " + pane + " -t " + p.Window + " -P -F '#{window_id}'")
	s.actErr(err, "moved pane "+pane+" to a new window")
	if err != nil {
		return
	}
	win := ""
	if len(out) > 0 && len(out[0]) > 0 {
		win = strings.TrimSpace(out[0][0])
	}
	if win != "" {
		s.curWin, s.curPane, s.curLost = win, pane, false
	}
	s.renameAfterMove(p.Window, win)
}

// renameAfterMove renews the summary names of the windows a pane left and
// joined (a locked name stays; one pane's name makes no call).
func (s *Sidebar) renameAfterMove(wins ...string) {
	if !s.cfg.JobOn(jobs.WindowNaming) {
		return
	}
	for _, w := range wins {
		if w != "" {
			s.runBackground("name", "--window", w)
		}
	}
}

// dropPane is a pane line dragged and released on to: on another pane of
// its window it swaps with it; on another window's header or pane it joins
// that window as its last pane.
func (s *Sidebar) dropPane(from, to ui.Hit) {
	pane, dst := s.hitID(from), s.hitID(to)
	if pane == "" || dst == "" || pane == dst || to.Row < 0 || to.Row >= len(s.rows) {
		return
	}
	if to.Row == from.Row {
		if to.IsPane() {
			s.swapPanes(pane, dst)
		}
		return
	}
	s.joinPane(pane, s.rows[to.Row].ID, false)
}

// moveMenu is the chooser for "Move to window…": every other window, then
// a new one.
func (s *Sidebar) moveMenu(h ui.Hit, x, y int) {
	client := s.client()
	if client == "" || !h.IsPane() || h.Row < 0 || h.Row >= len(s.rows) {
		return
	}
	r := s.rows[h.Row]
	p := r.Panes[h.Pane]
	act := s.menuCmd(client)
	var items []string
	key := 0
	for _, w := range s.rows {
		if w.ID == r.ID {
			continue
		}
		k := ""
		if key < 9 {
			key++
			k = itoa(key)
		}
		items = append(items, tmux.EscapeFormat(fmt.Sprintf("%d %s", w.Index, w.Name)), k, act("pjoin:"+w.ID, p.ID))
	}
	if len(items) > 0 {
		items = append(items, "", "", "")
	}
	items = append(items, "New window", "n", act("pbreak", p.ID))
	title := tmux.EscapeFormat(fmt.Sprintf(" move %s to ", p.Name))
	s.showMenu(client, title, items, x, y)
}

// paneHit is pane's line as a hit in the current rows.
func (s *Sidebar) paneHit(pane string) (ui.Hit, bool) {
	p := s.snap.Pane(pane)
	if p == nil {
		return ui.Hit{}, false
	}
	r := s.rowIndex(p.Window)
	if r < 0 {
		return ui.Hit{}, false
	}
	j := paneIndex(s.rows[r], pane)
	return ui.Hit{Kind: ui.HitRow, Row: r, Pane: j}, j >= 0
}
