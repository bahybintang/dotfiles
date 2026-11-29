// Package notify tells the user that a window needs them: a toast in the
// tmux clients that are looking elsewhere, and a desktop banner through
// the terminal when no client has focus.
package notify

import (
	"strings"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/tmux"
	"golang.org/x/sys/unix"
)

// ClientFormat is the list-clients format ParseClients reads.
const ClientFormat = "#{client_name}\t#{client_control_mode}\t#{client_flags}\t#{window_id}\t#{client_tty}\t#{client_termname}"

// Client is an attached terminal client. Control-mode clients (the
// sidebar's own connection) are never returned.
type Client struct {
	Name   string
	Flags  string
	Window string // the window it is viewing
	TTY    string
	Term   string
}

// ParseClients reads list-clients output in ClientFormat.
func ParseClients(lines []string) []Client {
	var out []Client
	for _, l := range lines {
		f := strings.Split(l, "\t")
		if len(f) != 6 || f[1] == "1" {
			continue
		}
		out = append(out, Client{Name: f[0], Flags: f[2], Window: f[3], TTY: f[4], Term: f[5]})
	}
	return out
}

// Focused reports whether the client's terminal has focus.
func (c Client) Focused() bool {
	for _, f := range strings.Split(c.Flags, ",") {
		if f == "focused" {
			return true
		}
	}
	return false
}

// AnyFocused reports whether any client has terminal focus.
func AnyFocused(cs []Client) bool {
	for _, c := range cs {
		if c.Focused() {
			return true
		}
	}
	return false
}

// Watched reports whether a focused client is viewing win: the user sees
// it already, so no badge or toast is needed.
func Watched(cs []Client, win string) bool {
	for _, c := range cs {
		if c.Window == win && c.Focused() {
			return true
		}
	}
	return false
}

// ToastCmds are the display-message commands for the clients not viewing
// win.
func ToastCmds(cs []Client, win, msg string) []string {
	var out []string
	for _, c := range cs {
		if c.Window != win {
			out = append(out, "display-message -c "+tmux.Quote(c.Name)+" -d 3000 "+tmux.Quote(tmux.EscapeFormat(Clean(msg))))
		}
	}
	return out
}

// Clean removes control characters (an escape sequence in a window name
// or a Claude message must not reach the terminal) and bounds the length.
func Clean(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || (r >= 0x7f && r < 0xa0) {
			r = ' '
		}
		b.WriteRune(r)
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if r := []rune(out); len(r) > 200 {
		out = string(r[:200]) + "…"
	}
	return out
}

// OSC is the desktop-notification sequence for a terminal: OSC 777 for
// Ghostty (and others that speak it), OSC 9 otherwise. One, not both:
// Ghostty understands both and would show two banners.
func OSC(term, title, body string) []byte {
	title, body = Clean(title), Clean(body)
	if strings.Contains(term, "ghostty") || strings.Contains(term, "rxvt") || strings.Contains(term, "foot") {
		// ';' separates the fields of OSC 777.
		return []byte("\x1b]777;notify;" + strings.ReplaceAll(title, ";", ",") + ";" + body + "\x07")
	}
	return []byte("\x1b]9;" + title + ": " + body + "\x07")
}

// Banner writes the notification straight to each client's terminal (not
// through tmux: allow-passthrough is off). It does nothing while any
// client has focus. It returns how many terminals were written.
func Banner(cs []Client, title, body string) int {
	if AnyFocused(cs) {
		return 0
	}
	n := 0
	for _, c := range cs {
		if !strings.HasPrefix(c.TTY, "/dev/") {
			continue
		}
		fd, err := unix.Open(c.TTY, unix.O_WRONLY|unix.O_NOCTTY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			continue
		}
		if _, err := unix.Write(fd, OSC(c.Term, title, body)); err == nil {
			n++
		}
		unix.Close(fd)
	}
	return n
}
