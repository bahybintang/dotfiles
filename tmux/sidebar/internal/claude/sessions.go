// Package claude reads Claude Code's session registry (~/.claude/sessions)
// and watches it for changes.
package claude

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Session is one live Claude Code process.
type Session struct {
	Pid       int    `json:"pid"`
	SessionID string `json:"sessionId"`
	Status    string `json:"status"` // "busy", "idle", ...
	Tmux      string `json:"tmux"`   // "<session>:@<window>.%<pane>"
	Name      string `json:"name"`
	Cwd       string `json:"cwd"`
	Version   string `json:"version"`
}

// Pane returns the tmux pane id ("%3") recorded for the session.
func (s Session) Pane() string {
	if i := strings.LastIndexByte(s.Tmux, '.'); i >= 0 {
		return s.Tmux[i+1:]
	}
	return ""
}

// Busy reports whether Claude is working.
func (s Session) Busy() bool { return s.Status == "busy" }

// Dir is the session registry directory.
func Dir() string {
	if d := os.Getenv("TMUX_SIDEBAR_CLAUDE_SESSIONS"); d != "" {
		return d
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".claude", "sessions")
}

// Alive reports whether pid exists.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// Load returns the sessions whose process is still alive.
func Load(dir string) []Session {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Session
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var s Session
		// A file caught mid-rewrite fails to parse; the write that finishes
		// it fires another event.
		if json.Unmarshal(b, &s) != nil || !Alive(s.Pid) {
			continue
		}
		out = append(out, s)
	}
	return out
}
