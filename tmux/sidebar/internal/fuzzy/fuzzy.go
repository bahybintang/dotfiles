// Package fuzzy scores search queries against short fields (names,
// folders: an fzf-v2-style scorer) and long text (command lines,
// transcripts, scrollback: every term within one line, as a substring or
// a chain of word prefixes, with a capped span). Stdlib only.
package fuzzy

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// fzf v2's constants (junegunn/fzf src/algo/algo.go).
const (
	scoreMatch        = 16
	scoreGapStart     = -3
	scoreGapExtension = -1
	bonusBoundary     = scoreMatch / 2 // 8
	bonusWhite        = bonusBoundary + 2
	bonusDelimiter    = bonusBoundary + 1
	bonusCamel        = bonusBoundary - 1
	bonusConsecutive  = -(scoreGapStart + scoreGapExtension) // 4
	bonusFirstCharMul = 2
)

// Term is one word of a query: all terms must match (AND). Exact terms
// (written 'term) match only as a substring.
type Term struct {
	Text  []rune
	Exact bool
	Fold  bool // smart case: no capital in the term, so case is ignored
}

// Parse splits a query into terms.
func Parse(q string) []Term {
	var out []Term
	for _, w := range strings.Fields(q) {
		t := Term{}
		if strings.HasPrefix(w, "'") && len(w) > 1 {
			t.Exact, w = true, w[1:]
		}
		t.Fold = w == strings.ToLower(w)
		if t.Fold {
			w = strings.ToLower(w)
		}
		t.Text = []rune(w)
		out = append(out, t)
	}
	return out
}

type class int

const (
	cWhite class = iota
	cDelim
	cLower
	cUpper
	cOther
)

func classOf(r rune) class {
	switch {
	case unicode.IsSpace(r):
		return cWhite
	case strings.ContainsRune("/,:;|-_.@#()[]{}=\"'`", r):
		return cDelim
	case unicode.IsLower(r):
		return cLower
	case unicode.IsUpper(r):
		return cUpper
	}
	return cOther
}

// bonus is the bonus for a match at a rune of class cur after prev.
func bonus(prev, cur class) int {
	switch {
	case cur == cWhite || cur == cDelim:
		return 0
	case prev == cWhite:
		return bonusWhite
	case prev == cDelim:
		return bonusDelimiter
	case prev == cLower && cur == cUpper:
		return bonusCamel
	}
	return 0
}

func fold(r rune, on bool) rune {
	if on {
		return unicode.ToLower(r)
	}
	return r
}

// Field scores one term against a short field: fzf v2 (Smith-Waterman
// without mismatches). ok is false when the term's runes do not appear in
// order; pos are the matched rune positions, for highlighting.
func Field(text string, t Term) (score int, pos []int, ok bool) {
	if len(t.Text) == 0 {
		return 0, nil, true
	}
	hay := []rune(text)
	if t.Exact {
		return exact(hay, t)
	}
	n, m := len(hay), len(t.Text)
	if m > n || n > 512 {
		return greedy(hay, t)
	}
	// Quick reject: the runes in order (fzf's v1 pass).
	if _, _, ok := greedy(hay, t); !ok {
		return 0, nil, false
	}
	bon := make([]int, n)
	prev := cWhite
	for i, r := range hay {
		c := classOf(r)
		bon[i] = bonus(prev, c)
		prev = c
	}
	// H[i][j]: best score with term[:i+1] matched and term[i] at hay[j];
	// back[i][j]: where term[i-1] was. A gap costs scoreGapStart then
	// scoreGapExtension per rune; an adjacent match gets at least
	// bonusConsecutive.
	const neg = -1 << 30
	H := make([][]int, m)
	back := make([][]int, m)
	for i := range H {
		H[i] = make([]int, n)
		back[i] = make([]int, n)
		for j := range H[i] {
			H[i][j], back[i][j] = neg, -1
		}
	}
	for j := 0; j < n; j++ {
		if fold(hay[j], t.Fold) == t.Text[0] {
			H[0][j] = scoreMatch + bon[j]*bonusFirstCharMul
		}
	}
	for i := 1; i < m; i++ {
		gapBest, gapK := neg, -1 // best H[i-1][k] + gap cost to reach j, k <= j-2
		for j := i; j < n; j++ {
			if j >= 2 {
				if gapBest > neg {
					gapBest += scoreGapExtension
				}
				if c := H[i-1][j-2]; c > neg && c+scoreGapStart > gapBest {
					gapBest, gapK = c+scoreGapStart, j-2
				}
			}
			if fold(hay[j], t.Fold) != t.Text[i] {
				continue
			}
			if c := H[i-1][j-1]; c > neg {
				H[i][j], back[i][j] = c+scoreMatch+max(bon[j], bonusConsecutive), j-1
			}
			if gapBest > neg && gapBest+scoreMatch+bon[j] > H[i][j] {
				H[i][j], back[i][j] = gapBest+scoreMatch+bon[j], gapK
			}
		}
	}
	end, score := -1, neg
	for j := m - 1; j < n; j++ {
		if H[m-1][j] > score {
			score, end = H[m-1][j], j
		}
	}
	if end < 0 {
		return 0, nil, false
	}
	pos = make([]int, m)
	for i, j := m-1, end; i >= 0; i-- {
		pos[i] = j
		j = back[i][j]
	}
	return score, pos, true
}

// greedy is fzf's v1: the first occurrence of each rune in order, then
// shortened from the end. Used for long fields and as a precheck.
func greedy(hay []rune, t Term) (int, []int, bool) {
	var pos []int
	j := 0
	for i := 0; i < len(hay) && j < len(t.Text); i++ {
		if fold(hay[i], t.Fold) == t.Text[j] {
			pos = append(pos, i)
			j++
		}
	}
	if j < len(t.Text) {
		return 0, nil, false
	}
	span := pos[len(pos)-1] - pos[0] + 1
	return scoreMatch*len(t.Text) - (span - len(t.Text)), pos, true
}

func exact(hay []rune, t Term) (int, []int, bool) {
	i := index(hay, t.Text, t.Fold, 0)
	if i < 0 {
		return 0, nil, false
	}
	pos := make([]int, len(t.Text))
	for k := range pos {
		pos[k] = i + k
	}
	prev := cWhite
	if i > 0 {
		prev = classOf(hay[i-1])
	}
	return (scoreMatch+bonusConsecutive)*len(t.Text) + bonus(prev, classOf(hay[i]))*bonusFirstCharMul, pos, true
}

// index finds needle in hay from rune from, -1 if absent.
func index(hay, needle []rune, foldCase bool, from int) int {
	for i := from; i+len(needle) <= len(hay); i++ {
		k := 0
		for k < len(needle) && fold(hay[i+k], foldCase) == needle[k] {
			k++
		}
		if k == len(needle) {
			return i
		}
	}
	return -1
}

// Fields scores all terms against a set of short fields (each term may
// match a different field); the sum of each term's best field score.
// pos maps a field index to its matched positions.
func Fields(fields []string, terms []Term) (score int, pos map[int][]int, ok bool) {
	pos = map[int][]int{}
	for _, t := range terms {
		best, bf := -1, -1
		var bp []int
		for f, text := range fields {
			if s, p, ok := Field(text, t); ok && s > best {
				best, bf, bp = s, f, p
			}
		}
		if bf < 0 {
			return 0, nil, false
		}
		score += best
		pos[bf] = append(pos[bf], bp...)
	}
	return score, pos, true
}

// Line matches every term within one line of long text: each as a
// substring, or as a chain of word prefixes ("pay pod" in "payments-api
// pod"), spanning at most twice the term's length. pos are the matched
// rune positions; the score favours word starts and compact spans.
func Line(line string, terms []Term) (score int, pos []int, ok bool) {
	if len(terms) == 0 || !utf8.ValidString(line) {
		return 0, nil, false
	}
	hay := []rune(line)
	for _, t := range terms {
		if len(t.Text) == 0 {
			continue
		}
		s, p, ok := lineTerm(hay, t)
		if !ok {
			return 0, nil, false
		}
		score += s
		pos = append(pos, p...)
	}
	return score, pos, true
}

func lineTerm(hay []rune, t Term) (int, []int, bool) {
	if i := index(hay, t.Text, t.Fold, 0); i >= 0 {
		prev := cWhite
		if i > 0 {
			prev = classOf(hay[i-1])
		}
		pos := make([]int, len(t.Text))
		for k := range pos {
			pos[k] = i + k
		}
		return (scoreMatch+bonusConsecutive)*len(t.Text) + bonus(prev, classOf(hay[i]))*bonusFirstCharMul, pos, true
	}
	if t.Exact {
		return 0, nil, false
	}
	// A chain of word prefixes: each matched run starts at a word start.
	limit := 2 * len(t.Text)
	for start := 0; start < len(hay); start++ {
		if !wordStart(hay, start) || fold(hay[start], t.Fold) != t.Text[0] {
			continue
		}
		var pos []int
		i, k := start, 0
		for k < len(t.Text) && i < len(hay) && i-start < limit {
			if fold(hay[i], t.Fold) == t.Text[k] && (len(pos) == 0 || pos[len(pos)-1] == i-1 || wordStart(hay, i)) {
				pos = append(pos, i)
				k++
			} else if len(pos) > 0 && pos[len(pos)-1] == i-1 {
				// the run ended: the next must start a word
			}
			i++
		}
		if k == len(t.Text) {
			return scoreMatch*len(t.Text) + bonusBoundary*2 - (pos[len(pos)-1] - start), pos, true
		}
	}
	return 0, nil, false
}

func wordStart(hay []rune, i int) bool {
	if i == 0 {
		return true
	}
	p, c := classOf(hay[i-1]), classOf(hay[i])
	return bonus(p, c) > 0
}

// Snippet is width cells of line around the first matched position, with
// "…" where it was cut, and the positions shifted to match.
func Snippet(line string, pos []int, width int) (string, []int) {
	r := []rune(line)
	if width <= 0 {
		return "", nil
	}
	if len(r) <= width {
		return line, pos
	}
	first := 0
	if len(pos) > 0 {
		first = pos[0]
	}
	start := max(0, first-width/3)
	if start+width > len(r) {
		start = len(r) - width
	}
	end := start + width
	out := r[start:end]
	shift := start
	var s []rune
	if start > 0 {
		s = append([]rune{'…'}, out[1:]...)
	} else {
		s = append([]rune{}, out...)
	}
	if end < len(r) {
		s[len(s)-1] = '…'
	}
	var np []int
	for _, p := range pos {
		if q := p - shift; q > 0 && q < len(s)-1 || (q == 0 && start == 0) || (q == len(s)-1 && end == len(r)) {
			np = append(np, q)
		}
	}
	return string(s), np
}

// MaskBlobs hides long base64 or hex runs (32+ characters) in a snippet:
// the redaction rules cover command lines, not every token in output.
func MaskBlobs(s string) string {
	r := []rune(s)
	var b strings.Builder
	for i := 0; i < len(r); {
		j := i
		for j < len(r) && blobRune(r[j]) {
			j++
		}
		if j-i >= 32 {
			b.WriteString(string(r[i:min(i+4, j)]) + "***")
			i = j
			continue
		}
		if j > i {
			b.WriteString(string(r[i:j]))
			i = j
			continue
		}
		b.WriteRune(r[i])
		i++
	}
	return b.String()
}

func blobRune(c rune) bool {
	return c < 128 && (unicode.IsLetter(c) || unicode.IsDigit(c) || c == '+' || c == '/' || c == '=' || c == '_' || c == '-')
}
