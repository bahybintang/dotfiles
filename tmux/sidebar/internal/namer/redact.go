package namer

import (
	"regexp"
	"strings"
)

// The redaction rules mask secret-looking content in command lines and
// prompts before they are stored or sent to a model. The zsh logger
// (zsh/.zsh_tmux_namer, _tsn_redact) applies the same rules, in the same
// order, before writing; TestRedactTable runs one table through both and
// requires identical output, so change the two together.
//
// Both sides work on " "+s, so a rule that needs a word start can ask for a
// preceding space instead of ^ (which zsh patterns cannot express mid-way).
// Each rule's match is unambiguous (one possible end for a given start), so
// RE2's leftmost-first and zsh's longest match agree.

// val is a secret value: a quoted string (which may hold spaces) plus any
// characters glued to it, or a run of non-space characters.
const val = `(?:"[^"]*"|'[^']*')[^[:space:]]*|[^[:space:]]+`

// pem marks a private key block: the whole entry is dropped.
var pem = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)

var redactions = []struct {
	re   *regexp.Regexp
	repl string
}{
	// JWT: header.payload.signature
	{regexp.MustCompile(`eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`), "eyJ***"},
	// Authorization: ..., X-Api-Key: v, any *-Token: / *-Key: header
	{regexp.MustCompile(`(?i)((?:authorization|[A-Za-z0-9-]*-(?:token|key))[[:space:]]*:[[:space:]]*)[^"'\n]+`), "${1}***"},
	{regexp.MustCompile(`(?i)(bearer[[:space:]]+)[^[:space:]"']+`), "${1}***"},
	// export GITHUB_TOKEN=..., AWS_SECRET_ACCESS_KEY=..., DB_PASSWORD="a b"
	{regexp.MustCompile(`(?i)([A-Za-z0-9_]*(?:token|secret|password|passwd|api_?key)[A-Za-z0-9_]*=)(?:` + val + `)`), "${1}***"},
	// --password=x, --token x, --api-key "x y", ...
	{regexp.MustCompile(`(?i)(--(?:password|token|secret|api-key|apikey|access-key|auth|pass)(?:=|[[:space:]]+))(?:` + val + `)`), "${1}***"},
	// curl -u user:pw, --user user:pw, --user=user:pw
	{regexp.MustCompile(`([[:space:]](?:-u|--user)(?:=|[[:space:]]+)?[^[:space:]:"']+:)(?:` + val + `)`), "${1}***"},
	// mysql -psecret (attached value only; "-p 8080" and "mkdir -p" stay)
	{regexp.MustCompile(`([[:space:]]-p)[^[:space:]]+`), "${1}***"},
	// aws configure set aws_secret_access_key v
	{regexp.MustCompile(`(?i)((?:aws_secret_access_key|aws_session_token)[[:space:]]+)(?:` + val + `)`), "${1}***"},
	// scheme://user:pw@host
	{regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://[^[:space:]/@:]+:)[^[:space:]/@]+@`), "${1}***@"},
	// prose: "password hunter2", "passwd: x"
	{regexp.MustCompile(`(?i)((?:password|passwd)(?:[[:space:]]*[:=][[:space:]]*|[[:space:]]+))(?:(?:"[^"]*"|'[^']*')[^[:space:]]*|[^[:space:]:=][^[:space:]]*)`), "${1}***"},
	{regexp.MustCompile(`(AKIA|ASIA)[0-9A-Z]{16}`), "${1}***"},
	{regexp.MustCompile(`([^A-Za-z0-9])sk-[A-Za-z0-9_-]{8,}`), "${1}sk-***"},
	{regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`), "github_pat_***"},
	{regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{20,}`), "gh_***"},
	{regexp.MustCompile(`glpat-[A-Za-z0-9_-]{8,}`), "glpat-***"},
	{regexp.MustCompile(`xox[abposr]-[A-Za-z0-9-]+`), "xox-***"},
}

// Redact masks secrets in s. It returns "" when s holds a private key: the
// entry is dropped, not masked.
func Redact(s string) string {
	if pem.MatchString(s) {
		return ""
	}
	s = " " + s
	for _, r := range redactions {
		s = r.re.ReplaceAllString(s, r.repl)
	}
	return strings.TrimPrefix(s, " ")
}
