package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/claude"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

// Pane roles, stored in pane option @tmux_sidebar_role. Every role pane
// also carries @tmux_sidebar 1 so tmux.conf's pane counting skips it.
const (
	RoleSidebar     = "sidebar"     // the floating pane running `tmux-sidebar ui`
	RoleSpacer      = "spacer"      // empty tiled pane under the rail, one per window
	RolePlaceholder = "placeholder" // transient swap partner while following
)

// Window is one tmux window of the session.
type Window struct {
	ID       string
	Index    int
	Active   bool
	Last     bool
	Width    int
	Height   int
	Zoomed   bool
	Badge    string
	Fallback bool
	Locked   bool
	Name     string
}

// Pane is one tmux pane of the session.
type Pane struct {
	Window   string
	ID       string
	Active   bool
	Role     string
	Floating bool
	Left     int
	Top      int
	Width    int
	Height   int
	Pid      int
	Dead     bool
	Cmd      string
	Path     string
}

// Client is one client attached to the session.
type Client struct {
	Name    string
	Control bool
	Flags   string
}

// Snapshot is the session as tmux reported it.
type Snapshot struct {
	Windows []Window
	Panes   []Pane
	Clients []Client
}

// Snapshot formats. Every record ends in a "." field, and every free-text
// field has its control characters replaced, so a newline or tab in a
// path or name cannot split or shift a record (a split record once made a
// window look empty, and reconcile killed it). A path holding a control
// character is reported empty rather than mangled: it is used as a cwd.
// "#:" is an escaped ':' inside a format modifier.
const (
	clean        = "s/[[#:cntrl#:]]/ /:"
	cleanPath    = "#{?#{==:#{s/[[#:cntrl#:]]//:pane_current_path},#{pane_current_path}},#{pane_current_path},}"
	windowFormat = "#{window_id}\t#{window_index}\t#{window_active}\t#{window_last_flag}\t#{window_width}\t#{window_height}\t#{window_zoomed_flag}\t#{" + clean + "@badge}\t#{@name_fallback}\t#{@name_locked}\t#{" + clean + "window_name}\t."
	paneFormat   = "#{window_id}\t#{pane_id}\t#{pane_active}\t#{" + clean + "@tmux_sidebar_role}\t#{pane_floating_flag}\t#{pane_left}\t#{pane_top}\t#{pane_width}\t#{pane_height}\t#{pane_pid}\t#{pane_dead}\t#{" + clean + "pane_current_command}\t" + cleanPath + "\t."
	clientFormat = "#{" + clean + "client_name}\t#{client_control_mode}\t#{" + clean + "client_flags}\t."
)

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// fields splits one record and checks its field count and terminator.
func fields(kind, l string, n int) ([]string, error) {
	f := strings.Split(l, "\t")
	if len(f) != n+1 || f[n] != "." {
		return nil, fmt.Errorf("snapshot: malformed %s line %q", kind, l)
	}
	return f[:n], nil
}

// ParseSnapshot reads the output of the three list commands above. Any
// line it cannot parse fails the whole snapshot: acting on a partial view
// of the session can kill windows that still hold user panes.
func ParseSnapshot(windows, panes, clients []string) (Snapshot, error) {
	var s Snapshot
	for _, l := range windows {
		f, err := fields("window", l, 11)
		if err != nil {
			return Snapshot{}, err
		}
		s.Windows = append(s.Windows, Window{
			ID: f[0], Index: atoi(f[1]), Active: f[2] == "1", Last: f[3] == "1",
			Width: atoi(f[4]), Height: atoi(f[5]), Zoomed: f[6] == "1",
			Badge: f[7], Fallback: f[8] == "1", Locked: f[9] == "1", Name: f[10],
		})
	}
	for _, l := range panes {
		f, err := fields("pane", l, 13)
		if err != nil {
			return Snapshot{}, err
		}
		s.Panes = append(s.Panes, Pane{
			Window: f[0], ID: f[1], Active: f[2] == "1", Role: f[3], Floating: f[4] == "1",
			Left: atoi(f[5]), Top: atoi(f[6]), Width: atoi(f[7]), Height: atoi(f[8]),
			Pid: atoi(f[9]), Dead: f[10] == "1", Cmd: f[11], Path: f[12],
		})
	}
	for _, l := range clients {
		f, err := fields("client", l, 3)
		if err != nil {
			return Snapshot{}, err
		}
		s.Clients = append(s.Clients, Client{Name: f[0], Control: f[1] == "1", Flags: f[2]})
	}
	return s, s.check()
}

// check rejects a snapshot whose windows and panes do not agree: every
// window has at least one pane and every pane belongs to a listed window.
func (s Snapshot) check() error {
	n := map[string]int{}
	for _, w := range s.Windows {
		if !strings.HasPrefix(w.ID, "@") {
			return fmt.Errorf("snapshot: bad window id %q", w.ID)
		}
		n[w.ID] = 0
	}
	for _, p := range s.Panes {
		if _, ok := n[p.Window]; !ok {
			return fmt.Errorf("snapshot: pane %s in unlisted window %s", p.ID, p.Window)
		}
		if !strings.HasPrefix(p.ID, "%") {
			return fmt.Errorf("snapshot: bad pane id %q", p.ID)
		}
		n[p.Window]++
	}
	for _, w := range s.Windows {
		if n[w.ID] == 0 {
			return fmt.Errorf("snapshot: window %s has no panes", w.ID)
		}
	}
	return nil
}

// Pane returns the pane with id, or nil.
func (s Snapshot) Pane(id string) *Pane {
	for i := range s.Panes {
		if s.Panes[i].ID == id {
			return &s.Panes[i]
		}
	}
	return nil
}

// Window returns the window with id, or nil.
func (s Snapshot) Window(id string) *Window {
	for i := range s.Windows {
		if s.Windows[i].ID == id {
			return &s.Windows[i]
		}
	}
	return nil
}

// ActiveWindow returns the session's current window, or nil.
func (s Snapshot) ActiveWindow() *Window {
	for i := range s.Windows {
		if s.Windows[i].Active {
			return &s.Windows[i]
		}
	}
	return nil
}

// UserPanes are the panes of win that are not the sidebar's own.
func (s Snapshot) UserPanes(win string) []Pane {
	var out []Pane
	for _, p := range s.Panes {
		if p.Window == win && p.Role == "" {
			out = append(out, p)
		}
	}
	return out
}

// RolePanes are the panes of win with role.
func (s Snapshot) RolePanes(win, role string) []Pane {
	var out []Pane
	for _, p := range s.Panes {
		if (win == "" || p.Window == win) && p.Role == role {
			out = append(out, p)
		}
	}
	return out
}

// RealClients are the attached terminal clients (not control mode).
func (s Snapshot) RealClients() []Client {
	var out []Client
	for _, c := range s.Clients {
		if !c.Control {
			out = append(out, c)
		}
	}
	return out
}

// Focused reports whether a real client has terminal focus.
func (s Snapshot) Focused() bool {
	for _, c := range s.RealClients() {
		for _, f := range strings.Split(c.Flags, ",") {
			if f == "focused" {
				return true
			}
		}
	}
	return false
}

var shells = map[string]bool{"zsh": true, "bash": true, "sh": true, "fish": true, "dash": true, "ksh": true, "tcsh": true, "csh": true, "nu": true, "login": true}

// IsShell reports whether a pane's foreground command is an idle shell.
func IsShell(cmd string) bool { return shells[strings.TrimPrefix(cmd, "-")] }

// ClaudeByPane maps tmux pane ids to the Claude sessions running in them.
// The pane id recorded by Claude is trusted only when that pane's process
// is Claude or its parent: pane ids are per tmux server, and the registry
// holds sessions from every server.
func ClaudeByPane(s Snapshot, sessions []claude.Session, ppid func(int) int) map[string][]claude.Session {
	out := map[string][]claude.Session{}
	byPid := map[int]string{}
	for _, p := range s.Panes {
		byPid[p.Pid] = p.ID
	}
	for _, cs := range sessions {
		parent := ppid(cs.Pid)
		match := ""
		if p := s.Pane(cs.Pane()); p != nil && (p.Pid == cs.Pid || p.Pid == parent) {
			match = p.ID
		} else if id, ok := byPid[cs.Pid]; ok {
			match = id
		} else if id, ok := byPid[parent]; ok {
			match = id
		}
		if match != "" {
			out[match] = append(out[match], cs)
		}
	}
	return out
}

// BuildRows merges tmux state and Claude state into sidebar rows.
// lastActive maps a window to its most recently active user pane.
func BuildRows(s Snapshot, byPane map[string][]claude.Session, lastActive map[string]string, home string) []ui.Row {
	rows := make([]ui.Row, 0, len(s.Windows))
	for _, w := range s.Windows {
		r := ui.Row{ID: w.ID, Index: w.Index, Name: w.Name, Active: w.Active, Badge: w.Badge, Fallback: w.Fallback}
		users := s.UserPanes(w.ID)
		var ref *Pane
		busy, claudeSeen := false, false
		for i := range users {
			cs := byPane[users[i].ID]
			if len(cs) == 0 {
				continue
			}
			claudeSeen = true
			if ref == nil {
				ref = &users[i]
			}
			for _, c := range cs {
				if c.Busy() {
					busy = true
				}
			}
		}
		switch {
		case busy:
			r.Dot = ui.DotBusy
		case claudeSeen && w.Active:
			r.Dot = ui.DotClaude
		case claudeSeen:
			r.Dot = ui.DotNeedsYou
		}
		if ref == nil {
			for i := range users {
				if users[i].ID == lastActive[w.ID] || (ref == nil && users[i].Active) {
					ref = &users[i]
				}
			}
		}
		if ref == nil && len(users) > 0 {
			ref = &users[0]
		}
		if ref != nil {
			r.Branch, r.Folder = Detail(ref.Path, home)
		}
		rows = append(rows, r)
	}
	return rows
}

// Detail is what the second row line can show for a window in path: its
// git branch, else the folder with home written as "~" ("" for home
// itself, which is not worth a line).
func Detail(path, home string) (branch, folder string) {
	if path == "" {
		return "", ""
	}
	if b := GitBranch(path); b != "" {
		return b, ""
	}
	if home != "" && home != "/" {
		if path == home {
			return "", ""
		}
		if rel, ok := strings.CutPrefix(path, home+"/"); ok {
			return "", "~/" + rel
		}
	}
	return "", path
}

// GitBranch reads the branch of the repository containing dir without
// running git: .git/HEAD, following a "gitdir:" file for worktrees.
func GitBranch(dir string) string {
	for d := dir; ; {
		g := filepath.Join(d, ".git")
		if st, err := os.Stat(g); err == nil {
			head := filepath.Join(g, "HEAD")
			if !st.IsDir() {
				b, err := os.ReadFile(g)
				if err != nil {
					return ""
				}
				gd := strings.TrimSpace(strings.TrimPrefix(string(b), "gitdir:"))
				if !filepath.IsAbs(gd) {
					gd = filepath.Join(d, gd)
				}
				head = filepath.Join(gd, "HEAD")
			}
			b, err := os.ReadFile(head)
			if err != nil {
				return ""
			}
			h := strings.TrimSpace(string(b))
			if ref, ok := strings.CutPrefix(h, "ref: refs/heads/"); ok {
				return ref
			}
			if len(h) >= 7 {
				return h[:7]
			}
			return h
		}
		parent := filepath.Dir(d)
		if parent == d {
			return ""
		}
		d = parent
	}
}

// BusyWindows is the set of rows whose Claude session is working.
func BusyWindows(rows []ui.Row) map[string]bool {
	out := map[string]bool{}
	for _, r := range rows {
		if r.Dot == ui.DotBusy {
			out[r.ID] = true
		}
	}
	return out
}

// AttentionToClear returns the windows whose "!" (attention) badge is
// answered: their Claude session has turned busy since the previous build
// (wasBusy). Only a transition counts, so a badge set while the session
// still reports busy (a permission prompt) stays until work resumes.
// wasBusy nil means there is no previous build.
func AttentionToClear(rows []ui.Row, wasBusy map[string]bool) []string {
	if wasBusy == nil {
		return nil
	}
	var out []string
	for _, r := range rows {
		if r.Badge == "attention" && r.Dot == ui.DotBusy && !wasBusy[r.ID] {
			out = append(out, r.ID)
		}
	}
	return out
}
