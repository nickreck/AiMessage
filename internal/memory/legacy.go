package memory

import (
	"os"
	"path/filepath"
	"strings"
)

// This product was called agentctl before it was AiMessage. Hooks, files and MCP
// entries written under the old name are in the user's Claude and Grok config, and
// the old app's binary is about to be replaced: left alone they would point at
// nothing, and every agent start would report a failing hook. Wiring removes them.
const (
	legacyName = "agentctl"
	legacyMCP  = "agentctl-memory"
)

// isOurExe reports whether a binary is this product's, under its current or its old name.
func isOurExe(exe string) bool {
	base := filepath.Base(exe)
	return strings.Contains(base, "aimessage") || strings.Contains(base, legacyName)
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
	return strings.Contains(filepath.Base(exe), legacyName)
}

// removeLegacy deletes what the old name left behind: Grok's hook file and the old memory MCP entry.
// Claude's old hooks and status line are replaced by the normal wiring, which recognises them.
func removeLegacy(home string) error {
	if err := os.Remove(filepath.Join(home, ".grok", "hooks", legacyName+".json")); err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, path := range mcpPaths(home) {
		if err := editMCP(path, false, func(servers map[string]any) { delete(servers, legacyMCP) }); err != nil {
			return err
		}
	}
	return nil
}

// hasLegacy reports whether anything wired under the old name is still in the user's config.
func hasLegacy(home string) bool {
	if _, err := os.Stat(filepath.Join(home, ".grok", "hooks", legacyName+".json")); err == nil {
		return true
	}
	for _, path := range mcpPaths(home) {
		if root, ok := readJSON(path); ok {
			if servers, _ := root["mcpServers"].(map[string]any); servers[legacyMCP] != nil {
				return true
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
