package hooks

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/nickreck/guild/internal/guard"
	"github.com/nickreck/guild/internal/paths"
)

// GuardEnv lists extra allowed command prefixes for the read-only guard, one per line. The daemon
// sets it from the readonly_allow_commands setting in the environment of a read-only session.
const GuardEnv = "GUILD_GUARD_ALLOW"

// GuardCommand is the hook command that guards a read-only session.
const GuardCommand = "guard-readonly"

// GuardVerifyCommand is the hook command that guards a reviewer: the read-only guard in verify
// mode, which lets tests, builds, scripts and preview environments run (see guard.Options.Verify).
const GuardVerifyCommand = "guard-verify"

// GuardVarsEnv lists extra variable names the read-only guard lets a command set, one per line.
// The daemon sets it from the readonly_allow_env setting in the environment of a read-only session.
const GuardVarsEnv = "GUILD_GUARD_ENV"

// guardedTools are the tools that change files, or ask the person a question nobody is there to
// answer. A read-only session may use none of them.
var guardedTools = map[string]bool{
	"Edit": true, "Write": true, "MultiEdit": true, "NotebookEdit": true, "AskUserQuestion": true,
}

// GuardReadOnly is `guild hook guard-readonly`: a PreToolUse hook for read-only sessions. It
// reads the hook input from stdin and prints a deny decision for a write tool or a Bash command the
// classifier does not recognise as read-only, a test, a build or a diagnostic, and an allow decision
// for a Bash command it does recognise, so Claude Code's dontAsk mode does not refuse it. Unlike Run
// it fails closed: bad input, a panic or an unreadable stdin all deny. It never calls the daemon,
// and the capture variable does not switch it off. It always exits 0; the decision is in the output.
func GuardReadOnly(stdin io.Reader, stdout io.Writer) { guardHook(stdin, stdout, guardOptions(false)) }

// GuardVerify is `guild hook guard-verify`: GuardReadOnly in verify mode, for reviewers. The write
// tools stay refused; Bash is refused only what verify mode refuses. It fails closed the same way.
func GuardVerify(stdin io.Reader, stdout io.Writer) { guardHook(stdin, stdout, guardOptions(true)) }

// guardOptions are the classifier's rules for this session, read from the environment the daemon
// launched it with.
func guardOptions(verify bool) guard.Options {
	return guard.Options{
		ExtraRunners: envLines(GuardEnv),
		ExtraEnv:     envLines(GuardVarsEnv),
		TempDir:      os.Getenv("TMPDIR"),
		CodeRoots:    []string{paths.Worktrees()},
		Verify:       verify,
	}
}

const allowReason = "Allowed by Guild's read-only guard; the sandbox still applies"

func guardHook(stdin io.Reader, stdout io.Writer, o guard.Options) {
	decision, reason := guardDecision(stdin, o)
	if decision == "" {
		return
	}
	out, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName":            "PreToolUse",
		"permissionDecision":       decision,
		"permissionDecisionReason": reason,
	}})
	fmt.Fprintln(stdout, string(out))
}

// guardDecision is "deny" with why the call is refused, "allow" for a Bash command the classifier
// lets through, or "" for any other tool, which is left to the session's permission rules.
func guardDecision(stdin io.Reader, o guard.Options) (decision, reason string) {
	agent := "main agent"
	defer func() {
		if r := recover(); r != nil {
			decision, reason = "deny", fmt.Sprintf("read-only guard failed (%v) for %s; refusing the call", r, agent)
		}
	}()
	body, err := io.ReadAll(io.LimitReader(stdin, 4<<20))
	if err != nil {
		return "deny", "read-only guard could not read the tool call; refusing it"
	}
	var in struct {
		ToolName  string          `json:"tool_name"`
		ToolInput json.RawMessage `json:"tool_input"`
		AgentID   string          `json:"agent_id"`
	}
	if err := json.Unmarshal(body, &in); err != nil || in.ToolName == "" {
		return "deny", "read-only guard could not parse the tool call; refusing it"
	}
	if in.AgentID != "" {
		agent = "agent " + in.AgentID
	}
	if guardedTools[in.ToolName] {
		return "deny", fmt.Sprintf("%s is not available in a read-only session (%s). Report what you would change instead of changing it.", in.ToolName, agent)
	}
	if in.ToolName != "Bash" {
		return "", ""
	}
	var tool struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal(in.ToolInput, &tool); err != nil || strings.TrimSpace(tool.Command) == "" {
		return "deny", fmt.Sprintf("read-only guard could not read the Bash command (%s); refusing it", agent)
	}
	d := o.Classify(tool.Command)
	if d.Allow {
		return "allow", allowReason
	}
	if o.Verify {
		return "deny", fmt.Sprintf("Reviewer (%s): %s. Tests, builds, scripts and preview environments may run; changing git history, branches, GitHub or anything outside your checkout may not.", agent, d.Reason)
	}
	return "deny", fmt.Sprintf("Read-only session (%s): %s. Only reads, searches, tests, builds and diagnostics may run here; describe the change you would make instead.", agent, d.Reason)
}

// envLines are the non-blank lines of the environment variable name, trimmed.
func envLines(name string) []string {
	var out []string
	for _, l := range strings.Split(os.Getenv(name), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}
