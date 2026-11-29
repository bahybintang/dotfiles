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
	ShowBranch     bool     // show_branch: the branch line under an item
	SearchDepth    int      // search_depth: scrollback lines a search reads per pane
	// Jobs: each background job's switch and interval ([jobs.<id>]
	// tables), declared in internal/jobs.
	Jobs map[string]jobs.Conf
}

// MaxSearchDepth caps search_depth: capturing more scrollback per pane
// makes one search refresh too slow for the control connection.
const MaxSearchDepth = 1000

// Default is the settings without a config file.
func Default() Settings {
	return Settings{NameAfter: 2, Providers: []string{"claude", "local"}, Width: 40, Previews: true, Elapsed: true, ShowBranch: true, SearchDepth: 300,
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
		case "show_branch":
			s.ShowBranch = parseBool(v, s.ShowBranch)
		}
	}
	s.NameAfter = min(max(s.NameAfter, 1), 20)
	s.Width = min(max(s.Width, 28), 80)
	s.SearchDepth = min(max(s.SearchDepth, 0), MaxSearchDepth)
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
		{"show_branch", b(s.ShowBranch)},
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

// Set changes one setting in the file: it reads the file afresh, applies
// change to what the file says, and writes back only key (a menu key:
// "width", "job:<id>", "every:<id>"...), so a change made meanwhile by
// another sidebar or by hand survives. It returns the settings after the
// change; on an error they still hold the change, for this run.
func Set(key string, change func(*Settings)) (Settings, error) {
	path := Path()
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		s := Default()
		change(&s)
		return s, err
	}
	text := string(b)
	s, _ := Parse(text)
	change(&s)
	out, err := SetKey(text, key, s)
	if err != nil {
		return s, err
	}
	if out == text {
		return s, nil
	}
	return s, writeAtomic(path, []byte(out))
}

// SetKey writes one setting's value from s into text: a top-level key, or
// a job's enabled ("job:<id>") or interval ("every:<id>") in its table.
func SetKey(text, key string, s Settings) (string, error) {
	if id, ok := strings.CutPrefix(key, "job:"); ok {
		return updateTable(text, "jobs."+id, [][2]string{{"enabled", strconv.FormatBool(s.JobOn(id))}}), nil
	}
	if id, ok := strings.CutPrefix(key, "every:"); ok {
		return updateTable(text, "jobs."+id, [][2]string{{"interval", strconv.Quote(fmtEvery(s.JobEvery(id)))}}), nil
	}
	for _, kv := range s.Values() {
		if kv[0] == key {
			return Update(text, [][2]string{kv})
		}
	}
	return text, fmt.Errorf("settings: unknown key %q", key)
}

// Changed lists the TmuxCmds keys whose values differ between a and b:
// top-level keys by name, a job as "jobs.<id>".
func Changed(a, b Settings) map[string]bool {
	out := map[string]bool{}
	av, bv := a.Values(), b.Values()
	for i := range av {
		if av[i] != bv[i] {
			out[av[i][0]] = true
		}
	}
	for _, d := range jobs.All {
		if a.JobOn(d.ID) != b.JobOn(d.ID) || a.JobEvery(d.ID) != b.JobEvery(d.ID) {
			out["jobs."+d.ID] = true
		}
	}
	return out
}

// Stamp identifies the file's version (modification time and size), so a
// caller can reload only when it changed; zero when there is no file.
type Stamp struct {
	Mod  time.Time
	Size int64
}

// CurrentStamp stats the settings file.
func CurrentStamp() Stamp {
	st, err := os.Stat(Path())
	if err != nil {
		return Stamp{}
	}
	return Stamp{st.ModTime(), st.Size()}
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
// other lines, comments included, stay. A key whose current value is
// malformed (an array or string never closed) is left as it is, and
// reported: rewriting it would swallow the lines after it.
func Update(text string, kvs [][2]string) (string, error) {
	lines := strings.Split(text, "\n")
	if text == "" {
		lines = nil
	}
	var errs []string
	for _, kv := range kvs {
		key, val := kv[0], kv[1]
		start, end, bad := -1, -1, false
		for i := 0; i < len(lines); i++ {
			t := strings.TrimSpace(lines[i])
			if isTable(t) {
				break // a table: the top level ends
			}
			k, v, ok := strings.Cut(stripComment(t), "=")
			if !ok || strings.TrimSpace(k) != key {
				continue
			}
			start = i
			end, ok = valueEnd(lines, i, v)
			bad = !ok
			break
		}
		if bad {
			errs = append(errs, fmt.Sprintf("%s: malformed value on line %d, not rewritten", key, start+1))
			continue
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
	if len(errs) > 0 {
		return out, fmt.Errorf("settings: %s", strings.Join(errs, "; "))
	}
	return out, nil
}

// isTable reports whether a trimmed line is a [table] header.
func isTable(t string) bool { return strings.HasPrefix(t, "[") && !strings.Contains(t, "=") }

// isKeyLine reports whether a trimmed line starts a `key = value` pair.
func isKeyLine(t string) bool {
	k, _, ok := strings.Cut(t, "=")
	k = strings.TrimSpace(k)
	if !ok || k == "" {
		return false
	}
	for _, r := range k {
		if !(r == '_' || r == '-' || r == '.' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

// valueEnd is the last line of the value that starts on line i (v: the
// text after its "="): line i itself, or the line closing a multi-line
// array. ok is false for a value never closed: a string without its
// closing quote, or an array still open at the next table header, the
// next key line, or the end of the file.
func valueEnd(lines []string, i int, v string) (end int, ok bool) {
	v = strings.TrimSpace(stripComment(v))
	if strings.HasPrefix(v, `"`) && (len(v) < 2 || !strings.HasSuffix(v, `"`)) {
		return i, false
	}
	if !strings.HasPrefix(v, "[") || strings.Contains(v, "]") {
		return i, true
	}
	for j := i + 1; j < len(lines); j++ {
		t := strings.TrimSpace(stripComment(lines[j]))
		if isTable(t) || isKeyLine(t) {
			return i, false
		}
		if strings.Contains(t, "]") {
			return j, true
		}
	}
	return i, false
}

// topLevel returns the top-level `key = value` pairs, multi-line arrays
// joined, up to the first [table]. A malformed value is left out (its
// key keeps the default) and the lines after it are still read.
func topLevel(text string) map[string]string {
	out := map[string]string{}
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		t := strings.TrimSpace(stripComment(lines[i]))
		if isTable(t) {
			break
		}
		k, v, ok := strings.Cut(t, "=")
		if !ok {
			continue
		}
		end, ok := valueEnd(lines, i, v)
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		for j := i + 1; j <= end; j++ {
			v += " " + strings.TrimSpace(stripComment(lines[j]))
		}
		i = end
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
// opened O_EXCL|O_NOFOLLOW, synced, then renamed over it. A symlinked
// config (a dotfiles checkout) is written at its target, so the link
// stays a link.
func writeAtomic(path string, b []byte) error {
	if st, err := os.Lstat(path); err == nil && st.Mode()&os.ModeSymlink != 0 {
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return fmt.Errorf("settings: %w", err)
		}
		path = real
	}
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
	if err == nil {
		err = f.Sync()
	}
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
	if d, err := os.Open(dir); err == nil {
		d.Sync() // the rename itself; best effort
		d.Close()
	}
	return nil
}
