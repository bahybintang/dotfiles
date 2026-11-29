package namer

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// redactTable is shared by the Go and the zsh implementation: both must
// produce want exactly.
var redactTable = []struct{ in, want string }{
	// kept from the first version
	{"export GITHUB_TOKEN=abc123def", "export GITHUB_TOKEN=***"},
	{"export MY_SECRET=hunter2", "export MY_SECRET=***"},
	{"AWS_SECRET_ACCESS_KEY=wJalrXUtnFEMI aws s3 ls", "AWS_SECRET_ACCESS_KEY=*** aws s3 ls"},
	{"DB_PASSWORD=pa55 ./run", "DB_PASSWORD=*** ./run"},
	{"mysql -uroot -psup3rs3cret db", "mysql -uroot -p*** db"},
	{"-psecret first", "-p*** first"},
	{"psql --password=letmein", "psql --password=***"},
	{"login --password letmein", "login --password ***"},
	{`curl -H "Authorization: token zzz999" https://x`, `curl -H "Authorization: ***" https://x`},
	{`curl -H 'Authorization: Basic dXNlcjpwYXNz'`, `curl -H 'Authorization: ***'`},
	{"http get x Bearer abc.def", "http get x Bearer ***"},
	{"aws configure set aws_access_key_id AKIAIOSFODNN7EXAMPLE", "aws configure set aws_access_key_id AKIA***"},
	{"OPENAI=sk-proj-abcdefghijklmnop", "OPENAI=sk-***"},
	{"git clone https://ghp_abcdefghijklmnopqrstuvwxyz0123@github.com/x", "git clone https://gh_***@github.com/x"},
	{"curl -d token=xoxb-1234-5678-abcdef slack", "curl -d token=*** slack"},
	{"slack xoxb-1234-5678-abcdef", "slack xox-***"},
	// flags, = or space, quoted values
	{"vault login --token s.abcdef", "vault login --token ***"},
	{"x --secret=abc --api-key 'a b c' y", "x --secret=*** --api-key *** y"},
	{"x --apikey=k1 --access-key k2 --auth u:p --pass p1", "x --apikey=*** --access-key *** --auth *** --pass ***"},
	{"git commit --author 'Jo <j@x>'", "git commit --author 'Jo <j@x>'"},
	{`export API_TOKEN="a b c" && run`, "export API_TOKEN=*** && run"},
	{`TOKEN='x y'z next`, "TOKEN=*** next"},
	// basic auth
	{"curl -u admin:hunter2 https://x", "curl -u admin:*** https://x"},
	{"curl --user admin:hunter2 x", "curl --user admin:*** x"},
	{"curl --user=admin:'a b' x", "curl --user=admin:*** x"},
	{"sort -u file.txt", "sort -u file.txt"},
	// headers
	{`curl -H 'X-Api-Key: abc123' https://x`, `curl -H 'X-Api-Key: ***' https://x`},
	{`curl -H "X-Auth-Token:abc" -H "Private-Key: k"`, `curl -H "X-Auth-Token:***" -H "Private-Key: ***"`},
	// aws configure, URL credentials
	{"aws configure set aws_secret_access_key wJalr/XUtn", "aws configure set aws_secret_access_key ***"},
	{"aws configure set aws_session_token 'abc def'", "aws configure set aws_session_token ***"},
	{"psql postgres://app:s3cr3t@db:5432/x", "psql postgres://app:***@db:5432/x"},
	{"git clone https://user@host/x", "git clone https://user@host/x"},
	// token formats
	{"export X=ASIAABCDEFGHIJKLMNOP", "export X=ASIA***"},
	{"gh auth login github_pat_11ABCDEFG0123456789_abcdefghij", "gh auth login github_pat_***"},
	{"x gho_abcdefghijklmnopqrstuv1234 ghs_abcdefghijklmnopqrstuv1234", "x gh_*** gh_***"},
	{"glab auth login glpat-abcdefghij0123456789", "glab auth login glpat-***"},
	{"jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.sig-nat_ure ok", "jwt eyJ*** ok"},
	{"echo task-runner-config disk-encryption-key", "echo task-runner-config disk-encryption-key"},
	// prose
	{"my password hunter2 is weak", "my password *** is weak"},
	{"passwd: s3cret", "passwd: ***"},
	{"the password = 'a b' here", "the password = *** here"},
	{"passwords are hard", "passwords are hard"},
	// quoting edge cases where RE2 and zsh matching could disagree
	{`TOKEN="abc"def ghi`, "TOKEN=*** ghi"},
	{`password "ab"cd ef`, "password *** ef"},
	{`TOKEN="unterminated value`, "TOKEN=*** value"},
	{"password =foo bar", "password =*** bar"},
	{"Authorization: Bearer x\nnext line", "Authorization: ***\nnext line"},
	{"curl -uadmin:pw x", "curl -uadmin:*** x"},
	{"a=1 SECRET_KEY=x -pz https://u:p@h sk-abcdefghijk", "a=1 SECRET_KEY=*** -p*** https://u:***@h sk-***"},
	// private keys drop the entry
	{"echo '-----BEGIN RSA PRIVATE KEY----- MIIE' > k", ""},
	{"-----BEGIN OPENSSH PRIVATE KEY-----", ""},
	{"-----BEGIN PRIVATE KEY-----", ""},
	// must not redact
	{"mkdir -p /tmp/x", "mkdir -p /tmp/x"},
	{"kubectl port-forward -p 8080", "kubectl port-forward -p 8080"},
	{"ls -la", "ls -la"},
	{"git push origin main", "git push origin main"},
	{"-----BEGIN CERTIFICATE-----", "-----BEGIN CERTIFICATE-----"},
}

func TestRedactTable(t *testing.T) {
	for _, c := range redactTable {
		if got := Redact(c.in); got != c.want {
			t.Errorf("Redact(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}

// TestRedactZshMatchesGo runs the table through _tsn_redact.
func TestRedactZshMatchesGo(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh not installed")
	}
	_, file, _, _ := runtime.Caller(0)
	src := filepath.Join(filepath.Dir(file), "../../../../zsh/.zsh_tmux_namer")
	if _, err := os.Stat(src); err != nil {
		t.Skip("zsh logger not found:", err)
	}
	dir := t.TempDir()
	var in strings.Builder
	for _, c := range redactTable {
		in.WriteString(c.in + "\x00")
	}
	inFile := filepath.Join(dir, "in")
	os.WriteFile(inFile, []byte(in.String()), 0o600)
	script := `source "$1" || exit 3
typeset -a xs; xs=("${(@0)$(<$2)}")
for i in {1..$3}; do _tsn_redact "$xs[i]"; print -rn -- "$REPLY"$'\0'; done`
	cmd := exec.Command(zsh, "-f", "-c", script, "zsh", src, inFile, strconv.Itoa(len(redactTable)))
	// The logger only loads inside tmux; it must not touch the real state dir.
	cmd.Env = append(os.Environ(), "TMUX=/nonexistent/sock,1,0", "TMUX_PANE=%0", "TMPDIR="+dir, "TMUX_SIDEBAR_BIN=/nonexistent")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("zsh: %v", err)
	}
	got := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	if len(got) != len(redactTable) {
		t.Fatalf("zsh returned %d results, want %d: %q", len(got), len(redactTable), got)
	}
	for i, c := range redactTable {
		if got[i] != c.want {
			t.Errorf("_tsn_redact(%q)\n got %q\nwant %q", c.in, got[i], c.want)
		}
	}
}
