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
	joined := joinCmds(cmds)
	if strings.Contains(joined, "window-style") {
		t.Fatalf("pane colors should stay the terminal default:\n%s", joined)
	}
	if !strings.Contains(joined, "status-style bg="+LightPalette.Bar+",fg="+LightPalette.Muted) {
		t.Fatalf("missing app status bar in\n%s", joined)
	}
}

func TestStartCommandsApplyTheme(t *testing.T) {
	cmds := StartCommands(Spec{Name: "s", ScriptPath: "/tmp/run.sh", LogPath: "/tmp/log", Title: "fix #12"}, Theme{Dark: true, FG: "#333333", BG: "#fafafa"})
	joined := joinCmds(cmds)
	for _, want := range []string{
		"COLORFGBG=15;0",
		"status-style bg=" + DarkPalette.Bar + ",fg=" + DarkPalette.Muted,
		"#[fg=##" + strings.TrimPrefix(DarkPalette.Accent, "#") + ",bold] agentctl",
		"pane-active-border-style fg=" + DarkPalette.Accent,
		"fix ##12",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "window-style") {
		t.Fatalf("window-style overrides the app background:\n%s", joined)
	}
}

func joinCmds(cmds [][]string) string {
	joined := ""
	for _, cmd := range cmds {
		joined += strings.Join(cmd, " ") + "\n"
	}
	return joined
}
