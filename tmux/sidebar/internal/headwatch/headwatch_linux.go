package headwatch

import (
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Watcher signals on C when a watched file changes. inotify watches each
// file's directory and reports events on the file's name (git renames
// HEAD.lock over HEAD, which a watch on the file itself would lose).
type Watcher struct {
	C    chan struct{}
	fd   int
	mu   sync.Mutex
	set  map[string]bool // watched HEAD paths
	wds  map[string]int  // dir -> watch descriptor
	dirs map[int]string  // watch descriptor -> dir
	refs map[string]int  // dir -> number of HEAD paths in it
}

// New starts an inotify watcher with nothing watched.
func New() (*Watcher, error) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC)
	if err != nil {
		return nil, err
	}
	w := &Watcher{C: make(chan struct{}, 1), fd: fd, set: map[string]bool{}, wds: map[string]int{}, dirs: map[int]string{}, refs: map[string]int{}}
	go w.loop()
	return w, nil
}

// Set makes the watched set exactly paths.
func (w *Watcher) Set(paths []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	add, remove := Diff(w.set, paths)
	for _, p := range remove {
		delete(w.set, p)
		d := filepath.Dir(p)
		if w.refs[d]--; w.refs[d] <= 0 {
			delete(w.refs, d)
			if wd, ok := w.wds[d]; ok {
				unix.InotifyRmWatch(w.fd, uint32(wd))
				delete(w.wds, d)
				delete(w.dirs, wd)
			}
		}
	}
	for _, p := range add {
		d := filepath.Dir(p)
		if _, ok := w.wds[d]; !ok {
			wd, err := unix.InotifyAddWatch(w.fd, d, unix.IN_CREATE|unix.IN_MOVED_TO|unix.IN_CLOSE_WRITE|unix.IN_MODIFY)
			if err != nil {
				continue // not there now: the next Set tries again
			}
			w.wds[d], w.dirs[wd] = wd, d
		}
		w.set[p] = true
		w.refs[d]++
	}
}

func (w *Watcher) loop() {
	buf := make([]byte, 8192)
	for {
		n, err := unix.Read(w.fd, buf)
		if err != nil {
			if err == unix.EINTR {
				continue
			}
			return
		}
		hit := false
		for off := 0; off+unix.SizeofInotifyEvent <= n; {
			ev := (*unix.InotifyEvent)(unsafe.Pointer(&buf[off]))
			name := ""
			if ev.Len > 0 {
				b := buf[off+unix.SizeofInotifyEvent : off+unix.SizeofInotifyEvent+int(ev.Len)]
				for i, c := range b {
					if c == 0 {
						b = b[:i]
						break
					}
				}
				name = string(b)
			}
			w.mu.Lock()
			if d, ok := w.dirs[int(ev.Wd)]; ok && w.set[filepath.Join(d, name)] {
				hit = true
			}
			w.mu.Unlock()
			off += unix.SizeofInotifyEvent + int(ev.Len)
		}
		if hit {
			signal(w.C)
		}
	}
}
