package hooks

import (
	"os"
	"testing"
)

// TestMain points HOME at a throwaway dir so no test, or daemon it starts, can
// write the real ~/.claude, ~/.claude.json or ~/.grok config.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "aimessage-test-home")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
