package app

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/claude"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/jobs"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/namer"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/settings"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

// s opens the menu; j/k move; Enter changes and saves; Esc closes. The
// ⚙ button opens it, a click on a line changes that line.
func TestSettingsMenuKeysAndClicks(t *testing.T) {
	s := manySidebar(3)
	defer stop(s)
	s.cfg = settings.Default()
	s.kbd = true
	s.onKey(ui.Key{Rune: 's'})
	if !s.setOpen || s.view().Settings == nil {
		t.Fatal("s did not open the menu")
	}
	rows := settings.Rows()
	at := func(key string) int {
		for i, r := range rows {
			if r.Key == key {
				return i
			}
		}
		t.Fatalf("no row %s", key)
		return -1
	}
	if rows[s.setCur].Header() {
		t.Fatal("cursor on a heading")
	}
	// Down to Compact view, Enter: headings are skipped.
	for s.setCur != at("compact") {
		s.onKey(ui.Key{Rune: 'j'})
	}
	c0 := s.cfg.Compact
	s.onKey(ui.Key{Name: "enter"})
	if s.compact == c0 || s.cfg.Compact == c0 {
		t.Errorf("compact: %v %v %v", s.compact, s.cfg.Compact, cmds(s).cmds)
	}
	// Width: l steps up by 4.
	for s.setCur != at("width") {
		s.onKey(ui.Key{Rune: 'j'})
	}
	w0 := s.cfg.Width // the file other tests left: the source of truth
	want := w0 + 4
	if want > 80 {
		want = 28
	}
	s.onKey(ui.Key{Rune: 'l'})
	ws := strconv.Itoa(want)
	if s.cfg.Width != want || s.expW != want || !cmds(s).has("set -g @tmux_sidebar_width '"+ws+"'") {
		t.Errorf("width %d -> %d %d", w0, s.cfg.Width, s.expW)
	}
	for i := 0; i < 50; i++ {
		s.onKey(ui.Key{Rune: 'j'})
		if rows[s.setCur].Header() {
			t.Fatalf("cursor on heading %q", rows[s.setCur].Label)
		}
	}
	b, _ := os.ReadFile(settings.Path())
	if !strings.Contains(string(b), "width = "+ws) || !strings.Contains(string(b), "compact = ") {
		t.Errorf("not saved:\n%s", b)
	}
	s.onKey(ui.Key{Name: "esc"})
	if s.setOpen || !s.kbd {
		t.Errorf("esc: open %v kbd %v", s.setOpen, s.kbd)
	}
	// The gear, then a click on the toasts job row.
	g := s.layout()
	s.onInput(lpress(g.SettingsX, 0))
	s.onInput(release(g.SettingsX, 0))
	if !s.setOpen {
		t.Fatal("gear did not open the menu")
	}
	s.setCur = at("job:" + jobs.Toasts) // scrolled into view
	g = s.layout()
	y := -1
	for _, l := range g.Lines {
		if l.Hit.Kind == ui.HitSetting && l.Hit.Row == at("job:"+jobs.Toasts) {
			y = l.Y
		}
	}
	if y < 0 {
		t.Fatal("toasts row not on screen")
	}
	s.onInput(lpress(10, y))
	s.onInput(release(10, y))
	if s.cfg.JobOn(jobs.Toasts) || !cmds(s).has("set -g @tmux_sidebar_job_toasts_enabled 0") {
		t.Errorf("toasts click: %v %v", s.cfg.JobOn(jobs.Toasts), cmds(s).cmds)
	}
	if v := s.view(); v.Settings.Values[at("job:"+jobs.Toasts)] != "off" {
		t.Errorf("menu shows %q", v.Settings.Values[at("job:"+jobs.Toasts)])
	}
	// The log action opens the log view.
	s.setCur = at(settings.ActionLog)
	s.onKey(ui.Key{Name: "enter"})
	if !s.logOpen || s.view().Log == nil {
		t.Error("log action")
	}
	// Previews off reaches the view.
	s.cfg.Previews = false
	if !s.view().NoPreviews {
		t.Error("previews setting not applied")
	}
}

func TestRefreshPick(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	old := now.Add(-time.Hour).Unix()
	fresh := now.Add(-time.Minute).Unix()
	snap := Snapshot{
		Windows: []Window{{ID: "@1", NameAt: old}, {ID: "@2", NameAt: old - 60}, {ID: "@3", NameAt: fresh}, {ID: "@4", NameAt: old - 120, Locked: true}},
		Panes: []Pane{
			{Window: "@1", ID: "%1"},                    // lone shell pane: 6 new commands
			{Window: "@2", ID: "%2", NameAt: old - 300}, // shell pane, 2 new commands
			{Window: "@2", ID: "%3", NameAt: old - 200}, // Claude pane, newer prompt
			{Window: "@3", ID: "%4"},                    // named a minute ago
			{Window: "@4", ID: "%5"},                    // locked window
		},
	}
	byPane := map[string][]claude.Session{"%3": {{}}}
	cmds := func(n int, since int64) []namer.LogEntry {
		var out []namer.LogEntry
		for i := 0; i < n; i++ {
			out = append(out, namer.LogEntry{Time: since + int64(i) + 1})
		}
		return out
	}
	c := RefreshCtx{Now: now, Every: 30 * time.Minute, Windows: true, Panes: true,
		Logs: func(p Pane) []namer.LogEntry {
			switch p.ID {
			case "%1":
				return cmds(6, old)
			case "%2":
				return cmds(2, old-300)
			case "%4", "%5":
				return cmds(9, old-200)
			}
			return nil
		},
		PromptAt: func(p Pane) time.Time {
			if p.ID == "%3" {
				return now.Add(-10 * time.Minute)
			}
			return time.Time{}
		},
	}
	// The oldest due name: the Claude pane %3 (window @2 has a Claude pane
	// with a new prompt too, but %3 was named earlier).
	if got := strings.Join(RefreshPick(snap, byPane, c), " "); got != "--window @2 --claude-pane %3 --pane-only --refresh" {
		t.Errorf("pick %q", got)
	}
	snap.Panes[2].NameLocked = true
	if got := strings.Join(RefreshPick(snap, byPane, c), " "); got != "--window @2 --refresh" {
		t.Errorf("after lock %q", got)
	}
	c.Windows = false
	if got := RefreshPick(snap, byPane, c); got != nil {
		t.Errorf("windows off, shell pane %%2 has only 2 commands: %v", got)
	}
	c.Windows, c.Every = true, 0
	if got := RefreshPick(snap, byPane, c); got != nil {
		t.Errorf("refresh off: %v", got)
	}
	c.Every = 30 * time.Minute
	delete(byPane, "%3")
	snap.Panes[2].NameLocked = false
	// No Claude now: @2 needs 5 new commands across panes (it has 2), @1 has 6.
	if got := strings.Join(RefreshPick(snap, byPane, c), " "); got != "--window @1 --refresh" {
		t.Errorf("shell windows %q", got)
	}
}

// The refresh job asks for nothing without the model budget.
func TestMaybeRefreshNeedsBudget(t *testing.T) {
	s := manySidebar(1)
	defer stop(s)
	s.cfg = settings.Default()
	if r := s.maybeRefresh(time.Now(), 30*time.Minute, false); r.Model || len(cmds(s).cmds) != 0 {
		t.Errorf("ran without budget: %+v %v", r, cmds(s).cmds)
	}
}
