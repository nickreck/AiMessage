package hooks

import "fmt"

// GuardSettings is what a read-only session adds to its settings: the guard as a PreToolUse hook
// for every tool, subagents included. verify picks the reviewer's guard (GuardVerifyCommand).
func GuardSettings(exe string, verify bool) map[string]any {
	command := GuardCommand
	if verify {
		command = GuardVerifyCommand
	}
	return map[string]any{"hooks": map[string]any{
		"PreToolUse": []any{map[string]any{
			"matcher": "*",
			"hooks":   []any{map[string]any{"type": "command", "command": fmt.Sprintf("%q hook %s", exe, command)}},
		}},
	}}
}

// MergeSettings returns base with extra merged in: objects merge key by key, lists are joined
// (so extra hooks run beside the built-in ones), anything else in extra replaces base. Neither
// argument is changed.
func MergeSettings(base, extra map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(extra))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = mergeValue(out[k], v)
	}
	return out
}

func mergeValue(a, b any) any {
	switch bv := b.(type) {
	case map[string]any:
		if av, ok := a.(map[string]any); ok {
			return MergeSettings(av, bv)
		}
	case []any:
		if av, ok := a.([]any); ok {
			return append(append([]any(nil), av...), bv...)
		}
	}
	return b
}
