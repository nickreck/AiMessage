package hooks

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMergeSettingsAddsGuardBesideBuiltInHooks(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	base := ClaudeSettings("/bin/aimessage")
	baseJSON, _ := json.Marshal(base)
	merged := MergeSettings(base, map[string]any{
		"permissions": map[string]any{"deny": []any{"Edit"}},
		"sandbox":     map[string]any{"enabled": true},
	})
	merged = MergeSettings(merged, GuardSettings("/bin/aimessage"))
	pre := merged["hooks"].(map[string]any)["PreToolUse"].([]any)
	if len(pre) != 2 {
		t.Fatalf("PreToolUse has %d entries, want the built-in one and the guard", len(pre))
	}
	raw, _ := json.Marshal(pre)
	if !strings.Contains(string(raw), "hook tool-start") || !strings.Contains(string(raw), "hook guard-readonly") {
		t.Errorf("PreToolUse = %s", raw)
	}
	if merged["sandbox"].(map[string]any)["enabled"] != true {
		t.Error("sandbox missing")
	}
	if _, ok := merged["hooks"].(map[string]any)["Stop"]; !ok {
		t.Error("Stop hook lost")
	}
	after, _ := json.Marshal(base)
	if string(after) != string(baseJSON) {
		t.Error("MergeSettings changed its base")
	}
	if got := MergeSettings(base, nil); len(got) != len(base) {
		t.Error("nil extra changed the settings")
	}
}
