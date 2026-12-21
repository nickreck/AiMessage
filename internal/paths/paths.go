// Package paths resolves guild's on-disk layout.
package paths

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Home is the configuration and data directory.
// GUILD_HOME overrides the default ~/.guild.
func Home() string {
	if v := os.Getenv("GUILD_HOME"); v != "" {
		return v
	}
	dir, err := os.UserHomeDir()
	if err != nil {
		return ".guild"
	}
	return filepath.Join(dir, ".guild")
}

// DB is the application database (sessions, settings, usage).
func DB() string { return filepath.Join(Home(), "guild.db") }

// MemoryDB is the memory graph database.
func MemoryDB() string { return filepath.Join(Home(), "memory", "memory.db") }

// MemoryDir holds the memory database and downloaded embedding models.
func MemoryDir() string { return filepath.Join(Home(), "memory") }

// EvalDir holds the forecast evaluation database and the unpacked evaluation engine.
func EvalDir() string { return filepath.Join(Home(), "eval") }

// EvalDB is the forecast evaluation database: every forecast Guild made, kept unchanged.
func EvalDB() string { return filepath.Join(EvalDir(), "eval.db") }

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
	extra := []string{
		"/opt/homebrew/bin", "/opt/homebrew/sbin", "/usr/local/bin",
		filepath.Join(home, ".local", "bin"), filepath.Join(home, ".claude", "local"),
		filepath.Join(home, ".grok", "bin"), filepath.Join(home, ".bun", "bin"),
		filepath.Join(home, ".npm-global", "bin"), "/usr/bin", "/bin", "/usr/sbin", "/sbin",
	}
	if runtime.GOOS == "windows" {
		// Where the Claude Code, Git, GitHub CLI, Go and npm installers put their programs.
		extra = []string{
			filepath.Join(home, ".local", "bin"), filepath.Join(home, ".claude", "local"),
			filepath.Join(home, ".grok", "bin"), filepath.Join(home, ".bun", "bin"),
			filepath.Join(os.Getenv("APPDATA"), "npm"),
			filepath.Join(os.Getenv("ProgramFiles"), "Git", "cmd"),
			filepath.Join(os.Getenv("ProgramFiles"), "GitHub CLI"),
			filepath.Join(os.Getenv("ProgramFiles"), "Go", "bin"),
			filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "WinGet", "Links"),
		}
	}
	for _, p := range extra {
		if !have[p] {
			parts = append(parts, p)
			have[p] = true
		}
	}
	_ = os.Setenv("PATH", strings.Join(parts, string(filepath.ListSeparator)))
	if os.Getenv("SHELL") == "" && runtime.GOOS != "windows" {
		_ = os.Setenv("SHELL", "/bin/zsh")
	}
}
