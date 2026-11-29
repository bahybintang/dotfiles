package resurrect

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFilter(t *testing.T) {
	in := strings.Join([]string{
		"pane\tbase\t1\t1\t:*\t1\t\t:/tmp\t0\tzsh\t100\t0",
		"pane\tbase\t1\t1\t:*\t2\t\t:/tmp\t1\tclaude\t101\t0",
		"pane\tbase\t1\t1\t:*\t3\ttmux-sidebar\t:/tmp\t0\ttmux-sidebar\t102\t0",
		"pane\tbase\t2\t0\t:-\t1\t\t:/tmp\t0\tzsh\t103\t0",
		"pane\tbase\t2\t0\t:-\t2\t\t:/tmp\t1\tzsh\t104\t0",
		`window` + "\tbase\t1\t:work\t1\t:*\t" + `{"V":2,"L":{"t":"h","w":120,"h":30,"x":0,"y":0,"c":[{"t":"p","w":3,"h":30,"x":0,"y":0,"i":0,"I":"%6"},{"t":"p","w":116,"h":30,"x":4,"y":0,"a":true,"i":1,"I":"%5"},{"t":"p","w":3,"h":30,"x":0,"y":0,"i":2,"z":0,"I":"%7"}]}}`,
		"window\tbase\t2\t:misc\t0\t:-\tc908,120x30,0,0{3x30,0,0,2,50x30,4,0,0,65x30,55,0,1}",
		"state\tbase\t",
		"",
	}, "\n")
	refs := []PaneRef{
		{"base", "1", "1", "%6", 0},
		{"base", "1", "3", "%7", 102},
		{"base", "2", "1", "%2", 103},
	}
	out, err := Filter(in, refs)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(out, "\n")
	if len(lines) != 6 {
		t.Fatalf("want 6 lines, got %d:\n%s", len(lines), out)
	}
	if !strings.HasPrefix(lines[0], "pane\tbase\t1\t1\t:*\t1\t\t:/tmp\t1\tclaude") {
		t.Errorf("claude pane not renumbered to 1: %q", lines[0])
	}
	if !strings.HasPrefix(lines[1], "pane\tbase\t2\t0\t:-\t1\t\t:/tmp\t1\tzsh\t104") {
		t.Errorf("window 2 pane not renumbered: %q", lines[1])
	}
	if !strings.HasSuffix(lines[2], `{"V":2,"L":{"t":"p","w":120,"h":30,"x":0,"y":0,"a":true,"i":0,"I":"%5"}}`) {
		t.Errorf("window 1 layout: %q", lines[2])
	}
	if !strings.Contains(lines[3], ",120x30,0,0{54x30,0,0,0,65x30,55,0,1}") {
		t.Errorf("window 2 layout: %q", lines[3])
	}
}

func TestFilterNoSidebarIsIdentity(t *testing.T) {
	in := "pane\tbase\t1\t1\t:*\t1\t\t:/tmp\t1\tzsh\t1\t0\n"
	if out, err := Filter(in, nil); err != nil || out != in {
		t.Fatal("changed")
	}
}

// pane_pid identifies the sidebar pane even when indices moved between the
// save and the filter; an index match against a pane with another pid is a
// user pane and stays.
func TestFilterMatchesByPid(t *testing.T) {
	in := strings.Join([]string{
		"pane\tbase\t1\t1\t:*\t1\t\t:/tmp\t1\tzsh\t100\t0",
		"pane\tbase\t1\t1\t:*\t2\t\t:/tmp\t0\ttmux-sidebar\t102\t0",
		"window\tbase\t1\t:w\t1\t:*\tc908,120x30,0,0{3x30,0,0,7,116x30,4,0,5}",
		"",
	}, "\n")
	// Live: the sidebar is now pane index 1 (indices shifted), pid 102.
	out, err := Filter(in, []PaneRef{{Session: "base", Window: "1", Index: "1", ID: "%7", Pid: 102}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "zsh\t100") || strings.Contains(out, "tmux-sidebar\t102") {
		t.Errorf("wrong pane dropped:\n%s", out)
	}
	if !strings.Contains(out, ",120x30,0,0,5") {
		t.Errorf("layout not edited:\n%s", out)
	}
}

func TestFilterBadLayoutLeavesFileUnchanged(t *testing.T) {
	in := "pane\tbase\t1\t1\t:*\t1\t\t:/tmp\t1\tzsh\t100\t0\n" +
		"pane\tbase\t1\t1\t:*\t2\t\t:/tmp\t0\ttmux-sidebar\t102\t0\n" +
		"window\tbase\t1\t:w\t1\t:*\tnot-a-layout\n"
	refs := []PaneRef{{Session: "base", Window: "1", Index: "2", ID: "%7", Pid: 102}}
	if _, err := Filter(in, refs); err == nil {
		t.Fatal("unparseable layout accepted")
	}
	d := t.TempDir()
	real := filepath.Join(d, "tmux_resurrect_1.txt")
	os.WriteFile(real, []byte(in), 0o600)
	link := filepath.Join(d, "last")
	os.Symlink("tmux_resurrect_1.txt", link)
	if FilterFile(link, refs) == nil {
		t.Error("FilterFile succeeded")
	}
	if b, _ := os.ReadFile(real); string(b) != in {
		t.Error("file changed after a failed filter")
	}
	if ents, _ := os.ReadDir(d); len(ents) != 2 {
		t.Errorf("temp file left behind: %v", ents)
	}
}

func TestFilterFileFollowsSymlinkAtomically(t *testing.T) {
	in := "pane\tbase\t1\t1\t:*\t1\t\t:/tmp\t1\tzsh\t100\t0\n" +
		"pane\tbase\t1\t1\t:*\t2\t\t:/tmp\t0\ttmux-sidebar\t102\t0\n" +
		"window\tbase\t1\t:w\t1\t:*\tc908,120x30,0,0{3x30,0,0,7,116x30,4,0,5}\n"
	d := t.TempDir()
	real := filepath.Join(d, "tmux_resurrect_1.txt")
	os.WriteFile(real, []byte(in), 0o640)
	link := filepath.Join(d, "last")
	os.Symlink("tmux_resurrect_1.txt", link)
	if err := FilterFile(link, []PaneRef{{Session: "base", Window: "1", Index: "2", ID: "%7", Pid: 102}}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Error("symlink replaced by a file")
	}
	b, _ := os.ReadFile(real)
	if strings.Contains(string(b), "tmux-sidebar") {
		t.Errorf("not filtered:\n%s", b)
	}
	if fi, _ := os.Stat(real); fi.Mode().Perm() != 0o640 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
}
