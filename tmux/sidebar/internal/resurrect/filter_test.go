package resurrect

import (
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
		{"base", "1", "1", "%6"},
		{"base", "1", "3", "%7"},
		{"base", "2", "1", "%2"},
	}
	out := Filter(in, refs)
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
	if Filter(in, nil) != in {
		t.Fatal("changed")
	}
}
