package app

import (
	"strings"
	"testing"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/namer"
	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/ui"
)

func TestIndicator(t *testing.T) {
	var ind indicator
	t0 := time.Unix(1_800_000_000, 0)
	if ind.set("!", t0) || ind.current(t0) != "" {
		t.Error("an information glyph is not an outcome")
	}
	for _, g := range []string{namer.GlyphDone, namer.GlyphSkip, namer.GlyphFallback} {
		ind.set(g, t0)
		if ind.current(t0.Add(time.Second)) != g || ind.current(t0.Add(outcomeFor)) != "" {
			t.Errorf("%s: shown %q, then %q", g, ind.current(t0.Add(time.Second)), ind.current(t0.Add(outcomeFor)))
		}
	}
	// A failure stays until the next outcome, or until seen.
	ind.set(namer.GlyphFail, t0)
	if ind.current(t0.Add(time.Hour)) != namer.GlyphFail {
		t.Error("failure expired")
	}
	ind.set(namer.GlyphDone, t0.Add(time.Hour))
	if ind.current(t0.Add(time.Hour)) != namer.GlyphDone {
		t.Error("next outcome did not replace the failure")
	}
	ind.set(namer.GlyphFail, t0)
	ind.seen()
	if ind.current(t0) != "" {
		t.Error("seen failure still shown")
	}
}

// Outcomes from other processes arrive through the log; the footer shows
// the newest glyph, a running task shows the spinner (with a count above
// one), the log view opens on a click on it and clears a failure.
func TestActivityFooterAndLog(t *testing.T) {
	s := manySidebar(3)
	defer stop(s)
	s.logOff = namer.ActivitySize()
	namer.LogActivity(namer.GlyphDone, "named %3 “x”")
	namer.LogActivity(namer.GlyphFail, "naming %5 failed")
	s.readActivity()
	v := s.view()
	if v.ActGlyph != namer.GlyphFail || v.ActRun != 0 {
		t.Fatalf("glyph %q run %d", v.ActGlyph, v.ActRun)
	}
	foot := ui.StripANSI(ui.Render(v)[v.Height-1])
	if !strings.Contains(foot, "✕") {
		t.Errorf("footer %q", foot)
	}
	s.rows[1].Naming, s.rows[2].Panes[0].Naming = true, true
	v = s.view()
	if v.ActRun != 2 || !strings.Contains(ui.StripANSI(ui.Render(v)[v.Height-1]), ui.Spinner(v.Spin)+" 2") {
		t.Errorf("running %d footer %q", v.ActRun, ui.StripANSI(ui.Render(v)[v.Height-1]))
	}
	s.rows[1].Naming, s.rows[2].Panes[0].Naming = false, false
	// Click the glyph: the log opens, the failure is seen.
	g := s.layout()
	if g.ActY < 0 {
		t.Fatal("no activity glyph on the footer")
	}
	s.onInput(lpress(g.ActFrom, g.ActY))
	s.onInput(release(g.ActFrom, g.ActY))
	if !s.logOpen || s.view().ActGlyph != "" {
		t.Fatalf("log open %v glyph %q", s.logOpen, s.view().ActGlyph)
	}
	p := ui.Render(s.view())
	joined := ui.StripANSI(strings.Join(p, "\n"))
	if !strings.Contains(joined, "activity log") || !strings.Contains(joined, "✕ naming %5 failed") {
		t.Errorf("log view:\n%s", joined)
	}
	// New lines while it is open; navigation; Esc closes.
	for i := 0; i < 40; i++ {
		namer.LogActivity(namer.GlyphSkip, "line")
	}
	s.readActivity()
	s.onKey(ui.Key{Rune: 'k'})
	s.onKey(ui.Key{Rune: 'k'})
	if s.logBack != 2 {
		t.Errorf("k: back %d", s.logBack)
	}
	s.onKey(ui.Key{Rune: 'G'})
	if s.logBack != 0 {
		t.Errorf("G: back %d", s.logBack)
	}
	s.onKey(ui.Key{Rune: 'g'})
	s.onKey(ui.Key{Rune: 'g'})
	if s.logBack != len(s.logLines)-1 {
		t.Errorf("gg: back %d of %d", s.logBack, len(s.logLines))
	}
	s.onKey(ui.Key{Name: "esc"})
	if s.logOpen {
		t.Error("esc did not close")
	}
	s.onKey(ui.Key{Rune: 'L'})
	if !s.logOpen {
		t.Error("L did not open")
	}
}

// R names the cursor's row now; a locked (hand-made) name is kept: no
// unlock, no call, "· locked, kept", and the hints lead with U. U
// unlocks and clears the input hash, then names.
func TestRenameNow(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	s.kbd, s.curWin, s.curPane = true, "@2", "%3"
	s.onKey(ui.Key{Rune: 'R'})
	c := strings.Join(cmds(s).cmds, "\n")
	if !hasArgs(c, "name", "--pane", "%3", "--force") || strings.Contains(c, "--pane-only") || strings.Contains(c, "@pane_name_input") {
		t.Errorf("R on an unlocked shell pane:\n%s", c)
	}
	cmds(s).reset()
	s.snap.Panes[3].NameLocked = true
	off := namer.ActivitySize()
	s.onKey(ui.Key{Rune: 'R'})
	if c = strings.Join(cmds(s).cmds, "\n"); strings.Contains(c, "name") || strings.Contains(c, "@pane_name_locked") {
		t.Errorf("R on a locked pane ran:\n%s", c)
	}
	if l := namer.ReadActivity(off); len(l) != 1 || !strings.Contains(l[0], "· %3 locked, kept") {
		t.Errorf("log %q", l)
	}
	if v := s.view(); !v.HintUnlock || !strings.Contains(ui.StripANSI(ui.Render(v)[v.Height-1]), "U unlock") {
		t.Error("no U hint after R on a locked row")
	}
	cmds(s).reset()
	s.onKey(ui.Key{Rune: 'U'})
	c = strings.Join(cmds(s).cmds, "\n")
	// U also forgets the input hash behind the hand-made name: the next
	// naming calls the model once even with nothing new.
	if !strings.Contains(c, "set -pu -t %3 @pane_name_locked") || !strings.Contains(c, "set -pu -t %3 @pane_name_input") ||
		!hasArgs(c, "@pane_name_input", "name", "--pane", "%3", "--force") {
		t.Errorf("U on a locked pane:\n%s", c)
	}
	cmds(s).reset()
	// The menu's "Re-run auto-name" is `a`: on a one-pane window's header
	// it names the window alone (its pane's name), forgetting its input.
	s.menuAction("rerun", "@1")
	if c := strings.Join(cmds(s).cmds, "\n"); !strings.Contains(c, "set -wu -t @1 @name_input") ||
		!hasArgs(c, "name", "--window", "@1", "--force") || strings.Contains(c, "--claude-pane") || strings.Contains(c, "@pane_name") {
		t.Errorf("menu rerun on a one-pane Claude window's header:\n%s", c)
	}
	// ...and on its pane line, the pane alone (the window follows).
	cmds(s).reset()
	s.menuAction("rerun", "%1")
	if c := strings.Join(cmds(s).cmds, "\n"); !strings.Contains(c, "set -pu -t %1 @pane_name_input") || strings.Contains(c, "@name_input") ||
		!hasArgs(c, "name", "--window", "@1", "--claude-pane", "%1", "--pane-only", "--force") {
		t.Errorf("menu rerun on a one-pane Claude window's pane:\n%s", c)
	}
}

// hasArgs reports whether a run -b line carries these arguments in order
// (each shell-quoted, then tmux-quoted).
func hasArgs(c string, args ...string) bool {
	at := 0
	for _, a := range args {
		i := strings.Index(c[at:], a)
		if i < 0 {
			return false
		}
		at += i + len(a)
	}
	return true
}

// A stale @naming mark (a namer killed before it cleared it) neither
// shows a spinner nor starts the ticker, and the sidebar unsets it; a
// fresh one does both.
func TestStaleNamingIgnored(t *testing.T) {
	s := testSidebar(ui.ExpandedWidth)
	defer stop(s)
	old := time.Now().Add(-2 * namer.NamingStale).Unix()
	s.snap.Panes[3].Naming, s.snap.Panes[3].NamingAt = true, old
	s.snap.Windows[2].Naming, s.snap.Windows[2].NamingAt = true, 1 // "1" from an older namer
	s.buildRows()
	if s.spinT != nil || s.running() != 0 {
		t.Errorf("stale mark started the ticker: running %d", s.running())
	}
	if got := strings.Join(cmds(s).cmds, ","); !strings.Contains(got, "set -pu -t %3 @naming") || !strings.Contains(got, "set -wu -t @3 @naming") {
		t.Errorf("not cleared: %v", got)
	}
	s.snap.Panes[3].Naming, s.snap.Panes[3].NamingAt = true, time.Now().Unix()
	s.buildRows()
	if s.spinT == nil || s.running() != 1 {
		t.Errorf("fresh mark: ticker %v running %d", s.spinT != nil, s.running())
	}
	s.spinT.Stop()
}
