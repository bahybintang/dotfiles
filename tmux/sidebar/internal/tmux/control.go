package tmux

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Event is one control-mode notification, e.g. Name "session-window-changed",
// Args ["$0", "@3"].
type Event struct {
	Name string
	Args []string
}

type block struct {
	lines []string
	err   bool
}

// Control is a control-mode client (tmux -C). It gives the sidebar tmux
// notifications without hooks, and runs commands without a fork each.
// It attaches with ignore-size,no-output so it never sizes windows; other
// code that counts clients must skip client_control_mode=1.
//
// Replies are matched to commands by order. A reply that never comes (Run
// times out) would shift every later reply onto the wrong command, so a
// timeout kills the client instead: Done closes and the owner restarts.
// (The %begin command number cannot be used to match: tmux numbers
// commands server-wide, so the client does not know it in advance.)
type Control struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	mu      sync.Mutex
	resp    chan block
	Events  chan Event
	Done    chan struct{}
	timeout time.Duration
}

// Dial attaches a control client to session (an id like "$0").
func Dial(session string) (*Control, error) {
	base, err := baseArgs()
	if err != nil {
		return nil, err
	}
	args := append(base, "-C", "attach-session", "-t", session, "-f", "no-output,ignore-size")
	cmd := exec.Command(Bin, args...)
	cmd.Env = envWithoutTMUX()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := newControl(stdin, stdout)
	c.cmd = cmd
	return c, nil
}

func newControl(stdin io.WriteCloser, stdout io.Reader) *Control {
	c := &Control{
		stdin:   stdin,
		resp:    make(chan block, 16),
		Events:  make(chan Event, 512),
		Done:    make(chan struct{}),
		timeout: 3 * time.Second,
	}
	go c.read(stdout)
	return c
}

func (c *Control) read(r io.Reader) {
	defer close(c.Done)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var cur *block
	var mine bool
	for sc.Scan() {
		line := sc.Text()
		if cur != nil {
			if strings.HasPrefix(line, "%end ") || strings.HasPrefix(line, "%error ") {
				cur.err = strings.HasPrefix(line, "%error ")
				if mine {
					select {
					case c.resp <- *cur:
					default:
						// Nobody is waiting for this many replies: the
						// stream no longer lines up with our commands.
						c.kill()
						return
					}
				}
				cur = nil
				continue
			}
			cur.lines = append(cur.lines, line)
			continue
		}
		if strings.HasPrefix(line, "%begin ") {
			f := strings.Fields(line)
			// Flag 1 marks output of a command this client sent; flag 0 is
			// the implicit attach.
			mine = len(f) >= 4 && f[3] == "1"
			cur = &block{}
			continue
		}
		if strings.HasPrefix(line, "%") {
			f := strings.Fields(line[1:])
			if len(f) == 0 {
				continue
			}
			ev := Event{Name: f[0], Args: f[1:]}
			if ev.Name == "exit" {
				return
			}
			select {
			case c.Events <- ev:
			default: // listener is behind; it reloads everything anyway
			}
		}
	}
}

func (c *Control) kill() {
	if c.cmd != nil && c.cmd.Process != nil {
		c.cmd.Process.Kill()
	}
	if c.stdin != nil {
		c.stdin.Close()
	}
}

// Run sends commands as one line and returns each command's output lines.
// On a timeout the control client is killed (see Control).
func (c *Control) Run(cmds ...string) ([][]string, error) {
	if len(cmds) == 0 {
		return nil, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.Done:
		return nil, errors.New("tmux: control client exited")
	default:
	}
	line := strings.Join(cmds, " ; ")
	if strings.ContainsAny(line, "\n\r") {
		return nil, errors.New("tmux: newline in command")
	}
	// Replies left over from an earlier failed line would be read as ours.
	for drained := false; !drained; {
		select {
		case <-c.resp:
		default:
			drained = true
		}
	}
	if _, err := io.WriteString(c.stdin, line+"\n"); err != nil {
		return nil, err
	}
	out := make([][]string, 0, len(cmds))
	var firstErr error
	timeout := time.NewTimer(c.timeout)
	defer timeout.Stop()
	for range cmds {
		select {
		case b := <-c.resp:
			out = append(out, b.lines)
			if b.err && firstErr == nil {
				firstErr = fmt.Errorf("tmux: %s", strings.Join(b.lines, " "))
			}
			if b.err {
				// tmux stops the line at the first failing command.
				return out, firstErr
			}
		case <-c.Done:
			return out, errors.New("tmux: control client exited")
		case <-timeout.C:
			c.kill()
			return out, errors.New("tmux: control command timed out; control client killed")
		}
	}
	return out, firstErr
}

// Close detaches the control client.
func (c *Control) Close() {
	c.stdin.Close()
	if c.cmd == nil {
		return
	}
	done := make(chan struct{})
	go func() { c.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		c.cmd.Process.Kill()
		<-done
	}
}
