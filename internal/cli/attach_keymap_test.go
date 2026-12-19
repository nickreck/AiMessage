package cli

import "testing"

// The detach key comes from the effective keymap: the key_style preset with the stored overrides.
func TestDetachKeyFromEffectiveKeymap(t *testing.T) {
	cases := []struct {
		style     string
		overrides map[string][]string
		want      byte
		label     string
	}{
		{"", nil, 0x1c, `Ctrl-\`},
		{"vim", map[string][]string{"close": {"x"}}, 0x1c, `Ctrl-\`},
		{"classic", nil, 0x1c, `Ctrl-\`},
		{"", map[string][]string{"back": {"ctrl+g"}}, 0x07, "Ctrl-G"},
		{"classic", map[string][]string{"back": {"cmd+b", "ctrl+]"}}, 0x1d, "Ctrl-]"},
		{"", map[string][]string{"back": {}}, 0x1c, `Ctrl-\`},
	}
	for _, c := range cases {
		if got, label := detachKeyFromSettings(c.style, c.overrides); got != c.want || label != c.label {
			t.Errorf("%q %v: got %#x %q, want %#x %q", c.style, c.overrides, got, label, c.want, c.label)
		}
	}
}
