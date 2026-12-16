package memory

import (
	"os"
	"path/filepath"
)

// chromeEnv is the setting Claude Code reads to start with Claude in Chrome on, in a terminal
// as well as in AiMessage.
const chromeEnv = "CLAUDE_CODE_ENABLE_CFC"

// ClaudeChrome reports whether ~/.claude/settings.json turns Claude in Chrome on for every
// Claude Code session.
func ClaudeChrome() bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	root, ok := readJSON(filepath.Join(home, ".claude", "settings.json"))
	if !ok {
		return false
	}
	env, _ := root["env"].(map[string]any)
	return env[chromeEnv] == "1"
}

// SetClaudeChrome turns Claude in Chrome on for every Claude Code session by setting
// CLAUDE_CODE_ENABLE_CFC in ~/.claude/settings.json, or removes that setting. Other settings
// are kept.
func SetClaudeChrome(on bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return editClaudeRoot(home, on, func(root map[string]any) {
		env, _ := root["env"].(map[string]any)
		if on {
			if env == nil {
				env = map[string]any{}
			}
			env[chromeEnv] = "1"
			root["env"] = env
			return
		}
		if env == nil || env[chromeEnv] == nil {
			return
		}
		delete(env, chromeEnv)
		if len(env) == 0 {
			delete(root, "env")
		}
	})
}
