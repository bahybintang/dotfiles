package claude

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

// Watcher signals on C when the session registry changes or a watched
// Claude process exits. Events are coalesced: one pending signal at most.
type Watcher struct {
	C     chan struct{}
	dir   string
	kq    int
	dirFd int
	files map[string]int // path -> fd
	mu    sync.Mutex
	pids  map[int]bool
	// failed holds pids whose registration failed, so each causes at most
	// one extra reload.
	failed map[int]bool
}

// Watch starts watching dir with kqueue: the directory itself (entries
// added/removed/renamed), each *.json file (rewritten in place), and each
// Claude pid (exit without removing its file).
func Watch(dir string) (*Watcher, error) {
	kq, err := unix.Kqueue()
	if err != nil {
		return nil, err
	}
	unix.CloseOnExec(kq)
	w := &Watcher{C: make(chan struct{}, 1), dir: dir, kq: kq, dirFd: -1, files: map[string]int{}, pids: map[int]bool{}, failed: map[int]bool{}}
	w.sync()
	go w.loop()
	return w, nil
}

func (w *Watcher) addVnode(fd int) {
	ev := unix.Kevent_t{}
	unix.SetKevent(&ev, fd, unix.EVFILT_VNODE, unix.EV_ADD|unix.EV_CLEAR)
	ev.Fflags = unix.NOTE_WRITE | unix.NOTE_EXTEND | unix.NOTE_DELETE | unix.NOTE_RENAME | unix.NOTE_ATTRIB
	unix.Kevent(w.kq, []unix.Kevent_t{ev}, nil, nil)
}

func (w *Watcher) open(path string) int {
	fd, err := unix.Open(path, unix.O_EVTONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1
	}
	w.addVnode(fd)
	return fd
}

// sync re-registers the directory and file watches to match the directory.
func (w *Watcher) sync() {
	if w.dirFd < 0 {
		w.dirFd = w.open(w.dir) // may not exist yet; retried on next sync
	}
	seen := map[string]bool{}
	ents, _ := os.ReadDir(w.dir)
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		p := filepath.Join(w.dir, e.Name())
		seen[p] = true
		if _, ok := w.files[p]; !ok {
			if fd := w.open(p); fd >= 0 {
				w.files[p] = fd
			}
		}
	}
	for p, fd := range w.files {
		if !seen[p] {
			unix.Close(fd) // closing drops its kevents
			delete(w.files, p)
		}
	}
}

// WatchPids registers process-exit notifications for pids not yet watched.
// A pid whose registration fails (ESRCH: it already exited) is not kept as
// watched, so a later call can try again and the exit is not waited on
// forever.
func (w *Watcher) WatchPids(pids []int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var evs []unix.Kevent_t
	for _, pid := range pids {
		if w.pids[pid] || pid <= 0 {
			continue
		}
		w.pids[pid] = true
		ev := unix.Kevent_t{}
		// EV_RECEIPT returns one result per change instead of stopping at
		// the first error, and never dequeues a pending event.
		unix.SetKevent(&ev, pid, unix.EVFILT_PROC, unix.EV_ADD|unix.EV_ONESHOT|unix.EV_RECEIPT)
		ev.Fflags = unix.NOTE_EXIT
		evs = append(evs, ev)
	}
	if len(evs) == 0 {
		return
	}
	res := make([]unix.Kevent_t, len(evs))
	n, err := unix.Kevent(w.kq, evs, res, &unix.Timespec{})
	if err != nil {
		for _, ev := range evs {
			delete(w.pids, int(ev.Ident))
		}
		return
	}
	fresh := false
	for _, r := range res[:n] {
		if r.Flags&unix.EV_ERROR != 0 && r.Data != 0 {
			pid := int(r.Ident)
			delete(w.pids, pid)
			if !w.failed[pid] {
				w.failed[pid] = true
				fresh = true
			}
		}
	}
	if fresh {
		// A Claude that exited before it could be watched: reload now.
		// Once per pid, so a pid that keeps failing (a zombie still
		// passes kill -0) cannot spin the reload loop.
		select {
		case w.C <- struct{}{}:
		default:
		}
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
		resync := false
		for i := 0; i < n; i++ {
			ev := buf[i]
			switch ev.Filter {
			case unix.EVFILT_PROC:
				w.mu.Lock()
				delete(w.pids, int(ev.Ident))
				w.mu.Unlock()
			case unix.EVFILT_VNODE:
				if ev.Fflags&(unix.NOTE_DELETE|unix.NOTE_RENAME) != 0 || int(ev.Ident) == w.dirFd {
					resync = true
				}
				if int(ev.Ident) == w.dirFd && ev.Fflags&(unix.NOTE_DELETE|unix.NOTE_RENAME) != 0 {
					unix.Close(w.dirFd)
					w.dirFd = -1
				}
			}
		}
		if resync {
			// Drop file watches whose file was replaced so sync reopens them.
			for p, fd := range w.files {
				var st unix.Stat_t
				var fst unix.Stat_t
				if unix.Stat(p, &st) != nil || unix.Fstat(fd, &fst) != nil || st.Ino != fst.Ino {
					unix.Close(fd)
					delete(w.files, p)
				}
			}
			w.sync()
		}
		select {
		case w.C <- struct{}{}:
		default:
		}
	}
}
