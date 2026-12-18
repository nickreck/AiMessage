package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillAddFlags(t *testing.T) {
	mcp := filepath.Join(t.TempDir(), "mcp.json")
	if err := os.WriteFile(mcp, []byte(`{"mcpServers":{"pg":{"command":"pg-mcp","args":["-x"],"env":{"PW":"keychain:pw"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := parseSkillFlags([]string{"db", "Database", "--read-only", "--project", "api", "--project", "web", "--env", "TOKEN=env:TOKEN", "--mcp", mcp, "--allow-command", "./q", "--description", "d"})
	if err != nil {
		t.Fatal(err)
	}
	sk, err := skillFromFlags(f)
	if err != nil {
		t.Fatal(err)
	}
	if sk.ID != "db" || sk.Name != "Database" || !sk.ReadOnly || len(sk.Projects) != 2 || sk.Env["TOKEN"] != "env:TOKEN" ||
		sk.MCPServers["pg"].Command != "pg-mcp" || sk.MCPServers["pg"].Env["PW"] != "keychain:pw" || sk.AllowCommands[0] != "./q" || sk.Description != "d" {
		t.Errorf("%+v", sk)
	}
	for _, bad := range [][]string{{"--env", "noequals"}, {"--bogus"}, {"--project"}} {
		if _, err := parseSkillFlags(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	f, _ = parseSkillFlags([]string{"only-id"})
	if _, err := skillFromFlags(f); err == nil {
		t.Error("NAME is required")
	}
}

func TestReadSecretValue(t *testing.T) {
	if v, err := readSecretValue(strings.NewReader("abc\n")); err != nil || v != "abc" {
		t.Errorf("%q %v", v, err)
	}
	for _, bad := range []string{"", "\n", "a\nb\n"} {
		if _, err := readSecretValue(strings.NewReader(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
