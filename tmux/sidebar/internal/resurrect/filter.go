// Package resurrect strips the sidebar's panes out of a tmux-resurrect save
// file, so a restore does not recreate them as stray shells.
package resurrect

import (
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/layout"
)

// PaneRef identifies a pane as resurrect saves it.
type PaneRef struct {
	Session string
	Window  string // window_index
	Index   string // pane_index
	ID      string // %N
}

// Filter rewrites a save file: drops "pane" lines of sidebar panes,
// renumbers the remaining pane_index values per window, and removes the
// panes from each "window" line's layout.
func Filter(data string, sidebar []PaneRef) string {
	drop := map[[3]string]bool{}
	dropIDs := map[[2]string]map[string]bool{}
	for _, p := range sidebar {
		drop[[3]string{p.Session, p.Window, p.Index}] = true
		k := [2]string{p.Session, p.Window}
		if dropIDs[k] == nil {
			dropIDs[k] = map[string]bool{}
		}
		dropIDs[k][p.ID] = true
	}
	if len(drop) == 0 {
		return data
	}
	lines := strings.Split(data, "\n")

	// First pass: lowest original pane_index per window, so renumbering
	// keeps pane-base-index.
	base := map[[2]string]int{}
	for _, l := range lines {
		f := strings.Split(l, "\t")
		if len(f) < 6 || f[0] != "pane" {
			continue
		}
		k := [2]string{f[1], f[2]}
		if n, err := strconv.Atoi(f[5]); err == nil {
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
	for i, l := range lines {
		f := strings.Split(l, "\t")
		if len(f) < 6 || f[0] != "pane" {
			continue
		}
		if drop[[3]string{f[1], f[2], f[5]}] {
			lines[i] = "\x00"
			continue
		}
		n, _ := strconv.Atoi(f[5])
		k := [2]string{f[1], f[2]}
		perWin[k] = append(perWin[k], pl{i, n})
	}
	for k, ps := range perWin {
		sort.Slice(ps, func(a, b int) bool { return ps[a].idx < ps[b].idx })
		for j, p := range ps {
			f := strings.Split(lines[p.line], "\t")
			f[5] = strconv.Itoa(base[k] + j)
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
		if out, _, ok := layout.RemovePanes(f[6], ids); ok {
			f[6] = out
			lines[i] = strings.Join(f, "\t")
		}
	}
	out := lines[:0]
	for _, l := range lines {
		if l != "\x00" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// FilterFile applies Filter to path in place.
func FilterFile(path string, sidebar []PaneRef) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	out := Filter(string(b), sidebar)
	if out == string(b) {
		return nil
	}
	return os.WriteFile(path, []byte(out), 0o644)
}
