package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/jobs"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/namer"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/usage"
)

// The usage block: shown only with cswap and the job on; at most one
// cswap run a minute (a request inside it waits); a fetch error keeps the
// data and is reported once.
func TestUsageJob(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	runs := 0
	var fail error
	s.use.fetch = func(context.Context, string) ([]usage.Account, error) {
		runs++
		if fail != nil {
			return nil, fail
		}
		return []usage.Account{{Number: 1, Active: true, Five: &usage.Window{Pct: 19}}}, nil
	}
	s.fetchUsage()
	if runs != 0 || s.view().Usage != nil {
		t.Fatal("no cswap: fetched or shown")
	}
	s.use.bin = "/x/cswap"
	s.fetchUsage()
	if runs != 1 || len(s.view().Usage) != 1 {
		t.Fatalf("runs %d usage %v", runs, s.view().Usage)
	}
	if foot := ui.StripANSI(strings.Join(ui.Render(s.view()), "\n")); !strings.Contains(foot, "● 1  5h ▰▱▱▱ 19%") {
		t.Errorf("not drawn:\n%s", foot)
	}
	// Inside the minute: no run, a request waits.
	s.fetchUsage()
	if runs != 1 || !s.use.again {
		t.Errorf("inside the minute: runs %d again %v", runs, s.use.again)
	}
	s.use.last = time.Now().Add(-usageEvery)
	s.onUsageDue()
	if runs != 2 {
		t.Errorf("due: runs %d", runs)
	}
	// Errors: data kept, one report until a success.
	fail = errors.New("cswap timed out")
	off := namer.ActivitySize()
	for i := 0; i < 3; i++ {
		s.use.last = time.Time{}
		s.fetchUsage()
	}
	if l := namer.ReadActivity(off); len(l) != 1 || !strings.Contains(l[0], "claude usage: cswap timed out") || len(s.view().Usage) != 1 {
		t.Errorf("errors: log %q usage %v", l, s.view().Usage)
	}
	// Job off: hidden, no run.
	s.cfg.Jobs[jobs.ClaudeUsage] = jobs.Conf{On: false}
	fail, s.use.last = nil, time.Time{}
	n := runs
	s.fetchUsage()
	if runs != n || s.view().Usage != nil {
		t.Errorf("job off: runs %d usage %v", runs-n, s.view().Usage)
	}
}
