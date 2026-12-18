package config

import "testing"

// The Mac app mirrors DefaultKeymap in Keymap.swift. The v2 shell has one way to start work (new is New request)
// and no key may stay bound to an action the app no longer has.
func TestDefaultKeymapMatchesTheBusinessShell(t *testing.T) {
	km := DefaultKeymap()
	for _, removed := range []string{"quick", "newWork", "new_background"} {
		if _, ok := km[removed]; ok {
			t.Errorf("action %q was removed from the app but is still bound to %v", removed, km[removed])
		}
	}
	for action, want := range map[string][]string{
		"new":         {"n", "cmd+n"},
		"new_session": {"N", "shift+cmd+n"},
		"developer":   {"shift+cmd+u"},
	} {
		got := km[action]
		if len(got) != len(want) {
			t.Errorf("%s: got %v, want %v", action, got, want)
			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%s: got %v, want %v", action, got, want)
			}
		}
	}
}

func TestDefaultKeymapBindsEachKeyOnce(t *testing.T) {
	seen := map[string]string{}
	for action, keys := range DefaultKeymap() {
		for _, k := range keys {
			if other, dup := seen[k]; dup {
				t.Errorf("key %q is bound to both %s and %s", k, other, action)
			}
			seen[k] = action
		}
	}
}
