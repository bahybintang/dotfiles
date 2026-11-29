package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/jobs"
)

const sample = `# my sidebar
providers = [
  "claude", # first
  "local",
]
custom_thing = "keep me" # a key we do not know

[extra]
width = 99

[jobs.toasts]
enabled = false
note = "mine"
`

func TestParseDefaults(t *testing.T) {
	s, has := Parse("")
	if len(has) != 0 || !s.JobOn(jobs.WindowNaming) || s.JobEvery(jobs.NameRefresh) != 30*time.Minute || s.NameAfter != 2 || s.Width != 40 || strings.Join(s.Providers, ",") != "claude,local" {
		t.Errorf("defaults %+v", s)
	}
	s, has = Parse(sample)
	if !has["providers"] || has["width"] || s.Width != 40 || s.JobOn(jobs.Toasts) || !has["jobs.toasts"] {
		t.Errorf("tables: %+v %v", s, has)
	}
	s, _ = Parse("width = 7\nname_after = 0\ncompact = true\nproviders = [\"local\"]\n[jobs.name_refresh]\ninterval = \"1h\"\n[jobs.stale_check]\ninterval = 5\n[jobs.clock]\nenabled = false\n")
	if s.Width != 28 || s.NameAfter != 1 || !s.Compact || strings.Join(s.Providers, ",") != "local" ||
		s.JobEvery(jobs.NameRefresh) != time.Hour || s.JobEvery(jobs.StaleCheck) != 5*time.Minute || !s.JobOn(jobs.Clock) {
		t.Errorf("parsed %+v", s)
	}
}

// Writing keeps unknown keys, comments and tables; a second save changes
// nothing; the values and the jobs read back.
func TestRoundTrip(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	os.MkdirAll(filepath.Dir(Path()), 0o700)
	os.WriteFile(Path(), []byte(sample), 0o644)
	s := Load()
	s.Width, s.Compact, s.Providers = 52, true, []string{"local"}
	s.Cycle("every:"+jobs.NameRefresh, 1)
	s.Cycle("job:"+jobs.LogTrim, 1)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(Path())
	text := string(b)
	for _, want := range []string{"# my sidebar", `custom_thing = "keep me" # a key we do not know`, "[extra]\nwidth = 99", `providers = ["local"]`, "width = 52", "compact = true",
		"[jobs.toasts]\nenabled = false\nnote = \"mine\"", "[jobs.name_refresh]\nenabled = true\ninterval = \"1h\"", "[jobs.log_trim]\nenabled = false"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, `"claude", # first`) {
		t.Errorf("old array lines left:\n%s", text)
	}
	if i, j := strings.Index(text, "width = 52"), strings.Index(text, "[extra]"); i > j {
		t.Errorf("key added after the table:\n%s", text)
	}
	got := Load()
	if got.Width != 52 || !got.Compact || got.JobEvery(jobs.NameRefresh) != time.Hour || got.JobOn(jobs.LogTrim) || got.JobOn(jobs.Toasts) {
		t.Errorf("read back %+v", got)
	}
	got.Save()
	b2, _ := os.ReadFile(Path())
	if string(b2) != text {
		t.Errorf("second save changed the file:\n%s\n---\n%s", text, b2)
	}
	if st, _ := os.Stat(Path()); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
}

func TestTmuxCmds(t *testing.T) {
	s := Default()
	s.Cycle("job:"+jobs.Toasts, 1)
	c := strings.Join(s.TmuxCmds(nil), "\n")
	for _, want := range []string{"set -g @tmux_sidebar_width '40'", `set -g @tmux_sidebar_providers '["claude", "local"]'`,
		"set -g @tmux_sidebar_job_toasts_enabled 0", "set -g @tmux_sidebar_job_window_naming_enabled 1", "set -g @tmux_sidebar_job_name_refresh_interval 30"} {
		if !strings.Contains(c, want) {
			t.Errorf("missing %q in\n%s", want, c)
		}
	}
	if c := Default().TmuxCmds(map[string]bool{"compact": true}); len(c) != 1 || c[0] != "set -gu @tmux_sidebar_compact" {
		t.Errorf("%v", c)
	}
}

// The menu is generated from the job registry; every row shows a value
// and changes it (fixed jobs, headings and actions excepted).
func TestMenuRows(t *testing.T) {
	rows := Rows()
	have := map[string]bool{}
	for _, r := range rows {
		have[r.Key] = true
	}
	for _, d := range jobs.All {
		if !have["job:"+d.ID] || (len(d.Intervals) > 0) != have["every:"+d.ID] {
			t.Errorf("job %s rows", d.ID)
		}
	}
	if !have[ActionRefreshAll] || !have[ActionLog] {
		t.Error("actions")
	}
	for _, r := range rows {
		if r.Header() || strings.HasPrefix(r.Key, "action:") || r.Key == "job:"+jobs.Clock {
			continue
		}
		s := Default()
		before := s.Display(r.Key)
		if before == "" {
			t.Errorf("%s: no value", r.Key)
		}
		s.Cycle(r.Key, 1)
		after := s.Display(r.Key)
		if after == before {
			t.Errorf("%s: %q unchanged", r.Key, before)
		}
		text := UpdateJobs(Update("", s.Values()), s)
		if got, _ := Parse(text); got.Display(r.Key) != after {
			t.Errorf("%s: %q read back as %q", r.Key, after, got.Display(r.Key))
		}
	}
	s := Default()
	var seen []string
	for i := 0; i < 4; i++ {
		seen = append(seen, s.Display("every:"+jobs.NameRefresh))
		s.Cycle("every:"+jobs.NameRefresh, 1)
	}
	if strings.Join(seen, ",") != "30m,1h,15m,30m" {
		t.Errorf("refresh %v", seen)
	}
	if s.Display("job:"+jobs.Clock) != "always" {
		t.Error("clock")
	}
	s.Width = 80
	s.Cycle("width", 1)
	if s.Width != 28 {
		t.Errorf("width wraps to %d", s.Width)
	}
	s.NameAfter = 4
	s.Cycle("name_after", 1)
	if s.NameAfter != 5 {
		t.Errorf("off-step value %d", s.NameAfter)
	}
}
