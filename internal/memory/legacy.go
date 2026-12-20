package memory

import (
	"os"
	"path/filepath"
	"strings"
)

// This product was called agentctl, then aimessage, before it was Guild. Hooks, files and MCP
// entries written under an old name are in the user's Claude and Grok config, and the old app's
// binary is about to be replaced: left alone they would point at nothing, and every agent start
// would report a failing hook. Wiring removes them.
var (
	// legacyNames are the old binary and hook-file names, newest first.
	legacyNames = []string{"aimessage", "agentctl"}
	// legacyMCPs are the memory MCP servers the old names registered.
	legacyMCPs = []string{"aimessage-memory", "agentctl-memory"}
)

// isOurExe reports whether a binary is this product's, under its current or an old name.
func isOurExe(exe string) bool {
	base := filepath.Base(exe)
	return strings.Contains(base, "guild") || isLegacyExe(exe)
}

// hookExe is the binary of a hook command written as `"<exe>" hook EVENT`, or as a bare path.
func hookExe(command string) string {
	command = strings.TrimSpace(command)
	if strings.HasPrefix(command, `"`) {
		if end := strings.Index(command[1:], `"`); end >= 0 {
			return command[1 : end+1]
		}
		return ""
	}
	exe, _, _ := strings.Cut(command, " ")
	return exe
}

func isLegacyExe(exe string) bool {
	base := filepath.Base(exe)
	for _, name := range legacyNames {
		if strings.Contains(base, name) {
			return true
		}
	}
	return false
}

// removeLegacy deletes what the old name left behind: Grok's hook file and the old memory MCP entry.
// Claude's old hooks and status line are replaced by the normal wiring, which recognises them.
func removeLegacy(home string) error {
	for _, name := range legacyNames {
		if err := os.Remove(filepath.Join(home, ".grok", "hooks", name+".json")); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	for _, path := range mcpPaths(home) {
		if err := editMCP(path, false, func(servers map[string]any) {
			for _, name := range legacyMCPs {
				delete(servers, name)
			}
		}); err != nil {
			return err
		}
	}
	return nil
}

// hasLegacy reports whether anything wired under the old name is still in the user's config.
func hasLegacy(home string) bool {
	for _, name := range legacyNames {
		if _, err := os.Stat(filepath.Join(home, ".grok", "hooks", name+".json")); err == nil {
			return true
		}
	}
	for _, path := range mcpPaths(home) {
		if root, ok := readJSON(path); ok {
			servers, _ := root["mcpServers"].(map[string]any)
			for _, name := range legacyMCPs {
				if servers[name] != nil {
					return true
				}
			}
		}
	}
	root, ok := readJSON(filepath.Join(home, ".claude", "settings.json"))
	if !ok {
		return false
	}
	if cur, ok := root["statusLine"].(map[string]any); ok {
		if c, _ := cur["command"].(string); isLegacyExe(hookExe(c)) && ourStatusLine(c) {
			return true
		}
	}
	hooks, _ := root["hooks"].(map[string]any)
	for _, groups := range hooks {
		list, _ := groups.([]any)
		for _, g := range list {
			grp, _ := g.(map[string]any)
			entries, _ := grp["hooks"].([]any)
			for _, e := range entries {
				if m, ok := e.(map[string]any); ok {
					if c, _ := m["command"].(string); ours(c) && isLegacyExe(hookExe(c)) {
						return true
					}
				}
			}
		}
	}
	return false
}
