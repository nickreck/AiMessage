package hooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

// isolateGuard points everything the hook could reach at nothing: with no daemon socket and no home
// the hook must still decide by itself.
func isolateGuard(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("GUILD_HOME", dir)
	t.Setenv("GUILD_SOCK", dir+"/nothing.sock")
	t.Setenv("GUILD_SESSION", "s1")
	t.Setenv(GuardEnv, "")
	t.Setenv(GuardVarsEnv, "")
	t.Setenv("TMPDIR", "")
}

type guardOut struct {
	HookSpecificOutput struct {
		HookEventName            string `json:"hookEventName"`
		PermissionDecision       string `json:"permissionDecision"`
		PermissionDecisionReason string `json:"permissionDecisionReason"`
	} `json:"hookSpecificOutput"`
}

// hookDecision runs hook on in and returns the decision it printed ("" when it printed nothing) and
// its reason.
func hookDecision(t *testing.T, hook func(io.Reader, io.Writer), in string) (decision, reason string) {
	t.Helper()
	var out bytes.Buffer
	hook(strings.NewReader(in), &out)
	if strings.TrimSpace(out.String()) == "" {
		return "", ""
	}
	var g guardOut
	if err := json.Unmarshal(out.Bytes(), &g); err != nil {
		t.Fatalf("hook printed %q: %v", out.String(), err)
	}
	d := g.HookSpecificOutput.PermissionDecision
	if g.HookSpecificOutput.HookEventName != "PreToolUse" || (d != "deny" && d != "allow") {
		t.Fatalf("unexpected decision: %s", out.String())
	}
	return d, g.HookSpecificOutput.PermissionDecisionReason
}

func runGuard(t *testing.T, in string) (denied bool, reason string) {
	t.Helper()
	d, reason := hookDecision(t, GuardReadOnly, in)
	return d == "deny", reason
}

func bashInput(cmd string) string {
	in, _ := json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": cmd}})
	return string(in)
}

func TestGuardDeniesWriteTools(t *testing.T) {
	isolateGuard(t)
	for _, tool := range []string{"Edit", "Write", "MultiEdit", "NotebookEdit", "AskUserQuestion"} {
		denied, reason := runGuard(t, `{"tool_name":"`+tool+`","tool_input":{"file_path":"/x"},"agent_id":"sub-7"}`)
		if !denied {
			t.Errorf("%s was allowed", tool)
		}
		if !strings.Contains(reason, "sub-7") {
			t.Errorf("%s: reason %q does not name the agent", tool, reason)
		}
	}
}

func TestGuardBash(t *testing.T) {
	isolateGuard(t)
	for cmd, want := range map[string]bool{
		"go test ./...":          false,
		"git log --oneline -5":   false,
		"git commit -m x":        true,
		"echo hi > f":            true,
		"guild ls":               true,
		"sed -i s/a/b/ f":        true,
		"bash -c 'git add .'":    true,
		"ls && rm -rf .":         true,
		"make deploy":            true,
		"cat $(find . -name x)":  false,
		"cat $(rm x)":            true,
		"export FOO=1":           true,
		"python -c 'import os'":  true,
		"curl --unix-socket x y": true,
	} {
		denied, reason := runGuard(t, bashInput(cmd))
		if denied != want {
			t.Errorf("%q: denied=%v, want %v (%s)", cmd, denied, want, reason)
		}
		if denied && !strings.Contains(reason, "main agent") {
			t.Errorf("%q: reason %q should say it was the main agent", cmd, reason)
		}
	}
}

func TestGuardAllowsReadTools(t *testing.T) {
	isolateGuard(t)
	for _, tool := range []string{"Read", "Grep", "Glob", "Agent", "WebFetch", "mcp__guild-memory__memory_search"} {
		if denied, reason := runGuard(t, `{"tool_name":"`+tool+`","tool_input":{}}`); denied {
			t.Errorf("%s was denied: %s", tool, reason)
		}
	}
}

func TestGuardFailsClosed(t *testing.T) {
	isolateGuard(t)
	for name, in := range map[string]string{
		"empty":        ``,
		"not json":     `{{{`,
		"no tool":      `{"tool_input":{"command":"ls"}}`,
		"bash no cmd":  `{"tool_name":"Bash","tool_input":{}}`,
		"bash bad cmd": `{"tool_name":"Bash","tool_input":{"command":5}}`,
		"input array":  `{"tool_name":"Bash","tool_input":[1]}`,
	} {
		if denied, _ := runGuard(t, in); !denied {
			t.Errorf("%s: malformed input was allowed", name)
		}
	}
}

type failReader struct{}

func (failReader) Read([]byte) (int, error) { return 0, errors.New("boom") }

func TestGuardUnreadableStdinDenies(t *testing.T) {
	isolateGuard(t)
	var out bytes.Buffer
	GuardReadOnly(failReader{}, &out)
	if !strings.Contains(out.String(), `"permissionDecision":"deny"`) {
		t.Errorf("got %q", out.String())
	}
}

func TestGuardIgnoresCaptureEnv(t *testing.T) {
	isolateGuard(t)
	t.Setenv(CaptureEnv, "1")
	denied, _ := runGuard(t, `{"tool_name":"Write","tool_input":{}}`)
	if !denied {
		t.Error("GUILD_CAPTURE must not switch the guard off")
	}
}

func TestGuardExtraRunnersFromEnv(t *testing.T) {
	isolateGuard(t)
	in := `{"tool_name":"Bash","tool_input":{"command":"make deploy-preview"}}`
	if denied, _ := runGuard(t, in); !denied {
		t.Fatal("unlisted target allowed")
	}
	t.Setenv(GuardEnv, "make deploy-preview\n./scripts/ci")
	if denied, reason := runGuard(t, in); denied {
		t.Errorf("configured runner denied: %s", reason)
	}
}

func runVerifyGuard(t *testing.T, in string) (denied bool, reason string) {
	t.Helper()
	d, reason := hookDecision(t, GuardVerify, in)
	return d == "deny", reason
}

func TestGuardVerifyRunsChecksButKeepsWritesOut(t *testing.T) {
	isolateGuard(t)
	for _, cmd := range []string{"python3 -c 1", "echo hi > f", "/opt/x/query", "npx something"} {
		in := bashInput(cmd)
		if denied, reason := runVerifyGuard(t, in); denied {
			t.Errorf("%q refused: %s", cmd, reason)
		}
		if denied, _ := runGuard(t, in); !denied {
			t.Errorf("%q must stay refused in a read-only session", cmd)
		}
	}
	for _, cmd := range []string{"./scripts/preview.sh", "go run ./cmd/guild api-schema", "export DEVELOPER_DIR=/x && swift test --disable-sandbox"} {
		in := bashInput(cmd)
		if denied, reason := runVerifyGuard(t, in); denied {
			t.Errorf("verify: %q refused: %s", cmd, reason)
		}
		if denied, reason := runGuard(t, in); denied {
			t.Errorf("read-only: %q refused: %s", cmd, reason)
		}
	}
	denied, reason := runVerifyGuard(t, `{"tool_name":"Bash","tool_input":{"command":"git push"}}`)
	if !denied || !strings.Contains(reason, "Reviewer") {
		t.Errorf("git push: denied %v, reason %q", denied, reason)
	}
	for _, tool := range []string{"Edit", "Write", "MultiEdit", "NotebookEdit", "AskUserQuestion"} {
		if denied, _ := runVerifyGuard(t, `{"tool_name":"`+tool+`","tool_input":{}}`); !denied {
			t.Errorf("%s allowed for a reviewer", tool)
		}
	}
	if denied, _ := runVerifyGuard(t, `not json`); !denied {
		t.Error("the verify guard must fail closed")
	}
}

func TestGuardAnswersAllowForBashOnly(t *testing.T) {
	isolateGuard(t)
	for _, hook := range []func(io.Reader, io.Writer){GuardReadOnly, GuardVerify} {
		d, reason := hookDecision(t, hook, bashInput("for f in a.txt; do cat $f; done && echo $(git rev-parse --short HEAD)"))
		if d != "allow" || !strings.Contains(reason, "sandbox still applies") {
			t.Errorf("allowed Bash: decision %q reason %q", d, reason)
		}
		if d, _ := hookDecision(t, hook, `{"tool_name":"Read","tool_input":{"file_path":"/x"}}`); d != "" {
			t.Errorf("Read got decision %q; other tools must be left to the permission rules", d)
		}
		if d, _ := hookDecision(t, hook, bashInput("git push")); d != "deny" {
			t.Errorf("git push: decision %q", d)
		}
	}
}

func TestGuardExtraEnvFromEnv(t *testing.T) {
	isolateGuard(t)
	in := bashInput("export MY_FLAG=1 && go test ./...")
	if denied, _ := runGuard(t, in); !denied {
		t.Fatal("unlisted variable allowed")
	}
	t.Setenv(GuardVarsEnv, "OTHER\nMY_FLAG\n")
	if denied, reason := runGuard(t, in); denied {
		t.Errorf("configured variable denied: %s", reason)
	}
}

func TestGuardTempDirFromEnv(t *testing.T) {
	isolateGuard(t)
	tmp := t.TempDir()
	in := bashInput("git log > $TMPDIR/log.txt")
	if denied, _ := runGuard(t, in); !denied {
		t.Fatal("redirect allowed with no TMPDIR")
	}
	t.Setenv("TMPDIR", tmp)
	if denied, reason := runGuard(t, in); denied {
		t.Errorf("redirect into TMPDIR denied: %s", reason)
	}
	if denied, _ := runGuard(t, bashInput("git log > "+tmp+"/../x")); !denied {
		t.Error("redirect climbing out of TMPDIR with .. allowed")
	}
	if denied, _ := runGuard(t, bashInput("git log > "+filepath.Join(filepath.Dir(tmp), "sibling"))); !denied {
		t.Error("redirect into a sibling of TMPDIR allowed")
	}
}

func TestGuardCodeRootsAreGuildWorktrees(t *testing.T) {
	isolateGuard(t)
	home := t.TempDir()
	t.Setenv("GUILD_HOME", home)
	inside := filepath.Join(home, "worktrees", "x")
	if denied, reason := runGuard(t, bashInput("go test -C "+inside+" ./...")); denied {
		t.Errorf("test in a Guild worktree denied: %s", reason)
	}
	if denied, _ := runGuard(t, bashInput("go test -C /elsewhere ./...")); !denied {
		t.Error("test outside Guild's worktrees allowed")
	}
}
