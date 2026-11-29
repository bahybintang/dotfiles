// Package tmux runs tmux commands, either one process per command (Run) or
// over a long-lived control-mode connection (Control).
package tmux

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
)

// Bin is the tmux executable.
var Bin = "tmux"

// SocketPath returns the server socket of the tmux we run under: the first
// field of $TMUX, or $TMUX_SIDEBAR_SOCKET when set (tests).
func SocketPath() string {
	if s := os.Getenv("TMUX_SIDEBAR_SOCKET"); s != "" {
		return s
	}
	if t := os.Getenv("TMUX"); t != "" {
		if i := strings.IndexByte(t, ','); i >= 0 {
			return t[:i]
		}
		return t
	}
	return ""
}

func baseArgs() []string {
	if s := SocketPath(); s != "" {
		return []string{"-S", s}
	}
	return nil
}

// Run executes one tmux invocation. Commands may be chained with a ";"
// argument. Output is returned without the trailing newline.
func Run(args ...string) (string, error) {
	cmd := exec.Command(Bin, append(baseArgs(), args...)...)
	cmd.Env = envWithoutTMUX()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return string(out), errors.New(msg)
	}
	return strings.TrimRight(string(out), "\n"), nil
}

// Lines splits tmux output into lines, dropping a trailing empty one.
func Lines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimRight(s, "\n"), "\n")
}

func envWithoutTMUX() []string {
	env := os.Environ()
	out := env[:0:0]
	for _, e := range env {
		if strings.HasPrefix(e, "TMUX=") {
			continue
		}
		out = append(out, e)
	}
	return out
}

// Quote returns s as one tmux command-language word.
func Quote(s string) string {
	if s == "" {
		return "''"
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ShellQuote returns s as one POSIX shell word.
func ShellQuote(s string) string { return Quote(s) }

// EscapeFormat makes s literal for commands that expand formats
// (rename-window, display-message, menu titles).
func EscapeFormat(s string) string { return strings.ReplaceAll(s, "#", "##") }
