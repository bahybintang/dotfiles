package tmux

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
// tmux replies with one %begin/%end block per command executed, not per
// line: a ";"-joined line of 20 commands gives 20 blocks, an if-shell gives
// one for itself plus one per inner command, and the first top-level error
// ends the line. So Run does not count replies: it follows each line with a
// sentinel line (display -p <token>) and takes every block up to the
// sentinel's. The client's queue runs in order, even across if-shell's
// shell wait, so the sentinel always comes last. (The %begin command number
// cannot be used to match: tmux numbers commands server-wide.)
//
// A reply that never comes (Run times out) kills the client: Done closes
// and the owner restarts.
type Control struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	mu      sync.Mutex
	resp    chan block
	Events  chan Event
	Done    chan struct{}
	timeout time.Duration
	// waiting is set while a Run reads replies; the reader then blocks to
	// hand each one over instead of dropping it.
	waiting  atomic.Bool
	stop     chan struct{}
	stopOnce sync.Once
	seq      int
}

// Dial attaches a control client to session (an id like "$0").
func Dial(session string) (*Control, error) {
	base, err := baseArgs()
	if err != nil {
		return nil, err
	}
	// new-layouts: #{window_layout} in tmux 3.8's JSON, which lists
	// floating panes (app/floatpos.go); older servers ignore the flag.
	args := append(base, "-C", "attach-session", "-t", session, "-f", "no-output,ignore-size,new-layouts")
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
		stop:    make(chan struct{}),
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
				if mine && !c.deliver(*cur) {
					return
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

// deliver hands a reply to Run. It never drops one a Run is waiting for
// (a line can produce any number of blocks), and never blocks when no Run
// is waiting: a stray reply is dropped, since the sentinel resyncs Run.
// It returns false once the client is being killed.
func (c *Control) deliver(b block) bool {
	if c.waiting.Load() {
		select {
		case c.resp <- b:
			return true
		case <-c.stop:
			return false
		}
	}
	select {
	case c.resp <- b:
	default:
	}
	return true
}

func (c *Control) kill() {
	c.stopOnce.Do(func() { close(c.stop) })
	if c.cmd != nil && c.cmd.Process != nil {
		c.cmd.Process.Kill()
	}
	if c.stdin != nil {
		c.stdin.Close()
	}
}

// Run sends commands as one line and returns the output of every reply
// block tmux sent for it, in order: one per command run (see Control for
// if-shell). tmux stops the line at the first failing command; the error is
// returned with the output so far. On a timeout the client is killed.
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
	// Replies left over from a timed-out line would be read as ours.
	for drained := false; !drained; {
		select {
		case <-c.resp:
		default:
			drained = true
		}
	}
	c.seq++
	token := "tmux-sidebar-sync-" + strconv.Itoa(c.seq)
	c.waiting.Store(true)
	defer c.waiting.Store(false)
	if _, err := io.WriteString(c.stdin, line+"\ndisplay -p "+token+"\n"); err != nil {
		return nil, err
	}
	out := make([][]string, 0, len(cmds))
	var firstErr error
	timeout := time.NewTimer(c.timeout)
	defer timeout.Stop()
	for {
		select {
		case b := <-c.resp:
			if !b.err && len(b.lines) == 1 && b.lines[0] == token {
				return out, firstErr
			}
			out = append(out, b.lines)
			if b.err && firstErr == nil {
				firstErr = fmt.Errorf("tmux: %s", strings.Join(b.lines, " "))
			}
		case <-c.Done:
			return out, errors.New("tmux: control client exited")
		case <-timeout.C:
			c.kill()
			return out, errors.New("tmux: control command timed out; control client killed")
		}
	}
}

// Close detaches the control client.
func (c *Control) Close() {
	c.stopOnce.Do(func() { close(c.stop) })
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
