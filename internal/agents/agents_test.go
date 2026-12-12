package agents

import (
	"os"
	"path/filepath"
	"runtime"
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
	t.Setenv("AGENTCTL_GROK_BIN", path)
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

func TestRoute(t *testing.T) {
	if Route("auto", "opus") != Claude || Route("", "grok-4") != Grok || Route("grok", "opus") != Grok {
		t.Fatal(Route("auto", "opus"), Route("", "grok-4"), Route("grok", "opus"))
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
