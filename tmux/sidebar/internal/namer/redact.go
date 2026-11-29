package namer

import "regexp"

// redactions mask secret-looking content in command lines and prompts
// before they are stored or sent to a model. The zsh logger applies the
// same patterns before writing; this is the second line of defence.
var redactions = []struct {
	re   *regexp.Regexp
	repl string
}{
	// export GITHUB_TOKEN=..., AWS_SECRET_ACCESS_KEY=..., DB_PASSWORD=...
	{regexp.MustCompile(`(?i)([A-Za-z0-9_]*(?:token|secret|password|passwd|api_?key)[A-Za-z0-9_]*=)\S+`), "${1}***"},
	{regexp.MustCompile(`(?i)(--password[= ])\S+`), "${1}***"},
	// mysql -psecret (attached value only; "-p 8080" and "mkdir -p" stay)
	{regexp.MustCompile(`(^|\s)-p\S+`), "${1}-p***"},
	{regexp.MustCompile(`(?i)(authorization:\s*)[^"'\n]+`), "${1}***"},
	{regexp.MustCompile(`(?i)(bearer\s+)[^\s"']+`), "${1}***"},
	{regexp.MustCompile(`AKIA[0-9A-Z]{16}`), "AKIA***"},
	{regexp.MustCompile(`sk-[A-Za-z0-9_-]{8,}`), "sk-***"},
	{regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{20,}`), "gh_***"},
	{regexp.MustCompile(`xox[abposr]-[A-Za-z0-9-]+`), "xox-***"},
}

// Redact masks secrets in s.
func Redact(s string) string {
	for _, r := range redactions {
		s = r.re.ReplaceAllString(s, r.repl)
	}
	return s
}
