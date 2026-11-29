// Package search is the sidebar's content search: what each pane holds
// besides its name (the namer's description and keywords, the command
// log, the Claude transcript, the scrollback), and the scoring that ranks
// panes for a query. Everything here lives in memory only.
package search

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/claude"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/fuzzy"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/namer"
)

// Source weights (×100) and snippet glyphs.
const (
	WeightName       = 100
	WeightDesc       = 80
	WeightCommand    = 60
	WeightTranscript = 50
	WeightScrollback = 40

	GlyphDesc       = "#"
	GlyphCommand    = "$"
	GlyphTranscript = "›"
	GlyphScrollback = "≡"
)

// Caps.
const (
	TranscriptLines = 200
	TranscriptBytes = 32 << 10
	TranscriptCold  = 8 << 20 // a first read takes only the file's tail
	ScrollPane      = 64 << 10
	ScrollTotal     = 1 << 20
	lineMax         = 400 // runes kept per line
	// RecordMax: a transcript record longer than this (a pasted file, a
	// big tool result) is skipped unread rather than buffered whole.
	RecordMax = 64 << 10
)

// Pane is what a pane offers to search besides its name.
type Pane struct {
	Desc, Keywords string
	Commands       []string // command log, oldest first (already redacted)
	Transcript     []string // Claude transcript text, oldest first (redacted)
	// Prompts is a Claude pane's recent prompts and current preview
	// (PromptLines), searched like the transcript but without one.
	Prompts    []string
	Scrollback []string // captured lines, oldest first (raw: redacted when drawn)
}

// Hit is a pane's best match.
type Hit struct {
	Score   int
	NamePos map[int][]int // matched rune positions by name field index
	Glyph   string        // the snippet's source; "" when the name matched
	Snippet string        // the matched line, redacted
	SnipPos []int         // matched rune positions in Snippet
	Alts    []Alt         // every content hit, best first (Tab cycles)
}

// Alt is one content hit.
type Alt struct {
	Score       int
	Glyph, Line string
	Pos         []int
}

// Score ranks a pane for terms: the name fields (name, folder, branch)
// with the fuzzy scorer, then each content source line by line; the best
// weighted score wins. ok is false when nothing matched.
func Score(names []string, p Pane, terms []fuzzy.Term) (Hit, bool) {
	var h Hit
	ok := false
	if s, pos, m := fuzzy.Fields(names, terms); m {
		h.Score, h.NamePos, ok = s*WeightName, pos, true
	}
	if s, _, m := fuzzy.Fields([]string{p.Desc, p.Keywords}, terms); m {
		if line := strings.TrimSpace(p.Desc + " · " + p.Keywords); true {
			_, lp, _ := fuzzy.Line(line, terms)
			h.Alts = append(h.Alts, Alt{s * WeightDesc, GlyphDesc, line, lp})
		}
	}
	add := func(lines []string, weight int, glyph string) {
		for i, l := range lines {
			if s, pos, m := fuzzy.Line(l, terms); m {
				// Newer lines rank a little higher.
				h.Alts = append(h.Alts, Alt{s*weight + i, glyph, l, pos})
			}
		}
	}
	add(p.Commands, WeightCommand, GlyphCommand)
	add(p.Transcript, WeightTranscript, GlyphTranscript)
	for i, l := range p.Prompts {
		if s, pos, m := fuzzy.Line(l, terms); m && !dupOf(l, p.Transcript) {
			h.Alts = append(h.Alts, Alt{s*WeightTranscript + i, GlyphTranscript, l, pos})
		}
	}
	add(p.Scrollback, WeightScrollback, GlyphScrollback)
	sortAlts(h.Alts)
	if len(h.Alts) > 0 {
		if !ok || h.Alts[0].Score > h.Score {
			h.Score = h.Alts[0].Score
		}
		if !ok { // no snippet when the visible name matched
			h.Glyph, h.Snippet, h.SnipPos = h.Alts[0].Glyph, h.Alts[0].Line, h.Alts[0].Pos
		}
		ok = true
	}
	if len(h.Alts) > 8 {
		h.Alts = h.Alts[:8]
	}
	return h, ok
}

func sortAlts(a []Alt) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j].Score > a[j-1].Score; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

// Clean is a snippet as drawn: redacted like a command line, long base64
// or hex runs masked, one line.
func Clean(s string) string {
	return fuzzy.MaskBlobs(strings.Join(strings.Fields(namer.Redact(s)), " "))
}

// cleanCache keeps Clean's result per snippet (source glyph + text): a
// redraw runs the redaction rules over every visible hit otherwise.
var cleanCache = struct {
	sync.Mutex
	m map[string]string
}{m: map[string]string{}}

// cleanCacheMax bounds the cache; it starts over when full.
const cleanCacheMax = 1024

// CleanCached is Clean, cached by source and text.
func CleanCached(source, text string) string {
	k := source + "\x00" + text
	cleanCache.Lock()
	defer cleanCache.Unlock()
	if v, ok := cleanCache.m[k]; ok {
		return v
	}
	if len(cleanCache.m) >= cleanCacheMax {
		clear(cleanCache.m)
	}
	v := Clean(text)
	cleanCache.m[k] = v
	return v
}

// PromptLines is a Claude pane's prompt search source: the hooks' ring
// of recent prompts (oldest first), one line per prompt line, then the
// @pane_prompt preview (the latest prompt or reply) unless it repeats a
// ring prompt. Each line is redacted and its whitespace collapsed.
func PromptLines(ring []string, preview string) []string {
	var out, whole []string
	for _, p := range ring {
		var lines []string
		for _, l := range strings.Split(p, "\n") {
			if l = norm(namer.Redact(l)); l != "" {
				lines = append(lines, l)
			}
		}
		out = append(out, lines...)
		whole = append(whole, strings.Join(lines, " "))
	}
	if pv := norm(namer.Redact(preview)); pv != "" && !dupOf(pv, whole) {
		out = append(out, pv)
	}
	return out
}

func norm(s string) string { return strings.Join(strings.Fields(s), " ") }

// dupOf reports whether line is already among others (whitespace
// collapsed). A preview cut with "…" repeats any line it starts.
func dupOf(line string, others []string) bool {
	l := norm(line)
	stem, cut := strings.CutSuffix(l, "…")
	for _, o := range others {
		if o = norm(o); o == l || cut && strings.HasPrefix(o, stem) {
			return true
		}
	}
	return false
}

// Transcript is a Claude transcript's searchable text, read in deltas.
type Transcript struct {
	Path  string
	Pane  string // the pane it belongs to (for a read delivered later)
	Off   int64
	Lines []string
	size  int
}

// TranscriptRoot is the folder transcripts must be in: Claude Code's
// projects folder. The path comes from a tmux option any process of the
// user can set, so nothing outside it is read. Tests replace it.
var TranscriptRoot = claude.ProjectsDir

// openTranscript is claude.OpenTranscript under TranscriptRoot.
func openTranscript(path string) (*os.File, os.FileInfo, error) {
	return claude.OpenTranscript(TranscriptRoot(), path)
}

// Update reads what the transcript gained since the last read (a first
// read: the last TranscriptCold bytes) and keeps the last TranscriptLines
// lines, at most TranscriptBytes. A file that cannot be read leaves the
// index as it was; a record it does not know adds nothing, nor does one
// longer than RecordMax.
func (t *Transcript) Update() {
	f, st, err := openTranscript(t.Path)
	if err != nil {
		return
	}
	defer f.Close()
	if st.Size() < t.Off {
		t.Off, t.Lines, t.size = 0, nil, 0 // a new file at the path
	}
	from := t.Off
	skipFirst := false
	if from == 0 && st.Size() > TranscriptCold {
		from, skipFirst = st.Size()-TranscriptCold, true
	}
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return
	}
	r := bufio.NewReaderSize(f, RecordMax)
	read := from
	if skipFirst {
		n, ok := skipRecord(r) // a partial record
		if !ok {
			return
		}
		read += n
	}
	for {
		l, err := r.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			n, ok := skipRecord(r)
			if !ok {
				break // still being written: from its start next time
			}
			read += int64(len(l)) + n
			continue
		}
		if err != nil {
			break // a record still being written is read next time
		}
		read += int64(len(l))
		for _, s := range Extract(l) {
			t.add(s)
		}
	}
	t.Off = max(read, t.Off)
}

// skipRecord reads past the rest of a record without keeping it: the
// bytes skipped, and false when the file ended before its newline.
func skipRecord(r *bufio.Reader) (int64, bool) {
	var n int64
	for {
		l, err := r.ReadSlice('\n')
		n += int64(len(l))
		switch err {
		case nil:
			return n, true
		case bufio.ErrBufferFull:
			continue
		default:
			return n, false
		}
	}
}

func (t *Transcript) add(s string) {
	if r := []rune(s); len(r) > lineMax {
		s = string(r[:lineMax])
	}
	t.Lines = append(t.Lines, s)
	t.size += len(s)
	for len(t.Lines) > TranscriptLines || t.size > TranscriptBytes {
		t.size -= len(t.Lines[0])
		t.Lines = t.Lines[1:]
	}
}

// record is the part of a transcript line we read.
type record struct {
	Type        string `json:"type"`
	IsSidechain bool   `json:"isSidechain"`
	AITitle     string `json:"aiTitle"`
	LastPrompt  string `json:"lastPrompt"`
	CustomTitle string `json:"customTitle"`
	Message     *struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type block struct {
	Type  string `json:"type"`
	Text  string `json:"text"`
	Name  string `json:"name"`
	Input struct {
		FilePath string `json:"file_path"`
		Command  string `json:"command"`
	} `json:"input"`
}

// Extract returns the searchable lines of one transcript record: user
// prompts, assistant text, tool names with their file or command, and the
// titles. Tool results, thinking, attachments, side chains and any record
// type it does not know give nothing (it fails closed). Each line is
// redacted.
func Extract(raw []byte) []string {
	if !bytes.Contains(raw, []byte(`"type"`)) {
		return nil
	}
	var r record
	if json.Unmarshal(raw, &r) != nil || r.IsSidechain {
		return nil
	}
	var out []string
	keep := func(s string) {
		for _, l := range strings.Split(s, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				out = append(out, namer.Redact(l))
			}
		}
	}
	switch r.Type {
	case "ai-title":
		keep(r.AITitle)
	case "custom-title":
		keep(r.CustomTitle)
	case "last-prompt":
		keep(r.LastPrompt)
	case "user", "assistant":
		if r.Message == nil {
			return nil
		}
		var s string
		if json.Unmarshal(r.Message.Content, &s) == nil {
			if r.Type == "user" {
				keep(s)
			}
			return out
		}
		var blocks []block
		if json.Unmarshal(r.Message.Content, &blocks) != nil {
			return nil
		}
		for _, b := range blocks {
			switch b.Type {
			case "text":
				keep(b.Text)
			case "tool_use":
				switch {
				case b.Input.Command != "":
					keep(b.Name + " " + b.Input.Command)
				case b.Input.FilePath != "":
					keep(b.Name + " " + b.Input.FilePath)
				}
			}
		}
	}
	return out
}

// Scrollback turns captured text into lines: blank and repeated lines
// dropped, the newest kept up to ScrollPane bytes.
func Scrollback(text string) []string {
	var out []string
	size := 0
	lines := strings.Split(text, "\n")
	seen := map[string]bool{}
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimRight(lines[i], " ")
		if strings.TrimSpace(l) == "" || seen[l] {
			continue
		}
		if r := []rune(l); len(r) > lineMax {
			l = string(r[:lineMax])
		}
		if size+len(l) > ScrollPane {
			break
		}
		seen[l] = true
		size += len(l)
		out = append(out, l)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// CapTotal trims the scrollback of all panes to ScrollTotal bytes, the
// oldest lines first, each pane in turn.
func CapTotal(panes map[string]*Pane) {
	total := 0
	for _, p := range panes {
		for _, l := range p.Scrollback {
			total += len(l)
		}
	}
	for total > ScrollTotal {
		cut := false
		for _, p := range panes {
			if len(p.Scrollback) > 0 && total > ScrollTotal {
				total -= len(p.Scrollback[0])
				p.Scrollback = p.Scrollback[1:]
				cut = true
			}
		}
		if !cut {
			break
		}
	}
}
