package claude

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestWatchPidsUnmarksFailedRegistration(t *testing.T) {
	w, err := Watch(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command("true")
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	dead := c.Process.Pid
	select { // drain the initial signal, if any
	case <-w.C:
	default:
	}
	w.WatchPids([]int{dead, os.Getpid()})
	w.mu.Lock()
	gotDead, gotSelf := w.pids[dead], w.pids[os.Getpid()]
	w.mu.Unlock()
	if gotDead || !gotSelf {
		t.Errorf("watched: dead=%v self=%v", gotDead, gotSelf)
	}
	select {
	case <-w.C:
	case <-time.After(time.Second):
		t.Error("no reload signal for a pid that could not be watched")
	}
	// A second failure of the same pid does not signal again.
	w.WatchPids([]int{dead})
	select {
	case <-w.C:
		t.Error("signalled twice for the same pid")
	case <-time.After(100 * time.Millisecond):
	}
}
