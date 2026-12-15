package memory

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

// Wire merges aimessage hooks into Claude settings and writes Grok's hook file.
// Commands no-op unless AIMESSAGE_SESSION is set, except the memory MCP entry.
// AIMESSAGE_NO_WIRE=1 makes it a no-op, and an unstable or missing exe is an
// error so no caller can write a temp path into the user's config.
func Wire(exe string) error {
	if os.Getenv("AIMESSAGE_NO_WIRE") == "1" {
		return nil
	}
	if err := checkExe(exe); err != nil {
		return err
	}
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
	if err := wireStatusLine(home, exe); err != nil {
		return err
	}
	if err := writeMCP(home, exe); err != nil {
		return err
	}
	return removeLegacy(home)
}

func writeGrokHook(home, exe string) error {
	dir := filepath.Join(home, ".grok", "hooks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	body := map[string]any{"hooks": hookGroups(exe)}
	raw, _ := json.MarshalIndent(body, "", "  ")
	return os.WriteFile(filepath.Join(dir, "aimessage.json"), raw, 0o600)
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

// ours reports whether a hook command invokes an aimessage binary's hook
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
	return isOurExe(exe) && strings.HasPrefix(rest, " hook ")
}

// stale reports whether a hook command has aimessage's form ("<exe>" hook
// <event>) but its binary is a test binary or an aimessage binary that no
// longer exists. Other hooks
// are never stale, whatever they point at.
func stale(command string) bool {
	command = strings.TrimSpace(command)
	if !strings.HasPrefix(command, `"`) {
		return false
	}
	end := strings.Index(command[1:], `"`)
	if end < 0 || !strings.HasPrefix(command[end+2:], " hook ") {
		return false
	}
	exe := command[1 : end+1]
	if strings.HasSuffix(filepath.Base(exe), ".test") {
		return true
	}
	if !isOurExe(exe) || !filepath.IsAbs(exe) {
		return false
	}
	_, err := statExe(exe)
	return os.IsNotExist(err)
}

// stripOurs removes aimessage entries from one event's group list, keeping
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
				if c, _ := m["command"].(string); ours(c) || stale(c) {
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
	return editClaudeRoot(home, create, func(root map[string]any) {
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
	})
}

// editClaudeRoot is editClaude over the whole settings object.
func editClaudeRoot(home string, create bool, edit func(root map[string]any)) error {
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
	edit(root)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".aimessage.tmp"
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

// Unwire removes aimessage's hooks from Claude settings and Grok's hook file.
// Its memory MCP entries go too. Other hooks and servers are kept.
func Unwire() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(home, ".grok", "hooks", "aimessage.json")); err != nil && !os.IsNotExist(err) {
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
	if err := unwireStatusLine(home); err != nil {
		return err
	}
	if err := removeMCP(home); err != nil {
		return err
	}
	return removeLegacy(home)
}

const mcpName = "aimessage-memory"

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
	tmp := path + ".aimessage.tmp"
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

// Wired reports whether Grok's hook file, Claude's hooks and both memory MCP
// entries already point at exe. It reads only; a missing or stale piece, or
// an unreadable file, reads as not wired.
func Wired(exe string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	return grokWired(home, exe) && claudeWired(home, exe) && mcpWired(home, exe) && !hasLegacy(home)
}

func readJSON(path string) (map[string]any, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var root map[string]any
	if json.Unmarshal(b, &root) != nil {
		return nil, false
	}
	return root, true
}

func grokWired(home, exe string) bool {
	got, ok := readJSON(filepath.Join(home, ".grok", "hooks", "aimessage.json"))
	if !ok {
		return false
	}
	raw, _ := json.Marshal(map[string]any{"hooks": hookGroups(exe)})
	var want map[string]any
	_ = json.Unmarshal(raw, &want)
	return reflect.DeepEqual(got, want)
}

func claudeWired(home, exe string) bool {
	root, ok := readJSON(filepath.Join(home, ".claude", "settings.json"))
	if !ok {
		return false
	}
	hooks, _ := root["hooks"].(map[string]any)
	for event, v := range hookGroups(exe) {
		want := v.([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)["command"].(string)
		found := false
		groups, _ := hooks[event].([]any)
		for _, g := range groups {
			grp, _ := g.(map[string]any)
			entries, _ := grp["hooks"].([]any)
			for _, e := range entries {
				if m, ok := e.(map[string]any); ok && m["command"] == want {
					found = true
				}
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func mcpWired(home, exe string) bool {
	for _, path := range mcpPaths(home) {
		root, ok := readJSON(path)
		if !ok {
			return false
		}
		servers, _ := root["mcpServers"].(map[string]any)
		entry, _ := servers[mcpName].(map[string]any)
		args, _ := entry["args"].([]any)
		if entry["command"] != exe || len(args) != 1 || args[0] != "mcp" {
			return false
		}
	}
	return true
}

// IsPreview reports whether exe is inside an "AiMessage Preview.app" bundle.
// A preview never wires global config; the installed app's entries serve it.
func IsPreview(exe string) bool {
	return strings.Contains(exe, "AiMessage Preview.app/")
}

// wireStatusLine points Claude's status line at `aimessage statusline`, which
// reports the real usage limits to the app. Claude has one status line slot,
// so one the user set up themselves is left alone.
func wireStatusLine(home, exe string) error {
	return editClaudeRoot(home, true, func(root map[string]any) {
		if cur, ok := root["statusLine"].(map[string]any); ok {
			if c, _ := cur["command"].(string); !ourStatusLine(c) {
				return
			}
		} else if root["statusLine"] != nil {
			return
		}
		root["statusLine"] = map[string]any{"type": "command", "command": fmt.Sprintf("%q statusline", exe)}
	})
}

func unwireStatusLine(home string) error {
	return editClaudeRoot(home, false, func(root map[string]any) {
		if cur, ok := root["statusLine"].(map[string]any); ok {
			if c, _ := cur["command"].(string); ourStatusLine(c) {
				delete(root, "statusLine")
			}
		}
	})
}

// ourStatusLine reports whether a status line command is aimessage's.
func ourStatusLine(command string) bool {
	command = strings.TrimSpace(command)
	if strings.HasPrefix(command, `"`) {
		end := strings.Index(command[1:], `"`)
		if end < 0 {
			return false
		}
		return strings.TrimSpace(command[end+2:]) == "statusline" && isAiMessageExe(command[1:end+1])
	}
	f := strings.Fields(command)
	return len(f) == 2 && f[1] == "statusline" && isAiMessageExe(f[0])
}

// OurStatusLine reports whether a status line command is aimessage's.
func OurStatusLine(command string) bool { return ourStatusLine(command) }

func isAiMessageExe(exe string) bool { return isOurExe(exe) }
