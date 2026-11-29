package namer

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ipc"
)

// SockKey turns a tmux socket path into a directory name. The zsh logger
// (zsh/.zsh_tmux_namer) computes the same key as ${${TMUX%%,*}//\//_}, so
// keep the two in step.
func SockKey(socket string) string { return strings.ReplaceAll(socket, "/", "_") }

// paneFile is a per-pane file under kind ("cmdlog", "prompt", "named") for
// one tmux server. Panes are named without the "%".
func paneFile(kind, socket, pane string) string {
	return filepath.Join(ipc.Dir(), kind, SockKey(socket), strings.TrimPrefix(pane, "%"))
}

// CmdLogFile is the ring buffer the zsh logger writes for a pane: lines of
// "<epoch>\t<cwd>\t<command>", oldest first, already redacted.
func CmdLogFile(socket, pane string) string { return paneFile("cmdlog", socket, pane) }

// PromptFile holds the Claude task prompt last used to name a pane.
func PromptFile(socket, pane string) string { return paneFile("prompt", socket, pane) }

// NamedFile records the Claude session_id already named in a pane.
func NamedFile(socket, pane string) string { return paneFile("named", socket, pane) }

// WriteFile writes b, creating private parent directories.
func WriteFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}
