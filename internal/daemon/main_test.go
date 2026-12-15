package daemon

import (
	"os"
	"testing"
)

// TestMain points HOME at a throwaway dir so no test can write the real
// ~/.claude, ~/.claude.json or ~/.grok config.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "aimessage-test-home")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	os.Setenv("AIMESSAGE_NO_PLAN_POLL", "1") // tests must not run the real grok
	os.Setenv("AIMESSAGE_NO_CURSOR_MIGRATE", "1")
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
