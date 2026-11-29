package headwatch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDiff(t *testing.T) {
	have := map[string]bool{"/a/.git/HEAD": true, "/b/.git/HEAD": true}
	add, rm := Diff(have, []string{"/c/.git/HEAD", "/a/.git/HEAD", "", "/c/.git/HEAD"})
	if strings.Join(add, ",") != "/c/.git/HEAD" || strings.Join(rm, ",") != "/b/.git/HEAD" {
		t.Errorf("add %v remove %v", add, rm)
	}
	add, rm = Diff(nil, nil)
	if add != nil || rm != nil {
		t.Errorf("empty: %v %v", add, rm)
	}
	add, rm = Diff(have, nil)
	if len(add) != 0 || strings.Join(rm, ",") != "/a/.git/HEAD,/b/.git/HEAD" {
		t.Errorf("drop all: %v %v", add, rm)
	}
}

// git switch writes HEAD.lock and renames it over HEAD; the watcher must
// report that, and keep reporting after the file was replaced.
func TestWatcherSeesRenameOverHead(t *testing.T) {
	dir := t.TempDir()
	head := filepath.Join(dir, "HEAD")
	os.WriteFile(head, []byte("ref: refs/heads/main\n"), 0o644)
	w, err := New()
	if err != nil {
		t.Skip(err)
	}
	w.Set([]string{head})
	swap := func(ref string) {
		lock := head + ".lock"
		os.WriteFile(lock, []byte("ref: refs/heads/"+ref+"\n"), 0o644)
		os.Rename(lock, head)
	}
	for _, ref := range []string{"feature", "main", "other"} {
		swap(ref)
		select {
		case <-w.C:
		case <-time.After(2 * time.Second):
			t.Fatalf("no event after switching to %s", ref)
		}
		time.Sleep(50 * time.Millisecond)
		for drained := false; !drained; {
			select {
			case <-w.C:
			default:
				drained = true
			}
		}
	}
	// Unwatched: no more events.
	w.Set(nil)
	swap("x")
	select {
	case <-w.C:
		t.Error("event after the watch was removed")
	case <-time.After(300 * time.Millisecond):
	}
}
