package claude

import (
	"os"
	"strings"
	"sync"
)

// StaleChecker counts Claude sessions still running a binary an upgrade
// deleted (same test as tmux/scripts/claude-stale.sh). The executable path
// is looked up once per pid; each Count is then just a stat per session.
type StaleChecker struct {
	mu   sync.Mutex
	exe  map[int]string
	busy map[int]bool
}

func NewStaleChecker() *StaleChecker {
	return &StaleChecker{exe: map[int]string{}, busy: map[int]bool{}}
}

// Count returns the number of stale sessions among ss. Unknown pids are
// resolved in the background; onResolved runs when one finishes so the
// caller can recount.
func (c *StaleChecker) Count(ss []Session, onResolved func()) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	live := map[int]bool{}
	n := 0
	for _, s := range ss {
		live[s.Pid] = true
		exe, ok := c.exe[s.Pid]
		if !ok {
			if !c.busy[s.Pid] {
				c.busy[s.Pid] = true
				go func(pid int) {
					p := exePath(pid)
					c.mu.Lock()
					c.exe[pid] = p
					delete(c.busy, pid)
					c.mu.Unlock()
					if onResolved != nil {
						onResolved()
					}
				}(s.Pid)
			}
			continue
		}
		if strings.HasSuffix(exe, "/claude") {
			if _, err := os.Stat(exe); err != nil {
				n++
			}
		}
	}
	for pid := range c.exe {
		if !live[pid] {
			delete(c.exe, pid)
		}
	}
	return n
}
