package hooks

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/nickreck/guild/internal/guard"
)

// GuardEnv lists extra allowed command prefixes for the read-only guard, one per line. The daemon
// sets it from the readonly_allow_commands setting in the environment of a read-only session.
const GuardEnv = "GUILD_GUARD_ALLOW"

// GuardCommand is the hook command that guards a read-only session.
const GuardCommand = "guard-readonly"

// GuardVerifyCommand is the hook command that guards a reviewer: the read-only guard in verify
// mode, which lets tests, builds, scripts and preview environments run (see guard.Options.Verify).
const GuardVerifyCommand = "guard-verify"

// guardedTools are the tools that change files, or ask the person a question nobody is there to
// answer. A read-only session may use none of them.
var guardedTools = map[string]bool{
	"Edit": true, "Write": true, "MultiEdit": true, "NotebookEdit": true, "AskUserQuestion": true,
}

// GuardReadOnly is `guild hook guard-readonly`: a PreToolUse hook for read-only sessions. It
// reads the hook input from stdin and prints a deny decision for a write tool or a Bash command the
// classifier does not recognise as read-only, a test, a build or a diagnostic. Unlike Run it fails
// closed: bad input, a panic or an unreadable stdin all deny. It never calls the daemon, and the
// capture variable does not switch it off. It always exits 0; the decision is in the output.
func GuardReadOnly(stdin io.Reader, stdout io.Writer) { guardHook(stdin, stdout, false) }

// GuardVerify is `guild hook guard-verify`: GuardReadOnly in verify mode, for reviewers. The write
// tools stay refused; Bash is refused only what verify mode refuses. It fails closed the same way.
func GuardVerify(stdin io.Reader, stdout io.Writer) { guardHook(stdin, stdout, true) }

func guardHook(stdin io.Reader, stdout io.Writer, verify bool) {
	reason := guardReason(stdin, verify)
	if reason == "" {
		return
	}
	out, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName":            "PreToolUse",
		"permissionDecision":       "deny",
		"permissionDecisionReason": reason,
	}})
	fmt.Fprintln(stdout, string(out))
}

// guardReason returns why the call is refused, or "" to let it through.
func guardReason(stdin io.Reader, verify bool) (reason string) {
	agent := "main agent"
	defer func() {
		if r := recover(); r != nil {
			reason = fmt.Sprintf("read-only guard failed (%v) for %s; refusing the call", r, agent)
		}
	}()
	body, err := io.ReadAll(io.LimitReader(stdin, 4<<20))
	if err != nil {
		return "read-only guard could not read the tool call; refusing it"
	}
	var in struct {
		ToolName  string          `json:"tool_name"`
		ToolInput json.RawMessage `json:"tool_input"`
		AgentID   string          `json:"agent_id"`
	}
	if err := json.Unmarshal(body, &in); err != nil || in.ToolName == "" {
		return "read-only guard could not parse the tool call; refusing it"
	}
	if in.AgentID != "" {
		agent = "agent " + in.AgentID
	}
	if guardedTools[in.ToolName] {
		return fmt.Sprintf("%s is not available in a read-only session (%s). Report what you would change instead of changing it.", in.ToolName, agent)
	}
	if in.ToolName != "Bash" {
		return ""
	}
	var tool struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal(in.ToolInput, &tool); err != nil || strings.TrimSpace(tool.Command) == "" {
		return fmt.Sprintf("read-only guard could not read the Bash command (%s); refusing it", agent)
	}
	d := guard.Options{ExtraRunners: guardExtra(), Verify: verify}.Classify(tool.Command)
	if d.Allow {
		return ""
	}
	if verify {
		return fmt.Sprintf("Reviewer (%s): %s. Tests, builds, scripts and preview environments may run; changing git history, branches, GitHub or anything outside your checkout may not.", agent, d.Reason)
	}
	return fmt.Sprintf("Read-only session (%s): %s. Only reads, searches, tests, builds and diagnostics may run here; describe the change you would make instead.", agent, d.Reason)
}

func guardExtra() []string {
	var out []string
	for _, l := range strings.Split(os.Getenv(GuardEnv), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}
