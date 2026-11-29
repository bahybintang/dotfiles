// Package settings is the sidebar's user settings: read from and written
// to ~/.config/tmux-sidebar/config.toml (the file is the source of truth),
// and mirrored into global tmux options @tmux_sidebar_<key> for anything
// that already reads tmux. Only flat top-level `key = value` lines are
// understood; every other line of the file is kept as it is.
package settings

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/jobs"
)

// Settings are the values; Default() is what an empty file means.
type Settings struct {
	NameAfter      int      // name_after: commands before a shell pane is named
	Providers      []string // providers: ["claude", "local"] or ["local"]
	Compact        bool     // compact
	StartCollapsed bool     // start_collapsed
	Width          int      // width: 28..80
	Previews       bool     // prompt_previews
	Elapsed        bool     // elapsed_time
	SearchDepth    int      // search_depth: scrollback lines a search reads per pane
	// Jobs: each background job's switch and interval ([jobs.<id>]
	// tables), declared in internal/jobs.
	Jobs map[string]jobs.Conf
}

// Default is the settings without a config file.
func Default() Settings {
	return Settings{NameAfter: 2, Providers: []string{"claude", "local"}, Width: 40, Previews: true, Elapsed: true, SearchDepth: 300,
		Jobs: jobs.Defaults()}
}

// JobOn reports whether a job is on (a fixed job always is).
func (s Settings) JobOn(id string) bool {
	d, ok := jobs.Get(id)
	if !ok {
		return false
	}
	if d.Fixed {
		return true
	}
	if c, ok := s.Jobs[id]; ok {
		return c.On
	}
	return d.On
}

// JobEvery is a job's interval: the setting, else its default.
func (s Settings) JobEvery(id string) time.Duration {
	if c, ok := s.Jobs[id]; ok && c.Every > 0 {
		return c.Every
	}
	d, _ := jobs.Get(id)
	return d.Every
}

// Path is ~/.config/tmux-sidebar/config.toml ($XDG_CONFIG_HOME respected).
func Path() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		h, _ := os.UserHomeDir()
		dir = filepath.Join(h, ".config")
	}
	return filepath.Join(dir, "tmux-sidebar", "config.toml")
}

// Load reads the file at Path; a missing or unreadable file is Default.
func Load() Settings {
	s, _ := LoadHas()
	return s
}

// LoadHas is Load, with the keys the file sets.
func LoadHas() (Settings, map[string]bool) {
	b, _ := os.ReadFile(Path())
	return Parse(string(b))
}

// Parse reads settings from config text; has lists the keys present.
func Parse(text string) (Settings, map[string]bool) {
	s := Default()
	has := map[string]bool{}
	kv := topLevel(text)
	for k, v := range kv {
		has[k] = true
		switch k {
		case "name_after":
			s.NameAfter = parseInt(v, s.NameAfter)
		case "providers":
			if p := parseList(v); len(p) > 0 {
				s.Providers = p
			}
		case "compact":
			s.Compact = parseBool(v, s.Compact)
		case "start_collapsed":
			s.StartCollapsed = parseBool(v, s.StartCollapsed)
		case "width":
			s.Width = parseInt(v, s.Width)
		case "search_depth":
			s.SearchDepth = parseInt(v, s.SearchDepth)
		case "prompt_previews":
			s.Previews = parseBool(v, s.Previews)
		case "elapsed_time":
			s.Elapsed = parseBool(v, s.Elapsed)
		}
	}
	s.NameAfter = min(max(s.NameAfter, 1), 20)
	s.Width = min(max(s.Width, 28), 80)
	s.SearchDepth = min(max(s.SearchDepth, 0), 5000)
	for id, kv := range tables(text, "jobs.") {
		d, ok := jobs.Get(id)
		if !ok {
			continue
		}
		has["jobs."+id] = true
		c := s.Jobs[id]
		if v, ok := kv["enabled"]; ok {
			c.On = parseBool(v, c.On)
		}
		if v, ok := kv["interval"]; ok {
			if e := parseEvery(v); e > 0 {
				c.Every = e
			}
		}
		if c.Every == 0 {
			c.Every = d.Every
		}
		s.Jobs[id] = c
	}
	return s, has
}

// Values renders each setting as its TOML value, by key, in file order.
func (s Settings) Values() [][2]string {
	b := func(v bool) string { return strconv.FormatBool(v) }
	q := make([]string, len(s.Providers))
	for i, p := range s.Providers {
		q[i] = strconv.Quote(p)
	}
	return [][2]string{
		{"name_after", strconv.Itoa(s.NameAfter)},
		{"providers", "[" + strings.Join(q, ", ") + "]"},
		{"compact", b(s.Compact)},
		{"start_collapsed", b(s.StartCollapsed)},
		{"width", strconv.Itoa(s.Width)},
		{"prompt_previews", b(s.Previews)},
		{"search_depth", strconv.Itoa(s.SearchDepth)},
		{"elapsed_time", b(s.Elapsed)},
	}
}

// TmuxCmds mirror the settings into global tmux options
// (@tmux_sidebar_<key>); a bool is "1" or unset, like the other flags.
// only limits it to those keys (nil: all), so a key the file does not set
// leaves an option set elsewhere (tmux.conf) alone.
func (s Settings) TmuxCmds(only map[string]bool) []string {
	var out []string
	for _, kv := range s.Values() {
		if only != nil && !only[kv[0]] {
			continue
		}
		opt := "@tmux_sidebar_" + kv[0]
		switch kv[1] {
		case "true":
			out = append(out, "set -g "+opt+" 1")
		case "false":
			out = append(out, "set -gu "+opt)
		default:
			out = append(out, "set -g "+opt+" '"+strings.ReplaceAll(kv[1], "'", "")+"'")
		}
	}
	for _, d := range jobs.All {
		if only != nil && !only["jobs."+d.ID] {
			continue
		}
		on := "0"
		if s.JobOn(d.ID) {
			on = "1"
		}
		out = append(out, "set -g @tmux_sidebar_job_"+d.ID+"_enabled "+on)
		if e := s.JobEvery(d.ID); e > 0 {
			out = append(out, "set -g @tmux_sidebar_job_"+d.ID+"_interval "+strconv.Itoa(int(e/time.Minute)))
		}
	}
	return out
}

// Save writes s into the config file, keeping every line it does not own.
func (s Settings) Save() error {
	path := Path()
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return writeAtomic(path, []byte(UpdateJobs(Update(string(b), s.Values()), s)))
}

// UpdateJobs writes each job's [jobs.<id>] table: enabled, and interval
// when the job has one. Other keys in the table and other tables stay.
func UpdateJobs(text string, s Settings) string {
	for _, d := range jobs.All {
		kvs := [][2]string{{"enabled", strconv.FormatBool(s.JobOn(d.ID))}}
		if e := s.JobEvery(d.ID); e > 0 && len(d.Intervals) > 0 {
			kvs = append(kvs, [2]string{"interval", strconv.Quote(fmtEvery(e))})
		}
		text = updateTable(text, "jobs."+d.ID, kvs)
	}
	return text
}

// updateTable sets keys inside [name], adding the table at the end when
// it is not there.
func updateTable(text, name string, kvs [][2]string) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if text == "" {
		lines = nil
	}
	start := -1
	for i, l := range lines {
		if strings.TrimSpace(stripComment(l)) == "["+name+"]" {
			start = i
			break
		}
	}
	if start < 0 {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, "["+name+"]")
		for _, kv := range kvs {
			lines = append(lines, kv[0]+" = "+kv[1])
		}
		return strings.Join(lines, "\n") + "\n"
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if t := strings.TrimSpace(lines[i]); strings.HasPrefix(t, "[") && !strings.Contains(t, "=") {
			end = i
			break
		}
	}
	for _, kv := range kvs {
		set := false
		for i := start + 1; i < end; i++ {
			k, _, ok := strings.Cut(stripComment(lines[i]), "=")
			if ok && strings.TrimSpace(k) == kv[0] {
				lines[i] = kv[0] + " = " + kv[1]
				set = true
				break
			}
		}
		if !set {
			at := end
			for at > start+1 && strings.TrimSpace(lines[at-1]) == "" {
				at--
			}
			lines = append(lines[:at], append([]string{kv[0] + " = " + kv[1]}, lines[at:]...)...)
			end++
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

// tables returns the key/value pairs of each table whose name starts
// with prefix, by the rest of its name.
func tables(text, prefix string) map[string]map[string]string {
	out := map[string]map[string]string{}
	var cur map[string]string
	for _, l := range strings.Split(text, "\n") {
		t := strings.TrimSpace(stripComment(l))
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") && !strings.Contains(t, "=") {
			cur = nil
			if name, ok := strings.CutPrefix(strings.Trim(t, "[] "), prefix); ok {
				cur = map[string]string{}
				out[name] = cur
			}
			continue
		}
		if cur == nil {
			continue
		}
		if k, v, ok := strings.Cut(t, "="); ok {
			cur[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

// parseEvery reads an interval: "30m", "1h", or a number of minutes.
func parseEvery(v string) time.Duration {
	v = strings.Trim(v, `"' `)
	if d, err := time.ParseDuration(v); err == nil {
		return d
	}
	if n, err := strconv.Atoi(v); err == nil {
		return time.Duration(n) * time.Minute
	}
	return 0
}

// fmtEvery writes an interval the way people do: "30m", "1h", "24h".
func fmtEvery(d time.Duration) string {
	if d%time.Hour == 0 {
		return strconv.Itoa(int(d/time.Hour)) + "h"
	}
	return strconv.Itoa(int(d/time.Minute)) + "m"
}

// Update replaces the value of each key in text (a top-level key, a
// multi-line array included) or adds it before the first [table]; all
// other lines, comments included, stay.
func Update(text string, kvs [][2]string) string {
	lines := strings.Split(text, "\n")
	if text == "" {
		lines = nil
	}
	for _, kv := range kvs {
		key, val := kv[0], kv[1]
		start, end := -1, -1
		for i := 0; i < len(lines); i++ {
			t := strings.TrimSpace(lines[i])
			if strings.HasPrefix(t, "[") && !strings.Contains(t, "=") {
				break // a table: the top level ends
			}
			k, v, ok := strings.Cut(stripComment(t), "=")
			if !ok || strings.TrimSpace(k) != key {
				continue
			}
			start, end = i, i
			v = strings.TrimSpace(v)
			if strings.HasPrefix(v, "[") && !strings.Contains(v, "]") {
				for end+1 < len(lines) {
					end++
					if strings.Contains(stripComment(lines[end]), "]") {
						break
					}
				}
			}
			break
		}
		line := key + " = " + val
		if start >= 0 {
			lines = append(lines[:start], append([]string{line}, lines[end+1:]...)...)
			continue
		}
		at := len(lines)
		for i, l := range lines {
			t := strings.TrimSpace(l)
			if strings.HasPrefix(t, "[") && !strings.Contains(t, "=") {
				at = i
				break
			}
		}
		// Appending: drop trailing blank lines first, so the file does
		// not grow a blank line per save.
		for at == len(lines) && at > 0 && strings.TrimSpace(lines[at-1]) == "" {
			lines = lines[:at-1]
			at--
		}
		lines = append(lines[:at], append([]string{line}, lines[at:]...)...)
	}
	out := strings.Join(lines, "\n")
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return out
}

// topLevel returns the top-level `key = value` pairs, multi-line arrays
// joined, up to the first [table].
func topLevel(text string) map[string]string {
	out := map[string]string{}
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		t := strings.TrimSpace(stripComment(lines[i]))
		if strings.HasPrefix(t, "[") && !strings.Contains(t, "=") {
			break
		}
		k, v, ok := strings.Cut(t, "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if strings.HasPrefix(v, "[") {
			for !strings.Contains(v, "]") && i+1 < len(lines) {
				i++
				v += " " + strings.TrimSpace(stripComment(lines[i]))
			}
		}
		out[strings.TrimSpace(k)] = v
	}
	return out
}

// stripComment drops a # comment outside double quotes.
func stripComment(l string) string {
	in := false
	for i, r := range l {
		switch {
		case r == '"':
			in = !in
		case r == '#' && !in:
			return l[:i]
		}
	}
	return l
}

func parseBool(v string, def bool) bool {
	switch strings.Trim(v, `"' `) {
	case "true", "on", "1", "yes":
		return true
	case "false", "off", "0", "no":
		return false
	}
	return def
}

func parseInt(v string, def int) int {
	n, err := strconv.Atoi(strings.Trim(v, `"' `))
	if err != nil {
		return def
	}
	return n
}

func parseList(v string) []string {
	v = strings.TrimSpace(v)
	if !strings.HasPrefix(v, "[") {
		return nil
	}
	v = strings.Trim(v, "[] ")
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.Trim(strings.TrimSpace(p), `"'`); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// writeAtomic replaces path with b (0600): a temp file in the same folder,
// opened O_EXCL|O_NOFOLLOW, then renamed over it.
func writeAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	var rnd [6]byte
	rand.Read(rnd[:])
	tmp := filepath.Join(dir, ".tmp-"+filepath.Base(path)+"-"+hex.EncodeToString(rnd[:]))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
		return fmt.Errorf("settings: %w", err)
	}
	return nil
}
