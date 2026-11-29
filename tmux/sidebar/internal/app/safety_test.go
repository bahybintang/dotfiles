package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bahybintang/dotfiles/tmux/sidebar/internal/tmux"
)

// A pane line split by a newline in its path, or cut short by a control
// stream desync, must fail the whole snapshot rather than drop the pane:
// a window that looks empty gets killed.
func TestParseSnapshotRejectsMalformedLines(t *testing.T) {
	w, p, c := snapshotLines()
	split := append([]string{}, p...)
	// %2's path held a newline: the record arrives as two lines.
	split[1] = "@1\t%2\t1\t\t0\t4\t0\t96\t30\t100\t0\tclaude\t/home/u/a"
	split = append(split[:2], append([]string{"b\t."}, split[2:]...)...)
	if _, err := ParseSnapshot(w, split, c); err == nil {
		t.Error("split pane record accepted")
	}
	noTerm := append([]string{}, p...)
	noTerm[3] = strings.TrimSuffix(noTerm[3], "\t.")
	if _, err := ParseSnapshot(w, noTerm, c); err == nil {
		t.Error("record without terminator accepted")
	}
	extra := append([]string{}, w...)
	extra[0] = strings.Replace(extra[0], "dotfiles", "dot\tfiles", 1)
	if _, err := ParseSnapshot(extra, p, c); err == nil {
		t.Error("window record with an extra field accepted")
	}
	badClient := []string{"/dev/ttys1\t0"}
	if _, err := ParseSnapshot(w, p, badClient); err == nil {
		t.Error("short client record accepted")
	}
}

func TestParseSnapshotRejectsWindowWithoutPanes(t *testing.T) {
	w, p, c := snapshotLines()
	var keep []string
	for _, l := range p {
		if !strings.HasPrefix(l, "@3\t") {
			keep = append(keep, l)
		}
	}
	if _, err := ParseSnapshot(w, keep, c); err == nil || !strings.Contains(err.Error(), "@3 has no panes") {
		t.Errorf("window with zero panes: err %v", err)
	}
	orphan := append(append([]string{}, p...), "@7\t%70\t0\t\t0\t0\t0\t10\t10\t1\t0\tzsh\t/"+noState+"\t.")
	if _, err := ParseSnapshot(w, orphan, c); err == nil {
		t.Error("pane in an unlisted window accepted")
	}
}

func TestSnapshotFormatsSanitizeFreeText(t *testing.T) {
	for name, f := range map[string]string{"window": windowFormat, "pane": paneFormat, "client": clientFormat} {
		if !strings.HasSuffix(f, "\t.") {
			t.Errorf("%s format has no terminator", name)
		}
		if strings.Contains(f, "#{pane_current_path}\t") || strings.Contains(f, "#{window_name}") || strings.Contains(f, "#{pane_current_command}") {
			t.Errorf("%s format has an unsanitized free-text field", name)
		}
	}
}

func TestKillIfOnlyRoles(t *testing.T) {
	got := killIfOnlyRoles("@4", 2)
	want := `if -F -t @4 '#{&&:#{==:#{window_panes},2},#{==:#{P:#{?#{@tmux_sidebar_role},,x}},}}' 'kill-window -t @4'`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestAttentionClearsOnBusyTransition(t *testing.T) {
	snap := Snapshot{
		Windows: []Window{{ID: "@1", Badge: "attention"}, {ID: "@2", Badge: "attention"}, {ID: "@3", Badge: "attention"}, {ID: "@4", Badge: "done"}},
		Panes: []Pane{
			{Window: "@1", ID: "%1", Badge: "attention"}, // turned busy: clear
			{Window: "@2", ID: "%2", Badge: "attention"}, // was already busy (prompt): keep
			{Window: "@3", ID: "%3", Badge: "attention"}, // still waiting: keep
			{Window: "@4", ID: "%4", Badge: "done"},      // not "!": keep
		},
	}
	busyP := map[string]bool{"%1": true, "%2": true, "%4": true}
	busyW := BusyWindows(snap, busyP)
	if len(busyW) != 3 || busyW["@3"] {
		t.Errorf("busy %v", busyW)
	}
	if got := AttentionToClear(snap, busyW, map[string]bool{"@2": true}); len(got) != 1 || got[0] != "@1" {
		t.Errorf("windows cleared %v, want [@1]", got)
	}
	if got := PaneAttentionToClear(snap, busyP, map[string]bool{"%2": true}); len(got) != 1 || got[0] != "%1" {
		t.Errorf("panes cleared %v, want [%%1]", got)
	}
	if AttentionToClear(snap, busyW, nil) != nil || PaneAttentionToClear(snap, busyP, nil) != nil {
		t.Error("first build must not clear")
	}
}

func TestCollapseReArmsWhileMenuOpen(t *testing.T) {
	s := &Sidebar{expanded: true, collapseC: make(chan struct{}, 1), hover: -1}
	s.lastMouse = time.Now().Add(-time.Hour)
	s.menuOpen, s.menuAt = true, time.Now()
	if s.onCollapseTimer() || !s.expanded {
		t.Fatal("collapsed under an open menu")
	}
	if s.collapseT == nil {
		t.Fatal("timer not re-armed")
	}
	s.collapseT.Stop()
	// Esc closed the menu without a result: after the grace period the
	// overlay collapses.
	s.menuAt = time.Now().Add(-menuGrace - time.Second)
	if !s.onCollapseTimer() || s.expanded || s.menuOpen {
		t.Error("overlay stayed open after the menu was dismissed")
	}
}

// With no usable server every command that talks to tmux exits non-zero
// without running tmux at all (never tmux's default server).
func TestCommandsRefuseWithoutServer(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	fake := filepath.Join(t.TempDir(), "tmux")
	os.WriteFile(fake, []byte("#!/bin/sh\necho \"$@\" >> "+marker+"\n"), 0o755)
	old := tmux.Bin
	tmux.Bin = fake
	defer func() { tmux.Bin = old }()
	t.Setenv("TMPDIR", t.TempDir())

	cmds := map[string]func([]string) int{
		"start": Start, "stop": Stop, "refresh": Refresh, "msg": Msg,
		"toggle-pin": TogglePin, "resurrect-filter": ResurrectFilter, "ui": RunUI,
	}
	envs := []struct {
		name string
		set  func()
	}{
		{"neither", func() { os.Unsetenv("TMUX"); os.Unsetenv("TMUX_SIDEBAR_SOCKET") }},
		{"empty override", func() { t.Setenv("TMUX", ""); t.Setenv("TMUX_SIDEBAR_SOCKET", "") }},
		{"empty override, TMUX set", func() {
			t.Setenv("TMUX", "/tmp/tmux-0/default,1,0")
			t.Setenv("TMUX_SIDEBAR_SOCKET", "")
		}},
		{"TMUX without socket", func() { t.Setenv("TMUX", ",1,0"); os.Unsetenv("TMUX_SIDEBAR_SOCKET") }},
	}
	for _, e := range envs {
		t.Setenv("TMUX", "x")
		t.Setenv("TMUX_SIDEBAR_SOCKET", "x")
		e.set()
		for name, fn := range cmds {
			if code := fn([]string{"$1", "kill", "@1"}); code == 0 {
				t.Errorf("%s: %s exited 0", e.name, name)
			}
		}
	}
	if b, err := os.ReadFile(marker); err == nil {
		t.Errorf("tmux was run:\n%s", b)
	}
}
