package namer

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"strings"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/claude"
)

// TranscriptRoot is the only folder a transcript is read from (Claude
// Code's projects folder). Tests replace it.
var TranscriptRoot = claude.ProjectsDir

const (
	// transcriptTail: only the file's last bytes are read. Claude Code
	// writes ai-title and last-prompt records every few turns, so the
	// latest of each is in the tail; a tail without one gives nothing.
	transcriptTail = 2 << 20
	// transcriptRecordMax: a longer record (a big tool result) is skipped
	// unread; the two records wanted are short.
	transcriptRecordMax = 64 << 10
)

// SessionTitles returns the latest ai-title and last-prompt of a Claude
// transcript, trimmed but not redacted. It fails closed: a path outside
// TranscriptRoot, an unreadable file, a side chain or a malformed record
// gives "".
func SessionTitles(path string) (title, last string) {
	if path == "" {
		return "", ""
	}
	f, st, err := claude.OpenTranscript(TranscriptRoot(), path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	from := max(st.Size()-transcriptTail, 0)
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return "", ""
	}
	r := bufio.NewReaderSize(io.LimitReader(f, st.Size()-from), transcriptRecordMax)
	partial := from > 0 // the first line read is the end of a record
	for {
		l, err := r.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			for err == bufio.ErrBufferFull { // too long: skip to its end
				_, err = r.ReadSlice('\n')
			}
			partial = false
			continue
		}
		if err != nil {
			break // EOF: a record still being written is not read
		}
		if partial {
			partial = false
			continue
		}
		if t, p, ok := titleRecord(l); ok {
			if t != "" {
				title = t
			}
			if p != "" {
				last = p
			}
		}
	}
	return title, last
}

// titleRecord parses an ai-title or last-prompt record.
func titleRecord(l []byte) (title, last string, ok bool) {
	if !bytes.Contains(l, []byte(`"ai-title"`)) && !bytes.Contains(l, []byte(`"last-prompt"`)) {
		return "", "", false
	}
	var rec struct {
		Type        string `json:"type"`
		IsSidechain bool   `json:"isSidechain"`
		AITitle     string `json:"aiTitle"`
		LastPrompt  string `json:"lastPrompt"`
	}
	if json.Unmarshal(l, &rec) != nil || rec.IsSidechain {
		return "", "", false
	}
	switch rec.Type {
	case "ai-title":
		return strings.TrimSpace(rec.AITitle), "", true
	case "last-prompt":
		return "", strings.TrimSpace(rec.LastPrompt), true
	}
	return "", "", false
}
