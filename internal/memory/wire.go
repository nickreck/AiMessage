package memory

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Wire merges agentctl hooks into Claude settings and writes Grok's hook file.
// Commands no-op unless AGENTCTL_SESSION is set, except the memory MCP entry.
func Wire(exe string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if err := writeGrokHook(home, exe); err != nil {
		return err
	}
	if err := mergeClaude(home, exe); err != nil {
		return err
	}
	return writeMCP(home, exe)
}

func writeGrokHook(home, exe string) error {
	dir := filepath.Join(home, ".grok", "hooks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	body := map[string]any{"hooks": hookGroups(exe)}
	raw, _ := json.MarshalIndent(body, "", "  ")
	return os.WriteFile(filepath.Join(dir, "agentctl.json"), raw, 0o600)
}

func hookGroups(exe string) map[string]any {
	cmd := func(event string) string { return fmt.Sprintf("%q hook %s", exe, event) }
	one := func(event string) []any {
		return []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": cmd(event)}}}}
	}
	return map[string]any{
		"SessionStart":     one("context"),
		"UserPromptSubmit": one("prompt"),
		"PreToolUse":       one("working"),
		"Stop":             one("stop"),
		"PreCompact":       one("capture"),
		"SessionEnd":       one("capture"),
		"Notification":     one("approval"),
	}
}

// ours reports whether a hook command invokes an agentctl binary's hook
// subcommand, whatever path the binary lives at now.
func ours(command string) bool {
	command = strings.TrimSpace(command)
	var exe, rest string
	if strings.HasPrefix(command, `"`) {
		end := strings.Index(command[1:], `"`)
		if end < 0 {
			return false
		}
		exe, rest = command[1:end+1], command[end+2:]
	} else {
		exe, rest, _ = strings.Cut(command, " ")
		rest = " " + rest
	}
	return strings.Contains(filepath.Base(exe), "agentctl") && strings.HasPrefix(rest, " hook ")
}

// stripOurs removes agentctl entries from one event's group list, keeping
// every other group and entry (and any unknown fields) untouched.
func stripOurs(groups any) []any {
	list, _ := groups.([]any)
	out := make([]any, 0, len(list))
	for _, g := range list {
		grp, ok := g.(map[string]any)
		if !ok {
			out = append(out, g)
			continue
		}
		entries, ok := grp["hooks"].([]any)
		if !ok {
			out = append(out, g)
			continue
		}
		kept := make([]any, 0, len(entries))
		for _, e := range entries {
			if m, ok := e.(map[string]any); ok {
				if c, _ := m["command"].(string); ours(c) {
					continue
				}
			}
			kept = append(kept, e)
		}
		if len(kept) == 0 {
			continue
		}
		grp["hooks"] = kept
		out = append(out, grp)
	}
	return out
}

// editClaude loads settings.json, lets edit change its hooks map, and writes
// it back. Unknown keys are preserved; an unparseable file is left alone.
func editClaude(home string, create bool, edit func(hooks map[string]any)) error {
	path := filepath.Join(home, ".claude", "settings.json")
	root := map[string]any{}
	b, err := os.ReadFile(path)
	switch {
	case err == nil && len(strings.TrimSpace(string(b))) > 0:
		if err := json.Unmarshal(b, &root); err != nil {
			return fmt.Errorf("%s is not valid JSON, leaving it unchanged: %w", path, err)
		}
	case err != nil && !os.IsNotExist(err):
		return err
	case err != nil && !create:
		return nil
	}
	hooks, _ := root["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
	}
	edit(hooks)
	if len(hooks) == 0 {
		delete(root, "hooks")
	} else {
		root["hooks"] = hooks
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".agentctl.tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func mergeClaude(home, exe string) error {
	return editClaude(home, true, func(hooks map[string]any) {
		for k, v := range hooks {
			if rest := stripOurs(v); len(rest) > 0 {
				hooks[k] = rest
			} else {
				delete(hooks, k)
			}
		}
		for k, v := range hookGroups(exe) {
			existing, _ := hooks[k].([]any)
			hooks[k] = append(existing, v.([]any)...)
		}
	})
}

// Unwire removes agentctl's hooks from Claude settings and Grok's hook file.
// Its memory MCP entries go too. Other hooks and servers are kept.
func Unwire() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(home, ".grok", "hooks", "agentctl.json")); err != nil && !os.IsNotExist(err) {
		return err
	}
	err = editClaude(home, false, func(hooks map[string]any) {
		for k, v := range hooks {
			if rest := stripOurs(v); len(rest) > 0 {
				hooks[k] = rest
			} else {
				delete(hooks, k)
			}
		}
	})
	if err != nil {
		return err
	}
	return removeMCP(home)
}

const mcpName = "agentctl-memory"

// editMCP loads a JSON file with an mcpServers object, lets edit change that
// object, and writes the result atomically. Unknown keys are preserved and an
// invalid file is refused. A missing file is created only when create is set;
// when removing (create unset) an emptied mcpServers is dropped.
func editMCP(path string, create bool, edit func(servers map[string]any)) error {
	root := map[string]any{}
	b, err := os.ReadFile(path)
	switch {
	case err == nil && len(strings.TrimSpace(string(b))) > 0:
		if err := json.Unmarshal(b, &root); err != nil {
			return fmt.Errorf("%s is not valid JSON, leaving it unchanged: %w", path, err)
		}
	case err != nil && !os.IsNotExist(err):
		return err
	case err != nil && !create:
		return nil
	}
	servers, _ := root["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	edit(servers)
	if len(servers) == 0 && !create {
		delete(root, "mcpServers")
	} else {
		root["mcpServers"] = servers
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".agentctl.tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func mcpPaths(home string) []string {
	return []string{filepath.Join(home, ".claude.json"), filepath.Join(home, ".grok", "mcp.json")}
}

func writeMCP(home, exe string) error {
	for _, path := range mcpPaths(home) {
		err := editMCP(path, true, func(servers map[string]any) {
			servers[mcpName] = map[string]any{"command": exe, "args": []string{"mcp"}}
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func removeMCP(home string) error {
	for _, path := range mcpPaths(home) {
		if err := editMCP(path, false, func(servers map[string]any) { delete(servers, mcpName) }); err != nil {
			return err
		}
	}
	return nil
}

// IsPreview reports whether exe is inside an "Agentctl Preview.app" bundle.
func IsPreview(exe string) bool {
	return strings.Contains(exe, "Agentctl Preview.app/")
}

// NeedsWire reports whether Claude's memory MCP entry is missing or points at
// a binary that no longer exists, so the memory server cannot start.
func NeedsWire(home string) bool {
	b, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil {
		return true
	}
	var root struct {
		Servers map[string]struct {
			Command string `json:"command"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal(b, &root) != nil {
		return false // unreadable: Wire would refuse it anyway
	}
	entry, ok := root.Servers[mcpName]
	if !ok || entry.Command == "" {
		return true
	}
	_, err = os.Stat(entry.Command)
	return err != nil
}

// EnsureWired wires hooks and the MCP server when memory is on but its entry
// is missing or broken. It reports whether it wired. A preview build never does.
func EnsureWired(exe string) (bool, error) {
	if IsPreview(exe) {
		return false, nil
	}
	home, err := os.UserHomeDir()
	if err != nil || !NeedsWire(home) {
		return false, err
	}
	return true, Wire(exe)
}
