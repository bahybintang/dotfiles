// Package headwatch watches a set of files without polling: the HEAD files
// of the git repositories the sidebar shows (a branch switch fires no tmux
// event), and the activity log the other processes append to.
package headwatch

import "sort"

// Diff compares the watched set with the wanted one: what to add and what
// to remove, each sorted. Empty paths are ignored.
func Diff(have map[string]bool, want []string) (add, remove []string) {
	w := map[string]bool{}
	for _, p := range want {
		if p == "" || w[p] {
			continue
		}
		w[p] = true
		if !have[p] {
			add = append(add, p)
		}
	}
	for p := range have {
		if !w[p] {
			remove = append(remove, p)
		}
	}
	sort.Strings(add)
	sort.Strings(remove)
	return add, remove
}

// signal sends on c without blocking: one pending signal at most.
func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}
