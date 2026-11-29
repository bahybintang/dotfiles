// Package jobs is the registry of everything the sidebar does in the
// background or on a trigger. Each job is declared once here, with its
// defaults; the settings menu lists every job from this table (on/off,
// and its interval when it has one), the settings file keeps the user's
// choice under [jobs.<id>], and tmux options @tmux_sidebar_job_<id>_*
// mirror it for the hooks and the namer. A Registry runs the periodic
// jobs on the sidebar's minute tick.
package jobs

import (
	"sync"
	"time"
)

// Kind says what starts a job.
type Kind int

const (
	Periodic  Kind = iota // on the minute tick, every Every
	Triggered             // by an event in another process (zsh, a hook)
	Event                 // a watcher in the sidebar (no polling)
)

// Def is a job's declaration.
type Def struct {
	ID        string
	Label     string
	Kind      Kind
	On        bool            // enabled by default
	Fixed     bool            // cannot be turned off (listed only)
	Every     time.Duration   // default interval; 0 for none
	Intervals []time.Duration // the choices the settings menu cycles
	UsesModel bool            // calls a model: under the per-minute budget
	// AgeInterval: the interval is not how often the job runs (it checks
	// every minute) but how old a thing must be for it to act (refresh).
	AgeInterval bool
}

// IDs of the declared jobs.
const (
	WindowNaming   = "window_naming"
	PaneNaming     = "pane_naming"
	NameRefresh    = "name_refresh"
	ContinuumSave  = "continuum_save"
	StaleCheck     = "stale_check"
	Clock          = "clock"
	CwdBranchWatch = "cwd_branch_watch"
	DesktopBanner  = "desktop_banner"
	Toasts         = "toasts"
	LogTrim        = "log_trim"
	PaneDescribe   = "pane_describe"
	TranscriptIdx  = "transcript_index"
	SearchScroll   = "search_scrollback"
	ClaudeUsage    = "claude_usage"
)

var m = time.Minute

// All are the jobs, in the order the settings menu shows them.
var All = []Def{
	{ID: WindowNaming, Label: "Auto-name windows", Kind: Triggered, On: true, UsesModel: true},
	{ID: PaneNaming, Label: "Auto-name shell panes", Kind: Triggered, On: true, UsesModel: true},
	{ID: NameRefresh, Label: "Refresh names", Kind: Periodic, On: true, Every: 30 * m, Intervals: []time.Duration{15 * m, 30 * m, 60 * m}, UsesModel: true, AgeInterval: true},
	{ID: ContinuumSave, Label: "Continuum autosave", Kind: Periodic, On: true, Every: m, Intervals: []time.Duration{m, 5 * m, 15 * m}},
	{ID: StaleCheck, Label: "Stale Claude check", Kind: Periodic, On: true, Every: m, Intervals: []time.Duration{m, 5 * m, 15 * m}},
	{ID: Clock, Label: "Clock", Kind: Periodic, On: true, Fixed: true, Every: m},
	{ID: CwdBranchWatch, Label: "Folder and branch watch", Kind: Event, On: true},
	{ID: DesktopBanner, Label: "Desktop banner when unfocused", Kind: Triggered, On: true},
	{ID: Toasts, Label: "Toasts", Kind: Triggered, On: true},
	{ID: LogTrim, Label: "Activity log trim", Kind: Periodic, On: true, Every: 60 * m, Intervals: []time.Duration{60 * m, 6 * 60 * m, 24 * 60 * m}},
	// Content search (SPEC §5b). pane_describe rides on the naming call:
	// no extra model call, so no budget of its own.
	{ID: PaneDescribe, Label: "Describe panes for search", Kind: Triggered, On: true},
	{ID: TranscriptIdx, Label: "Search Claude transcripts", Kind: Event, On: true},
	{ID: SearchScroll, Label: "Search pane scrollback", Kind: Event, On: true},
	// Claude usage (SPEC §5c): cswap's cache file changing triggers a
	// fetch; the interval is the fallback. At most one cswap run a minute.
	{ID: ClaudeUsage, Label: "Claude usage", Kind: Periodic, On: true, Every: 5 * m, Intervals: []time.Duration{m, 5 * m, 15 * m}},
}

// Get returns a job's declaration.
func Get(id string) (Def, bool) {
	for _, d := range All {
		if d.ID == id {
			return d, true
		}
	}
	return Def{}, false
}

// Conf is a job's setting: on or off, and its interval (0: the default).
type Conf struct {
	On    bool
	Every time.Duration
}

// Defaults are every job's default settings.
func Defaults() map[string]Conf {
	out := map[string]Conf{}
	for _, d := range All {
		out[d.ID] = Conf{On: d.On, Every: d.Every}
	}
	return out
}

// Budget is the model-call budget: at most one call per Every across the
// jobs that use a model.
type Budget struct {
	Every time.Duration
	mu    sync.Mutex
	last  time.Time
}

// Take spends the budget at now; false when a call was made too recently.
func (b *Budget) Take(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.last.IsZero() && now.Sub(b.last) < b.Every {
		return false
	}
	b.last = now
	return true
}

// Result is what a job run reports: an activity glyph and a short text
// ("" text: nothing worth a line). Model: it made (or started) a model
// call, which the budget counts.
type Result struct {
	Glyph, Text string
	Model       bool
}

// Registry runs the periodic jobs. Run funcs are attached by the sidebar.
type Registry struct {
	Conf   func() map[string]Conf // the current settings
	Budget *Budget
	Report func(glyph, text string) // to the activity log and indicator
	runs   map[string]func(now time.Time, c Conf, budget bool) Result
	last   map[string]time.Time
}

// NewRegistry makes a registry with a one-call-a-minute model budget.
func NewRegistry(conf func() map[string]Conf, report func(glyph, text string)) *Registry {
	return &Registry{Conf: conf, Budget: &Budget{Every: time.Minute}, Report: report,
		runs: map[string]func(time.Time, Conf, bool) Result{}, last: map[string]time.Time{}}
}

// Handle attaches a job's run func. budget says whether a model call is
// allowed this run (always true for a job that uses no model).
func (r *Registry) Handle(id string, run func(now time.Time, c Conf, budget bool) Result) {
	r.runs[id] = run
}

// Enabled reports whether a job is on (a fixed job always is).
func (r *Registry) Enabled(id string) bool {
	d, ok := Get(id)
	if !ok {
		return false
	}
	if d.Fixed {
		return true
	}
	c, ok := r.Conf()[id]
	if !ok {
		return d.On
	}
	return c.On
}

// Tick runs the periodic jobs that are on and due: each one when its
// interval has passed since its last run (an age-interval job, every
// tick). A job that uses a model gets the budget only if no model call
// was made within the budget's interval.
func (r *Registry) Tick(now time.Time) {
	conf := r.Conf()
	for _, d := range All {
		run, ok := r.runs[d.ID]
		if !ok || d.Kind != Periodic || !r.Enabled(d.ID) {
			continue
		}
		c := conf[d.ID]
		if c.Every == 0 {
			c.Every = d.Every
		}
		if !d.AgeInterval {
			if last, ok := r.last[d.ID]; ok && now.Sub(last) < c.Every-time.Second {
				continue
			}
		}
		budget := true
		if d.UsesModel {
			budget = r.Budget.ok(now)
		}
		res := run(now, c, budget)
		r.last[d.ID] = now
		if res.Model && d.UsesModel {
			r.Budget.Take(now)
		}
		if res.Text != "" && r.Report != nil {
			r.Report(res.Glyph, res.Text)
		}
	}
}

// ok reports whether the budget allows a call now, without spending it.
func (b *Budget) ok(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.last.IsZero() || now.Sub(b.last) >= b.Every
}
