package supervisor

import (
	"strings"
	"testing"
)

func TestScriptAndStartCommands(t *testing.T) {
	script := Script("/tmp/work tree", "/tmp/exit code", []string{"claude", "--model", "opus"})
	if !strings.Contains(script, "cd '/tmp/work tree'") || !strings.Contains(script, "'claude' '--model' 'opus'") {
		t.Fatalf("script = %s", script)
	}
	cmds := StartCommands("agentctl-abc", "/tmp/run.sh", "/tmp/session log")
	if cmds[0][6] != "/tmp/run.sh" || !strings.Contains(cmds[1][5], "'/tmp/session log'") {
		t.Fatalf("cmds = %#v", cmds)
	}
}
