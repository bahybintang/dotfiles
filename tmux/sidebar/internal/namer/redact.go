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
	// Authorization: ..., Cookie: ..., X-Api-Key: v, any *-Token: / *-Key: header
	{regexp.MustCompile(`(?i)((?:authorization|cookie|[A-Za-z0-9-]*-(?:token|key))[[:space:]]*:[[:space:]]*)[^"'\n]+`), "${1}***"},
	{regexp.MustCompile(`(?i)(bearer[[:space:]]+)[^[:space:]"']+`), "${1}***"},
	// NAME=value where NAME holds token, secret, pass(word|wd), credential,
	// api_key or private_key, or ends in _key: GITHUB_TOKEN=..., STRIPE_KEY=...
	{regexp.MustCompile(`(?i)([A-Za-z0-9_]*(?:(?:token|secret|pass|credential|api_?key|private_?key)[A-Za-z0-9_]*|_key)=)(?:` + val + `)`), "${1}***"},
	// --password=x, --token x, --client-secret "x y", ...
	{regexp.MustCompile(`(?i)(--(?:password|token|secret|client-secret|private-key|api-key|apikey|access-key|auth|pass)(?:=|[[:space:]]+))(?:` + val + `)`), "${1}***"},
	// openssl -pass pass:pw, -passin pass:pw, -passout pass:pw
	{regexp.MustCompile(`([[:space:]]-pass(?:in|out)?[[:space:]]+pass:)(?:` + val + `)`), "${1}***"},
	// curl -u user:pw, --user user:pw, --user=user:pw
	{regexp.MustCompile(`([[:space:]](?:-u|--user)(?:=|[[:space:]]+)?[^[:space:]:"']+:)(?:` + val + `)`), "${1}***"},
	// aws configure set aws_secret_access_key v
	{regexp.MustCompile(`(?i)((?:aws_secret_access_key|aws_session_token)[[:space:]]+)(?:` + val + `)`), "${1}***"},
	// scheme://user:pw@host; pw may hold "/" unless the part before it is all
	// digits (host:8080/path@x is a port and a path, not credentials)
	{regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://[^[:space:]/@:]+:)(?:[^[:space:]/@]+|[^[:space:]/@]*[^[:space:]/@0-9][^[:space:]/@]*/[^[:space:]@]*)@`), "${1}***@"},
	// prose: "passwd: x", "password = 'a b'"
	{regexp.MustCompile(`((?i:password|passwd)[[:space:]]*[:=][[:space:]]*)(?:(?:"[^"]*"|'[^']*')[^[:space:]]*|[^[:space:]:=][^[:space:]]*)`), "${1}***"},
	// prose: "password hunter2", but not "password reset": the word must
	// hold a digit or a non-letter
	{regexp.MustCompile(`((?i:password|passwd)[[:space:]]+)(?:(?:"[^"]*"|'[^']*')[^[:space:]]*|[^[:space:]:=A-Za-z][^[:space:]]*|[A-Za-z]+[^[:space:]A-Za-z][^[:space:]]*)`), "${1}***"},
	{regexp.MustCompile(`(AKIA|ASIA)[0-9A-Z]{16}`), "${1}***"},
	{regexp.MustCompile(`([^A-Za-z0-9])sk-[A-Za-z0-9_-]{8,}`), "${1}sk-***"},
	{regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`), "github_pat_***"},
	{regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{20,}`), "gh_***"},
	{regexp.MustCompile(`glpat-[A-Za-z0-9_-]{8,}`), "glpat-***"},
	{regexp.MustCompile(`xox[abposr]-[A-Za-z0-9-]+`), "xox-***"},
}

// cmdStart is where a command word starts: the start of the entry or after
// ; & | ( or a newline, then any sudo/env. A command runs to the next of those.
const (
	cmdStart = `(?:^|[;&|(\n])[[:space:]]*(?:(?:sudo|env)[[:space:]]+)*`
	cmdRest  = `[[:space:]][^;&|\n]*`
)

// cmdRedactions mask a short flag only inside a command where it takes a
// password: "-pX" is a password to mysql but not to ls, tar, docker or ssh.
// They run after the first cmdAfter rules of redactions.
var cmdRedactions = []struct{ cmd, flag *regexp.Regexp }{
	// mysql -psecret (attached only: "mysql -p db" prompts)
	{regexp.MustCompile(cmdStart + `(?:mysql|mariadb|mysqldump|mysqladmin)` + cmdRest),
		regexp.MustCompile(`([[:space:]]-p)(?:` + val + `)`)},
	// sshpass -p pw, sshpass -ppw
	{regexp.MustCompile(cmdStart + `sshpass` + cmdRest),
		regexp.MustCompile(`([[:space:]]-p(?:[[:space:]]+)?)(?:` + val + `)`)},
	// openssl enc -k pw (-K hexkey)
	{regexp.MustCompile(cmdStart + `openssl` + cmdRest),
		regexp.MustCompile(`([[:space:]]-[kK][[:space:]]+)(?:` + val + `)`)},
}

// cmdAfter is how many redactions run before cmdRedactions (through -u).
const cmdAfter = 7

// Redact masks secrets in s. It returns "" when s holds a private key: the
// entry is dropped, not masked.
func Redact(s string) string {
	if pem.MatchString(s) {
		return ""
	}
	s = " " + s
	for i, r := range redactions {
		if i == cmdAfter {
			for _, c := range cmdRedactions {
				s = c.cmd.ReplaceAllStringFunc(s, func(m string) string {
					return c.flag.ReplaceAllString(m, "${1}***")
				})
			}
		}
		s = r.re.ReplaceAllString(s, r.repl)
	}
	return strings.TrimPrefix(s, " ")
}
