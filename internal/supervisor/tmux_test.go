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
	cmds := StartCommands(Spec{Name: "agentctl-abc", ScriptPath: "/tmp/run.sh", LogPath: "/tmp/session log", Width: 120, Height: 40}, Theme{})
	first := cmds[0]
	if first[len(first)-1] != "/tmp/run.sh" || !strings.Contains(cmds[1][5], "'/tmp/session log'") {
		t.Fatalf("cmds = %#v", cmds)
	}
	if !strings.Contains(strings.Join(first, " "), "-x 120 -y 40") {
		t.Fatalf("size missing: %v", first)
	}
	for _, cmd := range cmds {
		if len(cmd) > 4 && cmd[4] == "window-style" {
			t.Fatalf("window-style set without a detected theme: %v", cmd)
		}
	}
}

func TestStartCommandsApplyTheme(t *testing.T) {
	cmds := StartCommands(Spec{Name: "s", ScriptPath: "/tmp/run.sh", LogPath: "/tmp/log", Title: "fix #12"}, Theme{Dark: false, FG: "#333333", BG: "#fafafa"})
	joined := ""
	for _, cmd := range cmds {
		joined += strings.Join(cmd, " ") + "\n"
	}
	for _, want := range []string{
		"COLORFGBG=0;15",
		"window-style fg=#333333,bg=#fafafa",
		"status-style bg=default,fg=#333333",
		"fix ##12",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in\n%s", want, joined)
		}
	}
}
