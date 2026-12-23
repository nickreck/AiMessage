//go:build integration

package store

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/nickreck/guild/internal/config"
)

// storedKeymap reads the keymap of the saved settings document as it is in the database.
func storedKeymap(t *testing.T, s *Store) (map[string][]string, int) {
	t.Helper()
	var raw string
	if err := s.DB.QueryRow(`SELECT value FROM settings WHERE key = 'config'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Version int                 `json:"version"`
		Keymap  map[string][]string `json:"keymap"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Keymap, doc.Version
}

func putRawConfig(t *testing.T, s *Store, doc map[string]any) {
	t.Helper()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO settings(key, value) VALUES('config', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, string(raw)); err != nil {
		t.Fatal(err)
	}
}

// oldGoKeymap and oldMacKeymap are the defaults before version 3; a config saved once held the Go
// one in full, and the Mac app's Reset wrote its own entries over it.
var oldGoKeymap = map[string][]string{
	"new": {"n", "cmd+n"}, "new_session": {"N", "shift+cmd+n"}, "developer": {"shift+cmd+u"}, "compare": {"v"},
	"view": {"shift+cmd+e"}, "open": {"enter", "l"}, "ship": {"p", "shift+cmd+g"}, "model": {"c", "shift+cmd+m"},
	"rename": {"e"}, "close": {"x"}, "history": {"h", "shift+cmd+y"}, "retry": {"f"}, "budget": {"b"}, "usage": {"u"},
	"analytics": {"t", "shift+cmd+t"}, "settings": {"s", "cmd+,"}, "refresh": {"r"}, "help": {"?", "cmd+/"},
	"quit": {"q", "cmd+q"}, "feedback": {"!"}, "memory": {"m"}, "todos": {"d", "shift+cmd+d"}, "doctor": {"shift+cmd+o"},
	"palette": {"cmd+k"}, "sidebar": {"\\", "cmd+\\"}, "back": {"ctrl+\\"}, "next": {"cmd+]"}, "prev": {"cmd+["},
	"search": {"/", "i"}, "down": {"j", "down"}, "up": {"k", "up"}, "top": {"gg", "home"}, "bottom": {"G", "end"},
	"half_down": {"ctrl+d", "pgdown"}, "half_up": {"ctrl+u", "pgup"}, "hints": {";"}, "command": {":"},
	"text_normal": {"esc", "ctrl+["},
}

var oldMacOnly = map[string][]string{"new_background": {"N", "shift+cmd+n"}, "quick": {"a", "shift+cmd+k"}}

func oldStoredKeymap() map[string][]string {
	km := map[string][]string{}
	for k, v := range oldGoKeymap {
		km[k] = v
	}
	for k, v := range oldMacOnly {
		km[k] = v
	}
	return km
}

func TestLoadConfigMigratesAnOldFullKeymapToNoOverrides(t *testing.T) {
	s := openTest(t)
	putRawConfig(t, s, map[string]any{"version": 2, "work_autonomy": 3, "keymap": oldStoredKeymap()})
	c, err := s.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.Version != 3 || len(c.Keymap) != 0 || c.WorkAutonomy != 3 {
		t.Fatalf("loaded version %d autonomy %d keymap %v", c.Version, c.WorkAutonomy, c.Keymap)
	}
	if !reflect.DeepEqual(c.EffectiveKeymap(), config.PresetKeymap(config.KeyStyleVim)) {
		t.Fatal("an upgraded install without customisations must get the Vim preset")
	}
	if err := s.SaveConfig(c); err != nil {
		t.Fatal(err)
	}
	if km, v := storedKeymap(t, s); len(km) != 0 || v != 3 {
		t.Fatalf("saved version %d keymap %v", v, km)
	}
}

func TestLoadConfigKeepsACustomisedBinding(t *testing.T) {
	s := openTest(t)
	km := oldStoredKeymap()
	km["down"] = []string{"ctrl+n"}
	km["quick"] = []string{"a", "alt+cmd+q"}
	putRawConfig(t, s, map[string]any{"version": 2, "keymap": km})
	c, err := s.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"down": {"ctrl+n"}, "quick": {"a", "alt+cmd+q"}}
	if !reflect.DeepEqual(c.Keymap, want) {
		t.Fatalf("overrides %v, want %v", c.Keymap, want)
	}
	if eff := c.EffectiveKeymap(); !slices.Equal(eff["down"], []string{"ctrl+n"}) || !slices.Equal(eff["close"], []string{"dd"}) {
		t.Fatalf("effective %v", eff)
	}
	if err := s.SaveConfig(c); err != nil {
		t.Fatal(err)
	}
	if got, _ := storedKeymap(t, s); !reflect.DeepEqual(got, want) {
		t.Fatalf("saved %v, want %v", got, want)
	}
}

// A new install and a config without a keymap save no bindings: the preset is never written.
func TestSaveConfigWritesNoPresetBindings(t *testing.T) {
	for _, style := range []string{"", config.KeyStyleVim, config.KeyStyleClassic} {
		s := openTest(t)
		c, err := s.LoadConfig() // nothing stored: the defaults
		if err != nil {
			t.Fatal(err)
		}
		c.KeyStyle = style
		c.Keymap = config.PresetKeymap(style) // even a full preset handed in is dropped
		if err := s.SaveConfig(c); err != nil {
			t.Fatal(err)
		}
		if km, _ := storedKeymap(t, s); len(km) != 0 {
			t.Fatalf("%q: saved %v", style, km)
		}
		c, err = s.LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SaveConfig(c); err != nil {
			t.Fatal(err)
		}
		if km, _ := storedKeymap(t, s); len(km) != 0 {
			t.Fatalf("%q: load then save wrote %v", style, km)
		}
		if !reflect.DeepEqual(c.EffectiveKeymap(), config.PresetKeymap(style)) {
			t.Fatalf("%q: effective keymap is not the preset", style)
		}
	}
	s := openTest(t)
	putRawConfig(t, s, map[string]any{"version": 3, "keymap": nil})
	c, err := s.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.Keymap == nil || len(c.Keymap) != 0 {
		t.Fatalf("null keymap loaded as %#v", c.Keymap)
	}
}
