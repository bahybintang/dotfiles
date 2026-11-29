package settings

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/jobs"
)

// Row is one line of the settings menu. Key is a config key, "job:<id>"
// (a job's switch), "every:<id>" (a job's interval), "action:<name>", or
// "" for a section heading.
type Row struct {
	Key   string
	Label string
}

// Header reports whether the row is a section heading (not selectable).
func (r Row) Header() bool { return r.Key == "" }

// Actions run something instead of changing a value.
const (
	ActionRefreshAll = "action:refresh_all"
	ActionUnlockAll  = "action:unlock_all" // asks for a second Enter first
	ActionLog        = "action:log"
)

// Rows are the menu's lines: the view settings, then one row per job
// (and one for its interval) generated from the job registry, then the
// actions. A job added to internal/jobs appears here by itself.
func Rows() []Row {
	rows := []Row{
		{"", "View"},
		{"compact", "Compact view"},
		{"start_collapsed", "Start collapsed"},
		{"width", "Width"},
		{"prompt_previews", "Show prompt previews"},
		{"elapsed_time", "Show elapsed time"},
		{"show_branch", "Show git branch"},
		{"", "Naming"},
		{"name_after", "Name after N commands"},
		{"providers", "Naming provider"},
		{"", "Search"},
		{"search_depth", "Scrollback depth"},
		{"", "Background jobs"},
	}
	for _, d := range jobs.All {
		rows = append(rows, Row{"job:" + d.ID, d.Label})
		if len(d.Intervals) > 0 {
			label := "  every"
			if d.AgeInterval {
				label = "  after"
			}
			rows = append(rows, Row{"every:" + d.ID, label})
		}
	}
	return append(rows,
		Row{"", "Actions"},
		Row{ActionRefreshAll, "Refresh all names now"},
		Row{ActionUnlockAll, "Unlock all & refresh names"},
		Row{ActionLog, "Show activity log"},
	)
}

var (
	afterSteps = []int{1, 2, 3, 5}
	depthSteps = []int{100, 300, 1000}
)

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// LocalOnly reports whether naming skips the model.
func (s Settings) LocalOnly() bool { return len(s.Providers) > 0 && s.Providers[0] == "local" }

// CustomProviders reports a provider list the menu cannot show as one of
// its two choices: shown as "custom", replaced only when cycled.
func (s Settings) CustomProviders() bool {
	p := strings.Join(s.Providers, ",")
	return p != "claude,local" && p != "local"
}

// Display is a row's value as the menu shows it.
func (s Settings) Display(key string) string {
	if id, ok := strings.CutPrefix(key, "job:"); ok {
		if d, _ := jobs.Get(id); d.Fixed {
			return "always"
		}
		return onOff(s.JobOn(id))
	}
	if id, ok := strings.CutPrefix(key, "every:"); ok {
		return fmtEvery(s.JobEvery(id))
	}
	if strings.HasPrefix(key, "action:") {
		return "↵"
	}
	switch key {
	case "name_after":
		return strconv.Itoa(s.NameAfter)
	case "search_depth":
		return strconv.Itoa(s.SearchDepth)
	case "providers":
		if s.CustomProviders() {
			return "custom"
		}
		if s.LocalOnly() {
			return "local only"
		}
		return "claude → local"
	case "compact":
		return onOff(s.Compact)
	case "start_collapsed":
		return onOff(s.StartCollapsed)
	case "width":
		return strconv.Itoa(s.Width)
	case "prompt_previews":
		return onOff(s.Previews)
	case "elapsed_time":
		return onOff(s.Elapsed)
	case "show_branch":
		return onOff(s.ShowBranch)
	}
	return ""
}

// step moves cur through steps by dir, wrapping; a value off the steps
// goes to the nearest step in that direction.
func step[T int | time.Duration](steps []T, cur T, dir int) T {
	i := slices.Index(steps, cur)
	if i < 0 {
		i = 0
		for k, v := range steps {
			if v <= cur {
				i = k
			}
		}
		if dir < 0 {
			return steps[i]
		}
	}
	return steps[((i+dir)%len(steps)+len(steps))%len(steps)]
}

// Cycle changes a row's value by one step (dir +1 or -1): a switch flips,
// a choice moves to its next or previous value, wrapping. Headings,
// actions and fixed jobs do not change.
func (s *Settings) Cycle(key string, dir int) {
	if dir == 0 {
		dir = 1
	}
	if s.Jobs == nil {
		s.Jobs = jobs.Defaults()
	}
	if id, ok := strings.CutPrefix(key, "job:"); ok {
		if d, ok := jobs.Get(id); ok && !d.Fixed {
			c := s.Jobs[id]
			c.On = !s.JobOn(id)
			s.Jobs[id] = c
		}
		return
	}
	if id, ok := strings.CutPrefix(key, "every:"); ok {
		if d, ok := jobs.Get(id); ok && len(d.Intervals) > 0 {
			c := s.Jobs[id]
			c.Every = step(d.Intervals, s.JobEvery(id), dir)
			s.Jobs[id] = c
		}
		return
	}
	switch key {
	case "name_after":
		s.NameAfter = step(afterSteps, s.NameAfter, dir)
	case "search_depth":
		s.SearchDepth = step(depthSteps, s.SearchDepth, dir)
	case "providers":
		if s.LocalOnly() || s.CustomProviders() {
			s.Providers = []string{"claude", "local"}
		} else {
			s.Providers = []string{"local"}
		}
	case "compact":
		s.Compact = !s.Compact
	case "start_collapsed":
		s.StartCollapsed = !s.StartCollapsed
	case "width":
		w := s.Width + 4*dir
		switch {
		case w > 80:
			w = 28
		case w < 28:
			w = 80
		}
		s.Width = w
	case "prompt_previews":
		s.Previews = !s.Previews
	case "elapsed_time":
		s.Elapsed = !s.Elapsed
	case "show_branch":
		s.ShowBranch = !s.ShowBranch
	}
}

// MirrorKey is the TmuxCmds key a row's change is mirrored under.
func MirrorKey(key string) string {
	if id, ok := strings.CutPrefix(key, "job:"); ok {
		return "jobs." + id
	}
	if id, ok := strings.CutPrefix(key, "every:"); ok {
		return "jobs." + id
	}
	return key
}
