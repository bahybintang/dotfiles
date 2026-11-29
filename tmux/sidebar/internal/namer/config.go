package namer

import (
	"os"
	"path/filepath"
	"strings"
)

// DefaultProviders is used when the config file is missing or names none.
var DefaultProviders = []string{"claude", "local"}

// ConfigPath is ~/.config/tmux-sidebar/config.toml ($XDG_CONFIG_HOME
// respected).
func ConfigPath() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		h, _ := os.UserHomeDir()
		dir = filepath.Join(h, ".config")
	}
	return filepath.Join(dir, "tmux-sidebar", "config.toml")
}

// LoadProviders reads the provider order from the config file.
func LoadProviders(path string) []string {
	b, err := os.ReadFile(path)
	if err != nil {
		return DefaultProviders
	}
	return ParseProviders(string(b))
}

// ParseProviders reads the top-level `providers = ["a", "b"]` key (one or
// more lines) from TOML text. Only that key is understood; the rest of the
// file is ignored, so no TOML library is needed.
func ParseProviders(text string) []string {
	var buf string
	collecting := false
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(stripComment(line))
		if !collecting {
			if strings.HasPrefix(t, "[") {
				break // a table: providers must be top level
			}
			k, v, ok := strings.Cut(t, "=")
			if !ok || strings.TrimSpace(k) != "providers" {
				continue
			}
			buf, collecting = strings.TrimSpace(v), true
		} else {
			buf += " " + t
		}
		if strings.Contains(buf, "]") {
			break
		}
	}
	if !collecting {
		return DefaultProviders
	}
	buf = strings.Trim(strings.TrimSpace(buf), "[]")
	var out []string
	for _, f := range strings.Split(buf, ",") {
		f = strings.Trim(strings.TrimSpace(f), `"'`)
		if f != "" {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		return DefaultProviders
	}
	return out
}

// stripComment cuts a TOML comment: a '#' outside quotes.
func stripComment(line string) string {
	var q rune
	for i, r := range line {
		switch {
		case q != 0 && r == q:
			q = 0
		case q == 0 && (r == '"' || r == '\''):
			q = r
		case q == 0 && r == '#':
			return line[:i]
		}
	}
	return line
}
