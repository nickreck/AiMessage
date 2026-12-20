package hooks

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain points HOME at a throwaway dir so no test, or daemon it starts, can
// write the real ~/.claude, ~/.claude.json or ~/.grok config.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "guild-test-home")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	// A test run from inside a Guild session inherits that session's GUILD_HOME, and paths.Home prefers
	// it to HOME: without this, tests that set no home of their own would use the real ~/.guild.
	os.Setenv("GUILD_HOME", filepath.Join(home, ".guild"))
	for _, k := range []string{"GUILD_SESSION", "GUILD_SOCK", "GUILD_CAPTURE"} {
		os.Unsetenv(k)
	}
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
