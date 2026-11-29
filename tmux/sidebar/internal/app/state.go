package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/claude"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/namer"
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
	NameAt   int64 // @name_at: when a namer last named it (unix seconds)
	// CheckedAt: @name_checked, when a refresh last kept its name.
	CheckedAt int64
	Naming    bool  // @naming is set: a namer is naming it now
	NamingAt  int64 // @naming: when that namer started (unix seconds)
	// Applied: @name_applied, the name the namer last gave it. A name
	// that differs was set by hand (rename-window outside the sidebar).
	Applied string
	// AutoRename: tmux's automatic-rename, which rename-window and
	// new-window -n turn off. Only a window with it off can be hand-named.
	AutoRename bool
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
	Name     string // @pane_name: a model or manual name
	// NameFallback: @pane_name came from the local fallback namer
	// (@pane_name_fallback), shown with a dim ⌁.
	NameFallback bool
	NameAt       int64  // @pane_name_at: when a namer last named it
	CheckedAt    int64  // @pane_name_checked: when a refresh last kept its name
	NameLocked   bool   // @pane_name_locked: the user named it
	Naming       bool   // @naming is set: a namer is naming it now
	NamingAt     int64  // @naming: when that namer started
	Badge        string // @pane_badge: "done" | "attention" | ""
	// Claude state the hooks keep in pane options.
	State     string // @pane_status: running | waiting | idle | error
	Attention bool   // @pane_attention
	Reason    string // @pane_wait_reason
	Prompt    string // @pane_prompt: the last prompt or reply, redacted and cut
	Response  bool   // @pane_prompt_source is "response"
	Started   int64  // @pane_started_at, unix seconds
}

// Client is one client attached to the session.
type Client struct {
	Name    string
	Control bool
	Flags   string
	Window  string // the window it shows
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
	windowFormat = "#{window_id}\t#{window_index}\t#{window_active}\t#{window_last_flag}\t#{window_width}\t#{window_height}\t#{window_zoomed_flag}\t#{" + clean + "@badge}\t#{@name_fallback}\t#{@name_locked}\t#{" + clean + "window_name}\t#{@name_at}\t#{@naming}\t#{@name_checked}\t#{" + clean + "@name_applied}\t#{automatic-rename}\t."
	paneFormat   = "#{window_id}\t#{pane_id}\t#{pane_active}\t#{" + clean + "@tmux_sidebar_role}\t#{pane_floating_flag}\t#{pane_left}\t#{pane_top}\t#{pane_width}\t#{pane_height}\t#{pane_pid}\t#{pane_dead}\t#{" + clean + "pane_current_command}\t" + cleanPath + "\t#{" + clean + "@pane_name}\t#{" + clean + "@pane_badge}\t#{" + clean + "@pane_status}\t#{@pane_attention}\t#{" + clean + "@pane_wait_reason}\t#{" + clean + "@pane_prompt}\t#{" + clean + "@pane_prompt_source}\t#{" + clean + "@pane_started_at}\t#{@pane_name_fallback}\t#{@pane_name_at}\t#{@pane_name_locked}\t#{@naming}\t#{@pane_name_checked}\t."
	clientFormat = "#{" + clean + "client_name}\t#{client_control_mode}\t#{" + clean + "client_flags}\t#{window_id}\t."
)

// ExpireNaming turns off the Naming flag of every window and pane whose
// @naming mark is older than namer.NamingStale (a namer killed before it
// cleared it; "1" from an older namer counts as very old) and returns
// their ids, for the caller to unset.
func ExpireNaming(s *Snapshot, now time.Time) []string {
	var ids []string
	stale := func(at int64) bool { return now.Sub(time.Unix(at, 0)) > namer.NamingStale }
	for i := range s.Windows {
		if w := &s.Windows[i]; w.Naming && stale(w.NamingAt) {
			w.Naming = false
			ids = append(ids, w.ID)
		}
	}
	for i := range s.Panes {
		if p := &s.Panes[i]; p.Naming && stale(p.NamingAt) {
			p.Naming = false
			ids = append(ids, p.ID)
		}
	}
	return ids
}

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
		f, err := fields("window", l, 16)
		if err != nil {
			return Snapshot{}, err
		}
		s.Windows = append(s.Windows, Window{
			ID: f[0], Index: atoi(f[1]), Active: f[2] == "1", Last: f[3] == "1",
			Width: atoi(f[4]), Height: atoi(f[5]), Zoomed: f[6] == "1",
			Badge: f[7], Fallback: f[8] == "1", Locked: f[9] == "1", Name: f[10], NameAt: int64(atoi(f[11])),
			Naming: f[12] != "", NamingAt: int64(atoi(f[12])), CheckedAt: int64(atoi(f[13])),
			Applied: f[14], AutoRename: f[15] != "0" && f[15] != "off",
		})
	}
	for _, l := range panes {
		f, err := fields("pane", l, 26)
		if err != nil {
			return Snapshot{}, err
		}
		s.Panes = append(s.Panes, Pane{
			Window: f[0], ID: f[1], Active: f[2] == "1", Role: f[3], Floating: f[4] == "1",
			Left: atoi(f[5]), Top: atoi(f[6]), Width: atoi(f[7]), Height: atoi(f[8]),
			Pid: atoi(f[9]), Dead: f[10] == "1", Cmd: f[11], Path: f[12],
			Name: f[13], Badge: f[14], State: f[15], Attention: f[16] == "1", Reason: f[17],
			Prompt: f[18], Response: f[19] == "response", Started: int64(atoi(f[20])),
			NameFallback: f[21] == "1", NameAt: int64(atoi(f[22])), NameLocked: f[23] == "1",
			Naming: f[24] != "", NamingAt: int64(atoi(f[24])), CheckedAt: int64(atoi(f[25])),
		})
	}
	for _, l := range clients {
		f, err := fields("client", l, 4)
		if err != nil {
			return Snapshot{}, err
		}
		s.Clients = append(s.Clients, Client{Name: f[0], Control: f[1] == "1", Flags: f[2], Window: f[3]})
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

// BuildRows merges tmux state and Claude state into sidebar rows, one
// item per user pane. lastActive maps a window to its most recently active
// user pane.
func BuildRows(s Snapshot, byPane map[string][]claude.Session, lastActive map[string]string, home string) []ui.Row {
	rows := make([]ui.Row, 0, len(s.Windows))
	for _, w := range s.Windows {
		r := ui.Row{ID: w.ID, Index: w.Index, Name: w.Name, Active: w.Active, Fallback: w.Fallback, Naming: w.Naming, Locked: w.Locked}
		users := s.UserPanes(w.ID)
		cur := currentPane(users, lastActive[w.ID])
		// A window badge no pane carries (an older hook, or a single pane)
		// belongs to its Claude pane, else its current one.
		orphan := w.Badge
		for _, p := range users {
			if badgeRank(p.Badge) >= badgeRank(orphan) {
				orphan = ""
			}
		}
		owner := cur
		for i := range users {
			if len(byPane[users[i].ID]) > 0 {
				owner = &users[i]
				break
			}
		}
		for i := range users {
			p := users[i]
			cs := byPane[p.ID]
			badge := p.Badge
			if owner != nil && owner.ID == p.ID {
				badge = maxBadge(badge, orphan)
			}
			pr := ui.PaneRow{
				ID: p.ID, Name: PaneName(p, cs, home), Label: paneLabel(p, cs),
				Status: PaneStatus(p, badge, cs), Active: cur != nil && cur.ID == p.ID,
				Claude: len(cs) > 0, Fallback: p.Name != "" && p.NameFallback, Naming: p.Naming,
				Locked: p.Name != "" && p.NameLocked,
			}
			pr.Branch, pr.Folder = Detail(p.Path, home)
			if pr.Claude {
				// Hook state counts only while Claude still runs in the
				// pane: a crash leaves the options behind.
				pr.Prompt, pr.Response, pr.Reason, pr.Started = p.Prompt, p.Response, p.Reason, p.Started
			}
			r.Panes = append(r.Panes, pr)
			r.Status = max(r.Status, pr.Status)
			r.Badge = maxBadge(r.Badge, badge)
		}
		rows = append(rows, r)
	}
	return rows
}

// PaneStatus is the one place a pane's state is decided. The hooks' pane
// options lead and the session registry backs them up (older hooks, a
// missed event): a failed turn, then waiting for the user (attention
// included), then running, then a finished turn not looked at, then idle.
// Without a live Claude in the pane there is no Claude state.
func PaneStatus(p Pane, badge string, cs []claude.Session) ui.Status {
	if len(cs) == 0 {
		return ui.StatusNone
	}
	busy, known := false, false
	for _, c := range cs {
		busy = busy || c.Busy()
		known = known || c.Status != ""
	}
	switch {
	case p.State == "error":
		return ui.StatusError
	case p.Attention || p.State == "waiting" || badge == "attention":
		return ui.StatusWait
	// The registry has the last word on running: an Esc interrupt fires no
	// Stop hook, and @pane_status would stay "running".
	case busy || (p.State == "running" && !known):
		return ui.StatusBusy
	case badge == "done":
		return ui.StatusDone
	}
	return ui.StatusIdle
}

// paneLabel is a lone pane's item line: what runs in it, "" for a shell.
func paneLabel(p Pane, cs []claude.Session) string {
	switch {
	case len(cs) > 0:
		return "claude"
	case IsShell(p.Cmd):
		return ""
	}
	return p.Cmd
}

// currentPane is the window's current user pane: the last one active (the
// sidebar may hold tmux's focus), else tmux's active one, else the first.
func currentPane(users []Pane, last string) *Pane {
	var act *Pane
	for i := range users {
		if users[i].ID == last {
			return &users[i]
		}
		if act == nil && users[i].Active {
			act = &users[i]
		}
	}
	if act == nil && len(users) > 0 {
		act = &users[0]
	}
	return act
}

// badgeRank orders badges: attention outranks done.
func badgeRank(b string) int {
	switch b {
	case "attention":
		return 2
	case "done":
		return 1
	}
	return 0
}

func maxBadge(a, b string) string {
	if badgeRank(b) > badgeRank(a) {
		return b
	}
	return a
}

// PaneName is what a pane row shows: @pane_name (a model or manual name),
// else a local one at no cost: "claude: <session name>" for Claude, else
// "<command> · <folder>".
func PaneName(p Pane, cs []claude.Session, home string) string {
	if p.Name != "" {
		return p.Name
	}
	folder := FolderLabel(p.Path, home)
	if len(cs) > 0 {
		if cs[0].Name != "" {
			return "claude: " + cs[0].Name
		}
		return joinDot("claude", folder)
	}
	return joinDot(strings.TrimPrefix(p.Cmd, "-"), folder)
}

func joinDot(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + " · " + b
}

// FolderLabel is the last element of path, "~" for home.
func FolderLabel(path, home string) string {
	switch {
	case path == "":
		return ""
	case path == home:
		return "~"
	}
	return filepath.Base(path)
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
	head := GitHead(dir)
	if head == "" {
		return ""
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

// GitHead is the HEAD file of the repository dir is in, "" outside one:
// <repo>/.git/HEAD, or for a worktree (a .git file "gitdir: <dir>") that
// worktree's own HEAD. Only stat and one small read, no git process.
func GitHead(dir string) string {
	if dir == "" {
		return ""
	}
	for d := dir; ; {
		g := filepath.Join(d, ".git")
		if st, err := os.Stat(g); err == nil {
			if st.IsDir() {
				return filepath.Join(g, "HEAD")
			}
			b, err := os.ReadFile(g)
			if err != nil {
				return ""
			}
			gd := strings.TrimSpace(strings.TrimPrefix(string(b), "gitdir:"))
			if !filepath.IsAbs(gd) {
				gd = filepath.Join(d, gd)
			}
			return filepath.Join(gd, "HEAD")
		}
		parent := filepath.Dir(d)
		if parent == d {
			return ""
		}
		d = parent
	}
}

// HeadFiles are the HEAD files of the repositories the user panes are in,
// each once: what the sidebar watches for branch switches.
func HeadFiles(s Snapshot) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range s.Panes {
		if p.Role != "" || p.Dead {
			continue
		}
		if h := GitHead(p.Path); h != "" && !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	return out
}

// PaneSub is the control-mode subscription to every pane's folder and
// command: tmux sends %subscription-changed when one changes (checked
// once a second), the only signal for a cd.
const PaneSub = "tmux_sidebar_panes"

// ParseSubscription reads a %subscription-changed notification's
// arguments ("name $s @w idx %p ... : value"): the subscription's name,
// its pane ("" or "-" when not for a pane) and value (fields joined by one
// space).
func ParseSubscription(args []string) (name, pane, value string, ok bool) {
	if len(args) == 0 {
		return "", "", "", false
	}
	name = args[0]
	colon := -1
	for i, a := range args {
		if a == ":" {
			colon = i
			break
		}
	}
	if colon < 0 {
		return name, "", "", false
	}
	if colon > 4 {
		pane = args[4]
	}
	return name, pane, strings.Join(args[colon+1:], " "), true
}

// BusyPanes is the set of user panes whose Claude session is working.
func BusyPanes(s Snapshot, byPane map[string][]claude.Session) map[string]bool {
	out := map[string]bool{}
	for _, p := range s.Panes {
		for _, c := range byPane[p.ID] {
			if p.Role == "" && c.Busy() {
				out[p.ID] = true
			}
		}
	}
	return out
}

// PaneAttentionToClear is AttentionToClear for @pane_badge: the panes
// whose Claude turned busy since the previous build (wasBusy, nil when
// there is none).
func PaneAttentionToClear(s Snapshot, busy, wasBusy map[string]bool) []string {
	if wasBusy == nil {
		return nil
	}
	var out []string
	for _, p := range s.Panes {
		if p.Badge == "attention" && busy[p.ID] && !wasBusy[p.ID] {
			out = append(out, p.ID)
		}
	}
	return out
}

// BusyWindows is the set of windows with a working Claude.
func BusyWindows(s Snapshot, busyPanes map[string]bool) map[string]bool {
	out := map[string]bool{}
	for _, p := range s.Panes {
		if busyPanes[p.ID] {
			out[p.Window] = true
		}
	}
	return out
}

// AttentionToClear returns the windows whose "!" (attention) badge is
// answered: their Claude has turned busy since the previous build
// (wasBusy, nil when there is none). Only a transition counts, so a badge
// set while the session still reports busy (a permission prompt) stays
// until work resumes.
func AttentionToClear(s Snapshot, busy, wasBusy map[string]bool) []string {
	if wasBusy == nil {
		return nil
	}
	var out []string
	for _, w := range s.Windows {
		if w.Badge == "attention" && busy[w.ID] && !wasBusy[w.ID] {
			out = append(out, w.ID)
		}
	}
	return out
}
