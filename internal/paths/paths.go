// Package paths resolves agentctl's on-disk layout.
package paths

import (
	"os"
	"path/filepath"
)

// Home is the configuration and data directory.
// AGENTCTL_HOME overrides the default ~/.agentctl.
func Home() string {
	if v := os.Getenv("AGENTCTL_HOME"); v != "" {
		return v
	}
	dir, err := os.UserHomeDir()
	if err != nil {
		return ".agentctl"
	}
	return filepath.Join(dir, ".agentctl")
}

// DB is the application database (sessions, settings, usage).
func DB() string { return filepath.Join(Home(), "agentctl.db") }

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

// Worktrees is the root for per-session git worktrees.
func Worktrees() string { return filepath.Join(Home(), "worktrees") }

// ChatDir is the working directory for sessions that have no repository.
func ChatDir() string { return filepath.Join(Home(), "chat") }

// Pricing is the optional model price table.
func Pricing() string { return filepath.Join(Home(), "pricing.json") }

// StateDir holds hook dedupe files and other runtime state.
func StateDir() string { return filepath.Join(Home(), "state") }

// Ensure creates the directories the daemon needs.
func Ensure() error {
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
