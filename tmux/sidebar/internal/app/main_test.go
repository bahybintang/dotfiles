package app

import (
	"os"
	"testing"
)

// TestMain keeps every test away from the user's settings file and state
// folder: the sidebar saves settings on a toggle and logs its activity.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "sidebar-test-config")
	if err != nil {
		panic(err)
	}
	os.Setenv("XDG_CONFIG_HOME", dir)
	// The activity log and the other state files: never the user's.
	os.Setenv("TMPDIR", dir)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
