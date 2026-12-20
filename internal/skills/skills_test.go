package skills

import (
	"archive/zip"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/config"
)

func isolate(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GUILD_HOME", filepath.Join(home, ".guild"))
}

func write(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func makeZip(t *testing.T, entries map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "in.zip")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	return p
}

func TestImportSkillFolder(t *testing.T) {
	isolate(t)
	src := filepath.Join(t.TempDir(), "My Skill")
	write(t, filepath.Join(src, "SKILL.md"), "---\nname: pg-query\ndescription: x\n---\nUse psql.")
	write(t, filepath.Join(src, "scripts", "run.sh"), "#!/bin/sh\n")
	if err := os.Symlink("/etc/passwd", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	got, err := Import(src, "db", "database access")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Skills) != 1 || got.Skills[0] != "pg-query" {
		t.Fatalf("skills %v", got.Skills)
	}
	plugin := PluginDir("db")
	for _, f := range []string{".claude-plugin/plugin.json", "skills/pg-query/SKILL.md", "skills/pg-query/scripts/run.sh"} {
		if _, err := os.Lstat(filepath.Join(plugin, f)); err != nil {
			t.Errorf("missing %s: %v", f, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(plugin, "skills/pg-query/link")); err == nil {
		t.Error("a symlink was copied")
	}
	var manifest map[string]string
	raw, _ := os.ReadFile(filepath.Join(plugin, ".claude-plugin/plugin.json"))
	if err := json.Unmarshal(raw, &manifest); err != nil || manifest["name"] != "db" {
		t.Errorf("manifest %s %v", raw, err)
	}
	if !HasPlugin("db") {
		t.Error("HasPlugin")
	}
	// A copy, not a link: the source can go.
	if err := os.RemoveAll(src); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(plugin, "skills/pg-query/SKILL.md")); err != nil {
		t.Error("the copy depends on the source")
	}
}

func TestImportFolderOfSkillsAndPluginDir(t *testing.T) {
	isolate(t)
	src := t.TempDir()
	write(t, filepath.Join(src, "a", "SKILL.md"), "A")
	write(t, filepath.Join(src, "b", "SKILL.md"), "B")
	write(t, filepath.Join(src, "notes", "readme.txt"), "not a skill")
	got, err := Import(src, "many", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Skills) != 2 {
		t.Fatalf("skills %v", got.Skills)
	}
	plug := t.TempDir()
	write(t, filepath.Join(plug, ".claude-plugin", "plugin.json"), `{"name":"theirs","version":"2.0.0"}`)
	write(t, filepath.Join(plug, "skills", "s", "SKILL.md"), "S")
	write(t, filepath.Join(plug, "hooks", "hooks.json"), "{}")
	if _, err := Import(plug, "plug", ""); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(PluginDir("plug"), ".claude-plugin/plugin.json"))
	if !strings.Contains(string(raw), "theirs") {
		t.Errorf("the plugin's own manifest was replaced: %s", raw)
	}
	if _, err := os.Stat(filepath.Join(PluginDir("plug"), "hooks/hooks.json")); err != nil {
		t.Error("plugin files not copied whole")
	}
	empty := t.TempDir()
	write(t, filepath.Join(empty, "x.txt"), "x")
	if _, err := Import(empty, "none", ""); err == nil {
		t.Error("a folder without skills must be refused")
	}
	if _, err := os.Stat(PluginDir("none")); err == nil {
		t.Error("a failed import left a plugin folder")
	}
}

func TestImportZip(t *testing.T) {
	isolate(t)
	z := makeZip(t, map[string]string{"wrapped/SKILL.md": "---\nname: aws-read\n---\nx", "wrapped/ref/a.md": "a", "__MACOSX/._x": "junk"})
	got, err := Import(z, "aws", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Skills) != 1 || got.Skills[0] != "aws-read" {
		t.Fatalf("skills %v", got.Skills)
	}
	if _, err := os.Stat(filepath.Join(PluginDir("aws"), "skills/aws-read/ref/a.md")); err != nil {
		t.Error(err)
	}
}

func TestImportZipRejectsTraversalAndBombs(t *testing.T) {
	isolate(t)
	victim := filepath.Join(t.TempDir(), "victim")
	for name, entries := range map[string]map[string]string{
		"dotdot":    {"../../evil.txt": "x", "SKILL.md": "s"},
		"nested":    {"a/../../evil.txt": "x", "SKILL.md": "s"},
		"absolute":  {victim: "x", "SKILL.md": "s"},
		"backslash": {`..\evil.txt`: "x", "SKILL.md": "s"},
	} {
		if _, err := Import(makeZip(t, entries), "bad", ""); err == nil {
			t.Errorf("%s: zip accepted", name)
		}
	}
	if _, err := os.Stat(victim); err == nil {
		t.Error("an absolute entry was written")
	}
	if _, err := os.Stat(PluginDir("bad")); err == nil {
		t.Error("a rejected import left files")
	}
	var b copyBudget
	b.bytes = MaxImportBytes
	if err := b.add(1); err == nil {
		t.Error("size budget not enforced")
	}
}

func TestKeychainNeverPutsValueInArgs(t *testing.T) {
	var calls [][]string
	var stdins []string
	store := map[string]string{}
	k := NewKeychainWith(func(stdin, name string, args ...string) (string, error) {
		calls = append(calls, append([]string{name}, args...))
		stdins = append(stdins, stdin)
		if name != "/usr/bin/security" {
			t.Errorf("ran %s", name)
		}
		switch {
		case len(args) > 0 && args[0] == "-i":
			// parse: add-generic-password -U -s "svc" -a "acct" -X hex
			f := strings.Fields(stdin)
			raw, _ := hex.DecodeString(f[len(f)-1])
			store["x"] = string(raw)
			return "", nil
		case args[0] == "find-generic-password":
			if v, ok := store["x"]; ok {
				return v + "\n", nil
			}
			return "", errors.New("exit status 44: The specified item could not be found in the keychain.")
		}
		return "", nil
	})
	if _, err := k.Get("db", "pw"); !errors.Is(err, ErrNotSet) {
		t.Fatalf("missing: %v", err)
	}
	const secret = "s3cr3t-value"
	if err := k.Set("db", "pw", secret); err != nil {
		t.Fatal(err)
	}
	for _, c := range calls {
		if strings.Contains(strings.Join(c, " "), secret) {
			t.Errorf("secret in argv: %v", c)
		}
	}
	if !strings.Contains(stdins[len(stdins)-1], `-s "Guild skill db" -a "pw"`) {
		t.Errorf("stdin %q", stdins[len(stdins)-1])
	}
	if v, err := k.Get("db", "pw"); err != nil || v != secret {
		t.Errorf("get %q %v", v, err)
	}
	if err := k.Set("db", "pw", "two\nlines"); err == nil {
		t.Error("multi-line value accepted")
	}
	if err := k.Delete("db", "pw"); err != nil {
		t.Error(err)
	}
}

func TestResolveSecretsAndEnv(t *testing.T) {
	isolate(t)
	mem := NewMemStore()
	_ = mem.Set("db", "pg-pass", "PGPW")
	t.Setenv("DB_TOKEN", "TOK")
	s := config.Skill{ID: "db", Name: "DB", Projects: []string{"*"}, ReadOnly: true, Plugin: true,
		MCPServers:    map[string]config.MCPServer{"pg": {Command: "pg-mcp", Env: map[string]string{"PW": "keychain:pg-pass", "HOST": "h"}}, "web": {Type: "http", URL: "https://x", Headers: map[string]string{"Authorization": "env:DB_TOKEN"}}},
		Env:           map[string]string{"DB_TOKEN": "env:DB_TOKEN"},
		AllowCommands: []string{"./scripts/q"}}
	s.Normalize()
	cfg := config.Config{Skills: []config.Skill{s}}
	r := Resolver{Store: mem}
	if _, err := Resolve(cfg, []string{"db"}, "", false, r); err == nil || !strings.Contains(err.Error(), "plugin folder") {
		t.Errorf("missing plugin dir: %v", err)
	}
	write(t, filepath.Join(PluginDir("db"), ".claude-plugin", "plugin.json"), "{}")
	got, err := Resolve(cfg, []string{"db"}, "", true, r)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.PluginDirs) != 1 || got.MCPServers["pg"]["env"].(map[string]string)["PW"] != "PGPW" {
		t.Errorf("%+v", got)
	}
	if got.MCPServers["web"]["headers"].(map[string]string)["Authorization"] != "TOK" {
		t.Errorf("header not resolved: %+v", got.MCPServers["web"])
	}
	if len(got.Env) != 1 || got.Env[0] != "DB_TOKEN=TOK" {
		t.Errorf("env %v", got.Env)
	}
	if strings.Join(got.AllowTools, ",") != "mcp__pg__*,mcp__web__*" || len(got.AllowCommands) != 1 {
		t.Errorf("allow %v %v", got.AllowTools, got.AllowCommands)
	}
	if rw, _ := Resolve(cfg, []string{"db"}, "", false, r); len(rw.AllowCommands) != 0 {
		t.Error("allow_commands only matter for read-only sessions")
	}
	_ = mem.Delete("db", "pg-pass")
	if _, err := Resolve(cfg, []string{"db"}, "", false, r); err == nil || !strings.Contains(err.Error(), "not set") {
		t.Errorf("unset secret: %v", err)
	}
}

func TestMergeMCPConfigMode(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "mcp-s.json")
	write(t, existing, `{"mcpServers":{"guild-work":{"command":"x"}}}`)
	if err := os.Chmod(existing, 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := MergeMCPConfig(existing, existing, map[string]map[string]any{"pg": {"command": "pg"}})
	if err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	var doc struct {
		MCPServers map[string]any `json:"mcpServers"`
	}
	raw, _ := os.ReadFile(p)
	_ = json.Unmarshal(raw, &doc)
	if len(doc.MCPServers) != 2 {
		t.Errorf("servers %s", raw)
	}
	if _, err := MergeMCPConfig(existing, existing, map[string]map[string]any{"pg": {}}); err == nil {
		t.Error("a name clash must be refused")
	}
	if got, _ := MergeMCPConfig("", filepath.Join(dir, "none.json"), nil); got != "" {
		t.Error("nothing to add must not write a file")
	}
}

func TestKeychainCopiesASecretFromTheEarlierServiceName(t *testing.T) {
	items := map[string]string{"AiMessage skill db\x00pw": "old-value"}
	k := NewKeychainWith(func(stdin, name string, args ...string) (string, error) {
		switch {
		case len(args) > 0 && args[0] == "-i":
			f := strings.Fields(stdin) // add-generic-password -U -s "svc" -a "acct" -X hex
			raw, _ := hex.DecodeString(f[len(f)-1])
			service := strings.Trim(f[3]+" "+f[4]+" "+f[5], `"`)
			items[service+"\x00pw"] = string(raw)
			return "", nil
		case args[0] == "find-generic-password":
			if v, ok := items[args[2]+"\x00"+args[4]]; ok {
				return v + "\n", nil
			}
			return "", errors.New("exit status 44: The specified item could not be found in the keychain.")
		}
		return "", nil
	})
	v, err := k.Get("db", "pw")
	if err != nil || v != "old-value" {
		t.Fatalf("get %q %v", v, err)
	}
	if items["Guild skill db\x00pw"] != "old-value" {
		t.Errorf("the secret was not copied to the new service name: %v", items)
	}
	if _, err := k.Get("other", "pw"); !errors.Is(err, ErrNotSet) {
		t.Errorf("a secret that exists nowhere: %v", err)
	}
}
