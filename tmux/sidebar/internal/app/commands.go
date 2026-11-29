package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ipc"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/resurrect"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/tmux"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

func serverKey() string { return ipc.ServerKey(tmux.SocketPath()) }

// needServer reports whether the tmux server is known; when it is not, the
// command must exit without touching any server (never tmux's default).
func needServer() bool {
	if _, err := tmux.ResolveSocket(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return false
	}
	return true
}

// Hook indices [70]-[79] belong to this binary (tmux.conf uses 10/20/50).
// They restart the sidebar when its pane goes away with the user still
// attached (kill-window on the window holding it, a crash). The guard is
// format-only, so no process is spawned unless a sidebar is missing. These
// hooks run after the pane has left the pane list. (A delayed `run -C`
// fails instead: its target is the dead pane.)
func hooks(exe string) [][]string {
	missing := "#{S:#{?session_attached,#{?#{W:#{P:#{?#{==:#{@tmux_sidebar_role}," + RoleSidebar + "},1,}}},,x},}}"
	// run-shell expands formats, so a '#' in the path is doubled.
	inner := "run -b " + tmux.Quote(tmux.EscapeFormat(tmux.ShellQuote(exe)+" start"))
	cmd := "if -F " + tmux.Quote(missing) + " " + tmux.Quote(inner)
	var out [][]string
	for i, h := range []string{"pane-exited", "window-unlinked", "after-kill-pane"} {
		out = append(out, []string{"set-hook", "-g", fmt.Sprintf("%s[%d]", h, 70+i), cmd})
	}
	return out
}

func hookNames() []string {
	return []string{"pane-exited[70]", "window-unlinked[71]", "after-kill-pane[72]"}
}

func joinCmds(cmds [][]string) []string {
	var args []string
	for i, c := range cmds {
		if i > 0 {
			args = append(args, ";")
		}
		args = append(args, c...)
	}
	return args
}

func lockStart() func() {
	d, err := ipc.EnsureDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "tmux-sidebar:", err)
		return func() {}
	}
	f, err := os.OpenFile(filepath.Join(d, serverKey()+".lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return func() {}
	}
	syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
	return func() { syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }
}

// crashLoop records a sidebar launch and reports whether there have been
// too many in a short time (the binary keeps dying).
func crashLoop() bool {
	p := filepath.Join(ipc.Dir(), serverKey()+".starts")
	b, _ := os.ReadFile(p)
	now := time.Now().Unix()
	var keep []string
	for _, l := range strings.Fields(string(b)) {
		if t, err := strconv.ParseInt(l, 10, 64); err == nil && now-t < 30 {
			keep = append(keep, l)
		}
	}
	keep = append(keep, strconv.FormatInt(now, 10))
	os.WriteFile(p, []byte(strings.Join(keep, "\n")), 0o600)
	return len(keep) > 8
}

// Start is `tmux-sidebar start`: idempotent; ensures a sidebar in every
// session that has a terminal client attached.
func Start(args []string) int {
	if !needServer() {
		return 1
	}
	exe, err := os.Executable()
	if err != nil {
		return 1
	}
	unlock := lockStart()
	defer unlock()
	out, err := tmux.Run(joinCmds(append([][]string{
		{"list-clients", "-F", "C\t#{session_id}\t#{client_control_mode}"},
		{"list-panes", "-a", "-F", "P\t#{session_id}\t#{pane_id}\t#{@tmux_sidebar_role}\t#{pane_dead}"},
	}, hooks(exe)...))...)
	if err != nil {
		return 0 // no server or no clients yet
	}
	attached := map[string]bool{}
	have := map[string]bool{}
	var order []string
	for _, l := range tmux.Lines(out) {
		f := strings.Split(l, "\t")
		switch {
		case f[0] == "C" && len(f) == 3 && f[2] == "0":
			if !attached[f[1]] {
				order = append(order, f[1])
			}
			attached[f[1]] = true
		case f[0] == "P" && len(f) == 5 && f[3] == RoleSidebar && f[4] != "1":
			have[f[1]] = true
		}
	}
	for _, sid := range order {
		if have[sid] {
			continue
		}
		if crashLoop() {
			tmux.Run("set", "-g", "status", "on", ";", "display-message", "tmux-sidebar keeps exiting; status bar restored (see "+ipc.Dir()+"/sidebar.log)")
			return 1
		}
		cmd := tmux.ShellQuote(exe) + " ui " + tmux.ShellQuote(sid)
		id, err := tmux.Run("new-pane", "-d", "-B", "none", "-x", strconv.Itoa(ui.CollapsedWidth), "-y", "100%", "-X", "0", "-Y", "0",
			"-t", sid, "-P", "-F", "#{pane_id}", cmd)
		if err != nil {
			fmt.Fprintln(os.Stderr, "tmux-sidebar:", err)
			continue
		}
		id = strings.TrimSpace(id)
		tmux.Run("set", "-p", "-t", id, "@tmux_sidebar", "1", ";",
			"set", "-p", "-t", id, "@tmux_sidebar_role", RoleSidebar, ";",
			"select-pane", "-t", id, "-T", "tmux-sidebar")
	}
	return 0
}

// Stop is `tmux-sidebar stop`: removes every sidebar pane, spacer and hook,
// and turns the status bar back on.
func Stop(args []string) int {
	if !needServer() {
		return 1
	}
	var unhook [][]string
	for _, h := range hookNames() {
		unhook = append(unhook, []string{"set-hook", "-gu", h})
	}
	tmux.Run(joinCmds(unhook)...)
	if ipc.Broadcast(serverKey(), "quit") > 0 {
		time.Sleep(300 * time.Millisecond)
	}
	out, _ := tmux.Run("list-panes", "-a", "-F", "#{pane_id}\t#{@tmux_sidebar_role}")
	var kill [][]string
	for _, l := range tmux.Lines(out) {
		f := strings.Split(l, "\t")
		if len(f) == 2 && f[1] != "" {
			kill = append(kill, []string{"kill-pane", "-t", f[0]})
		}
	}
	if len(kill) > 0 {
		tmux.Run(joinCmds(kill)...)
	}
	tmux.Run("set", "-g", "status", "on")
	return 0
}

// Refresh is `tmux-sidebar refresh [window-id]`: one datagram per running
// sidebar, no tmux round trip.
func Refresh(args []string) int {
	if !needServer() {
		return 1
	}
	msg := "refresh"
	if len(args) > 0 {
		msg += " " + args[0]
	}
	ipc.Broadcast(serverKey(), msg)
	return 0
}

// TogglePin is `tmux-sidebar toggle-pin` (prefix+W): collapse or expand the
// sidebar of the current client's session; the others follow the global
// option on their next reload.
func TogglePin(args []string) int {
	if !needServer() {
		return 1
	}
	sid, err := tmux.Run("display-message", "-p", "#{session_id}")
	if err != nil {
		return 1
	}
	if ipc.Send(ipc.Path(serverKey(), strings.TrimSpace(sid)), "pin") != nil {
		tmux.Run("display-message", "tmux-sidebar is not running in this session")
		return 1
	}
	return 0
}

// Msg is `tmux-sidebar msg <session-id> <action> [target [client]]`: menu
// items, confirm prompts and the key bindings (focus, rename-window @w,
// rename-pane %p). client is the tmux client a prompt or message goes to.
// It fails when no sidebar runs in the session, so a binding can fall back
// to tmux's own prompt.
func Msg(args []string) int {
	if !needServer() {
		return 1
	}
	if len(args) < 2 || strings.ContainsAny(strings.Join(args, ""), " \t\n") {
		return 2
	}
	m := "msg " + args[1]
	for _, a := range args[2:min(len(args), 4)] {
		m += " " + a
	}
	if ipc.Send(ipc.Path(serverKey(), args[0]), m) != nil {
		return 1
	}
	return 0
}

// ResurrectFilter is `tmux-sidebar resurrect-filter <save-file>`.
func ResurrectFilter(args []string) int {
	if !needServer() {
		return 1
	}
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "usage: tmux-sidebar resurrect-filter <save-file>")
		return 2
	}
	out, err := tmux.Run("list-panes", "-a", "-F", "#{session_name}\t#{window_index}\t#{pane_index}\t#{pane_id}\t#{@tmux_sidebar}\t#{pane_pid}")
	if err != nil {
		fmt.Fprintln(os.Stderr, "tmux-sidebar:", err)
		return 1
	}
	var refs []resurrect.PaneRef
	for _, l := range tmux.Lines(out) {
		f := strings.Split(l, "\t")
		if len(f) == 6 && f[4] == "1" {
			pid, _ := strconv.Atoi(f[5])
			refs = append(refs, resurrect.PaneRef{Session: f[0], Window: f[1], Index: f[2], ID: f[3], Pid: pid})
		}
	}
	if err := resurrect.FilterFile(args[0], refs); err != nil {
		fmt.Fprintln(os.Stderr, "tmux-sidebar:", err)
		return 1
	}
	return 0
}
