//go:build integration

package memory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	oldExe    = "/Applications/Agentctl.app/Contents/MacOS/agentctl-cli"
	oldAimExe = "/Applications/AiMessage.app/Contents/MacOS/aimessage-cli"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// oldHome is a home folder as the product's earlier name left it: hooks, a status line, the memory
// server and Grok's hook file, mixed in with things that are the user's own.
func oldHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GUILD_NO_WIRE", "")
	writeFile(t, filepath.Join(home, ".claude", "settings.json"), `{"model":"opus",
 "statusLine":{"type":"command","command":"\"`+oldExe+`\" statusline"},
 "hooks":{"Stop":[{"hooks":[{"type":"command","command":"say done"},{"type":"command","command":"\"`+oldExe+`\" hook stop"},{"type":"command","command":"\"`+oldAimExe+`\" hook stop"}]}],
          "Custom":[{"hooks":[{"type":"command","command":"keep me"}]}]}}`)
	servers := `{"mcpServers":{"agentctl-memory":{"command":"` + oldExe + `","args":["mcp"]},"aimessage-memory":{"command":"` + oldAimExe + `","args":["mcp"]},"other":{"command":"x"}}}`
	writeFile(t, filepath.Join(home, ".claude.json"), servers)
	writeFile(t, filepath.Join(home, ".grok", "mcp.json"), servers)
	writeFile(t, filepath.Join(home, ".grok", "hooks", "agentctl.json"), `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"\"`+oldExe+`\" hook stop"}]}]}}`)
	writeFile(t, filepath.Join(home, ".grok", "hooks", "aimessage.json"), `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"\"`+oldAimExe+`\" hook stop"}]}]}}`)
	return home
}

func TestWireReplacesWhatWasWiredUnderTheOldName(t *testing.T) {
	fakeExe(t)
	home := oldHome(t)
	if Wired("/bin/guild") {
		t.Fatal("config wired under the old name must not count as wired")
	}
	if !hasLegacy(home) {
		t.Fatal("the old entries are there to be found")
	}
	if err := Wire("/bin/guild"); err != nil {
		t.Fatal(err)
	}
	if hasLegacy(home) || !Wired("/bin/guild") {
		t.Fatal("after wiring nothing of the old name is left and the new is wired")
	}

	raw, _ := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	s := string(raw)
	if strings.Contains(s, "agentctl") || strings.Contains(s, "Agentctl") || strings.Contains(s, "aimessage") || strings.Contains(s, "AiMessage") {
		t.Errorf("old hooks or status line left in Claude's settings:\n%s", s)
	}
	for _, want := range []string{`say done`, `keep me`, `"model": "opus"`, `/bin/guild\" hook stop`, `/bin/guild\" statusline`} {
		if !strings.Contains(s, want) {
			t.Errorf("settings lack %q:\n%s", want, s)
		}
	}
	for _, path := range []string{filepath.Join(home, ".claude.json"), filepath.Join(home, ".grok", "mcp.json")} {
		var root struct {
			Servers map[string]json.RawMessage `json:"mcpServers"`
		}
		b, _ := os.ReadFile(path)
		if err := json.Unmarshal(b, &root); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"agentctl-memory", "aimessage-memory"} {
			if _, old := root.Servers[name]; old {
				t.Errorf("%s still has the old memory server %s", path, name)
			}
		}
		if _, ok := root.Servers["guild-memory"]; !ok {
			t.Errorf("%s lacks the new memory server", path)
		}
		if _, ok := root.Servers["other"]; !ok {
			t.Errorf("%s lost a server that is not ours", path)
		}
	}
	for _, name := range []string{"agentctl.json", "aimessage.json"} {
		if _, err := os.Stat(filepath.Join(home, ".grok", "hooks", name)); !os.IsNotExist(err) {
			t.Errorf("Grok's old hook file %s is still there", name)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".grok", "hooks", "guild.json")); err != nil {
		t.Error("Grok's new hook file is missing")
	}
}

func TestUnwireAlsoRemovesTheOldName(t *testing.T) {
	home := oldHome(t)
	if err := Unwire(); err != nil {
		t.Fatal(err)
	}
	if hasLegacy(home) {
		t.Error("unwire must leave nothing of the old name")
	}
	raw, _ := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if s := string(raw); strings.Contains(s, "agentctl") || strings.Contains(s, "aimessage") || !strings.Contains(s, "say done") || !strings.Contains(s, "keep me") {
		t.Errorf("%s", s)
	}
}

func TestAUsersOwnStatusLineAndHooksAreNotTakenForOurs(t *testing.T) {
	fakeExe(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GUILD_NO_WIRE", "")
	writeFile(t, filepath.Join(home, ".claude", "settings.json"),
		`{"statusLine":{"type":"command","command":"/usr/local/bin/my-notes statusline"},"hooks":{"Stop":[{"hooks":[{"type":"command","command":"/usr/local/bin/other hook stop"}]}]}}`)
	if hasLegacy(home) {
		t.Error("a user's own hooks and status line are not ours")
	}
	if ours(`"/usr/local/bin/other" hook stop`) || ourStatusLine(`/usr/local/bin/my-notes statusline`) {
		t.Error("hooks that are not ours")
	}
	if !ours(`"`+oldExe+`" hook stop`) || !ours(`"`+oldAimExe+`" hook stop`) || !ours(`"/Applications/Guild.app/Contents/MacOS/guild-cli" hook stop`) {
		t.Error("both names are ours")
	}
}
