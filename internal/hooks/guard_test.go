package hooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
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
}

type guardOut struct {
	HookSpecificOutput struct {
		HookEventName            string `json:"hookEventName"`
		PermissionDecision       string `json:"permissionDecision"`
		PermissionDecisionReason string `json:"permissionDecisionReason"`
	} `json:"hookSpecificOutput"`
}

func runGuard(t *testing.T, in string) (denied bool, reason string) {
	t.Helper()
	var out bytes.Buffer
	GuardReadOnly(strings.NewReader(in), &out)
	if strings.TrimSpace(out.String()) == "" {
		return false, ""
	}
	var g guardOut
	if err := json.Unmarshal(out.Bytes(), &g); err != nil {
		t.Fatalf("hook printed %q: %v", out.String(), err)
	}
	if g.HookSpecificOutput.HookEventName != "PreToolUse" || g.HookSpecificOutput.PermissionDecision != "deny" {
		t.Fatalf("unexpected decision: %s", out.String())
	}
	return true, g.HookSpecificOutput.PermissionDecisionReason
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
		"cat $(find . -name x)":  true,
		"python -c 'import os'":  true,
		"curl --unix-socket x y": true,
	} {
		in, _ := json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": cmd}})
		denied, reason := runGuard(t, string(in))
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
	var out bytes.Buffer
	GuardVerify(strings.NewReader(in), &out)
	if strings.TrimSpace(out.String()) == "" {
		return false, ""
	}
	var g guardOut
	if err := json.Unmarshal(out.Bytes(), &g); err != nil {
		t.Fatalf("hook printed %q: %v", out.String(), err)
	}
	if g.HookSpecificOutput.PermissionDecision != "deny" {
		t.Fatalf("unexpected decision: %s", out.String())
	}
	return true, g.HookSpecificOutput.PermissionDecisionReason
}

func TestGuardVerifyRunsChecksButKeepsWritesOut(t *testing.T) {
	isolateGuard(t)
	for _, cmd := range []string{"./scripts/preview.sh", "go run ./cmd/guild api-schema", "export DEVELOPER_DIR=/x && swift test --disable-sandbox"} {
		in := `{"tool_name":"Bash","tool_input":{"command":` + strconv.Quote(cmd) + `}}`
		if denied, reason := runVerifyGuard(t, in); denied {
			t.Errorf("%q refused: %s", cmd, reason)
		}
		if denied, _ := runGuard(t, in); !denied {
			t.Errorf("%q must stay refused in a read-only session", cmd)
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
