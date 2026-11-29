// Package usage reads Claude account usage from cswap (claude-swap): the
// sidebar's usage block (SPEC §5c). Only `cswap list --json`, read-only,
// with a timeout; never the API, never tokens, never an email.
package usage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Timeout bounds one `cswap list --json`.
const Timeout = 5 * time.Second

// Window is a 5-hour or 7-day usage window.
type Window struct {
	Pct       float64
	Countdown string // to its reset, compact ("3h30m"); "" unknown
	Ahead     bool   // 7d: ahead of a pace that lasts to the reset
}

// Account is one cswap slot. Emails and organisations are never read.
type Account struct {
	Number  int
	Alias   string // the cswap alias, when one is set
	Active  bool
	Relogin bool     // the slot's login is dead: "re-login"
	Five    *Window  // nil when unknown
	Seven   *Window  // nil when unknown
	Spend   *float64 // extra-usage spend, percent of its limit; nil none
}

// Parse reads `cswap list --json` (schemaVersion 1). Unknown or missing
// keys are skipped; an account without a usable slot number is dropped.
func Parse(b []byte) ([]Account, error) {
	var doc struct {
		Accounts []json.RawMessage `json:"accounts"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	var out []Account
	for _, raw := range doc.Accounts {
		var a struct {
			Number      *float64 `json:"number"`
			Alias       any      `json:"alias"`
			Active      any      `json:"active"`
			UsageStatus any      `json:"usageStatus"`
			Usage       *struct {
				FiveHour json.RawMessage `json:"fiveHour"`
				SevenDay json.RawMessage `json:"sevenDay"`
				Spend    json.RawMessage `json:"spend"`
			} `json:"usage"`
		}
		if json.Unmarshal(raw, &a) != nil || a.Number == nil || *a.Number < 0 || *a.Number > 999 {
			continue
		}
		acc := Account{Number: int(*a.Number)}
		acc.Alias, _ = a.Alias.(string)
		acc.Alias = cleanAlias(acc.Alias)
		acc.Active, _ = a.Active.(bool)
		status, _ := a.UsageStatus.(string)
		acc.Relogin = status == "relogin_required"
		if a.Usage != nil {
			acc.Five = window(a.Usage.FiveHour)
			acc.Seven = window(a.Usage.SevenDay)
			if w := window(a.Usage.Spend); w != nil {
				acc.Spend = &w.Pct
			}
		}
		out = append(out, acc)
	}
	return out, nil
}

func window(raw json.RawMessage) *Window {
	if len(raw) == 0 {
		return nil
	}
	var w struct {
		Pct       any `json:"pct"`
		Countdown any `json:"countdown"`
		Ahead     any `json:"aheadOfPace"`
	}
	if json.Unmarshal(raw, &w) != nil {
		return nil
	}
	pct, ok := w.Pct.(float64)
	if !ok || pct != pct || pct < 0 {
		return nil
	}
	out := &Window{Pct: min(pct, 999)}
	if c, ok := w.Countdown.(string); ok {
		out.Countdown = compact(c)
	}
	out.Ahead, _ = w.Ahead.(bool)
	return out
}

// compact is cswap's "3h 30m" as "3h30m"; anything unexpected is dropped.
func compact(c string) string {
	c = strings.ReplaceAll(strings.TrimSpace(c), " ", "")
	if c == "" || len(c) > 8 {
		return ""
	}
	for _, r := range c {
		if !(r >= '0' && r <= '9' || r == 'd' || r == 'h' || r == 'm' || r == 's') {
			return ""
		}
	}
	return c
}

// cleanAlias keeps an alias short and printable; anything that looks like
// an email is not shown.
func cleanAlias(s string) string {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "@") {
		return ""
	}
	var b strings.Builder
	n := 0
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			continue
		}
		if n == 12 {
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// Bin is the cswap executable: ~/.local/bin/cswap, else on PATH; "" when
// there is none (the usage block is hidden).
func Bin() string {
	if home, err := os.UserHomeDir(); err == nil {
		p := filepath.Join(home, ".local", "bin", "cswap")
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	if p, err := exec.LookPath("cswap"); err == nil {
		return p
	}
	return ""
}

// CachePath is cswap's cache/usage.json, which its cswap-auto loop
// rewrites: the trigger for a fetch. macOS keeps cswap's data in
// ~/.claude-swap-backup; Linux in $XDG_DATA_HOME/claude-swap.
func CachePath() string {
	home, _ := os.UserHomeDir()
	if runtime.GOOS == "linux" {
		if x := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(x) {
			return filepath.Join(x, "claude-swap", "cache", "usage.json")
		}
		return filepath.Join(home, ".local", "share", "claude-swap", "cache", "usage.json")
	}
	return filepath.Join(home, ".claude-swap-backup", "cache", "usage.json")
}

// Fetch runs `cswap list --json` with Timeout and parses it.
func Fetch(ctx context.Context, bin string) ([]Account, error) {
	if bin == "" {
		return nil, errors.New("cswap not found")
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "list", "--json")
	cmd.Env = withoutTmux(os.Environ())
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("cswap timed out")
		}
		return nil, errors.New("cswap: " + err.Error())
	}
	return Parse(out.Bytes())
}

func withoutTmux(env []string) []string {
	out := env[:0:0]
	for _, e := range env {
		if !strings.HasPrefix(e, "TMUX=") && !strings.HasPrefix(e, "TMUX_PANE=") {
			out = append(out, e)
		}
	}
	return out
}
