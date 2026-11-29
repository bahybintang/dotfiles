// Package resurrect strips the sidebar's panes out of a tmux-resurrect save
// file, so a restore does not recreate them as stray shells.
package resurrect

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/layout"
)

// PaneRef identifies a live sidebar pane as resurrect saves it.
type PaneRef struct {
	Session string
	Window  string // window_index
	Index   string // pane_index
	ID      string // %N
	Pid     int    // pane_pid; 0 if unknown
}

// Field positions in a resurrect "pane" line.
const (
	fSession = 1
	fWindow  = 2
	fIndex   = 5
	fPid     = 10
)

// Filter rewrites a save file: drops "pane" lines of sidebar panes,
// renumbers the remaining pane_index values per window, and removes the
// panes from each "window" line's layout.
//
// A pane line is matched by its pane_pid when both it and the live pane
// have one (indices can shift between the save and this filter, and a
// shifted index would drop a user pane); otherwise by session, window and
// pane index. If a window's layout cannot be edited, Filter returns an
// error and the caller must leave the file as it was.
func Filter(data string, sidebar []PaneRef) (string, error) {
	if len(sidebar) == 0 {
		return data, nil
	}
	byIdx := map[[3]string]PaneRef{}
	byPid := map[int]PaneRef{}
	for _, p := range sidebar {
		byIdx[[3]string{p.Session, p.Window, p.Index}] = p
		if p.Pid > 0 {
			byPid[p.Pid] = p
		}
	}
	match := func(f []string) (PaneRef, bool) {
		if pid, err := strconv.Atoi(f[fPid]); err == nil && pid > 0 {
			if p, ok := byPid[pid]; ok {
				return p, true
			}
			// The line has a pid that is no sidebar's: an index match is
			// trusted only for a ref whose pid is unknown.
			p, ok := byIdx[[3]string{f[fSession], f[fWindow], f[fIndex]}]
			return p, ok && p.Pid == 0
		}
		p, ok := byIdx[[3]string{f[fSession], f[fWindow], f[fIndex]}]
		return p, ok
	}
	lines := strings.Split(data, "\n")
	isPane := func(f []string) bool { return len(f) > fPid && f[0] == "pane" }

	// First pass: lowest original pane_index per window, so renumbering
	// keeps pane-base-index.
	base := map[[2]string]int{}
	for _, l := range lines {
		f := strings.Split(l, "\t")
		if !isPane(f) {
			continue
		}
		k := [2]string{f[fSession], f[fWindow]}
		if n, err := strconv.Atoi(f[fIndex]); err == nil {
			if b, ok := base[k]; !ok || n < b {
				base[k] = n
			}
		}
	}
	// Order surviving panes by original index, then assign dense indices.
	type pl struct {
		line, idx int
	}
	perWin := map[[2]string][]pl{}
	dropIDs := map[[2]string]map[string]bool{}
	drop := map[int]bool{}
	for i, l := range lines {
		f := strings.Split(l, "\t")
		if !isPane(f) {
			continue
		}
		k := [2]string{f[fSession], f[fWindow]}
		if p, ok := match(f); ok {
			drop[i] = true
			if dropIDs[k] == nil {
				dropIDs[k] = map[string]bool{}
			}
			dropIDs[k][p.ID] = true
			continue
		}
		n, _ := strconv.Atoi(f[fIndex])
		perWin[k] = append(perWin[k], pl{i, n})
	}
	if len(drop) == 0 {
		return data, nil
	}
	for k, ps := range perWin {
		if dropIDs[k] == nil {
			continue // nothing removed from this window
		}
		sort.Slice(ps, func(a, b int) bool { return ps[a].idx < ps[b].idx })
		for j, p := range ps {
			f := strings.Split(lines[p.line], "\t")
			f[fIndex] = strconv.Itoa(base[k] + j)
			lines[p.line] = strings.Join(f, "\t")
		}
	}
	for i, l := range lines {
		f := strings.Split(l, "\t")
		if len(f) < 7 || f[0] != "window" {
			continue
		}
		ids := dropIDs[[2]string{f[1], f[2]}]
		if ids == nil {
			continue
		}
		out, _, ok := layout.RemovePanes(f[6], ids)
		if !ok {
			return data, fmt.Errorf("resurrect: cannot remove sidebar panes from the layout of window %s:%s", f[1], f[2])
		}
		f[6] = out
		lines[i] = strings.Join(f, "\t")
	}
	out := lines[:0]
	for i, l := range lines {
		if !drop[i] {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n"), nil
}

// FilterFile applies Filter to path. The file is replaced atomically (a
// temporary file in the same directory, then rename), following a symlink
// such as resurrect's "last" to the real save. On any error the file is
// left unchanged.
func FilterFile(path string, sidebar []PaneRef) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	st, err := os.Stat(real)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(real)
	if err != nil {
		return err
	}
	out, err := Filter(string(b), sidebar)
	if err != nil {
		return err
	}
	if out == string(b) {
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(real), ".tmux-sidebar-filter-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.WriteString(out); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(st.Mode().Perm()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), real)
}
