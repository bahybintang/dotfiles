package usage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Fixture is `cswap list --json` as cswap 0.26 prints it (emails and
// organisations are placeholders): an active account with spend and an
// alias, a dead one, one with fields missing or of the wrong type, and
// one without a number.
const Fixture = `{
 "schemaVersion": 1,
 "activeAccountNumber": 1,
 "accounts": [
  {"number": 1, "email": "someone@example.com", "organizationName": "Example Org", "alias": "work",
   "active": true, "usageStatus": "ok",
   "usage": {
    "fiveHour": {"pct": 19.0, "resetsAt": "2026-11-29T20:29:59+00:00", "countdown": "3h 30m", "clock": "Nov 30 03:29"},
    "sevenDay": {"pct": 12.0, "countdown": "5d 13h", "expectedPct": 20.8, "aheadOfPace": false, "willLastToReset": true},
    "spend": {"used": 46.47, "limit": 50.0, "pct": 92.94, "currency": "USD"},
    "scoped": [{"pct": 0.0, "name": "Fable"}]
   }},
  {"number": 2, "email": "other@example.com", "active": false, "usageStatus": "relogin_required", "usage": null,
   "lastGoodUsage": {"fiveHour": {"pct": 0.0}}},
  {"number": 3, "alias": "x@y.z", "active": "yes", "usageStatus": "ok",
   "usage": {"fiveHour": {"pct": "high"}, "sevenDay": {"pct": 91, "countdown": "<b>", "aheadOfPace": true}, "spend": {}}},
  {"email": "nonumber@example.com", "usage": {"fiveHour": {"pct": 5}}}
 ]
}`

func TestParse(t *testing.T) {
	a, err := Parse([]byte(Fixture))
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 3 {
		t.Fatalf("%d accounts: %+v", len(a), a)
	}
	one := a[0]
	if one.Number != 1 || !one.Active || one.Alias != "work" || one.Relogin || one.Five == nil || one.Five.Pct != 19 ||
		one.Five.Countdown != "3h30m" || one.Seven == nil || one.Seven.Pct != 12 || one.Seven.Ahead ||
		one.Spend == nil || *one.Spend != 92.94 {
		t.Errorf("account 1: %+v five %+v seven %+v", one, one.Five, one.Seven)
	}
	if two := a[1]; two.Number != 2 || !two.Relogin || two.Five != nil || two.Active {
		t.Errorf("account 2: %+v", two)
	}
	// Wrong types and missing keys: skipped, never a crash; an email-like
	// alias is not shown.
	if three := a[2]; three.Active || three.Alias != "" || three.Five != nil || three.Seven == nil ||
		three.Seven.Pct != 91 || !three.Seven.Ahead || three.Seven.Countdown != "" || three.Spend != nil {
		t.Errorf("account 3: %+v seven %+v", three, three.Seven)
	}
	for _, bad := range []string{"", "null", "[]", `{"accounts": 5}`, `{"accounts": [1, "x", null]}`} {
		if a, _ := Parse([]byte(bad)); len(a) != 0 {
			t.Errorf("%q: %+v", bad, a)
		}
	}
}

// Fetch runs the binary with list --json only, and times out.
func TestFetch(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "cswap")
	args := filepath.Join(dir, "args")
	os.WriteFile(bin, []byte("#!/bin/sh\necho \"$@\" > "+args+"\ncat <<'J'\n"+Fixture+"\nJ\n"), 0o755)
	a, err := Fetch(context.Background(), bin)
	if err != nil || len(a) != 3 {
		t.Fatalf("%v %+v", err, a)
	}
	if b, _ := os.ReadFile(args); strings.TrimSpace(string(b)) != "list --json" {
		t.Errorf("args %q", b)
	}
	if _, err := Fetch(context.Background(), ""); err == nil {
		t.Error("no binary: no error")
	}
	os.WriteFile(bin, []byte("#!/bin/sh\nexit 3\n"), 0o755)
	if _, err := Fetch(context.Background(), bin); err == nil {
		t.Error("exit 3: no error")
	}
}
