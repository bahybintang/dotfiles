package claude

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// ProjectsDir is Claude Code's projects folder (~/.claude/projects), the
// only place a transcript is read from.
func ProjectsDir() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".claude", "projects")
}

// OpenTranscript opens path for reading only if it is a regular file
// under root, symlinks resolved: never a FIFO or device (opened
// non-blocking, so a FIFO cannot hang the open), never a link at the end.
// The path comes from a tmux option (@claude_transcript) any process of
// the user can set, so nothing outside root is read.
func OpenTranscript(root, path string) (*os.File, os.FileInfo, error) {
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, nil, err
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return nil, nil, err
	}
	if rel, err := filepath.Rel(root, dir); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, nil, fmt.Errorf("transcript: %s is outside %s", path, root)
	}
	f, err := os.OpenFile(filepath.Join(dir, filepath.Base(path)), os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, nil, fmt.Errorf("transcript: %s is not a regular file", path)
	}
	return f, st, nil
}
