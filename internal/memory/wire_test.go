package memory

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeExe lets Wire accept /bin/aimessage, which does not exist, for the test.
func fakeExe(t *testing.T) {
	t.Helper()
	old := statExe
	statExe = func(p string) (os.FileInfo, error) {
		if p == "/bin/aimessage" {
			return os.Stat("/bin/sh")
		}
		return old(p)
	}
	t.Cleanup(func() { statExe = old })
}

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
	seed := `{"model":"opus","hooks":{"Stop":[{"hooks":[{"type":"command","command":"say done"},{"type":"command","command":"\"/old/bin/aimessage\" hook stop"}]},{"matcher":"x","hooks":[{"type":"command","command":"echo hi"}]}],"Custom":[{"hooks":[{"type":"command","command":"keep"}]}]}}`
	_ = os.WriteFile(filepath.Join(dir, "settings.json"), []byte(seed), 0o600)
	for i := 0; i < 3; i++ {
		if err := mergeClaude(home, "/new/aimessage"); err != nil {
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
	if strings.Contains(string(raw), "aimessage") || !strings.Contains(string(raw), "say done") {
		t.Fatalf("unwire wrong: %s", raw)
	}
}

func TestMergeClaudeRefusesInvalidJSON(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude")
	_ = os.MkdirAll(dir, 0o700)
	p := filepath.Join(dir, "settings.json")
	_ = os.WriteFile(p, []byte("{broken"), 0o600)
	if err := mergeClaude(home, "/x/aimessage"); err == nil {
		t.Fatal("expected error")
	}
	if b, _ := os.ReadFile(p); string(b) != "{broken" {
		t.Fatal("file modified")
	}
}

func TestOurs(t *testing.T) {
	for cmd, want := range map[string]bool{
		`"/a b/aimessage" hook stop`: true,
		`/usr/bin/aimessage hook x`:  true,
		`say hook stop`:              false,
		`"/a/aimessage" mcp`:         false,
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
	fakeExe(t)
	_ = os.MkdirAll(filepath.Join(home, ".grok"), 0o700)
	grok := filepath.Join(home, ".grok", "mcp.json")
	claude := filepath.Join(home, ".claude.json")
	_ = os.WriteFile(grok, []byte(`{"extra":1,"mcpServers":{"other":{"command":"x"},"aimessage-memory":{"command":"old"}}}`), 0o600)
	_ = os.WriteFile(claude, []byte(`{"projects":{"a":1},"mcpServers":{"keep":{"command":"y"}}}`), 0o600)
	if err := Wire("/bin/aimessage"); err != nil {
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
		if srv["aimessage-memory"].(map[string]any)["command"] != "/bin/aimessage" || len(srv) != 2 {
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
		if _, ok := srv["aimessage-memory"]; ok || len(srv) != 1 {
			t.Fatalf("%s after unwire: %v", p, srv)
		}
	}
}

func TestWireRefusesInvalidMCPJSON(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	fakeExe(t)
	_ = os.MkdirAll(filepath.Join(home, ".grok"), 0o700)
	grok := filepath.Join(home, ".grok", "mcp.json")
	_ = os.WriteFile(grok, []byte(`{not json`), 0o600)
	if err := Wire("/bin/aimessage"); err == nil {
		t.Fatal("want error")
	}
	if b, _ := os.ReadFile(grok); string(b) != `{not json` {
		t.Fatalf("file changed: %s", b)
	}
}

func TestUnstable(t *testing.T) {
	cases := map[string]bool{
		"/tmp/ac-1/bin/aimessage-cli":                                                    true,
		"/private/tmp/x/aimessage":                                                       true,
		"/var/folders/ab/cd/T/go-build123/b001/daemon.test":                              true,
		"/private/var/folders/ab/aimessage":                                              true,
		"/Users/a/Library/AppTranslocation/X/AiMessage.app/Contents/MacOS/aimessage-cli": true,
		"/Users/a/go/pkg/go-build9/aimessage":                                            true,
		"/Users/a/src/daemon.test":                                                       true,
		"":                                                                               true,
		"/Applications/AiMessage.app/Contents/MacOS/aimessage-cli":                       false,
		"/usr/local/bin/aimessage":                                                       false,
		"/Users/a/go/bin/aimessage":                                                      false,
		"/tmpfoo/aimessage":                                                              false,
	}
	for p, want := range cases {
		if got := Unstable(p); got != want {
			t.Errorf("Unstable(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestWireRejectsUnstableExe(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, exe := range []string{"/tmp/ac-1/bin/aimessage-cli", "/Users/a/daemon.test", "aimessage", "/nonexistent/aimessage"} {
		if err := Wire(exe); err == nil {
			t.Errorf("Wire(%q) = nil, want error", exe)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".claude")); err == nil {
		t.Error("Wire wrote config despite rejecting the exe")
	}
}

func TestWireNoWireEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AIMESSAGE_NO_WIRE", "1")
	if err := Wire("/usr/bin/true"); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(home); len(entries) != 0 {
		t.Errorf("AIMESSAGE_NO_WIRE wrote %d entries", len(entries))
	}
}

func TestStaleHooksRemoved(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	fakeExe(t)
	live := filepath.Join(home, "live-aimessage")
	_ = os.WriteFile(live, []byte("x"), 0o755)
	dir := filepath.Join(home, ".claude")
	_ = os.MkdirAll(dir, 0o700)
	hook := func(c string) any {
		return map[string]any{"hooks": []any{map[string]any{"type": "command", "command": c}}}
	}
	cfg := map[string]any{"hooks": map[string]any{"Stop": []any{
		hook(`"/var/folders/x/go-build1/daemon.test" hook stop`),
		hook(`"/tmp/gone/bin/aimessage-cli" hook stop`),
		hook(`"/usr/local/bin/mytool" hook stop`),
		hook(`"` + home + `/missing-aimessage" hook stop`),
		hook(`"` + home + `/missing-tool" hook stop`),
		hook(`"` + live + `" hook stop`),
		hook(`echo done`),
	}}}
	raw, _ := json.Marshal(cfg)
	_ = os.WriteFile(filepath.Join(dir, "settings.json"), raw, 0o600)
	if err := Unwire(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "settings.json"))
	s := string(b)
	for _, gone := range []string{"daemon.test", "/tmp/gone", "missing-aimessage"} {
		if strings.Contains(s, gone) {
			t.Errorf("stale hook %q kept", gone)
		}
	}
	for _, kept := range []string{"/usr/local/bin/mytool", "missing-tool", "echo done"} {
		if !strings.Contains(s, kept) {
			t.Errorf("user hook %q removed", kept)
		}
	}
}

func TestWiredTracksWire(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	fakeExe(t)
	if Wired("/bin/aimessage") {
		t.Fatal("empty home reads as wired")
	}
	if err := Wire("/bin/aimessage"); err != nil {
		t.Fatal(err)
	}
	if !Wired("/bin/aimessage") {
		t.Fatal("not wired after Wire")
	}
	if Wired("/other/aimessage") {
		t.Fatal("a different binary reads as wired")
	}
	if err := Unwire(); err != nil {
		t.Fatal(err)
	}
	if Wired("/bin/aimessage") {
		t.Fatal("wired after Unwire")
	}
}

func TestStableExeRefusesTestBinary(t *testing.T) {
	// This process is a go test binary in a build dir: it must not fall back to
	// an installed aimessage, or a test could wire the user's real install.
	if exe, err := StableExe(); err == nil {
		t.Fatalf("StableExe() = %q from a test binary, want error", exe)
	}
}

func TestWireStatusLine(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	fakeExe(t)
	settings := filepath.Join(home, ".claude", "settings.json")
	status := func() any {
		var m map[string]any
		b, err := os.ReadFile(settings)
		if err != nil {
			t.Fatal(err)
		}
		_ = json.Unmarshal(b, &m)
		return m["statusLine"]
	}
	if err := Wire("/bin/aimessage"); err != nil {
		t.Fatal(err)
	}
	if got := status().(map[string]any)["command"]; got != `"/bin/aimessage" statusline` {
		t.Fatalf("statusLine = %v", got)
	}
	if err := Unwire(); err != nil {
		t.Fatal(err)
	}
	if status() != nil {
		t.Fatalf("statusLine kept after unwire: %v", status())
	}
	// A status line the user set up is left alone, wired or unwired.
	_ = os.WriteFile(settings, []byte(`{"statusLine":{"type":"command","command":"~/bar.sh"}}`), 0o600)
	if err := Wire("/bin/aimessage"); err != nil {
		t.Fatal(err)
	}
	if err := Unwire(); err != nil {
		t.Fatal(err)
	}
	if got := status().(map[string]any)["command"]; got != "~/bar.sh" {
		t.Fatalf("user statusLine changed: %v", got)
	}
}

func TestSetClaudeChromeKeepsOtherSettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"theme":"dark","env":{"KEEP":"1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if ClaudeChrome() {
		t.Fatal("not on yet")
	}
	if err := SetClaudeChrome(true); err != nil || !ClaudeChrome() {
		t.Fatalf("on: %v %v", err, ClaudeChrome())
	}
	root := readSettings(t, home)
	if root["theme"] != "dark" || root["env"].(map[string]any)["KEEP"] != "1" {
		t.Fatalf("other settings lost: %v", root)
	}
	if err := SetClaudeChrome(false); err != nil || ClaudeChrome() {
		t.Fatalf("off: %v %v", err, ClaudeChrome())
	}
	if env := readSettings(t, home)["env"].(map[string]any); env["KEEP"] != "1" || len(env) != 1 {
		t.Fatalf("off should only remove its own key: %v", env)
	}
}
