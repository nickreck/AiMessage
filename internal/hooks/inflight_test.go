//go:build integration

package hooks

import (
	"strings"
	"testing"
)

// hookCommand returns the command of the first hook registered for event.
func hookCommand(t *testing.T, hooks map[string]any, event string) string {
	t.Helper()
	groups, ok := hooks[event].([]any)
	if !ok || len(groups) == 0 {
		t.Fatalf("no hook registered for %s", event)
	}
	group := groups[0].(map[string]any)["hooks"].([]any)
	return group[0].(map[string]any)["command"].(string)
}

// Claude Code must be told about tool and subagent boundaries, or the daemon
// never learns that work is in flight.
func TestClaudeSettingsReportsInFlightWork(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // no real ~/.claude/settings.json is read
	hooks := ClaudeSettings("/bin/guild")["hooks"].(map[string]any)
	for event, want := range map[string]string{
		"PreToolUse":         "hook tool-start",
		"PostToolUse":        "hook tool-end",
		"PostToolUseFailure": "hook tool-end",
		"SubagentStart":      "hook subagent-start",
		"SubagentStop":       "hook subagent-stop",
		"Stop":               "hook stop",
	} {
		if got := hookCommand(t, hooks, event); !strings.HasSuffix(got, want) {
			t.Errorf("%s runs %q, want it to end with %q", event, got, want)
		}
	}
}

// Each in-flight event reports the matching count, and keeps reporting working
// as the tool hooks always did (a subagent stop reports no state of its own).
func TestInFlightEventsPostCounts(t *testing.T) {
	f := startDaemon(t, false)
	t.Setenv("GUILD_SESSION", "s1")
	run(t, "tool-start", `{}`)
	run(t, "tool-end", `{}`)
	run(t, "subagent-start", `{}`)
	run(t, "subagent-stop", `{}`)
	want := "state:s1:working,inflight:s1:tool+,state:s1:working,inflight:s1:tool-," +
		"state:s1:working,inflight:s1:subagent+,inflight:s1:subagent-"
	if got := strings.Join(f.seen(), ","); got != want {
		t.Fatalf("calls:\n got %s\nwant %s", got, want)
	}
}

// Two quick tool starts are two tools. The dedupe window must not drop the
// second, or its end would drive the count negative.
func TestInFlightEventsAreNotDeduped(t *testing.T) {
	f := startDaemon(t, false)
	t.Setenv("GUILD_SESSION", "s1")
	run(t, "tool-start", `{}`)
	run(t, "tool-start", `{}`)
	want := "state:s1:working,inflight:s1:tool+,state:s1:working,inflight:s1:tool+"
	if got := strings.Join(f.seen(), ","); got != want {
		t.Fatalf("calls:\n got %s\nwant %s", got, want)
	}
}
