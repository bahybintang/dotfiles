package fuzzy

import (
	"sort"
	"strings"
	"testing"
)

func score(text, q string) int {
	s, _, ok := Fields([]string{text}, Parse(q))
	if !ok {
		return -1
	}
	return s
}

// Word starts and consecutive runs beat scattered letters; a missing
// letter is no match.
func TestFieldRanking(t *testing.T) {
	names := []string{"payments pod debug", "dotfiles shell review", "kubectl helm check", "pod payments", "plain old dog"}
	ranked := append([]string(nil), names...)
	sort.SliceStable(ranked, func(i, j int) bool { return score(ranked[i], "pod") > score(ranked[j], "pod") })
	if ranked[0] != "pod payments" && ranked[0] != "payments pod debug" {
		t.Errorf("pod ranked %v", ranked)
	}
	if score("plain old dog", "pod") >= score("payments pod debug", "pod") {
		t.Error("scattered beat a word")
	}
	if score("dotfiles shell review", "xyz") != -1 {
		t.Error("no match matched")
	}
	if score("kubectl helm check", "kh") <= score("kubectl helm check", "lc") {
		t.Error("word starts should win")
	}
	// Smart case.
	if score("Payments", "pay") < 0 || score("payments", "Pay") >= 0 {
		t.Error("smart case")
	}
	// Exact.
	if score("payments", "'pmt") >= 0 || score("payments", "'pay") < 0 {
		t.Error("exact")
	}
}

func TestFieldPositions(t *testing.T) {
	_, pos, ok := Field("dotfiles shell review", Parse("shrev")[0])
	if !ok || len(pos) != 5 {
		t.Fatalf("%v %v", pos, ok)
	}
	r := []rune("dotfiles shell review")
	got := ""
	for _, p := range pos {
		got += string(r[p])
	}
	if got != "shrev" || pos[0] != 9 || pos[2] != 15 {
		t.Errorf("positions %v (%q)", pos, got)
	}
	for i := 1; i < len(pos); i++ {
		if pos[i] <= pos[i-1] {
			t.Errorf("not increasing %v", pos)
		}
	}
}

// Long text: every term in one line, as a substring or word-prefix chain
// with a capped span; scattered letters across a line do not match.
func TestLine(t *testing.T) {
	terms := Parse("pay pod")
	if _, _, ok := Line("kubectl -n payments-api get pod", terms); !ok {
		t.Error("terms in one line")
	}
	if _, _, ok := Line("kubectl get payments", terms); ok {
		t.Error("a missing term matched")
	}
	if _, _, ok := Line("speak away happy", Parse("payp")); ok {
		t.Error("scattered letters matched")
	}
	_, pos, ok := Line("git push origin feature", Parse("gpo"))
	if ok {
		t.Errorf("word-prefix chain beyond its span matched %v", pos)
	}
	if _, pos, ok := Line("payments-api", Parse("payapi")); !ok || len(pos) != 6 {
		t.Errorf("prefix chain: %v %v", pos, ok)
	}
	// A substring outranks a prefix chain.
	a, _, _ := Line("deploy payapi now", Parse("payapi"))
	b, _, _ := Line("payments-api", Parse("payapi"))
	if a <= b {
		t.Errorf("substring %d chain %d", a, b)
	}
}

func TestSnippetAndMask(t *testing.T) {
	line := strings.Repeat("a", 50) + "NEEDLE" + strings.Repeat("b", 50)
	s, pos := Snippet(line, []int{50, 51, 52, 53, 54, 55}, 20)
	if len([]rune(s)) != 20 || !strings.Contains(s, "NEEDLE") || !strings.HasPrefix(s, "…") || !strings.HasSuffix(s, "…") {
		t.Errorf("snippet %q", s)
	}
	r := []rune(s)
	if len(pos) != 6 || string(r[pos[0]]) != "N" {
		t.Errorf("positions %v in %q", pos, s)
	}
	m := MaskBlobs("token " + strings.Repeat("ab12", 10) + " and a1b2c3d4e5f60718293a4b5c6d7e8f90aa end short")
	if strings.Contains(m, "ab12ab12ab12") || strings.Contains(m, "c3d4e5f6") || !strings.Contains(m, "short") || !strings.Contains(m, "token") {
		t.Errorf("mask %q", m)
	}
}
