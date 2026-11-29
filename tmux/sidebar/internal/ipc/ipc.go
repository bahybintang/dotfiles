// Package ipc carries one-line messages ("refresh @3", "pin") to running
// sidebars over unixgram sockets, so a poke costs one sendto and no tmux
// round trip. Raw syscalls rather than package net keep the binary ~1 MB
// smaller.
package ipc

import (
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Dir is the per-user socket directory. Use EnsureDir before trusting it.
func Dir() string {
	return filepath.Join(os.TempDir(), "tmux-sidebar-"+strconv.Itoa(os.Getuid()))
}

// EnsureDir creates Dir if needed and checks it can be trusted: a real
// directory (not a symlink), owned by this user, mode 0700. Under a shared
// /tmp another user could otherwise pre-create it and read the log or
// plant sockets.
func EnsureDir() (string, error) {
	d := Dir()
	if err := os.MkdirAll(d, 0o700); err != nil {
		return "", err
	}
	return d, CheckDir(d)
}

// CheckDir reports why d is not a private directory of this user.
func CheckDir(d string) error {
	var st unix.Stat_t
	if err := unix.Lstat(d, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return fmt.Errorf("ipc: %s is not a directory (symlink?)", d)
	}
	if int(st.Uid) != os.Getuid() {
		return fmt.Errorf("ipc: %s is owned by uid %d, not %d", d, st.Uid, os.Getuid())
	}
	if st.Mode&0o777 != 0o700 {
		return fmt.Errorf("ipc: %s has mode %o, want 700", d, st.Mode&0o777)
	}
	return nil
}

// OpenLog opens name in the trusted Dir for appending, refusing a symlink.
// A log past maxSize is first cut down to its last keep bytes.
func OpenLog(name string, maxSize, keep int64) (*os.File, error) {
	d, err := EnsureDir()
	if err != nil {
		return nil, err
	}
	p := filepath.Join(d, name)
	if maxSize > 0 {
		if f, err := os.OpenFile(p, os.O_RDWR|unix.O_NOFOLLOW, 0); err == nil {
			if st, err := f.Stat(); err == nil && st.Mode().IsRegular() && st.Size() > maxSize {
				truncateTail(f, st.Size(), keep)
			}
			f.Close()
		}
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf("ipc: %s is not a regular file", p)
	}
	return f, nil
}

// truncateTail keeps the last keep bytes of f, starting at a line.
func truncateTail(f *os.File, size, keep int64) {
	if keep > size {
		keep = size
	}
	buf := make([]byte, keep)
	if _, err := f.ReadAt(buf, size-keep); err != nil && err != io.EOF {
		return
	}
	if i := indexByte(buf, '\n'); i >= 0 && i+1 < len(buf) {
		buf = buf[i+1:]
	}
	if _, err := f.WriteAt(buf, 0); err != nil {
		return
	}
	f.Truncate(int64(len(buf)))
}

func indexByte(b []byte, c byte) int {
	for i, x := range b {
		if x == c {
			return i
		}
	}
	return -1
}

// ServerKey names a tmux server by its socket path.
func ServerKey(socket string) string {
	h := fnv.New32a()
	h.Write([]byte(socket))
	return strconv.FormatUint(uint64(h.Sum32()), 16)
}

// Path is the socket of the sidebar for session ("$0") on a server.
func Path(serverKey, session string) string {
	return filepath.Join(Dir(), serverKey+"-"+strings.TrimPrefix(session, "$")+".sock")
}

// Conn is a bound datagram socket.
type Conn struct{ fd int }

// Listen opens the socket for a session's sidebar.
func Listen(path string) (*Conn, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := CheckDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	os.Remove(path)
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_DGRAM, 0)
	if err != nil {
		return nil, err
	}
	unix.CloseOnExec(fd)
	if err := unix.Bind(fd, &unix.SockaddrUnix{Name: path}); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return &Conn{fd: fd}, nil
}

// Read blocks for one message.
func (c *Conn) Read(b []byte) (int, error) {
	for {
		n, _, err := unix.Recvfrom(c.fd, b, 0)
		if err == unix.EINTR {
			continue
		}
		return n, err
	}
}

// Close closes the socket (a blocked Read returns an error).
func (c *Conn) Close() error {
	unix.Shutdown(c.fd, unix.SHUT_RDWR)
	return unix.Close(c.fd)
}

// ErrBusy means the receiver's queue is full and the message was dropped.
// Messages are pokes ("refresh"), so dropping one while the sidebar is
// behind loses nothing; blocking the sender (a tmux hook, a Claude hook)
// would.
var ErrBusy = errors.New("ipc: receiver busy, message dropped")

// Send delivers msg to one socket without ever blocking. A socket nobody
// listens on is removed.
func Send(path, msg string) error {
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_DGRAM, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err := unix.SetNonblock(fd, true); err != nil {
		return err
	}
	err = unix.Sendto(fd, []byte(msg), 0, &unix.SockaddrUnix{Name: path})
	switch {
	case errors.Is(err, unix.ECONNREFUSED):
		os.Remove(path)
	case errors.Is(err, unix.EAGAIN), errors.Is(err, unix.ENOBUFS):
		return ErrBusy
	}
	return err
}

// Broadcast sends msg to every sidebar of a server (serverKey "" = all
// servers) and returns how many received it.
func Broadcast(serverKey, msg string) int {
	pat := "*.sock"
	if serverKey != "" {
		pat = serverKey + "-*.sock"
	}
	if CheckDir(Dir()) != nil {
		return 0
	}
	paths, _ := filepath.Glob(filepath.Join(Dir(), pat))
	n := 0
	for _, p := range paths {
		if Send(p, msg) == nil {
			n++
		}
	}
	return n
}
