// Package ipc carries one-line messages ("refresh @3", "pin") to running
// sidebars over unixgram sockets, so a poke costs one sendto and no tmux
// round trip. Raw syscalls rather than package net keep the binary ~1 MB
// smaller.
package ipc

import (
	"errors"
	"hash/fnv"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Dir is the per-user socket directory.
func Dir() string {
	return filepath.Join(os.TempDir(), "tmux-sidebar-"+strconv.Itoa(os.Getuid()))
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

// Send delivers msg to one socket. A socket nobody listens on is removed.
func Send(path, msg string) error {
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_DGRAM, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	err = unix.Sendto(fd, []byte(msg), 0, &unix.SockaddrUnix{Name: path})
	if errors.Is(err, unix.ECONNREFUSED) {
		os.Remove(path)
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
	paths, _ := filepath.Glob(filepath.Join(Dir(), pat))
	n := 0
	for _, p := range paths {
		if Send(p, msg) == nil {
			n++
		}
	}
	return n
}
