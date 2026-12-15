package agents

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCommand(t *testing.T) {
	args, err := Command(Claude, Launch{Bin: "claude", Model: "opus", SessionID: "abc", Prompt: "hi", HooksFile: "/tmp/h.json"})
	if err != nil {
		t.Fatal(err)
	}
	want := "claude --model opus --settings /tmp/h.json --session-id abc -- hi"
	if join(args) != want {
		t.Fatalf("got %s", join(args))
	}
	args, err = Command(Grok, Launch{Bin: "grok", Model: "grok-4", WorkDir: "/w", SessionID: "abc", Resume: true, RulesFile: "/r", NoMemory: true, Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	got := join(args)
	for _, part := range []string{"--model grok-4", "--cwd /w", "--resume abc", "--rules /r", "--no-memory", "--trust"} {
		if !contains(got, part) {
			t.Fatalf("missing %q in %s", part, got)
		}
	}
}

func TestFindRejectsAgentName(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "agent")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho grok version\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("AIMESSAGE_GROK_BIN", path)
	if _, err := Find(Grok, ""); err == nil {
		t.Fatal("bare agent binary must be rejected")
	}
}

func TestFindIdentifies(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	path := filepath.Join(dir, "grok")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho grok 1.2.3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	info, err := Find(Grok, path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Path != path {
		t.Fatalf("path %s", info.Path)
	}
	bad := filepath.Join(dir, "claude")
	if err := os.WriteFile(bad, []byte("#!/bin/sh\necho something else\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Find(Claude, bad); err == nil {
		t.Fatal("expected identity failure")
	}
}

func join(args []string) string {
	out := ""
	for i, a := range args {
		if i > 0 {
			out += " "
		}
		out += a
	}
	return out
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || (func() bool { return stringIndex(s, sub) >= 0 })())
}

func stringIndex(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func TestCommandEffort(t *testing.T) {
	args, _ := Command(Claude, Launch{Bin: "claude", Effort: "high"})
	if !contains(join(args), "--effort high") {
		t.Fatalf("got %s", join(args))
	}
	args, _ = Command(Grok, Launch{Bin: "grok", Effort: "low"})
	if !contains(join(args), "--reasoning-effort low") {
		t.Fatalf("got %s", join(args))
	}
}

func TestValidEffort(t *testing.T) {
	for _, c := range []struct {
		tool, effort string
		ok           bool
	}{{Claude, "", true}, {Claude, "max", true}, {Grok, "max", false}, {Grok, "high", true}, {Claude, "huge", false}} {
		if got := ValidEffort(c.tool, c.effort) == nil; got != c.ok {
			t.Errorf("%s %q: ok=%v", c.tool, c.effort, got)
		}
	}
}

func TestClaudeModelListFallback(t *testing.T) {
	got := claudeModelList(nil)
	var ids []string
	for _, m := range got {
		ids = append(ids, m.ID)
		if m.Default || m.Tool != Claude {
			t.Fatalf("unexpected %+v", m)
		}
	}
	want := "opus sonnet haiku fable opusplan claude-opus-5-5 claude-sonnet-5-5 claude-haiku-5-5 claude-fable-5-2 claude-fable-5-1 claude-fable-5 claude-opus-5 claude-sonnet-5 claude-opus-4-8"
	if join(ids) != want {
		t.Fatalf("got %s", join(ids))
	}
	if got[4].Name != "Opus to plan, Sonnet to execute" || got[5].Name != "Opus 5.5" || got[8].Name != "Fable 5.2" {
		t.Fatalf("labels: %+v", got[:7])
	}
}

func TestClaudeModelListMergesHelp(t *testing.T) {
	help := "  -h, --help  x\n  --model <model>   Model. Use an alias ('fable', 'opus', 'sonnet', 'mythos')\n                    or 'claude-opus-5-6' or 'claude-opus-5-5'.\n  -n, --name <name>  Name 'other'\n"
	names := modelHelpNames(help)
	if join(names) != "fable opus sonnet mythos claude-opus-5-6 claude-opus-5-5" {
		t.Fatalf("names %v", names)
	}
	got := claudeModelList(names)
	if got[5].ID != "mythos" || got[6].ID != "claude-opus-5-6" {
		t.Fatalf("alias not merged after aliases: %+v", got[:7])
	}
	count := 0
	for _, m := range got {
		if m.ID == "claude-opus-5-5" || m.ID == "opus" {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("duplicates: %+v", got)
	}
}

func TestOpusplanLaunch(t *testing.T) {
	if ModelTool("opusplan") != Claude || ModelTool("fable") != Claude {
		t.Fatal("aliases should route to claude")
	}
	if err := ValidEffort(Claude, "high"); err != nil {
		t.Fatal(err)
	}
	args, _ := Command(Claude, Launch{Bin: "claude", Model: "opusplan", Effort: "high"})
	if !contains(join(args), "--model opusplan") {
		t.Fatal(join(args))
	}
}

func fakeGrokCLI(t *testing.T, dir, name, models string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	script := "#!/bin/sh\ncase \"$1\" in\n--version) echo 'grok 9.9';;\nmodels) printf 'Available models:\\n" + models + "';;\nesac\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestGrokBackendsPickByModel(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", t.TempDir()) // no real grok or cursor-agent found by name
	t.Setenv("AIMESSAGE_GROK_BIN", "")
	t.Setenv("AIMESSAGE_CURSOR_BIN", "")
	grok := fakeGrokCLI(t, dir, "grok", "  * grok-4.7 (default)\\n")
	cursor := fakeGrokCLI(t, dir, "cursor-agent", "  - grok-4.7\\n  - composer-2.5\\n")

	list := GrokModelList(grok, cursor)
	got := map[string]string{}
	for _, m := range list {
		got[m.ID] = m.Source
	}
	if len(got) != 2 || got["grok-4.7"] != SourceGrok || got["composer-2.5"] != SourceCursor {
		t.Fatalf("model sources = %v", got)
	}
	for model, want := range map[string]string{"": grok, "grok-4.7": grok, "composer-2.5": cursor, "unknown": grok} {
		info, err := GrokBin(grok, cursor, model)
		if err != nil || info.Path != want {
			t.Errorf("GrokBin(%q) = %q, %v; want %q", model, info.Path, err, want)
		}
	}
	// Only Cursor Agent installed: it runs everything.
	info, err := GrokBin(filepath.Join(dir, "missing"), cursor, "grok-4.7")
	if err != nil || info.Path != cursor {
		t.Errorf("cursor only: %q, %v", info.Path, err)
	}
}

func TestPickFollowsLiveModelLists(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("AIMESSAGE_CLAUDE_BIN", "")
	t.Setenv("AIMESSAGE_GROK_BIN", "")
	t.Setenv("AIMESSAGE_CURSOR_BIN", "")
	ForgetCached()
	claude := filepath.Join(dir, "claude")
	if err := os.WriteFile(claude, []byte("#!/bin/sh\necho 'claude 9.9'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	grok := fakeGrokCLI(t, dir, "grok", "  * grok-4.7 (default)\\n")
	cursor := fakeGrokCLI(t, dir, "cursor-agent", "  - grok-4.7\\n  - composer-2.5\\n  - brand-new-model-9\\n")
	p := Paths{Claude: claude, Grok: grok, Cursor: cursor}
	for _, c := range []struct{ model, def, want string }{
		{"composer-2.5", Claude, Grok},      // only Cursor Agent lists it
		{"brand-new-model-9", Claude, Grok}, // any id a CLI reports works, no name rules
		{"grok-4.7", Claude, Grok},
		{"opus", Grok, Claude}, // a Claude alias
		{"", Grok, Grok},       // no model: the default agent
		{"", "", Claude},
		{"unlisted-model", Grok, Grok}, // nothing lists it: the default agent
	} {
		if got := Pick(p, c.model, c.def); got != c.want {
			t.Errorf("Pick(%q, default %q) = %q, want %q", c.model, c.def, got, c.want)
		}
	}
}

func TestChatCommandRunsClaudeAsAConversation(t *testing.T) {
	argv, err := ChatCommand(Claude, Launch{Bin: "/bin/claude", Model: "opus", Effort: "high", HooksFile: "/h.json",
		SessionID: "abc", Prompt: "do the thing", Extra: []string{"--add-dir", "/x"}})
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(argv, " ")
	for _, want := range []string{"/bin/claude -p", "--input-format stream-json", "--output-format stream-json", "--include-partial-messages",
		"--permission-mode auto", "--permission-prompt-tool stdio", "--model opus", "--effort high", "--settings /h.json", "--session-id abc", "--add-dir /x"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "do the thing") {
		t.Errorf("the prompt is a message, not an argument: %q", got)
	}
	if argv, _ = ChatCommand(Claude, Launch{Bin: "claude", SessionID: "abc", Resume: true}); !strings.Contains(strings.Join(argv, " "), "--resume abc") {
		t.Errorf("%v", argv)
	}
	if _, err := ChatCommand("mystery", Launch{Bin: "x"}); err == nil {
		t.Error("an agent that is not known has no chat view")
	}
	if HasChat("mystery") || !HasChat(Claude) || !HasChat(Grok) {
		t.Error("claude and grok have a chat view")
	}
	// Grok and Cursor Agent: the same `agent stdio`, with the folder and the prompt left to the protocol
	argv, err = ChatCommand(Grok, Launch{Bin: "/bin/grok", Model: "grok-4.7", Effort: "high", WorkDir: "/w", Prompt: "do it",
		SessionID: "abc", Resume: true, Extra: []string{"--tui-only-flag"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(argv, " "); got != "/bin/grok agent --model grok-4.7 --reasoning-effort high stdio" {
		t.Errorf("%q", got)
	}
	if ChatProtocol(Grok) != "acp" || ChatProtocol(Claude) != "" {
		t.Error("protocols")
	}
	if _, err := ChatCommand(Claude, Launch{}); err == nil {
		t.Error("a missing binary must fail")
	}
}

func TestClaudeChromeFlag(t *testing.T) {
	on, _ := Command(Claude, Launch{Bin: "claude", Chrome: true})
	off, _ := Command(Claude, Launch{Bin: "claude"})
	chat, _ := ChatCommand(Claude, Launch{Bin: "claude", Chrome: true})
	has := func(a []string) bool {
		for _, x := range a {
			if x == "--chrome" {
				return true
			}
		}
		return false
	}
	if !has(on) || has(off) || !has(chat) {
		t.Fatalf("--chrome: on=%v off=%v chat=%v", on, off, chat)
	}
}
