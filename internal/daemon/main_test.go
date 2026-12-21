package daemon

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain runs the tests as parallel processes when it can, and otherwise points HOME at a throwaway dir so no test can write the real
// ~/.claude, ~/.claude.json or ~/.grok config.
func TestMain(m *testing.M) {
	if code, ok := runSharded(); ok { // see shard_test.go
		os.Exit(code)
	}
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
	os.Setenv("GUILD_NO_PLAN_POLL", "1") // tests must not run the real grok
	os.Setenv("GUILD_NO_CURSOR_MIGRATE", "1")
	os.Setenv("GUILD_NO_DEFAULT_RUBRICS", "1") // the rubrics that ship are tested in internal/rubrics
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
