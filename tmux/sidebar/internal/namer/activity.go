package namer

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ipc"
)

// The activity log: one short line per thing the sidebar, the namer or
// the hooks did, "HH:MM <glyph> <text>", in $TMPDIR/tmux-sidebar-<uid>/
// activity.log. The sidebar shows its last glyph in the footer and the
// lines in its log view (L). Glyphs: ✓ done, · skipped, ⌁ fallback used,
// ✕ failed; others are information.
const (
	ActivityName   = "activity.log"
	ActivityKeep   = 500 // lines kept when the sidebar starts
	activityMaxLen = 60  // runes per line
)

// Activity glyphs.
const (
	GlyphDone     = "✓"
	GlyphSkip     = "·"
	GlyphFallback = "⌁"
	GlyphFail     = "✕"
)

// ActivityPath is the activity log's path.
func ActivityPath() string { return filepath.Join(ipc.Dir(), ActivityName) }

// ActivityLine renders one line: the time, the glyph, the redacted text
// on one line, cut to activityMaxLen runes.
func ActivityLine(now time.Time, glyph, text string) string {
	text = strings.Join(strings.Fields(Redact(text)), " ")
	l := []rune(now.Format("15:04") + " " + glyph + " " + text)
	if len(l) > activityMaxLen {
		l = append(l[:activityMaxLen-1], '…')
	}
	return string(l)
}

// LogActivity appends a line to the activity log (0600, O_APPEND: the
// sidebar, the namer and the hooks write it at once).
func LogActivity(glyph, text string) {
	f, err := ipc.OpenLog(ActivityName, 0, 0)
	if err != nil {
		return
	}
	defer f.Close()
	f.WriteString(ActivityLine(time.Now(), glyph, text) + "\n")
}

// CapActivity keeps the last ActivityKeep lines of the log; the sidebar
// runs it at start. It also creates the file, so it can be watched.
func CapActivity() {
	lines := ReadActivity(0)
	if len(lines) > ActivityKeep {
		lines = lines[len(lines)-ActivityKeep:]
		WriteFile(ActivityPath(), []byte(strings.Join(lines, "\n")+"\n"))
		return
	}
	if f, err := ipc.OpenLog(ActivityName, 0, 0); err == nil {
		f.Close()
	}
}

// ReadActivity returns the log's lines from byte offset from on.
func ReadActivity(from int64) []string {
	b, _, err := readPrivate(ActivityPath())
	if err != nil || from > int64(len(b)) {
		return nil
	}
	var out []string
	sc := bufio.NewScanner(strings.NewReader(string(b[from:])))
	for sc.Scan() {
		if l := sc.Text(); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// ActivitySize is the log's size: where the next new line starts.
func ActivitySize() int64 {
	st, err := os.Lstat(ActivityPath())
	if err != nil {
		return 0
	}
	return st.Size()
}

// ParseActivity splits a line into its time, glyph and text.
func ParseActivity(l string) (at, glyph, text string) {
	f := strings.SplitN(l, " ", 3)
	switch len(f) {
	case 3:
		return f[0], f[1], f[2]
	case 2:
		return f[0], f[1], ""
	}
	return "", "", l
}
