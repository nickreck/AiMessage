// Package paths resolves aimessage's on-disk layout.
package paths

import (
	"os"
	"path/filepath"
	"strings"
)

// Home is the configuration and data directory.
// AIMESSAGE_HOME overrides the default ~/.aimessage.
func Home() string {
	if v := os.Getenv("AIMESSAGE_HOME"); v != "" {
		return v
	}
	dir, err := os.UserHomeDir()
	if err != nil {
		return ".aimessage"
	}
	return filepath.Join(dir, ".aimessage")
}

// DB is the application database (sessions, settings, usage).
func DB() string { return filepath.Join(Home(), "aimessage.db") }

// MemoryDB is the memory graph database.
func MemoryDB() string { return filepath.Join(Home(), "memory", "memory.db") }

// MemoryDir holds the memory database and downloaded embedding models.
func MemoryDir() string { return filepath.Join(Home(), "memory") }

// Socket is the daemon's Unix socket.
func Socket() string { return filepath.Join(Home(), "daemon", "daemon.sock") }

// LogDir holds the daemon's log files.
func LogDir() string { return filepath.Join(Home(), "logs") }

// DaemonLog is the daemon's current log file; older ones are daemon.log.1 and .2.
func DaemonLog() string { return filepath.Join(LogDir(), "daemon.log") }

// HookLog is where hook commands record their own errors, so a failure never
// reaches the agent that ran the hook.
func HookLog() string { return filepath.Join(LogDir(), "hooks.log") }

// Worktrees is the root for per-session git worktrees.
func Worktrees() string { return filepath.Join(Home(), "worktrees") }

// ChatDir is the working directory for sessions that have no repository.
func ChatDir() string { return filepath.Join(Home(), "chat") }

// Pricing is the optional model price table.
func Pricing() string { return filepath.Join(Home(), "pricing.json") }

// StateDir holds hook dedupe files and other runtime state.
func StateDir() string { return filepath.Join(Home(), "state") }

// Ensure creates the directories the daemon needs, after moving the folder of the product's
// earlier name into place if that is still where the data is.
func Ensure() error {
	if _, err := MigrateLegacyHome(); err != nil {
		return err
	}
	for _, d := range []string{
		Home(),
		filepath.Join(Home(), "daemon"),
		filepath.Join(Home(), "memory"),
		LogDir(),
		Worktrees(),
		ChatDir(),
		StateDir(),
	} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// WidenPath adds the usual install locations for claude, grok, gh, git, and
// brew. A daemon launched by the Mac app inherits launchd's minimal PATH.
func WidenPath() {
	home, _ := os.UserHomeDir()
	have := map[string]bool{}
	parts := filepath.SplitList(os.Getenv("PATH"))
	for _, p := range parts {
		have[p] = true
	}
	for _, p := range []string{
		"/opt/homebrew/bin", "/opt/homebrew/sbin", "/usr/local/bin",
		filepath.Join(home, ".local", "bin"), filepath.Join(home, ".claude", "local"),
		filepath.Join(home, ".grok", "bin"), filepath.Join(home, ".bun", "bin"),
		filepath.Join(home, ".npm-global", "bin"), "/usr/bin", "/bin", "/usr/sbin", "/sbin",
	} {
		if !have[p] {
			parts = append(parts, p)
			have[p] = true
		}
	}
	_ = os.Setenv("PATH", strings.Join(parts, string(filepath.ListSeparator)))
	if os.Getenv("SHELL") == "" {
		_ = os.Setenv("SHELL", "/bin/zsh")
	}
}
