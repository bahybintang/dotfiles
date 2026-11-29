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
	{"-psecret first", "-psecret first"}, // -p is a password only to mysql & co.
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
	{"a=1 SECRET_KEY=x -pz https://u:p@h sk-abcdefghijk", "a=1 SECRET_KEY=*** -pz https://u:***@h sk-***"},
	{"a=1 SECRET_KEY=x && mysql -pz https://u:p@h sk-abcdefghijk", "a=1 SECRET_KEY=*** && mysql -p*** https://u:***@h sk-***"},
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
	// NAME=value by name: *_KEY, PASS, CREDENTIAL, PRIVATE_KEY
	{"export X_KEY='a b' next", "export X_KEY=*** next"},
	{"STRIPE_KEY=sk_live_x ./run", "STRIPE_KEY=*** ./run"},
	{"PRIVATE_KEY=abc123 deploy", "PRIVATE_KEY=*** deploy"},
	{"export privatekey=abc", "export privatekey=***"},
	{"pass=hunter2 x", "pass=*** x"},
	{"export GCP_CREDENTIALS=/k.json", "export GCP_CREDENTIALS=***"},
	{"export Db_Passwd=x", "export Db_Passwd=***"},
	{"MONKEY=banana make", "MONKEY=banana make"},
	// long flags
	{"az login --client-secret abc", "az login --client-secret ***"},
	{"az login --client-secret=abc", "az login --client-secret=***"},
	{"x --private-key abc y", "x --private-key *** y"},
	{"x --private-key-file k.pem", "x --private-key-file k.pem"},
	// short password flags, only inside their command
	{"mysql -uroot -p'a b' db", "mysql -uroot -p*** db"},
	{"mysql -h h -p db", "mysql -h h -p db"},
	{"sudo mysqldump -psecret db > d.sql", "sudo mysqldump -p*** db > d.sql"},
	{"env mariadb -pabc", "env mariadb -p***"},
	{"cd x; mysqladmin -pabc status", "cd x; mysqladmin -p*** status"},
	{"echo mysql -pabc", "echo mysql -pabc"},
	{"sshpass -p hunter2 ssh h", "sshpass -p *** ssh h"},
	{"sshpass -phunter2 ssh h", "sshpass -p*** ssh h"},
	{"openssl enc -aes-256-cbc -k pw -in f", "openssl enc -aes-256-cbc -k *** -in f"},
	{"openssl enc -d -pass pass:pw -in f", "openssl enc -d -pass pass:*** -in f"},
	{"openssl pkcs12 -passin pass:'a b' -passout pass:c", "openssl pkcs12 -passin pass:*** -passout pass:***"},
	{"curl -k https://x", "curl -k https://x"},
	{"ls -plah", "ls -plah"},
	{"tar -pxf a.tar", "tar -pxf a.tar"},
	{"docker run -p8080:80 nginx", "docker run -p8080:80 nginx"},
	{"ssh -p2222 host", "ssh -p2222 host"},
	{"ls -p && mysql -pz", "ls -p && mysql -p***"},
	// cookies
	{"Cookie: session=abc123", "Cookie: ***"},
	{`curl -H "Cookie: session=abc; id=2" https://x`, `curl -H "Cookie: ***" https://x`},
	{`curl -H 'cookie:sid=x' https://x`, `curl -H 'cookie:***' https://x`},
	// URL credentials with "/" in the password
	{"psql postgres://u:p/ss@h/db", "psql postgres://u:***@h/db"},
	{"psql postgres://u:p/ss@h/a@b", "psql postgres://u:***@h/a@b"},
	{"curl http://host:8080/path@x", "curl http://host:8080/path@x"},
	{"curl https://u:p@h/a@b", "curl https://u:***@h/a@b"},
	// prose: only a word with a digit or a non-letter, or after : or =
	{"fix password reset flow", "fix password reset flow"},
	{"Password Reset page", "Password Reset page"},
	{"password: reset", "password: ***"},
	{"the passwd is s3cret!", "the passwd is s3cret!"},
	{"try password p@ss now", "try password *** now"},
	{"PASSWORD hunter2", "PASSWORD ***"},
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
