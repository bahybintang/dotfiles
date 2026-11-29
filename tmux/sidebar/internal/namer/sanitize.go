package namer

import (
	"strings"
	"unicode"
)

// MaxLen and the word bounds are the limits for a model-made name.
const (
	MaxLen   = 24
	MinWords = 2
	MaxWords = 4
)

// stopwords may not end a name.
var stopwords = map[string]bool{"and": true, "of": true, "to": true, "the": true, "in": true, "for": true, "with": true, "on": true, "a": true}

// Sanitize turns raw model output into a window name, or "" when it does
// not look like one: first line, lowercase, emoji, quotes and trailing
// punctuation stripped, 2-4 words, at most 24 characters, and only
// letters, digits and " -_./+·". Trailing words are dropped to fit.
func Sanitize(raw string) string {
	s := strings.TrimSpace(raw)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	s = strings.ToLower(s)
	for _, p := range []string{"name:", "label:", "window:"} {
		s = strings.TrimSpace(strings.TrimPrefix(s, p))
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case strings.ContainsRune("\"'`‘’“”«»", r):
			// quotes: dropped
		case r > 0xFFFF || unicode.Is(unicode.So, r) || unicode.Is(unicode.Sk, r) || r == 0xFE0F || r == 0x200D:
			// emoji and their modifiers: dropped
		case unicode.IsSpace(r):
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	s = strings.Trim(b.String(), " .,;:!?-_/")
	words := strings.Fields(s)
	if len(words) < MinWords || len(words) > MaxWords {
		return ""
	}
	// Haiku cannot count characters: drop trailing words to fit, as long
	// as two remain.
	for len(words) > MinWords && len([]rune(strings.Join(words, " "))) > MaxLen {
		words = words[:len(words)-1]
	}
	// Cutting can leave "payments api for"; a name that still ends on a
	// stopword at two words is discarded.
	for len(words) > 0 && stopwords[words[len(words)-1]] {
		words = words[:len(words)-1]
	}
	if len(words) < MinWords {
		return ""
	}
	s = strings.Join(words, " ")
	if len([]rune(s)) > MaxLen {
		return ""
	}
	for _, r := range s {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(" -_./+·", r)) {
			return ""
		}
	}
	return s
}
