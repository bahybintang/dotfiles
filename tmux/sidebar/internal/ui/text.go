package ui

import (
	"os"
	"strconv"
	"strings"
	"unicode"
)

// BranchMark marks a git branch: the Powerline branch glyph U+E0A0 (one
// cell in a Nerd Font), or ⎇ with TMUX_SIDEBAR_ASCII=1 for other fonts.
// Not the devicon U+E725: it renders broken at one cell.
var BranchMark = branchMark(os.Getenv("TMUX_SIDEBAR_ASCII"))

func branchMark(ascii string) string {
	if ascii == "1" {
		return "\u2387"
	}
	return "\ue0a0"
}

// PinMark marks a name the user set by hand (locked: refreshes keep it):
// the Nerd Font octicon pin U+F435 (in JetBrainsMono Nerd Font; U+2316
// ⌖ is not), or ⌖ with TMUX_SIDEBAR_ASCII=1.
var PinMark = pinMark(os.Getenv("TMUX_SIDEBAR_ASCII"))

func pinMark(ascii string) string {
	if ascii == "1" {
		return "\u2316"
	}
	return "\uf435"
}

// RuneWidth is the terminal cell width of r (0, 1 or 2). Nerd Font glyphs
// live in the private use area and count as one cell.
func RuneWidth(r rune) int {
	switch {
	case r == 0 || r == 0x200b || r == 0xfe0f || unicode.Is(unicode.Mn, r):
		return 0
	case r < 0x1100:
		return 1
	case r <= 0x115f,
		r >= 0x2e80 && r <= 0xa4cf && r != 0x303f,
		r >= 0xac00 && r <= 0xd7a3,
		r >= 0xf900 && r <= 0xfaff,
		r >= 0xfe30 && r <= 0xfe4f,
		r >= 0xff00 && r <= 0xff60,
		r >= 0xffe0 && r <= 0xffe6,
		r >= 0x1f300 && r <= 0x1f64f,
		r >= 0x1f680 && r <= 0x1f6ff,
		r >= 0x1f900 && r <= 0x1f9ff,
		r >= 0x1fa70 && r <= 0x1faff,
		r >= 0x20000 && r <= 0x3fffd:
		return 2
	}
	return 1
}

// Width is the cell width of s.
func Width(s string) int {
	n := 0
	for _, r := range s {
		n += RuneWidth(r)
	}
	return n
}

// Truncate cuts s to at most w cells, ending in "…" when cut. Spaces and
// separators left dangling at the cut are dropped ("payments…", not
// "payments …").
func Truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if Width(s) <= w {
		return s
	}
	var b strings.Builder
	n := 0
	for _, r := range s {
		rw := RuneWidth(r)
		if n+rw > w-1 {
			break
		}
		b.WriteRune(r)
		n += rw
	}
	return strings.TrimRight(b.String(), " ·-/|:,") + "…"
}

// TruncateLeft cuts s to at most w cells from the left, starting with "…"
// when cut, and at a "/" when one is left so a path reads "…/sub/dir".
func TruncateLeft(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if Width(s) <= w {
		return s
	}
	rs := []rune(s)
	i, n := len(rs), 0
	for i > 0 && n+RuneWidth(rs[i-1]) <= w-1 {
		i--
		n += RuneWidth(rs[i])
	}
	tail := string(rs[i:])
	if k := strings.IndexByte(tail, '/'); k > 0 && k < len(tail)-1 {
		tail = tail[k:]
	}
	return "…" + tail
}

// WrapName splits s over two lines of w1 and w2 cells. It breaks at the
// last space that keeps the first line within w1; a first word longer than
// w1 is broken at the cell limit (a wide character that would straddle it
// moves down). The second line is cut with "…" when the rest is longer
// than w2. rest is "" when s fits on the first line.
func WrapName(s string, w1, w2 int) (first, rest string) {
	if Width(s) <= w1 {
		return s, ""
	}
	rs := []rune(s)
	cut, n := 0, 0
	for cut < len(rs) && n+RuneWidth(rs[cut]) <= w1 {
		n += RuneWidth(rs[cut])
		cut++
	}
	brk, skip := cut, 0
	for i := cut; i > 0; i-- {
		if i < len(rs) && rs[i] == ' ' && strings.TrimSpace(string(rs[:i])) != "" {
			brk, skip = i, 1
			break
		}
	}
	first = strings.TrimRight(string(rs[:brk]), " ")
	rest = strings.TrimLeft(string(rs[brk+skip:]), " ")
	return first, Truncate(rest, w2)
}

// Printable reports a rune that is not a C0, DEL or C1 control: the only
// runes drawn, and the only ones typed into an edit or a search.
func Printable(r rune) bool {
	return r >= 0x20 && r != 0x7f && (r < 0x80 || r >= 0xa0)
}

// sanitize drops control characters so a window name cannot inject escapes.
func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		if !Printable(r) {
			return -1
		}
		return r
	}, s)
}

// style is one run of text with colours ("" = inherit the line's).
type style struct {
	fg, bg    string
	bold, dim bool
	underline bool
	reverse   bool
}

type seg struct {
	text string
	st   style
}

func sgr(b *strings.Builder, st style, lineBg string) {
	b.WriteString("\x1b[0")
	if st.bold {
		b.WriteString(";1")
	}
	if st.dim {
		b.WriteString(";2")
	}
	if st.underline {
		b.WriteString(";4")
	}
	if st.reverse {
		b.WriteString(";7")
	}
	if st.fg != "" {
		r, g, bb := rgb(st.fg)
		b.WriteString(";38;2;" + strconv.Itoa(r) + ";" + strconv.Itoa(g) + ";" + strconv.Itoa(bb))
	}
	bg := st.bg
	if bg == "" {
		bg = lineBg
	}
	if bg != "" {
		r, g, bb := rgb(bg)
		b.WriteString(";48;2;" + strconv.Itoa(r) + ";" + strconv.Itoa(g) + ";" + strconv.Itoa(bb))
	}
	b.WriteByte('m')
}

// line renders segments into exactly width cells on background bg.
func line(width int, bg string, segs ...seg) string {
	var b strings.Builder
	used := 0
	for _, s := range segs {
		if used >= width {
			break
		}
		t := s.text
		if w := Width(t); used+w > width {
			t = Truncate(t, width-used)
		}
		sgr(&b, s.st, bg)
		b.WriteString(t)
		used += Width(t)
	}
	if used < width {
		sgr(&b, style{}, bg)
		b.WriteString(strings.Repeat(" ", width-used))
	}
	b.WriteString("\x1b[0m")
	return b.String()
}

// pad returns s padded with spaces (or truncated) to exactly w cells.
func pad(s string, w int) string {
	s = Truncate(s, w)
	if d := w - Width(s); d > 0 {
		s += strings.Repeat(" ", d)
	}
	return s
}

// StripANSI removes SGR sequences (tests, capture comparisons).
func StripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
				j++
			}
			i = j
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
