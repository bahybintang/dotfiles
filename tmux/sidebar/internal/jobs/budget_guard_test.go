package jobs

import (
	"testing"
	"time"
)

// Across every periodic model job, one simulated minute of ticks (the
// minute tick plus extra ones, as a reload or a settings change makes)
// gives the model budget at most once.
func TestBudgetOneModelCallPerMinute(t *testing.T) {
	r := NewRegistry(func() map[string]Conf { return Defaults() }, nil)
	calls := 0
	for _, d := range All {
		if d.UsesModel && d.Kind == Periodic {
			r.Handle(d.ID, func(now time.Time, c Conf, budget bool) Result {
				if budget {
					calls++
					return Result{Model: true}
				}
				return Result{}
			})
		}
	}
	t0 := time.Unix(1_800_000_000, 0)
	for s := 0; s < 60; s += 7 {
		r.Tick(t0.Add(time.Duration(s) * time.Second))
	}
	if calls > 1 {
		t.Errorf("%d model calls in one minute", calls)
	}
	r.Tick(t0.Add(time.Minute))
	if calls != 2 {
		t.Errorf("next minute: %d calls in all, want 2", calls)
	}
}
