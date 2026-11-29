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

// ErrNoServer is returned when the tmux server to talk to cannot be
// determined. The binary never falls back to tmux's default server: a
// stray command there would land in the user's live sessions.
var ErrNoServer = errors.New("tmux-sidebar: no tmux server: run inside tmux ($TMUX) or set TMUX_SIDEBAR_SOCKET")

// ResolveSocket returns the server socket to use: a non-empty
// $TMUX_SIDEBAR_SOCKET, else the socket field of $TMUX. A
// TMUX_SIDEBAR_SOCKET that is set but empty is an error, not a fallback.
func ResolveSocket() (string, error) {
	if s, ok := os.LookupEnv("TMUX_SIDEBAR_SOCKET"); ok {
		if s == "" {
			return "", errors.New("tmux-sidebar: TMUX_SIDEBAR_SOCKET is set but empty")
		}
		return s, nil
	}
	t := os.Getenv("TMUX")
	if i := strings.IndexByte(t, ','); i >= 0 {
		t = t[:i]
	}
	if t == "" {
		return "", ErrNoServer
	}
	return t, nil
}

// SocketPath is ResolveSocket without the error ("" when unresolved).
func SocketPath() string {
	s, _ := ResolveSocket()
	return s
}

func baseArgs() ([]string, error) {
	s, err := ResolveSocket()
	if err != nil {
		return nil, err
	}
	return []string{"-S", s}, nil
}

// Run executes one tmux invocation. Commands may be chained with a ";"
// argument. Output is returned without the trailing newline.
func Run(args ...string) (string, error) {
	base, err := baseArgs()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(Bin, append(base, args...)...)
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
