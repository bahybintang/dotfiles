package layout

import (
	"fmt"
	"testing"
)

func TestChecksumMatchesTmux(t *testing.T) {
	// Taken from a live tmux 3.8 %layout-change notification.
	if got := fmt.Sprintf("%04x", Checksum("120x30,0,0{3x30,0,0,2,50x30,4,0,0,65x30,55,0,1}")); got != "c908" {
		t.Fatalf("checksum %s, want c908", got)
	}
}

func TestRemoveLegacySpacer(t *testing.T) {
	in := "c908,120x30,0,0{3x30,0,0,2,50x30,4,0,0,65x30,55,0,1}"
	out, n, ok := RemovePanes(in, map[string]bool{"%2": true})
	body := "120x30,0,0{54x30,0,0,0,65x30,55,0,1}"
	want := fmt.Sprintf("%04x,%s", Checksum(body), body)
	if !ok || n != 1 || out != want {
		t.Fatalf("got %q %d %v, want %q", out, n, ok, want)
	}
}

func TestRemoveLegacyCollapsesToSinglePane(t *testing.T) {
	out, _, ok := RemovePanes("aaaa,120x30,0,0{3x30,0,0,6,116x30,4,0,5}", map[string]bool{"6": true})
	body := "120x30,0,0,5"
	if !ok || out != fmt.Sprintf("%04x,%s", Checksum(body), body) {
		t.Fatalf("got %q", out)
	}
}

func TestRemoveLegacyNested(t *testing.T) {
	// spacer | (top / bottom)
	in := "0000,120x30,0,0{3x30,0,0,9,116x30,4,0[116x15,4,0,1,116x14,4,16,2]}"
	out, _, ok := RemovePanes(in, map[string]bool{"9": true})
	body := "120x30,0,0[120x15,0,0,1,120x14,0,16,2]"
	if !ok || out != fmt.Sprintf("%04x,%s", Checksum(body), body) {
		t.Fatalf("got %q", out)
	}
}

func TestRemoveLegacyLastChild(t *testing.T) {
	in := "0000,120x30,0,0{60x30,0,0,1,59x30,61,0,2}"
	out, _, _ := RemovePanes(in, map[string]bool{"2": true})
	body := "120x30,0,0,1"
	if out != fmt.Sprintf("%04x,%s", Checksum(body), body) {
		t.Fatalf("got %q", out)
	}
}

func TestRemoveJSONSpacerAndFloatingSidebar(t *testing.T) {
	in := `{"V":2,"L":{"t":"h","w":120,"h":30,"x":0,"y":0,"c":[{"t":"p","w":3,"h":30,"x":0,"y":0,"i":0,"I":"%6"},{"t":"p","w":116,"h":30,"x":4,"y":0,"a":true,"i":1,"I":"%5"},{"t":"p","w":3,"h":30,"x":0,"y":0,"i":2,"z":0,"I":"%7"}]}}`
	out, n, ok := RemovePanes(in, map[string]bool{"%6": true, "%7": true})
	want := `{"V":2,"L":{"t":"p","w":120,"h":30,"x":0,"y":0,"a":true,"i":0,"I":"%5"}}`
	if !ok || n != 2 || out != want {
		t.Fatalf("got %s (%d %v)\nwant %s", out, n, ok, want)
	}
}

func TestRemoveJSONKeepsOthers(t *testing.T) {
	in := `{"V":2,"L":{"t":"h","w":120,"h":30,"x":0,"y":0,"c":[{"t":"p","w":3,"h":30,"x":0,"y":0,"i":0,"I":"%2"},{"t":"p","w":58,"h":30,"x":4,"y":0,"l":0,"i":1,"I":"%0"},{"t":"p","w":57,"h":30,"x":63,"y":0,"a":true,"i":2,"I":"%1"}]}}`
	out, _, ok := RemovePanes(in, map[string]bool{"%2": true})
	want := `{"V":2,"L":{"t":"h","w":120,"h":30,"x":0,"y":0,"c":[{"t":"p","w":62,"h":30,"x":0,"y":0,"l":0,"i":0,"I":"%0"},{"t":"p","w":57,"h":30,"x":63,"y":0,"a":true,"i":1,"I":"%1"}]}}`
	if !ok || out != want {
		t.Fatalf("got  %s\nwant %s", out, want)
	}
}

func TestRemoveNothingIsIdentity(t *testing.T) {
	in := `{"V":2,"L":{"t":"p","w":120,"h":30,"x":0,"y":0,"a":true,"i":0,"I":"%5"}}`
	out, n, ok := RemovePanes(in, map[string]bool{"%9": true})
	if !ok || n != 0 || out != in {
		t.Fatalf("got %s", out)
	}
}

func TestPaneIDs(t *testing.T) {
	got := PaneIDs("c908,120x30,0,0{3x30,0,0,2,50x30,4,0,0,65x30,55,0,1}")
	if fmt.Sprint(got) != "[2 0 1]" {
		t.Fatalf("got %v", got)
	}
}
