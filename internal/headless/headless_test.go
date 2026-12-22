package headless

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/agents"
)

// stub installs an executable shell script named name first on PATH and
// returns the path exec.LookPath finds for it.
func stub(t *testing.T, name, script string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	bin, err := exec.LookPath(name)
	if err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestRunClaudeArgsAndOutput(t *testing.T) {
	bin := stub(t, "claude", `printf '  args:'; for a in "$@"; do printf ' [%s]' "$a"; done; printf '\n\n'`)
	out, err := Run("claude", bin, "summarize this", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if out != "args: [-p] [summarize this] [--output-format] [text]" {
		t.Fatalf("output %q (must be trimmed and carry the claude flags)", out)
	}
}

func TestRunGrokArgs(t *testing.T) {
	bin := stub(t, "grok", `printf '%s|%s|%s' "$1" "$2" "$#"`)
	out, err := Run("grok", bin, "hello", 5*time.Second)
	if err != nil || out != "-p|hello|2" {
		t.Fatalf("%q %v", out, err)
	}
}

func TestRunMarksChildAsCapture(t *testing.T) {
	t.Setenv("GUILD_SESSION", "real-session")
	bin := stub(t, "claude", `printf '%s/%s' "$GUILD_CAPTURE" "${GUILD_SESSION-unset}"`)
	out, err := Run("claude", bin, "x", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if out != "1/" {
		t.Fatalf("child env = %q: it must run as a capture with no session", out)
	}
}

func TestRunErrors(t *testing.T) {
	if _, err := Run("claude", "", "x", time.Second); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("empty binary: %v", err)
	}
	if _, err := Run("gpt", "/bin/echo", "x", time.Second); err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Fatalf("unknown tool: %v", err)
	}
	bin := stub(t, "claude", `echo "login required" >&2; exit 3`)
	if _, err := Run("claude", bin, "x", 5*time.Second); err == nil || !strings.Contains(err.Error(), "claude: login required") {
		t.Fatalf("stderr must be the error message: %v", err)
	}
	quiet := stub(t, "grok", `exit 1`)
	if _, err := Run("grok", quiet, "x", 5*time.Second); err == nil || !strings.Contains(err.Error(), "grok: exit status 1") {
		t.Fatalf("a silent failure falls back to the exit error: %v", err)
	}
	if _, err := Run("claude", filepath.Join(t.TempDir(), "missing"), "x", time.Second); err == nil {
		t.Fatal("a missing binary must fail")
	}
}

func TestRunTimeoutKillsChild(t *testing.T) {
	bin := stub(t, "claude", `sleep 30`)
	start := time.Now()
	_, err := Run("claude", bin, "x", 200*time.Millisecond)
	if err == nil {
		t.Fatal("expected a timeout error")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("took %v: the child was not killed", time.Since(start))
	}
}

func TestRunDefaultTimeoutApplies(t *testing.T) {
	// A zero timeout means the 45 second default, so a quick command works.
	bin := stub(t, "claude", `echo ok`)
	if out, err := Run("claude", bin, "x", 0); err != nil || out != "ok" {
		t.Fatalf("%q %v", out, err)
	}
}

func TestRunModelContextCancelKillsChild(t *testing.T) {
	bin := stub(t, "claude", `sleep 30`)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := RunModelContext(ctx, "claude", bin, "haiku", "x", time.Minute)
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a cancelled run returned no error")
		}
	case <-time.After(15 * time.Second):
		t.Fatal("cancelling did not end the child")
	}
}

func TestRunInfoCursorArgs(t *testing.T) {
	bin := stub(t, "cursor-agent", `for a in "$@"; do printf '[%s]' "$a"; done`)
	info := agents.Info{Tool: "grok", Path: bin, CLI: agents.CursorBin}
	out, err := RunInfo(context.Background(), info, "composer-2.5", "hello", 5*time.Second)
	if err != nil || out != "[-p][hello][--trust][--model][composer-2.5]" {
		t.Fatalf("%q %v", out, err)
	}
	if _, err := RunInfo(context.Background(), agents.Info{Tool: "gpt", Path: bin}, "", "x", time.Second); err == nil {
		t.Fatal("unknown tool accepted")
	}
}
