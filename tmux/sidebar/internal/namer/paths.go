package namer

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/claude"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ipc"
)

// SockKey turns a tmux socket path into a directory name. The zsh logger
// (zsh/.zsh_tmux_namer) computes the same key as ${${TMUX%%,*}//\//_}, so
// keep the two in step.
func SockKey(socket string) string { return strings.ReplaceAll(socket, "/", "_") }

// paneKinds are the per-pane state folders.
var paneKinds = []string{"cmdlog", "prompt", "named"}

// paneFile is a per-pane file under kind ("cmdlog", "prompt", "named") for
// one tmux server. Panes are named without the "%".
func paneFile(kind, socket, pane string) string {
	return filepath.Join(ipc.Dir(), kind, SockKey(socket), strings.TrimPrefix(pane, "%"))
}

// CmdLogFile is the ring buffer the zsh logger writes for a pane: a record
// header, then lines of "<epoch>\t<cwd>\t<command>", oldest first, already
// redacted.
func CmdLogFile(socket, pane string) string { return paneFile("cmdlog", socket, pane) }

// PromptFile holds the Claude task prompt to name a pane from.
func PromptFile(socket, pane string) string { return paneFile("prompt", socket, pane) }

// RecentPrompts is how many of a Claude pane's latest prompts its name
// comes from: the current task, not the session's first prompt.
const RecentPrompts = 3

// promptSep separates the prompts in a prompt file's body (a prompt may
// span lines; it never holds a record separator after redaction).
const promptSep = "\x1e"

// AddPrompt is a prompt file's body with p appended, the oldest dropped
// past RecentPrompts.
func AddPrompt(body, p string) string {
	p = strings.ReplaceAll(p, promptSep, " ")
	var keep []string
	for _, q := range strings.Split(body, promptSep) {
		if strings.TrimSpace(q) != "" {
			keep = append(keep, q)
		}
	}
	keep = append(keep, p)
	if len(keep) > RecentPrompts {
		keep = keep[len(keep)-RecentPrompts:]
	}
	return strings.Join(keep, promptSep)
}

// Prompts is a prompt file's body as its prompts, oldest first.
func Prompts(body string) []string {
	var out []string
	for _, q := range strings.Split(body, promptSep) {
		if q = strings.TrimSpace(q); q != "" {
			out = append(out, q)
		}
	}
	return out
}

// PromptText is the naming input's prompt from a prompt file's body: the
// recent prompts, newest first (a long text is cut at its end, so the
// newest always counts). A body from before the ring is one prompt.
func PromptText(body string) string {
	parts := strings.Split(body, promptSep)
	var out []string
	for i := len(parts) - 1; i >= 0; i-- {
		if q := strings.TrimSpace(parts[i]); q != "" {
			out = append(out, q)
		}
	}
	return strings.Join(out, "\n")
}

// NamedFile records the Claude session already named by a model in a pane.
func NamedFile(socket, pane string) string { return paneFile("named", socket, pane) }

// Record is a per-pane file: a "#tsn pid=<pid> session=<id>" header and a
// body. Pane ids are reused after a pane closes, so a record counts only
// while Pid still owns the pane (see PidMatches).
type Record struct {
	Pid     int
	Session string
	Body    string
}

const recordTag = "#tsn"

// Encode renders the record. The session id loses any whitespace.
func (r Record) Encode() []byte {
	h := fmt.Sprintf("%s pid=%d", recordTag, r.Pid)
	if s := strings.Join(strings.Fields(r.Session), ""); s != "" {
		h += " session=" + s
	}
	return []byte(h + "\n" + r.Body)
}

// ParseRecord reads a record; ok is false without a valid header (a file
// from an older version, or garbage).
func ParseRecord(b []byte) (r Record, ok bool) {
	head, body, _ := strings.Cut(string(b), "\n")
	f := strings.Fields(head)
	if len(f) < 2 || f[0] != recordTag {
		return Record{}, false
	}
	for _, kv := range f[1:] {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "pid":
			r.Pid, _ = strconv.Atoi(v)
		case "session":
			r.Session = v
		}
	}
	r.Body = body
	return r, r.Pid > 0
}

// PidMatches reports whether a record written by pid belongs to the pane
// whose process is panePid: the same process, or a descendant (a nested
// shell logs its own $$).
func PidMatches(pid, panePid int) bool {
	if pid <= 0 || panePid <= 0 {
		return false
	}
	for i := 0; i < 4 && pid > 1; i++ {
		if pid == panePid {
			return true
		}
		pid = claude.Ppid(pid)
	}
	return false
}

// ReadRecord reads the record at path if it belongs to panePid.
func ReadRecord(path string, panePid int) (Record, os.FileInfo, bool) {
	b, st, err := readPrivate(path)
	if err != nil {
		return Record{}, nil, false
	}
	r, ok := ParseRecord(b)
	if !ok || !PidMatches(r.Pid, panePid) {
		return Record{}, nil, false
	}
	return r, st, true
}

// maxRead bounds a state file read.
const maxRead = 1 << 20

// readPrivate reads a regular file without following a symlink.
func readPrivate(path string) ([]byte, os.FileInfo, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%s: not a regular file", path)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxRead))
	return b, st, err
}

// WriteFile replaces path with b (mode 0600) under the trusted state dir:
// written to a temp file opened with O_NOFOLLOW|O_EXCL, then renamed, so a
// planted symlink is replaced rather than followed and a reader never sees
// half a file.
func WriteFile(path string, b []byte) error {
	if _, err := ipc.EnsureDir(); err != nil {
		return err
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
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// maxClean bounds the entries looked at per folder in one CleanStale run.
const maxClean = 512

// CleanStale removes per-pane files of panes that no longer exist on the
// server (live holds pane ids, with or without "%"), and temp files left
// by an interrupted write.
func CleanStale(socket string, live map[string]bool) int {
	n := 0
	for _, kind := range paneKinds {
		dir := filepath.Join(ipc.Dir(), kind, SockKey(socket))
		d, err := os.Open(dir)
		if err != nil {
			continue
		}
		ents, _ := d.ReadDir(maxClean)
		d.Close()
		for _, e := range ents {
			name := e.Name()
			if strings.HasPrefix(name, ".tmp-") {
				if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > time.Minute {
					os.Remove(filepath.Join(dir, name))
					n++
				}
				continue
			}
			if !live["%"+name] && !live[name] {
				os.Remove(filepath.Join(dir, name))
				n++
			}
		}
	}
	return n
}
