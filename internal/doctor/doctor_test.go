package doctor

import "testing"

func TestReadyRequiresGitTmuxAndOneAgent(t *testing.T) {
	checks := []Check{
		{Name: "git", OK: true, Required: true},
		{Name: "tmux", OK: false, Required: true},
		{Name: "claude", Group: "agent"},
		{Name: "grok", OK: true, Group: "agent"},
		{Name: "nvim"},
	}
	ok, missing := Ready(checks)
	if ok || len(missing) != 1 || missing[0] != "tmux" {
		t.Fatalf("ok=%v missing=%v", ok, missing)
	}
	checks[1].OK = true
	checks[3].OK = false
	ok, missing = Ready(checks)
	if ok || missing[0] != "an agent CLI (claude, grok, or cursor-agent)" {
		t.Fatalf("ok=%v missing=%v", ok, missing)
	}
	checks[2].OK = true
	ok, missing = Ready(checks)
	if !ok || len(missing) != 0 {
		t.Fatalf("ok=%v missing=%v", ok, missing)
	}
}

func TestInstallScriptGroupsCasks(t *testing.T) {
	if !HasBrew() {
		t.Skip("brew not installed")
	}
	script, err := InstallScript([]Check{
		{Name: "tmux", Install: []string{"brew", "install", "tmux"}},
		{Name: "gh", OK: true, Install: []string{"brew", "install", "gh"}},
		{Name: "claude", Install: []string{"brew", "install", "--cask", "claude-code"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "brew install tmux && brew install --cask claude-code"
	if script != want {
		t.Fatalf("script = %s", script)
	}
}
