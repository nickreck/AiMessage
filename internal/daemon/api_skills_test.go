package daemon

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/guard"
	"github.com/nickreck/aimessage/internal/hooks"
	"github.com/nickreck/aimessage/internal/sessions"
	"github.com/nickreck/aimessage/internal/skills"
)

const skillSecret = "s3cr3t-pg-password-9f2"
const skillToken = "tok-env-secret-77a"

// envChatAgent is the chat agent that also writes the skill variables and the guard list it was
// started with to files, so a test can see the process environment.
func envChatAgent() string {
	return strings.Replace(chatAgent, `echo "$@" >> "$AIMESSAGE_HOME/argv.log"`,
		`echo "$@" >> "$AIMESSAGE_HOME/argv.log"
printf '%s' "$DB_TOKEN" > "$AIMESSAGE_HOME/env-token.log"
printf '%s' "$AIMESSAGE_GUARD_ALLOW" > "$AIMESSAGE_HOME/env-guard.log"`, 1)
}

func skillHarness(t *testing.T) (*harness, string) {
	t.Helper()
	h := newHarness(t)
	if err := os.WriteFile(filepath.Join(h.home, "bin", "claude"), []byte(envChatAgent()), 0o755); err != nil {
		t.Fatal(err)
	}
	isolateAgents(t)
	h.srv.sess.Profile = h.srv.profileFor
	t.Setenv("DB_TOKEN_SRC", skillToken)
	return h, gitRepo(t)
}

func (h *harness) addSkill(sk config.Skill) SkillView {
	h.t.Helper()
	var v SkillView
	h.want(200, "POST", "/v1/skills", sk, &v)
	return v
}

func (h *harness) setSecret(id, name, value string) {
	h.t.Helper()
	h.want(200, "PUT", "/v1/skills/"+id+"/secrets/"+name, SecretRequest{Value: value}, nil)
}

func dbSkill(readOnly bool) config.Skill {
	id, name := "dbread", "Database read"
	if !readOnly {
		id, name = "dbwrite", "Database write"
	}
	srv := "pg" + strings.TrimPrefix(id, "db")
	return config.Skill{ID: id, Name: name, Projects: []string{"*"}, ReadOnly: readOnly,
		MCPServers: map[string]config.MCPServer{srv: {Command: "pg-mcp", Env: map[string]string{"PGPASSWORD": "keychain:pg-pass"}}},
		Env:        map[string]string{"DB_TOKEN": "env:DB_TOKEN_SRC"}, AllowCommands: []string{"./scripts/query"}}
}

func importSkillFolder(t *testing.T, h *harness, id string) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "pg-skill")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "SKILL.md"), []byte("---\nname: pg\ndescription: query\n---\nUse the pg tools."), 0o644); err != nil {
		t.Fatal(err)
	}
	var rep SkillImportReply
	h.want(200, "POST", "/v1/skills/import", SkillImportRequest{Path: src, ID: id, Name: id}, &rep)
	if !rep.Plugin || len(rep.ImportedSkills) != 1 {
		t.Fatalf("import reply %+v", rep)
	}
}

func TestSkillsAPILibrary(t *testing.T) {
	h, _ := skillHarness(t)
	var list SkillList
	h.want(200, "GET", "/v1/skills", nil, &list)
	if len(list.Skills) != 0 {
		t.Fatal("library not empty")
	}
	v := h.addSkill(dbSkill(true))
	if len(v.Secrets) != 2 {
		t.Fatalf("secrets %+v", v.Secrets)
	}
	h.want(409, "POST", "/v1/skills", dbSkill(true), nil)
	bad := dbSkill(true)
	bad.ID, bad.Name = "lit", "Literal"
	bad.Env = map[string]string{"DB_TOKEN": "hunter2"}
	bad.MCPServers = nil
	h.want(400, "POST", "/v1/skills", bad, nil)
	h.want(404, "GET", "/v1/skills/nope", nil, nil)

	// Secrets are write-only and only for references the skill has.
	h.want(404, "PUT", "/v1/skills/dbread/secrets/other", SecretRequest{Value: "x"}, nil)
	h.setSecret("dbread", "pg-pass", skillSecret)
	var got SkillView
	h.want(200, "GET", "/v1/skills/dbread", nil, &got)
	set := map[string]bool{}
	for _, s := range got.Secrets {
		set[s.Ref] = s.Set
	}
	if !set["keychain:pg-pass"] || !set["env:DB_TOKEN_SRC"] {
		t.Errorf("secret status %+v", got.Secrets)
	}
	for _, p := range []string{"/v1/skills", "/v1/skills/dbread", "/v1/settings"} {
		h.want(200, "GET", p, nil, nil)
		if strings.Contains(h.lastBody, skillSecret) || strings.Contains(h.lastBody, skillToken) {
			t.Errorf("GET %s returned a secret value", p)
		}
	}
	h.want(200, "DELETE", "/v1/skills/dbread/secrets/pg-pass", nil, nil)
	h.want(200, "GET", "/v1/skills/dbread", nil, &got)
	for _, s := range got.Secrets {
		if s.Ref == "keychain:pg-pass" && s.Set {
			t.Error("secret still set after delete")
		}
	}

	// Patch.
	h.want(200, "PATCH", "/v1/skills/dbread", map[string]any{"description": "reads", "projects": []string{"api"}, "risk": []string{"changes_stored_data_or_schema"}}, &got)
	if got.Description != "reads" || got.Projects[0] != "api" || got.Risk[0] != "changes_stored_data_or_schema" || got.ID != "dbread" || !got.ReadOnly {
		t.Errorf("patched %+v", got.Skill)
	}
	h.want(400, "PATCH", "/v1/skills/dbread", map[string]any{"env": map[string]string{"PATH": "env:X"}}, nil)
	h.want(404, "PATCH", "/v1/skills/zzz", map[string]any{"name": "x"}, nil)

	// Import, then delete removes the files.
	importSkillFolder(t, h, "imp")
	if !skills.HasPlugin("imp") {
		t.Error("no plugin after import")
	}
	h.want(409, "POST", "/v1/skills/import", SkillImportRequest{Path: t.TempDir(), ID: "imp"}, nil)
	h.want(400, "POST", "/v1/skills/import", SkillImportRequest{Path: "relative/dir", ID: "x"}, nil)
	h.want(400, "POST", "/v1/skills/import", SkillImportRequest{Path: t.TempDir(), ID: "empty"}, nil)
	h.want(200, "DELETE", "/v1/skills/imp", nil, nil)
	if _, err := os.Stat(skills.SkillDir("imp")); err == nil {
		t.Error("skill files left after delete")
	}
	h.want(404, "DELETE", "/v1/skills/imp", nil, nil)
}

func TestSkillsLaunchPlumbingAndSecretHygiene(t *testing.T) {
	h, _ := skillHarness(t)
	importSkillFolder(t, h, "dbwrite")
	sk := dbSkill(false)
	h.want(200, "DELETE", "/v1/skills/dbwrite", nil, nil) // replace the imported entry with the full definition, keeping files
	importSkillFolder(t, h, "dbwrite")
	h.want(200, "PATCH", "/v1/skills/dbwrite", map[string]any{"name": sk.Name, "mcp_servers": sk.MCPServers, "env": sk.Env}, nil)
	h.setSecret("dbwrite", "pg-pass", skillSecret)

	row := h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Prompt: "hello", Name: "s", Mode: "chat", Skills: []string{"dbwrite"}})
	if len(row.Skills) != 1 || row.Skills[0] != "dbwrite" {
		t.Fatalf("row skills %v", row.Skills)
	}
	var got sessions.Row
	h.want(200, "GET", "/v1/sessions/"+row.ID, nil, &got)
	if len(got.Skills) != 1 {
		t.Errorf("session API skills %v", got.Skills)
	}
	var argv string
	waitFor(t, "launch", func() bool { argv = h.argvLog(); return strings.Contains(argv, "--mcp-config") })
	mcpPath := sessions.MCPConfigPath(row.ID)
	if !strings.Contains(argv, "--plugin-dir "+skills.PluginDir("dbwrite")) || !strings.Contains(argv, "--mcp-config "+mcpPath) {
		t.Errorf("argv lacks the plugin dir or the mcp config:\n%s", argv)
	}
	if strings.Count(argv, "--mcp-config") != 1 {
		t.Errorf("want ONE mcp-config: %s", argv)
	}
	if strings.Contains(argv, "mcp__pgwrite__*") == false {
		t.Errorf("skill tools not allow-listed: %s", argv)
	}
	st, err := os.Stat(mcpPath)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mcp config mode %v", st.Mode().Perm())
	}
	raw, _ := os.ReadFile(mcpPath)
	if !strings.Contains(string(raw), skillSecret) || !strings.Contains(string(raw), `"pgwrite"`) {
		t.Errorf("mcp config lacks the resolved server:\n%s", raw)
	}
	waitFor(t, "env", func() bool {
		b, _ := os.ReadFile(filepath.Join(h.home, "env-token.log"))
		return string(b) == skillToken
	})

	// The secrets are in the mcp-config file and the agent's environment, nowhere else on disk
	// (the fake agent's own env-token.log is the test's view of the environment).
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/chat/send", ChatSendRequest{Text: "ping"}, nil)
	waitFor(t, "reply", func() bool { return strings.Contains(lastAssistantText(h.chatSnapshot(row.ID)), "pong: ping") })
	h.want(200, "GET", "/v1/sessions", nil, nil)
	h.want(200, "GET", "/v1/sessions/"+row.ID+"/chat", nil, nil)
	for _, body := range []string{h.lastBody} {
		if strings.Contains(body, skillSecret) || strings.Contains(body, skillToken) {
			t.Error("a secret reached an API reply")
		}
	}
	h.srv.sess.Shutdown() // flush
	_ = filepath.WalkDir(h.home, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || p == mcpPath || filepath.Base(p) == "env-token.log" {
			return nil
		}
		b, _ := os.ReadFile(p)
		if strings.Contains(string(b), skillSecret) || strings.Contains(string(b), skillToken) {
			t.Errorf("secret value found in %s", p)
		}
		return nil
	})

	h.want(200, "POST", "/v1/sessions/"+row.ID+"/close", nil, nil)
	if _, err := os.Stat(mcpPath); err == nil {
		t.Error("the mcp config (with secrets) outlived the session")
	}
	// A skill in use cannot be deleted; closed, it can.
	row2 := h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Prompt: "again", Name: "s2", Mode: "chat", Skills: []string{"dbwrite"}})
	h.want(409, "DELETE", "/v1/skills/dbwrite", nil, nil)
	h.want(200, "POST", "/v1/sessions/"+row2.ID+"/close", nil, nil)

	// Refusals: unknown skill, missing secret.
	h.want(400, "POST", "/v1/sessions", sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Prompt: "x", Name: "u", Mode: "chat", Skills: []string{"ghost"}}, nil)
	h.want(200, "DELETE", "/v1/skills/dbwrite/secrets/pg-pass", nil, nil)
	h.want(400, "POST", "/v1/sessions", sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Prompt: "x", Name: "u", Mode: "chat", Skills: []string{"dbwrite"}}, nil)
	if !strings.Contains(h.lastBody, "pg-pass") || strings.Contains(h.lastBody, skillSecret) {
		t.Errorf("error should name the missing secret, not leak: %s", h.lastBody)
	}
}

func TestSkillsReadOnlySessions(t *testing.T) {
	h, repo := skillHarness(t)
	h.addSkill(dbSkill(true))
	h.addSkill(dbSkill(false))
	h.setSecret("dbread", "pg-pass", skillSecret)
	h.setSecret("dbwrite", "pg-pass", skillSecret)
	mk := func(skillsList ...string) sessions.CreateRequest {
		return sessions.CreateRequest{Repo: repo, Tool: "claude", Model: "opus", Name: "ro", Mode: "chat", Policy: "readonly", Prompt: "look", Skills: skillsList}
	}
	// A skill that is not read-only is refused, not dropped.
	h.want(400, "POST", "/v1/sessions", mk("dbwrite"), nil)
	if !strings.Contains(h.lastBody, "not read-only") {
		t.Errorf("refusal reason: %s", h.lastBody)
	}
	if strings.Contains(h.argvLog(), "pgwrite") {
		t.Error("a refused session was launched")
	}
	// A mix is refused too.
	h.want(400, "POST", "/v1/sessions", mk("dbread", "dbwrite"), nil)

	row := h.create(mk("dbread"))
	var argv string
	waitFor(t, "launch", func() bool { argv = h.argvLog(); return strings.Contains(argv, "--mcp-config") })
	if !strings.Contains(argv, "mcp__pgread__*") || !strings.Contains(argv, "mcp__aimessage-memory__*") {
		t.Errorf("tools not allow-listed:\n%s", argv)
	}
	wantReadonlySettings(t, "skills", row.ID, repo)
	// The guard of that session allows the skill's script and still refuses another one.
	var lines []string
	waitFor(t, "guard env", func() bool {
		b, _ := os.ReadFile(filepath.Join(h.home, "env-guard.log"))
		lines = strings.Split(strings.TrimSpace(string(b)), "\n")
		return len(lines) > 0 && lines[0] != ""
	})
	g := guard.Options{ExtraRunners: lines}
	if d := g.Classify("./scripts/query --table users"); !d.Allow {
		t.Errorf("the skill's command was not allowed: %s", d.Reason)
	}
	if d := g.Classify("./scripts/other"); d.Allow {
		t.Error("an unlisted script must stay refused")
	}
	if d := (guard.Options{}).Classify("./scripts/query"); d.Allow {
		t.Error("without the skill the command is refused")
	}
	if hooks.GuardEnv != "AIMESSAGE_GUARD_ALLOW" {
		t.Error("the fake agent logs the wrong variable")
	}
}

func TestSkillDocsAreWrittenReadAndRemoved(t *testing.T) {
	h := newHarness(t)
	h.want(404, "GET", "/v1/skills/nope/docs", nil, nil)
	h.want(404, "PUT", "/v1/skills/nope/docs/x", SkillDocWrite{Markdown: "x"}, nil)
	sk := h.addSkill(config.Skill{ID: "tips", Name: "Tips", Description: "Team tips"})
	if sk.Plugin {
		t.Fatal("a skill added without files has no plugin")
	}
	var list SkillDocList
	h.want(200, "GET", "/v1/skills/tips/docs", nil, &list)
	if list.Docs == nil || len(list.Docs) != 0 {
		t.Fatalf("an empty list, not null: %s", h.lastBody)
	}
	var d skills.Doc
	h.want(200, "PUT", "/v1/skills/tips/docs/deploys", SkillDocWrite{Markdown: "Deploy on Tuesdays."}, &d)
	if d.Name != "deploys" || !strings.HasPrefix(d.Markdown, "---\nname: \"deploys\"\ndescription: \"Team tips\"\n---") || !strings.Contains(d.Markdown, "Deploy on Tuesdays.") {
		t.Fatalf("%+v", d)
	}
	var got SkillView
	h.want(200, "GET", "/v1/skills/tips", nil, &got)
	if !got.Plugin || !skills.HasPlugin("tips") {
		t.Fatalf("writing a skill makes the plugin a session is given: %+v", got.Skill)
	}
	h.want(400, "PUT", "/v1/skills/tips/docs/Bad Name", SkillDocWrite{Markdown: "x"}, nil)
	h.want(400, "PUT", "/v1/skills/tips/docs/empty", SkillDocWrite{Markdown: " "}, nil)
	h.want(200, "PUT", "/v1/skills/tips/docs/deploys", SkillDocWrite{Markdown: "Deploy on Wednesdays."}, &d)
	h.want(200, "GET", "/v1/skills/tips/docs", nil, &list)
	if len(list.Docs) != 1 || !strings.Contains(list.Docs[0].Markdown, "Wednesdays") {
		t.Fatalf("%+v", list)
	}
	h.want(200, "DELETE", "/v1/skills/tips/docs/deploys", nil, nil)
	h.want(404, "DELETE", "/v1/skills/tips/docs/deploys", nil, nil)
	h.want(200, "GET", "/v1/skills/tips", nil, &got)
	if !got.Plugin || !skills.HasPlugin("tips") {
		t.Fatal("removing the last instructions keeps the skill and its plugin usable")
	}
}
