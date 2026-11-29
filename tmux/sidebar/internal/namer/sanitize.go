package namer

import (
	"encoding/json"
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

// Limits for the search description and keywords.
const (
	MaxDesc     = 80
	MaxKeywords = 8
	maxKwLen    = 120
)

// ParseReply reads a model reply: {"title","desc","keywords"} JSON, or
// plain text, which is the title (a model that ignored the format). Each
// field is checked: desc one line of at most MaxDesc characters, keywords
// at most MaxKeywords words of [a-z0-9-].
func ParseReply(raw string) (title, desc, keywords string) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "```json"), "```")
	s = strings.TrimSpace(strings.TrimSuffix(s, "```"))
	var r struct {
		Title    string `json:"title"`
		Desc     string `json:"desc"`
		Keywords any    `json:"keywords"`
	}
	if !strings.HasPrefix(s, "{") || json.Unmarshal([]byte(s), &r) != nil || r.Title == "" {
		return raw, "", ""
	}
	return r.Title, CleanDesc(r.Desc), CleanKeywords(r.Keywords)
}

// CleanDesc is a description as stored: redacted, one line, no control
// characters, at most MaxDesc characters.
func CleanDesc(s string) string {
	s = strings.Join(strings.Fields(Redact(s)), " ")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > MaxDesc {
		s = strings.TrimSpace(string(r[:MaxDesc-1])) + "…"
	}
	return s
}

// CleanKeywords is the keyword list as stored: lowercase words of
// [a-z0-9-], at most MaxKeywords, space separated, at most maxKwLen.
func CleanKeywords(v any) string {
	var words []string
	switch k := v.(type) {
	case string:
		words = strings.FieldsFunc(k, func(r rune) bool { return r == ' ' || r == ',' })
	case []any:
		for _, w := range k {
			if s, ok := w.(string); ok {
				words = append(words, strings.Fields(s)...)
			}
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, w := range words {
		w = strings.ToLower(strings.Trim(w, " .,;:"))
		ok := w != ""
		for _, r := range w {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				ok = false
			}
		}
		if !ok || seen[w] || len(out) >= MaxKeywords || len(strings.Join(append(out, w), " ")) > maxKwLen {
			continue
		}
		seen[w] = true
		out = append(out, w)
	}
	return strings.Join(out, " ")
}

// LocalKeywords are the fallback's keywords: the commands' first words
// and the folders.
func LocalKeywords(in Input) string {
	var words []any
	for _, c := range in.Commands {
		if f := strings.Fields(c); len(f) > 0 {
			words = append(words, f[0])
		}
	}
	for _, f := range in.Folders {
		words = append(words, f)
	}
	return CleanKeywords(words)
}
