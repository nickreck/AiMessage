package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
)

type actionDef struct {
	id, desc         string
	standard, simple []string
	required         bool
}

var actionList = []actionDef{
	{id: "up", desc: "move up", standard: []string{"up", "k"}, simple: []string{"up"}},
	{id: "down", desc: "move down", standard: []string{"down", "j"}, simple: []string{"down"}},
	{id: "page_up", desc: "page up", standard: []string{"ctrl+b", "pgup"}, simple: []string{"pgup"}},
	{id: "page_down", desc: "page down", standard: []string{"ctrl+f", "pgdown"}, simple: []string{"pgdown"}},
	{id: "half_up", desc: "half page up", standard: []string{"ctrl+u"}, simple: []string{}},
	{id: "half_down", desc: "half page down", standard: []string{"ctrl+d"}, simple: []string{}},
	{id: "top", desc: "first", standard: []string{"home"}, simple: []string{"home"}},
	{id: "bottom", desc: "last", standard: []string{"G", "end"}, simple: []string{"end"}},
	{id: "right", desc: "open", standard: []string{"l", "right"}, simple: []string{"right"}},
	{id: "scroll_left", desc: "scroll left", standard: []string{"h", "left"}, simple: []string{}},
	{id: "scroll_right", desc: "scroll right", standard: []string{"l", "right"}, simple: []string{}},
	{id: "insert", desc: "type a message", standard: []string{"i", "a"}, simple: []string{}},
	{id: "open", desc: "interact", standard: []string{"enter"}, simple: []string{"enter"}},
	{id: "back", desc: "back", standard: []string{"esc"}, simple: []string{"esc"}},
	{id: "new", desc: "new session", standard: []string{"n"}, simple: []string{"ctrl+n"}},
	{id: "stop", desc: "close", standard: []string{"s"}, simple: []string{"ctrl+s"}},
	{id: "archive", desc: "archive", standard: []string{"a"}, simple: []string{"ctrl+a"}},
	{id: "delete", desc: "delete", standard: []string{"x"}, simple: []string{"ctrl+x"}},
	{id: "costs", desc: "costs", standard: []string{"c"}, simple: []string{"ctrl+b"}},
	{id: "archived", desc: "show archived", standard: []string{"A"}, simple: []string{"ctrl+t"}},
	{id: "refresh", desc: "refresh", standard: []string{"r"}, simple: []string{"ctrl+r"}},
	{id: "help", desc: "help", standard: []string{"?", "f1"}, simple: []string{"?", "f1"}, required: true},
	{id: "settings", desc: "settings", standard: []string{","}, simple: []string{","}},
	{id: "quit", desc: "quit", standard: []string{"q"}, simple: []string{"ctrl+q"}, required: true},
	{id: "attach", desc: "full screen", standard: []string{"ctrl+o"}, simple: []string{"ctrl+o"}},
	{id: "lazygit", desc: "lazygit", standard: []string{"ctrl+g"}, simple: []string{"ctrl+g"}},
	{id: "editor", desc: "editor", standard: []string{"ctrl+n"}, simple: []string{"ctrl+e"}},
	{id: "pull_request", desc: "pull request", standard: []string{"ctrl+p"}, simple: []string{"ctrl+p"}},
	{id: "refresh_pr", desc: "refresh pull request", standard: []string{"ctrl+r"}, simple: []string{"ctrl+u"}},
	{id: "send", desc: "send", standard: []string{"enter"}, simple: []string{"enter"}},
	{id: "yes", desc: "yes", standard: []string{"y", "enter"}, simple: []string{"y", "enter"}},
	{id: "no", desc: "no", standard: []string{"n", "esc"}, simple: []string{"n", "esc"}},
	{id: "install", desc: "install", standard: []string{"i"}, simple: []string{"i"}},
	{id: "install_all", desc: "install all", standard: []string{"I"}, simple: []string{"I"}},
	{id: "skip", desc: "skip", standard: []string{"s"}, simple: []string{"s"}},
}

type scopeDef struct {
	name string
	ids  []string
}

var scopeList = []scopeDef{
	{"Dashboard", []string{"up", "down", "page_up", "page_down", "half_up", "half_down", "top", "bottom", "right", "open", "new", "stop", "archive", "delete", "costs", "archived", "refresh", "settings", "help", "quit"}},
	{"Session", []string{"insert", "send", "up", "down", "page_up", "page_down", "half_up", "half_down", "top", "bottom", "scroll_left", "scroll_right", "attach", "back", "lazygit", "editor", "pull_request", "refresh_pr", "help"}},
	{"New session", []string{"up", "down", "page_up", "page_down", "half_up", "half_down", "top", "bottom", "open", "back", "help"}},
	{"Costs", []string{"back", "help"}},
	{"Setup", []string{"up", "down", "page_up", "page_down", "half_up", "half_down", "top", "bottom", "right", "open", "back", "install", "install_all", "skip", "help"}},
	{"Settings", []string{"up", "down", "page_up", "page_down", "half_up", "half_down", "top", "bottom", "right", "open", "back", "refresh", "help"}},
	{"Confirm", []string{"yes", "no"}},
}

// KeyMap is the active set of bindings for one preset plus any saved overrides.
type KeyMap struct {
	Preset string
	byID   map[string]*key.Binding
	order  []string
}

func NewKeyMap(preset string) KeyMap {
	if preset != "simple" {
		preset = "standard"
	}
	km := KeyMap{Preset: preset, byID: map[string]*key.Binding{}}
	for _, action := range actionList {
		keys := action.standard
		if preset == "simple" {
			keys = action.simple
		}
		binding := key.NewBinding(
			key.WithKeys(keys...),
			key.WithHelp(strings.Join(keys, ", "), action.desc),
		)
		km.byID[action.id] = &binding
		km.order = append(km.order, action.id)
	}
	return km
}

func (k KeyMap) Match(msg tea.KeyMsg, ids ...string) string {
	for _, id := range ids {
		binding := k.byID[id]
		if binding == nil || !binding.Enabled() {
			continue
		}
		if key.Matches(msg, *binding) {
			return id
		}
	}
	return ""
}

func (k KeyMap) Bindings(ids ...string) []key.Binding {
	var out []key.Binding
	for _, id := range ids {
		binding := k.byID[id]
		if binding == nil || !binding.Enabled() {
			continue
		}
		out = append(out, *binding)
	}
	return out
}

func (k KeyMap) Desc(id string) string {
	for _, action := range actionList {
		if action.id == id {
			return action.desc
		}
	}
	return id
}

func (k KeyMap) IDs() []string {
	return append([]string(nil), k.order...)
}

// Current returns the keys for an action. A disabled action returns nil.
func (k KeyMap) Current(id string) []string {
	binding := k.byID[id]
	if binding == nil || !binding.Enabled() {
		return nil
	}
	return append([]string(nil), binding.Keys()...)
}

func (k KeyMap) HelpKey(id string) string {
	keys := k.Current(id)
	if len(keys) == 0 {
		return ""
	}
	return keys[0]
}

func (k *KeyMap) Set(id string, keys []string) error {
	binding := k.byID[id]
	if binding == nil {
		return fmt.Errorf("unknown action %q", id)
	}
	if len(keys) == 0 {
		if required(id) {
			return fmt.Errorf("%s can't be left unbound", k.Desc(id))
		}
		binding.SetEnabled(false)
		return nil
	}
	binding.SetEnabled(true)
	binding.SetKeys(keys...)
	binding.SetHelp(strings.Join(keys, ", "), k.Desc(id))
	return nil
}

func (k *KeyMap) Reset(id string) {
	_ = k.Set(id, k.defaultKeys(id))
}

func (k *KeyMap) ApplyOverrides(over map[string][]string) {
	for id, keys := range over {
		if _, ok := k.byID[id]; !ok {
			continue
		}
		_ = k.Set(id, keys)
	}
}

// Overrides returns bindings that differ from the preset. Unbound actions are stored as an empty slice.
func (k KeyMap) Overrides() map[string][]string {
	out := map[string][]string{}
	for _, id := range k.order {
		if sameKeys(k.defaultKeys(id), k.Current(id)) {
			continue
		}
		out[id] = k.Current(id)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

type Conflict struct {
	Scope   string
	Key     string
	Actions []string
}

func (c Conflict) String() string {
	return fmt.Sprintf("%s: %s is used by %s", c.Scope, c.Key, strings.Join(c.Actions, " and "))
}

func (k KeyMap) Conflicts() []Conflict {
	var out []Conflict
	for _, scope := range scopeList {
		used := map[string][]string{}
		for _, id := range scope.ids {
			for _, keyName := range k.Current(id) {
				used[keyName] = append(used[keyName], k.Desc(id))
			}
		}
		for keyName, actions := range used {
			if len(actions) < 2 {
				continue
			}
			out = append(out, Conflict{Scope: scope.name, Key: keyName, Actions: actions})
		}
	}
	return out
}

func (k KeyMap) Scopes() []scopeDef { return scopeList }

func (k KeyMap) bound(name string) bool {
	for _, id := range k.order {
		for _, keyName := range k.Current(id) {
			if keyName == name {
				return true
			}
		}
	}
	return false
}

func (k KeyMap) defaultKeys(id string) []string {
	for _, action := range actionList {
		if action.id != id {
			continue
		}
		if k.Preset == "simple" {
			return append([]string(nil), action.simple...)
		}
		return append([]string(nil), action.standard...)
	}
	return nil
}

func required(id string) bool {
	for _, action := range actionList {
		if action.id == id {
			return action.required
		}
	}
	return false
}

func sameKeys(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
