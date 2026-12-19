package config

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
)

// Key styles: the preset keymap the stored overrides are laid over.
const (
	KeyStyleVim     = "vim"
	KeyStyleClassic = "classic"
)

// The two presets live in these files and nowhere else: the Mac app's tests read the same files
// (apps/mac compares its Keymap defaults with them), so the app and the CLI cannot drift apart.
var (
	//go:embed keymap_vim.json
	keymapVimJSON []byte
	//go:embed keymap_classic.json
	keymapClassicJSON []byte
)

// parsePreset decodes a preset file. The files ship inside the binary, so a broken one is a
// programming error and panics at the first use (and in the tests).
func parsePreset(name string, raw []byte) map[string][]string {
	var m map[string][]string
	if err := json.Unmarshal(raw, &m); err != nil {
		panic(fmt.Sprintf("config: %s: %v", name, err))
	}
	return m
}

// PresetKeymap is a fresh copy of the preset of a key style: "classic" is Classic, anything else
// (empty included) is Vim.
func PresetKeymap(style string) map[string][]string {
	if style == KeyStyleClassic {
		return parsePreset("keymap_classic.json", keymapClassicJSON)
	}
	return parsePreset("keymap_vim.json", keymapVimJSON)
}

// DefaultKeymap is the Vim preset: what a new install's keys are. The Mac app and the CLI share it.
func DefaultKeymap() map[string][]string { return PresetKeymap(KeyStyleVim) }

// EffectiveKeymapFor is the preset of style with the overrides laid over it: an action with a
// non-empty override list takes that list. The result is a fresh map.
func EffectiveKeymapFor(style string, overrides map[string][]string) map[string][]string {
	km := PresetKeymap(style)
	for action, keys := range overrides {
		if len(keys) > 0 {
			km[action] = slices.Clone(keys)
		}
	}
	return km
}

// EffectiveKeymap is the keymap in force: the key_style preset with the keymap overrides over it.
func (c Config) EffectiveKeymap() map[string][]string {
	return EffectiveKeymapFor(c.KeyStyle, c.Keymap)
}

// KeymapOverrides keeps only the real overrides of a stored keymap: entries that differ from the
// preset of style. An empty list, or one equal to the preset's, is dropped. Never nil.
func KeymapOverrides(style string, km map[string][]string) map[string][]string {
	preset := PresetKeymap(style)
	out := map[string][]string{}
	for action, keys := range km {
		if len(keys) == 0 || slices.Equal(keys, preset[action]) {
			continue
		}
		out[action] = keys
	}
	return out
}

// legacyKeymapDefaults are every default binding the CLI (config.DefaultKeymap) and the Mac app
// (Keymap.defaults) shipped before version 3, per action, frozen here. Before version 3 a config
// saved once stored the whole default keymap, and the Mac app's Reset wrote its own defaults back,
// so a stored entry equal to any of these is not a choice the user made.
var legacyKeymapDefaults = map[string][][]string{
	"new":            {{"n", "cmd+n"}},
	"new_session":    {{"N", "shift+cmd+n"}},
	"new_background": {{"N", "shift+cmd+n"}},
	"quick":          {{"a", "shift+cmd+k"}},
	"developer":      {{"shift+cmd+u"}},
	"compare":        {{"v"}},
	"view":           {{"shift+cmd+e"}},
	"open":           {{"enter", "l"}},
	"ship":           {{"p", "shift+cmd+g"}},
	"model":          {{"c", "shift+cmd+m"}},
	"rename":         {{"e"}},
	"close":          {{"x"}},
	"history":        {{"h", "shift+cmd+y"}},
	"retry":          {{"f"}},
	"budget":         {{"b"}},
	"usage":          {{"u"}},
	"analytics":      {{"t", "shift+cmd+t"}},
	"settings":       {{"s", "cmd+,"}},
	"refresh":        {{"r"}},
	"help":           {{"?", "cmd+/"}},
	"quit":           {{"q", "cmd+q"}},
	"feedback":       {{"!"}},
	"memory":         {{"m"}},
	"todos":          {{"d", "shift+cmd+d"}},
	"doctor":         {{"shift+cmd+o"}},
	"palette":        {{"cmd+k"}},
	"sidebar":        {{"\\", "cmd+\\"}},
	"back":           {{"ctrl+\\"}},
	"next":           {{"cmd+]"}},
	"prev":           {{"cmd+["}},
	"search":         {{"/", "i"}, {"/"}},
	"down":           {{"j", "down"}},
	"up":             {{"k", "up"}},
	"top":            {{"gg", "home"}},
	"bottom":         {{"G", "end"}},
	"half_down":      {{"ctrl+d", "pgdown"}},
	"half_up":        {{"ctrl+u", "pgup"}},
	"hints":          {{";"}},
	"command":        {{":"}},
	"text_normal":    {{"esc", "ctrl+["}},
}

// dropLegacyKeymapDefaults removes the stored entries that equal a pre-version-3 default for their
// action and keeps the rest: those are the bindings the user changed.
func dropLegacyKeymapDefaults(km map[string][]string) map[string][]string {
	out := map[string][]string{}
	for action, keys := range km {
		if slices.ContainsFunc(legacyKeymapDefaults[action], func(def []string) bool { return slices.Equal(def, keys) }) {
			continue
		}
		out[action] = keys
	}
	return out
}
