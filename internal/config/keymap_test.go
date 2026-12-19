package config

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"
)

func readPreset(t *testing.T, file string) map[string][]string {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string][]string
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	return m
}

// The presets are the files the Mac app's tests read too; the Go side must return exactly them.
func TestPresetsAreTheSharedFiles(t *testing.T) {
	vim, classic := readPreset(t, "keymap_vim.json"), readPreset(t, "keymap_classic.json")
	if !reflect.DeepEqual(DefaultKeymap(), vim) || !reflect.DeepEqual(PresetKeymap(""), vim) || !reflect.DeepEqual(PresetKeymap(KeyStyleVim), vim) {
		t.Fatal("the default keymap is not keymap_vim.json")
	}
	if !reflect.DeepEqual(PresetKeymap(KeyStyleClassic), classic) {
		t.Fatal("the classic preset is not keymap_classic.json")
	}
	if !reflect.DeepEqual(Config{}.EffectiveKeymap(), vim) || !reflect.DeepEqual(Default().EffectiveKeymap(), vim) {
		t.Fatal("effective keymap of a new config is not the Vim preset")
	}
	if !reflect.DeepEqual(Config{KeyStyle: KeyStyleClassic}.EffectiveKeymap(), classic) {
		t.Fatal("effective keymap with key_style=classic is not the Classic preset")
	}
}

func TestPresetsBindEachKeyOnce(t *testing.T) {
	for _, style := range []string{KeyStyleVim, KeyStyleClassic} {
		seen := map[string]string{}
		for action, keys := range PresetKeymap(style) {
			if len(keys) == 0 {
				t.Errorf("%s: %s has no keys", style, action)
			}
			for _, k := range keys {
				if other, dup := seen[k]; dup {
					t.Errorf("%s: key %q is bound to both %s and %s", style, k, other, action)
				}
				seen[k] = action
			}
		}
	}
}

// The approved Vim keys (owner, question #94) and the ones that must stay.
func TestVimPresetHasTheApprovedKeys(t *testing.T) {
	vim := PresetKeymap(KeyStyleVim)
	for action, want := range map[string][]string{
		"down": {"j", "down"}, "up": {"k", "up"}, "top": {"gg", "home"}, "bottom": {"G", "end"},
		"half_down": {"ctrl+d", "pgdown"}, "half_up": {"ctrl+u", "pgup"}, "sidebar": {"h", "\\", "cmd+\\"},
		"open": {"enter", "l"}, "search": {"/"}, "search_next": {"n"}, "search_prev": {"N"},
		"next": {"gt", "cmd+]"}, "prev": {"gT", "cmd+["}, "new": {"o", "cmd+n"}, "new_job": {"O", "shift+cmd+j"},
		"insert": {"i"}, "close": {"dd"}, "ship": {"p", "shift+cmd+g"}, "rename": {"cw"}, "retry": {"."},
		"analytics": {"ga", "shift+cmd+t"}, "todos": {"gd", "shift+cmd+d"}, "memory": {"gm"}, "history": {"gh", "shift+cmd+y"},
		"settings": {"gs", "cmd+,"}, "budget": {"gb"}, "command": {":"}, "quit": {":q", "cmd+q"}, "help": {"?", "cmd+/"},
		"text_normal": {"esc", "ctrl+["}, "hints": {";"}, "back": {"ctrl+\\"},
	} {
		if got := vim[action]; !slices.Equal(got, want) {
			t.Errorf("vim %s: got %v, want %v", action, got, want)
		}
	}
	if _, ok := vim["developer"]; ok {
		t.Error("the developer action is gone from the app")
	}
	// Every ⌘ binding of Classic stays on its action under Vim.
	for action, keys := range PresetKeymap(KeyStyleClassic) {
		for _, k := range keys {
			if len(k) > 4 && k[len(k)-5:len(k)-1] == "cmd+" && !slices.Contains(vim[action], k) {
				t.Errorf("vim %s lost %s", action, k)
			}
		}
	}
}

// Classic is the Mac defaults before version 3, minus the developer action (plus a ⌘ key for new
// job and compare, which the one view starts from its New menu).
func TestClassicPresetIsTheOldMacDefaults(t *testing.T) {
	classic := PresetKeymap(KeyStyleClassic)
	if _, ok := classic["developer"]; ok {
		t.Fatal("developer must not be in the classic preset")
	}
	for action, defs := range legacyKeymapDefaults {
		switch action {
		case "developer", "new_session", "view", "compare":
			continue
		}
		if !slices.Equal(classic[action], defs[0]) {
			t.Errorf("classic %s: got %v, want %v", action, classic[action], defs[0])
		}
	}
	if !slices.Equal(classic["new_job"], []string{"shift+cmd+j"}) || !slices.Equal(classic["compare"], []string{"v", "alt+cmd+n"}) {
		t.Errorf("classic new_job %v, compare %v", classic["new_job"], classic["compare"])
	}
}

func TestPresetKeymapIsAFreshCopy(t *testing.T) {
	a := PresetKeymap(KeyStyleVim)
	a["down"][0] = "x"
	a["new"] = nil
	if b := PresetKeymap(KeyStyleVim); b["down"][0] != "j" || len(b["new"]) == 0 {
		t.Fatal("changing a returned preset changed the preset")
	}
}

func TestOverridesOverlayThePreset(t *testing.T) {
	c := Config{KeyStyle: KeyStyleClassic, Keymap: map[string][]string{"down": {"ctrl+n"}, "empty": {}}}
	km := c.EffectiveKeymap()
	if !slices.Equal(km["down"], []string{"ctrl+n"}) || !slices.Equal(km["up"], []string{"k", "up"}) || !slices.Equal(km["close"], []string{"x"}) {
		t.Fatalf("effective: %v", km)
	}
	if _, ok := km["empty"]; ok {
		t.Fatal("an empty override list must not unbind or add an action")
	}
	km["down"][0] = "z"
	if c.Keymap["down"][0] != "ctrl+n" {
		t.Fatal("the effective keymap shares lists with the overrides")
	}
}

func TestKeymapOverridesDropsPresetEntries(t *testing.T) {
	stored := map[string][]string{"down": {"j", "down"}, "close": {"x"}, "rename": {"cw"}, "gone": {}}
	if got := KeymapOverrides(KeyStyleVim, stored); !reflect.DeepEqual(got, map[string][]string{"close": {"x"}}) {
		t.Fatalf("vim overrides: %v", got)
	}
	if got := KeymapOverrides(KeyStyleClassic, stored); !reflect.DeepEqual(got, map[string][]string{"rename": {"cw"}}) {
		t.Fatalf("classic overrides: %v", got)
	}
	if got := KeymapOverrides("", nil); got == nil || len(got) != 0 {
		t.Fatalf("nil keymap: %#v", got)
	}
}

// oldFullKeymap is what a config saved before version 3 stored: the Go defaults of the time with
// the Mac app's own defaults written over them by its Reset.
func oldFullKeymap() map[string][]string {
	km := map[string][]string{
		"new": {"n", "cmd+n"}, "new_session": {"N", "shift+cmd+n"}, "developer": {"shift+cmd+u"}, "compare": {"v"},
		"view": {"shift+cmd+e"}, "open": {"enter", "l"}, "ship": {"p", "shift+cmd+g"}, "model": {"c", "shift+cmd+m"},
		"rename": {"e"}, "close": {"x"}, "history": {"h", "shift+cmd+y"}, "retry": {"f"}, "budget": {"b"}, "usage": {"u"},
		"analytics": {"t", "shift+cmd+t"}, "settings": {"s", "cmd+,"}, "refresh": {"r"}, "help": {"?", "cmd+/"},
		"quit": {"q", "cmd+q"}, "feedback": {"!"}, "memory": {"m"}, "todos": {"d", "shift+cmd+d"}, "doctor": {"shift+cmd+o"},
		"palette": {"cmd+k"}, "sidebar": {"\\", "cmd+\\"}, "back": {"ctrl+\\"}, "next": {"cmd+]"}, "prev": {"cmd+["},
		"search": {"/", "i"}, "down": {"j", "down"}, "up": {"k", "up"}, "top": {"gg", "home"}, "bottom": {"G", "end"},
		"half_down": {"ctrl+d", "pgdown"}, "half_up": {"ctrl+u", "pgup"}, "hints": {";"}, "command": {":"},
		"text_normal": {"esc", "ctrl+["},
		// Mac-only actions, as its Reset saved them.
		"new_background": {"N", "shift+cmd+n"}, "quick": {"a", "shift+cmd+k"},
	}
	return km
}

func TestUpgradeToVersion3DropsOldDefaults(t *testing.T) {
	c := Config{Version: 2, WorkAutonomy: 3, Keymap: oldFullKeymap()}
	c.Upgrade()
	if c.Version != ConfigVersion || ConfigVersion != 3 {
		t.Fatalf("version %d", c.Version)
	}
	if c.WorkAutonomy != 3 {
		t.Fatal("a version 2 config must not convert work_autonomy again")
	}
	if c.Keymap == nil || len(c.Keymap) != 0 {
		t.Fatalf("old defaults left as overrides: %v", c.Keymap)
	}
	// An older Go default for search ("/" alone) is a default too.
	c = Config{Version: 2, Keymap: map[string][]string{"search": {"/"}}}
	c.Upgrade()
	if len(c.Keymap) != 0 {
		t.Fatalf("old search default kept: %v", c.Keymap)
	}
}

func TestUpgradeToVersion3KeepsCustomisedBindings(t *testing.T) {
	km := oldFullKeymap()
	km["down"] = []string{"ctrl+n"}           // changed
	km["close"] = []string{"x", "cmd+w"}      // extended
	km["developer"] = []string{"shift+cmd+v"} // changed, on an action the app dropped
	c := Config{Version: 2, Keymap: km}
	c.Upgrade()
	want := map[string][]string{"down": {"ctrl+n"}, "close": {"x", "cmd+w"}, "developer": {"shift+cmd+v"}}
	if !reflect.DeepEqual(c.Keymap, want) {
		t.Fatalf("got %v, want %v", c.Keymap, want)
	}
	if got := c.EffectiveKeymap(); !slices.Equal(got["down"], []string{"ctrl+n"}) || !slices.Equal(got["up"], []string{"k", "up"}) || !slices.Equal(got["rename"], []string{"cw"}) {
		t.Fatalf("effective after upgrade: %v", got)
	}
}

// Upgrade runs the version 3 step once: at version 3 a binding equal to an old default is a choice
// the user made afterwards, so it stays.
func TestUpgradeAtVersion3KeepsOldLookingBindings(t *testing.T) {
	c := Config{Version: 3, Keymap: map[string][]string{"close": {"x"}}}
	c.Upgrade()
	if !slices.Equal(c.Keymap["close"], []string{"x"}) {
		t.Fatalf("got %v", c.Keymap)
	}
}

func TestValidateKeyStyleAndKeymap(t *testing.T) {
	for _, ok := range []string{"", KeyStyleVim, KeyStyleClassic} {
		c := Default()
		c.KeyStyle = ok
		if err := Validate(&c); err != nil {
			t.Errorf("key_style %q: %v", ok, err)
		}
	}
	c := Default()
	c.KeyStyle = "emacs"
	if err := Validate(&c); err == nil {
		t.Error("key_style emacs accepted")
	}
	c = Default()
	if err := SetKey(&c, "key_style", "emacs"); err == nil {
		t.Error("SetKey key_style emacs accepted")
	}
	// Setting a binding to the preset's (the Mac app's Reset) leaves no override behind.
	c = Default()
	if err := SetKey(&c, "keymap.close", `["x"]`); err != nil || !slices.Equal(c.Keymap["close"], []string{"x"}) {
		t.Fatalf("override: %v %v", err, c.Keymap)
	}
	if err := SetKey(&c, "keymap.close", `["dd"]`); err != nil || len(c.Keymap) != 0 {
		t.Fatalf("reset: %v %v", err, c.Keymap)
	}
	if err := SetKey(&c, "keymap.close", `["x"]`); err != nil {
		t.Fatal(err)
	}
	if err := SetKey(&c, "keymap.close", ""); err != nil || len(c.Keymap) != 0 {
		t.Fatalf("clear: %v %v", err, c.Keymap)
	}
	if err := SetKey(&c, "key_style", "classic"); err != nil || c.KeyStyle != KeyStyleClassic {
		t.Fatalf("key_style: %v %q", err, c.KeyStyle)
	}
}
