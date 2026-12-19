package agents

import (
	"os"
	"path/filepath"
	"testing"
)

// stubBin writes an executable shell script and returns its path.
func stubBin(t *testing.T, script string) string {
	t.Helper()
	ForgetCached()
	t.Cleanup(ForgetCached)
	p := filepath.Join(t.TempDir(), "stub")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAuthenticatedClaude(t *testing.T) {
	cases := []struct {
		name, script string
		want         bool
	}{
		{"logged in", `echo '{"loggedIn": true}'`, true},
		{"logged out", `echo '{"loggedIn": false}'`, false},
		{"non-zero exit with loggedIn true", `echo '{"loggedIn": true}'; exit 1`, false},
		{"not json", `echo 'loggedIn: true'`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bin := stubBin(t, c.script)
			got, _ := Authenticated(Claude, bin)
			if got != c.want {
				t.Fatalf("Authenticated = %v, want %v", got, c.want)
			}
		})
	}
}

func TestClaudeLoginArgs(t *testing.T) {
	for method, want := range map[string]string{"": "--claudeai", "bogus": "--claudeai", "claudeai": "--claudeai", "console": "--console", "sso": "--sso"} {
		got := ClaudeLoginArgs(method)
		if len(got) != 3 || got[0] != "auth" || got[1] != "login" || got[2] != want {
			t.Errorf("ClaudeLoginArgs(%q) = %v, want auth login %s", method, got, want)
		}
	}
}
