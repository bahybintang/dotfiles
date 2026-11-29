package jobs

import (
	"testing"
	"time"
)

func TestTickHonoursEnabledAndInterval(t *testing.T) {
	conf := Defaults()
	conf[StaleCheck] = Conf{On: true, Every: 5 * time.Minute}
	conf[LogTrim] = Conf{On: false, Every: time.Hour}
	var reports []string
	r := NewRegistry(func() map[string]Conf { return conf }, func(g, t string) { reports = append(reports, g+t) })
	runs := map[string]int{}
	for _, id := range []string{StaleCheck, LogTrim, Clock, NameRefresh} {
		id := id
		r.Handle(id, func(now time.Time, c Conf, budget bool) Result {
			runs[id]++
			if id == NameRefresh && budget {
				return Result{Glyph: "✓", Text: "refreshed", Model: true}
			}
			return Result{}
		})
	}
	t0 := time.Unix(1_800_000_000, 0)
	for i := 0; i < 10; i++ {
		r.Tick(t0.Add(time.Duration(i) * time.Minute))
	}
	if runs[StaleCheck] != 2 || runs[LogTrim] != 0 || runs[Clock] != 10 || runs[NameRefresh] != 10 {
		t.Errorf("runs %v", runs)
	}
	// The clock is fixed: turning it off does nothing.
	conf[Clock] = Conf{On: false}
	if !r.Enabled(Clock) || r.Enabled(LogTrim) {
		t.Error("enabled")
	}
	if len(reports) != 10 {
		t.Errorf("reports %v", reports)
	}
}

// One model call a minute across the model jobs.
func TestModelBudget(t *testing.T) {
	b := &Budget{Every: time.Minute}
	t0 := time.Unix(1_800_000_000, 0)
	if !b.Take(t0) || b.Take(t0.Add(30*time.Second)) || !b.Take(t0.Add(61*time.Second)) {
		t.Error("budget")
	}
	conf := Defaults()
	r := NewRegistry(func() map[string]Conf { return conf }, nil)
	r.Budget.Take(t0) // a call just made elsewhere
	got := []bool{}
	r.Handle(NameRefresh, func(now time.Time, c Conf, budget bool) Result {
		got = append(got, budget)
		return Result{Model: budget}
	})
	r.Tick(t0.Add(10 * time.Second))
	r.Tick(t0.Add(70 * time.Second))
	r.Tick(t0.Add(100 * time.Second))
	if len(got) != 3 || got[0] || !got[1] || got[2] {
		t.Errorf("budget per run %v", got)
	}
}

func TestDefs(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range All {
		if seen[d.ID] || d.Label == "" {
			t.Errorf("job %+v", d)
		}
		seen[d.ID] = true
		if d.Every != 0 && len(d.Intervals) > 0 {
			found := false
			for _, i := range d.Intervals {
				found = found || i == d.Every
			}
			if !found {
				t.Errorf("%s: default interval not a choice", d.ID)
			}
		}
	}
	if len(All) < 10 {
		t.Errorf("%d jobs", len(All))
	}
}
