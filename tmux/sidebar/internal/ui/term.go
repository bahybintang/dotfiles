package ui

import (
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Term owns the pane's terminal: raw mode, alternate screen, all-motion
// SGR mouse reporting, and a line-diffing writer.
type Term struct {
	in, out *os.File
	saved   *unix.Termios
	prev    []string
}

const (
	// ?2031h: report colour scheme changes (DSR 997), to ask for the
	// background again (QueryBg).
	setup   = "\x1b[?1049h\x1b[?25l\x1b[?7l\x1b[?1003h\x1b[?1006h\x1b[?1004h\x1b[?2031h\x1b[2J"
	restore = "\x1b[?2031l\x1b[?1004l\x1b[?1006l\x1b[?1003l\x1b[?7h\x1b[?25h\x1b[?1049l"
)

// QueryBg asks the terminal for its default background (OSC 11); the
// reply arrives as an Input with Bg set. tmux answers with the colour its
// client's terminal reported.
func (t *Term) QueryBg() { t.out.WriteString("\x1b]11;?\x1b\\") }

// Open puts stdin/stdout into sidebar mode.
func Open() (*Term, error) {
	t := &Term{in: os.Stdin, out: os.Stdout}
	fd := int(t.in.Fd())
	st, err := unix.IoctlGetTermios(fd, ioctlGetTermios)
	if err != nil {
		return nil, err
	}
	saved := *st
	t.saved = &saved
	raw := *st
	raw.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	raw.Oflag &^= unix.OPOST
	raw.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Cflag &^= unix.CSIZE | unix.PARENB
	raw.Cflag |= unix.CS8
	raw.Cc[unix.VMIN] = 1
	raw.Cc[unix.VTIME] = 0
	if err := unix.IoctlSetTermios(fd, ioctlSetTermios, &raw); err != nil {
		return nil, err
	}
	t.out.WriteString(setup)
	return t, nil
}

// Close restores the terminal.
func (t *Term) Close() {
	t.out.WriteString(restore)
	if t.saved != nil {
		unix.IoctlSetTermios(int(t.in.Fd()), ioctlSetTermios, t.saved)
	}
}

// Size returns the pane size.
func (t *Term) Size() (w, h int) {
	ws, err := unix.IoctlGetWinsize(int(t.out.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return 0, 0
	}
	return int(ws.Col), int(ws.Row)
}

// Read reads raw input.
func (t *Term) Read(b []byte) (int, error) { return t.in.Read(b) }

// Draw writes only the lines that changed since the last frame, inside a
// synchronized update so tmux paints the frame at once.
func (t *Term) Draw(lines []string) {
	var b strings.Builder
	if len(t.prev) != len(lines) {
		t.prev = make([]string, len(lines))
		b.WriteString("\x1b[0m\x1b[2J")
	}
	for i, l := range lines {
		if t.prev[i] == l {
			continue
		}
		b.WriteString("\x1b[" + strconv.Itoa(i+1) + ";1H")
		b.WriteString(l)
		t.prev[i] = l
	}
	if b.Len() == 0 {
		return
	}
	t.out.WriteString("\x1b[?2026h" + b.String() + "\x1b[?2026l")
}

// Invalidate forces the next Draw to repaint everything.
func (t *Term) Invalidate() { t.prev = nil }
