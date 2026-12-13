package memory

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readSettings(t *testing.T, home string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestMergeClaudeKeepsUserHooks(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude")
	_ = os.MkdirAll(dir, 0o700)
	seed := `{"model":"opus","hooks":{"Stop":[{"hooks":[{"type":"command","command":"say done"},{"type":"command","command":"\"/old/bin/agentctl\" hook stop"}]},{"matcher":"x","hooks":[{"type":"command","command":"echo hi"}]}],"Custom":[{"hooks":[{"type":"command","command":"keep"}]}]}}`
	_ = os.WriteFile(filepath.Join(dir, "settings.json"), []byte(seed), 0o600)
	for i := 0; i < 3; i++ {
		if err := mergeClaude(home, "/new/agentctl"); err != nil {
			t.Fatal(err)
		}
	}
	root := readSettings(t, home)
	if root["model"] != "opus" {
		t.Fatal("unknown key lost")
	}
	hooks := root["hooks"].(map[string]any)
	if len(hooks["Custom"].([]any)) != 1 {
		t.Fatal("custom event lost")
	}
	raw, _ := json.Marshal(hooks["Stop"])
	s := string(raw)
	if !strings.Contains(s, "say done") || !strings.Contains(s, "echo hi") {
		t.Fatalf("user hooks lost: %s", s)
	}
	if strings.Count(s, "hook stop") != 1 || strings.Contains(s, "/old/bin") {
		t.Fatalf("ours not deduped: %s", s)
	}
	if err := editClaude(home, false, func(h map[string]any) {
		for k, v := range h {
			h[k] = stripOurs(v)
		}
	}); err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(readSettings(t, home))
	if strings.Contains(string(raw), "agentctl") || !strings.Contains(string(raw), "say done") {
		t.Fatalf("unwire wrong: %s", raw)
	}
}

func TestMergeClaudeRefusesInvalidJSON(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude")
	_ = os.MkdirAll(dir, 0o700)
	p := filepath.Join(dir, "settings.json")
	_ = os.WriteFile(p, []byte("{broken"), 0o600)
	if err := mergeClaude(home, "/x/agentctl"); err == nil {
		t.Fatal("expected error")
	}
	if b, _ := os.ReadFile(p); string(b) != "{broken" {
		t.Fatal("file modified")
	}
}

func TestOurs(t *testing.T) {
	for cmd, want := range map[string]bool{
		`"/a b/agentctl" hook stop`: true,
		`/usr/bin/agentctl hook x`:  true,
		`say hook stop`:             false,
		`"/a/agentctl" mcp`:         false,
	} {
		if ours(cmd) != want {
			t.Errorf("%q: want %v", cmd, want)
		}
	}
}

func TestHookPromptUsesPayloadAndCaptureQueues(t *testing.T) {
	svc, err := Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	if _, err := svc.Record("record_fact", map[string]any{"name": "Retry logic", "summary": "uses exponential backoff", "cwd": "/p"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Hook("prompt", map[string]any{"stdin": `{"prompt":"short"}`, "cwd": "/p"}); err != nil {
		t.Fatal(err)
	}

	tr := filepath.Join(t.TempDir(), "t.jsonl")
	var sb strings.Builder
	for i := 0; i < 12; i++ {
		sb.WriteString(`{"type":"user","message":{"role":"user","content":"` + strings.Repeat("why did we choose sqlite ", 4) + `"}}` + "\n")
		sb.WriteString(`{"type":"assistant","message":{"content":[{"type":"text","text":"` + strings.Repeat("because it is embedded ", 4) + `"},{"type":"tool_use","name":"Bash"}]}}` + "\n")
	}
	_ = os.WriteFile(tr, []byte(sb.String()), 0o600)
	payload, _ := json.Marshal(map[string]any{"transcript_path": tr})
	if _, _, err := svc.Hook("capture", map[string]any{"stdin": string(payload), "cwd": "/p"}); err != nil {
		t.Fatal(err)
	}
	reply := "```json\n[{\"kind\":\"record_decision\",\"name\":\"Use sqlite\",\"summary\":\"embedded\"},{\"kind\":\"bogus\",\"name\":\"x\"}]\n```"
	var prompt string
	n := svc.RunCapture(func(p string) (string, error) { prompt = p; return reply, nil })
	if n != 1 || !strings.Contains(prompt, "User: why did we choose sqlite") || strings.Contains(prompt, "tool_use") {
		t.Fatalf("n=%d prompt=%q", n, prompt)
	}
	hits, err := svc.Search("Use sqlite", 5)
	if err != nil || !strings.Contains(fmt.Sprint(hits), "Use sqlite") {
		t.Fatalf("decision not saved: %v %v", hits, err)
	}
	if svc.RunCapture(func(string) (string, error) { return "", nil }) != 0 {
		t.Fatal("job ran twice")
	}

	// A short transcript queues nothing.
	short := filepath.Join(t.TempDir(), "s.jsonl")
	_ = os.WriteFile(short, []byte(`{"type":"user","message":{"content":"hi"}}`+"\n"), 0o600)
	payload, _ = json.Marshal(map[string]any{"transcript_path": short})
	_, _, _ = svc.Hook("capture", map[string]any{"stdin": string(payload)})
	if svc.RunCapture(func(string) (string, error) { return "", nil }) != 0 {
		t.Fatal("short transcript was captured")
	}
}

func TestWireMCPMergesAndUnwireRemoves(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	_ = os.MkdirAll(filepath.Join(home, ".grok"), 0o700)
	grok := filepath.Join(home, ".grok", "mcp.json")
	claude := filepath.Join(home, ".claude.json")
	_ = os.WriteFile(grok, []byte(`{"extra":1,"mcpServers":{"other":{"command":"x"},"agentctl-memory":{"command":"old"}}}`), 0o600)
	_ = os.WriteFile(claude, []byte(`{"projects":{"a":1},"mcpServers":{"keep":{"command":"y"}}}`), 0o600)
	if err := Wire("/bin/agentctl"); err != nil {
		t.Fatal(err)
	}
	read := func(p string) map[string]any {
		var m map[string]any
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	for _, p := range []string{grok, claude} {
		m := read(p)
		srv := m["mcpServers"].(map[string]any)
		if srv["agentctl-memory"].(map[string]any)["command"] != "/bin/agentctl" || len(srv) != 2 {
			t.Fatalf("%s: %v", p, srv)
		}
	}
	if read(grok)["extra"] == nil || read(claude)["projects"] == nil {
		t.Fatal("unknown keys lost")
	}
	if err := Unwire(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{grok, claude} {
		srv := read(p)["mcpServers"].(map[string]any)
		if _, ok := srv["agentctl-memory"]; ok || len(srv) != 1 {
			t.Fatalf("%s after unwire: %v", p, srv)
		}
	}
}

func TestWireRefusesInvalidMCPJSON(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	_ = os.MkdirAll(filepath.Join(home, ".grok"), 0o700)
	grok := filepath.Join(home, ".grok", "mcp.json")
	_ = os.WriteFile(grok, []byte(`{not json`), 0o600)
	if err := Wire("/bin/agentctl"); err == nil {
		t.Fatal("want error")
	}
	if b, _ := os.ReadFile(grok); string(b) != `{not json` {
		t.Fatalf("file changed: %s", b)
	}
}

func TestEnsureWiredRepairsMissingOrBrokenEntry(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	exe := filepath.Join(t.TempDir(), "agentctl")
	if err := os.WriteFile(exe, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if wired, err := EnsureWired("/Applications/Agentctl Preview.app/Contents/MacOS/agentctl-cli"); err != nil || wired {
		t.Fatalf("preview wired=%v err=%v", wired, err)
	}
	if wired, err := EnsureWired(exe); err != nil || !wired {
		t.Fatalf("missing entry: wired=%v err=%v", wired, err)
	}
	if wired, _ := EnsureWired(exe); wired {
		t.Fatal("a healthy entry was rewired")
	}
	if err := os.Remove(exe); err != nil {
		t.Fatal(err)
	}
	if !NeedsWire(home) {
		t.Fatal("an entry whose binary is gone should need wiring")
	}
}
