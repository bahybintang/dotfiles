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
	for _, c := range []struct {
		key string
		f   func(*Settings)
	}{
		{"width", func(s *Settings) { s.Width = 52 }},
		{"compact", func(s *Settings) { s.Compact = true }},
		{"providers", func(s *Settings) { s.Providers = []string{"local"} }},
		{"every:" + jobs.NameRefresh, func(s *Settings) { s.Cycle("every:"+jobs.NameRefresh, 1) }},
		{"job:" + jobs.LogTrim, func(s *Settings) { s.Cycle("job:"+jobs.LogTrim, 1) }},
	} {
		if _, err := Set(c.key, c.f); err != nil {
			t.Fatal(c.key, err)
		}
	}
	b, _ := os.ReadFile(Path())
	text := string(b)
	for _, want := range []string{"# my sidebar", `custom_thing = "keep me" # a key we do not know`, "[extra]\nwidth = 99", `providers = ["local"]`, "width = 52", "compact = true",
		"[jobs.toasts]\nenabled = false\nnote = \"mine\"", "[jobs.name_refresh]\ninterval = \"1h\"", "[jobs.log_trim]\nenabled = false"} {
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
	if _, err := Set("width", func(s *Settings) { s.Width = 52 }); err != nil {
		t.Fatal(err)
	}
	b2, _ := os.ReadFile(Path())
	if string(b2) != text {
		t.Errorf("an unchanged value changed the file:\n%s\n---\n%s", text, b2)
	}
	// Only the changed key is written: no job tables appear for jobs
	// nobody changed.
	if strings.Contains(text, "[jobs.window_naming]") {
		t.Errorf("unchanged job written:\n%s", text)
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
		text, err := SetKey("", r.Key, s)
		if err != nil {
			t.Fatal(err)
		}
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

// A malformed value is never rewritten: setting another key leaves the
// file byte-for-byte as it was except that key; setting the malformed key
// itself is refused with the file unchanged.
func TestMalformedPreserved(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	os.MkdirAll(filepath.Dir(Path()), 0o700)
	orig := "# hand edited\nproviders = [\"claude\",\n  \"local\"\nwidth = 44\ncompact = false\n\n[jobs.toasts]\nenabled = false\n"
	os.WriteFile(Path(), []byte(orig), 0o600)
	s := Load()
	if s.Width != 44 || strings.Join(s.Providers, ",") != "claude,local" {
		t.Errorf("parse past a broken array: width %d providers %v", s.Width, s.Providers)
	}
	if _, err := Set("compact", func(s *Settings) { s.Compact = true }); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(Path())
	if want := strings.Replace(orig, "compact = false", "compact = true", 1); string(b) != want {
		t.Errorf("file changed beyond the key:\n%q\nwant\n%q", b, want)
	}
	before := string(b)
	if _, err := Set("providers", func(s *Settings) { s.Providers = []string{"local"} }); err == nil {
		t.Error("a malformed key was rewritten without an error")
	}
	if b, _ := os.ReadFile(Path()); string(b) != before {
		t.Errorf("refused write changed the file:\n%s", b)
	}
	// An unterminated array at the end of the file, and an open string.
	for _, text := range []string{"width = 30\nproviders = [\"local\",\n", "providers = \"claude\nwidth = 30\n"} {
		if out, err := Update(text, [][2]string{{"providers", `["local"]`}}); err == nil || out != text {
			t.Errorf("%q: err %v out %q", text, err, out)
		}
	}
}

// A job disabled in the file (by another sidebar or by hand) stays
// disabled when this process changes something else.
func TestDisabledJobStaysDisabled(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	stale := Load() // what a sidebar read at start: toasts on
	if !stale.JobOn(jobs.Toasts) {
		t.Fatal("default")
	}
	os.MkdirAll(filepath.Dir(Path()), 0o700)
	os.WriteFile(Path(), []byte("[jobs.toasts]\nenabled = false\n"), 0o600)
	s, err := Set("compact", func(s *Settings) { s.Compact = true })
	if err != nil || s.JobOn(jobs.Toasts) || !s.Compact {
		t.Errorf("returned %+v %v", s, err)
	}
	if got := Load(); got.JobOn(jobs.Toasts) || !got.Compact {
		t.Errorf("file %+v", got)
	}
}

// A symlinked config is written through the link: it stays a symlink and
// the target holds the change.
func TestSymlinkKept(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	os.MkdirAll(filepath.Dir(Path()), 0o700)
	target := filepath.Join(dir, "dotfiles-config.toml")
	os.WriteFile(target, []byte("width = 30\n"), 0o600)
	if err := os.Symlink(target, Path()); err != nil {
		t.Fatal(err)
	}
	if _, err := Set("width", func(s *Settings) { s.Width = 60 }); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(Path()); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Errorf("not a symlink any more: %v %v", st.Mode(), err)
	}
	if b, _ := os.ReadFile(target); string(b) != "width = 60\n" {
		t.Errorf("target %q", b)
	}
	if st := CurrentStamp(); st.Size != int64(len("width = 60\n")) {
		t.Errorf("stamp %+v", st)
	}
}

func TestSearchDepthClamp(t *testing.T) {
	if s, _ := Parse("search_depth = 5000\n"); s.SearchDepth != MaxSearchDepth {
		t.Errorf("depth %d", s.SearchDepth)
	}
}

// A provider list the menu has no name for shows "custom", is never
// rewritten by another key's change, and is replaced only when cycled.
func TestCustomProviders(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	os.MkdirAll(filepath.Dir(Path()), 0o700)
	orig := "providers = [\"ollama\", \"local\"]\n"
	os.WriteFile(Path(), []byte(orig), 0o600)
	s := Load()
	if s.Display("providers") != "custom" {
		t.Errorf("display %q", s.Display("providers"))
	}
	Set("width", func(s *Settings) { s.Width = 32 })
	if b, _ := os.ReadFile(Path()); !strings.Contains(string(b), orig) {
		t.Errorf("custom list rewritten:\n%s", b)
	}
	s, _ = Set("providers", func(s *Settings) { s.Cycle("providers", 1) })
	if s.Display("providers") != "claude → local" {
		t.Errorf("cycled to %q", s.Display("providers"))
	}
}

func TestShowBranchRoundTrip(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if !Load().ShowBranch || Load().Display("show_branch") != "on" {
		t.Error("default on")
	}
	s, err := Set("show_branch", func(s *Settings) { s.Cycle("show_branch", 1) })
	if err != nil || s.ShowBranch || Load().ShowBranch {
		t.Errorf("off: %v %v", s.ShowBranch, err)
	}
	if c := s.TmuxCmds(map[string]bool{"show_branch": true}); len(c) != 1 || c[0] != "set -gu @tmux_sidebar_show_branch" {
		t.Errorf("mirror %v", c)
	}
}
