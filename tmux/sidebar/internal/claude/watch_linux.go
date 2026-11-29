package claude

import (
	"os"

	"golang.org/x/sys/unix"
)

// Watcher signals on C when the session registry changes. Events are
// coalesced: one pending signal at most.
type Watcher struct {
	C  chan struct{}
	fd int
}

// Watch starts an inotify watch on dir. Linux has no cheap per-pid exit
// notification here, so a Claude that dies without removing its file is
// noticed on the sidebar's once-a-minute tick.
func Watch(dir string) (*Watcher, error) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC)
	if err != nil {
		return nil, err
	}
	os.MkdirAll(dir, 0o755)
	mask := uint32(unix.IN_CREATE | unix.IN_DELETE | unix.IN_MOVED_TO | unix.IN_MOVED_FROM | unix.IN_CLOSE_WRITE | unix.IN_MODIFY)
	if _, err := unix.InotifyAddWatch(fd, dir, mask); err != nil {
		unix.Close(fd)
		return nil, err
	}
	w := &Watcher{C: make(chan struct{}, 1), fd: fd}
	go w.loop()
	return w, nil
}

// WatchPids is a no-op on Linux.
func (w *Watcher) WatchPids([]int) {}

func (w *Watcher) loop() {
	buf := make([]byte, 4096)
	for {
		n, err := unix.Read(w.fd, buf)
		if err != nil {
			if err == unix.EINTR {
				continue
			}
			return
		}
		if n > 0 {
			select {
			case w.C <- struct{}{}:
			default:
			}
		}
	}
}
