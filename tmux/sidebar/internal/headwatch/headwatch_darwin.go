package headwatch

import (
	"sync"

	"golang.org/x/sys/unix"
)

// Watcher signals on C when a watched HEAD file changes. git replaces HEAD
// by renaming HEAD.lock over it, so the old file's vnode sees a delete: the
// watch is reopened on the path after every event.
type Watcher struct {
	C     chan struct{}
	kq    int
	mu    sync.Mutex
	fds   map[string]int // path -> fd (-1: not there now)
	paths map[int]string // fd -> path
}

// New starts a kqueue watcher with nothing watched.
func New() (*Watcher, error) {
	kq, err := unix.Kqueue()
	if err != nil {
		return nil, err
	}
	unix.CloseOnExec(kq)
	w := &Watcher{C: make(chan struct{}, 1), kq: kq, fds: map[string]int{}, paths: map[int]string{}}
	go w.loop()
	return w, nil
}

// Set makes the watched set exactly paths.
func (w *Watcher) Set(paths []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	// A path that was not there (fd -1) counts as absent, so each Set
	// tries to open it again.
	have := make(map[string]bool, len(w.fds))
	for p, fd := range w.fds {
		if fd < 0 {
			delete(w.fds, p)
			continue
		}
		have[p] = true
	}
	add, remove := Diff(have, paths)
	for _, p := range remove {
		w.closeLocked(p)
		delete(w.fds, p)
	}
	for _, p := range add {
		w.openLocked(p)
	}
}

func (w *Watcher) openLocked(p string) {
	fd, err := unix.Open(p, unix.O_EVTONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		w.fds[p] = -1
		return
	}
	ev := unix.Kevent_t{}
	unix.SetKevent(&ev, fd, unix.EVFILT_VNODE, unix.EV_ADD|unix.EV_CLEAR)
	ev.Fflags = unix.NOTE_WRITE | unix.NOTE_EXTEND | unix.NOTE_DELETE | unix.NOTE_RENAME | unix.NOTE_ATTRIB
	if _, err := unix.Kevent(w.kq, []unix.Kevent_t{ev}, nil, nil); err != nil {
		unix.Close(fd)
		w.fds[p] = -1
		return
	}
	w.fds[p], w.paths[fd] = fd, p
}

func (w *Watcher) closeLocked(p string) {
	if fd, ok := w.fds[p]; ok && fd >= 0 {
		unix.Close(fd) // closing drops its kevents
		delete(w.paths, fd)
	}
}

func (w *Watcher) loop() {
	buf := make([]unix.Kevent_t, 16)
	for {
		n, err := unix.Kevent(w.kq, nil, buf, nil)
		if err != nil {
			if err == unix.EINTR {
				continue
			}
			return
		}
		w.mu.Lock()
		for _, ev := range buf[:n] {
			p, ok := w.paths[int(ev.Ident)]
			if !ok {
				continue
			}
			// Follow the path to the new file.
			w.closeLocked(p)
			w.openLocked(p)
		}
		w.mu.Unlock()
		signal(w.C)
	}
}
