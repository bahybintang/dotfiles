package ipc

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// shortDir is a temp dir short enough for a unix socket path (104 bytes
// on macOS; t.TempDir is longer).
func shortDir(t *testing.T) string {
	d, err := os.MkdirTemp("/tmp", "ipc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

func TestEnsureDirTrust(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	d, err := EnsureDir()
	if err != nil {
		t.Fatalf("fresh dir: %v", err)
	}
	os.Chmod(d, 0o755)
	if _, err := EnsureDir(); err == nil {
		t.Error("mode 0755 accepted")
	}
	os.Remove(d)
	target := t.TempDir()
	os.Chmod(target, 0o700)
	if err := os.Symlink(target, d); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureDir(); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Errorf("symlinked dir: %v", err)
	}
	if _, err := Listen(Path("k", "$1")); err == nil {
		t.Error("Listen in a symlinked dir")
	}
	if _, err := OpenLog("x.log", 0, 0); err == nil {
		t.Error("OpenLog in a symlinked dir")
	}
}

func TestCheckDirOwner(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root owns everything")
	}
	// / is root's: a dir owned by someone else is refused.
	if err := CheckDir("/"); err == nil {
		t.Error("root-owned dir accepted")
	}
}

func TestOpenLogRefusesSymlinkAndCaps(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	d, err := EnsureDir()
	if err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(t.TempDir(), "victim")
	os.WriteFile(victim, []byte("keep"), 0o600)
	os.Symlink(victim, filepath.Join(d, "evil.log"))
	if f, err := OpenLog("evil.log", 0, 0); err == nil {
		f.Close()
		t.Error("followed a symlinked log")
	}

	var b strings.Builder
	for i := 0; b.Len() < 4000; i++ {
		b.WriteString(strings.Repeat("x", 30) + "\n")
	}
	b.WriteString("last line\n")
	os.WriteFile(filepath.Join(d, "big.log"), []byte(b.String()), 0o600)
	f, err := OpenLog("big.log", 1000, 500)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("appended\n")
	f.Close()
	got, _ := os.ReadFile(filepath.Join(d, "big.log"))
	if len(got) > 520 || !strings.HasSuffix(string(got), "last line\nappended\n") || !strings.HasPrefix(string(got), "xxx") {
		t.Errorf("capped log is %d bytes: %q...", len(got), got[:min(40, len(got))])
	}
}

// A receiver that never reads fills its queue; Send must then drop the
// message instead of blocking the hook or command that sent it.
func TestSendNeverBlocks(t *testing.T) {
	t.Setenv("TMPDIR", shortDir(t))
	p := Path("k", "$1")
	c, err := Listen(p)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	done := make(chan error, 1)
	go func() {
		var last error
		for i := 0; i < 10000; i++ {
			if last = Send(p, strings.Repeat("r", 512)); last != nil {
				break
			}
		}
		done <- last
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrBusy) {
			t.Errorf("full queue: %v, want ErrBusy", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Send blocked on a full receiver")
	}
	buf := make([]byte, 1024)
	if n, err := c.Read(buf); err != nil || n != 512 {
		t.Errorf("read %d %v", n, err)
	}
}

func TestSendRemovesDeadSocket(t *testing.T) {
	t.Setenv("TMPDIR", shortDir(t))
	p := Path("k", "$2")
	c, err := Listen(p)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if Send(p, "x") == nil {
		t.Error("send to closed socket succeeded")
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Error("dead socket kept")
	}
}
