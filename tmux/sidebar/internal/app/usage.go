package app

import (
	"context"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/jobs"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/namer"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/usage"
)

// usageEvery is the least time between two cswap runs, whatever asks.
const usageEvery = time.Minute

// usageResult is a fetch's outcome, delivered to the event loop.
type usageResult struct {
	accts []usage.Account
	err   error
}

// usageState is the Claude usage block's data and fetch bookkeeping.
type usageState struct {
	bin     string // cswap; "" hides the block
	accts   []usage.Account
	busy    bool      // a fetch is running
	again   bool      // asked while busy or too soon: fetch when allowed
	last    time.Time // the last fetch started
	lastErr string    // the last error logged (a repeat is not logged again)
	timer   *time.Timer
	c       chan usageResult
	dueC    chan struct{} // the minute since the last fetch passed
	fetch   func(ctx context.Context, bin string) ([]usage.Account, error)
}

// usageOn reports whether the block shows: cswap is there and the job is
// on.
func (s *Sidebar) usageOn() bool {
	return s.use.bin != "" && s.cfg.JobOn(jobs.ClaudeUsage)
}

// fetchUsage runs `cswap list --json` off the event loop, at most once a
// minute: a request inside the minute (the cache file changes every
// ~10 s) is served when the minute is up.
func (s *Sidebar) fetchUsage() {
	u := &s.use
	if !s.usageOn() {
		return
	}
	if u.busy {
		u.again = true
		return
	}
	if wait := usageEvery - time.Since(u.last); !u.last.IsZero() && wait > 0 {
		u.again = true
		if u.timer == nil && u.dueC != nil {
			u.timer = time.AfterFunc(wait, func() { signal1(u.dueC) })
		}
		return
	}
	u.again, u.busy, u.last = false, true, time.Now()
	fetch := u.fetch
	if fetch == nil {
		fetch = usage.Fetch
	}
	if u.c == nil {
		a, err := fetch(context.Background(), u.bin)
		s.onUsage(usageResult{a, err})
		return
	}
	go func(bin string, c chan<- usageResult) {
		a, err := fetch(context.Background(), bin)
		c <- usageResult{a, err}
	}(u.bin, u.c)
}

// onUsage takes a fetch's result. An error keeps the last data and is
// reported once (footer ✕ and the activity log) until a fetch succeeds;
// a success is silent.
func (s *Sidebar) onUsage(r usageResult) {
	u := &s.use
	u.busy = false
	if r.err != nil {
		if msg := r.err.Error(); msg != u.lastErr {
			u.lastErr = msg
			logf("claude usage: %v", r.err)
			s.act(namer.GlyphFail, "claude usage: "+msg)
		}
	} else {
		u.accts, u.lastErr = r.accts, ""
	}
	if u.again {
		s.fetchUsage()
	}
}

// onUsageDue is the minute after the last fetch, with a request waiting.
func (s *Sidebar) onUsageDue() {
	s.use.timer = nil
	if s.use.again {
		s.fetchUsage()
	}
}

// watchUsage watches cswap's cache file (re-opened after each event: it
// is replaced, not rewritten in place) while the block is on.
func (s *Sidebar) watchUsage() {
	if s.useWatch == nil {
		return
	}
	if !s.usageOn() {
		s.useWatch.Set(nil)
		return
	}
	s.useWatch.Set(nil)
	s.useWatch.Set([]string{usage.CachePath()})
}
