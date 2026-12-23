//go:build integration

package memory

import (
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func isolate(t *testing.T) {
	t.Helper()
	t.Setenv("GUILD_HOME", t.TempDir())
	t.Setenv("GUILD_PROJECTS_FILE", filepath.Join(t.TempDir(), "projects.toml"))
	t.Setenv("GUILD_EMBEDDER", "hash")
	projectMu.Lock()
	projectCache = map[string]cachedRef{}
	projectMu.Unlock()
}

func newSvc(t *testing.T) *Service {
	t.Helper()
	isolate(t)
	s, err := Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func mustCall(t *testing.T, s *Service, name string, args map[string]any) map[string]any {
	t.Helper()
	out, err := s.Call(name, args, false)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	m, _ := out.(map[string]any)
	return m
}

func TestReRecordKeepsOneFullTextRow(t *testing.T) {
	s := newSvc(t)
	for _, detail := range []string{"first wording about zebras", "second wording about giraffes"} {
		mustCall(t, s, "record_fact", map[string]any{"statement": "Animals", "detail": detail, "project_only": false})
	}
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM nodes_fts`).Scan(&n)
	if n != 1 {
		t.Fatalf("fts rows = %d, want 1", n)
	}
	if hits, _ := s.Search("zebras", 5); len(hits) != 0 {
		t.Fatalf("stale text still matches: %+v", hits)
	}
	if hits, _ := s.Search("giraffes", 5); len(hits) != 1 {
		t.Fatalf("new text not found: %+v", hits)
	}
}

func TestScopeTiersAndAllProjects(t *testing.T) {
	s := newSvc(t)
	mustCall(t, s, "record_lesson", map[string]any{"title": "cache invalidation lesson", "detail": "mine", "project_key": "alpha"})
	mustCall(t, s, "record_lesson", map[string]any{"title": "cache invalidation lesson global", "detail": "shared", "global_scope": true, "project_key": "alpha"})
	mustCall(t, s, "record_lesson", map[string]any{"title": "cache invalidation lesson other", "detail": "theirs", "project_key": "beta"})

	res, err := s.SearchWith(SearchOptions{Query: "cache invalidation lesson", Project: "alpha", Limit: 10, ExcerptLimit: -1})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 2 {
		t.Fatalf("want current+global only, got %+v", res.Hits)
	}
	if res.Hits[0].Project != "alpha" || res.Hits[1].Scope != "global" {
		t.Fatalf("tier order wrong: %+v", res.Hits)
	}
	res, _ = s.SearchWith(SearchOptions{Query: "cache invalidation lesson", Project: "alpha", AllProjects: true, Limit: 10, ExcerptLimit: -1})
	if len(res.Hits) != 3 || res.Hits[2].Project != "beta" {
		t.Fatalf("other project should come last: %+v", res.Hits)
	}
}

func TestRecencyWeighting(t *testing.T) {
	s := newSvc(t)
	mustCall(t, s, "record_fact", map[string]any{"statement": "deploy runs on fridays old"})
	mustCall(t, s, "record_fact", map[string]any{"statement": "deploy runs on fridays new"})
	old := time.Now().AddDate(-2, 0, 0).Unix()
	if _, err := s.db.Exec(`UPDATE nodes SET updated_at=? WHERE name LIKE '%old'`, old); err != nil {
		t.Fatal(err)
	}
	s.gen.Add(1)
	hits, _ := s.Search("deploy fridays", 5)
	if len(hits) != 2 || !strings.HasSuffix(hits[0].Name, "new") {
		t.Fatalf("recent record should rank first: %+v", hits)
	}
	if hits[1].Score >= hits[0].Score {
		t.Fatalf("old not decayed: %+v", hits)
	}
}

func TestOneHopExpansion(t *testing.T) {
	s := newSvc(t)
	mustCall(t, s, "record_problem_solution", map[string]any{"problem": "flaky websocket reconnect", "solution": "add jittered backoff to the dialer"})
	res, _ := s.SearchWith(SearchOptions{Query: "flaky websocket reconnect", Limit: 5, ExcerptLimit: -1})
	var sol *hit
	for i := range res.Hits {
		if res.Hits[i].Label == "Solution" {
			sol = &res.Hits[i]
		}
	}
	if sol == nil || sol.Via == 0 {
		t.Fatalf("solution should join through its SOLVES edge: %+v", res.Hits)
	}
	if len(res.Hits[0].Related) == 0 {
		t.Fatalf("top hit should list its neighbours: %+v", res.Hits[0])
	}
}

func TestExploreDirectionPredicateLineage(t *testing.T) {
	s := newSvc(t)
	mustCall(t, s, "record_batch", map[string]any{"items": []any{
		map[string]any{"type": "relation", "subject": "Risk Analytics", "predicate": "ingests from", "object": "orders topic"},
		map[string]any{"type": "relation", "subject": "orders topic", "predicate": "is ingested by", "object": "Billing"}, // passive: Billing ingests from orders topic
		map[string]any{"type": "relation", "subject": "orders topic", "predicate": "ingests from", "object": "checkout api", "former": true},
		map[string]any{"type": "relation", "subject": "A", "predicate": "depends on", "object": "B"},
		map[string]any{"type": "relation", "subject": "B", "predicate": "depends on", "object": "C"},
	}})
	out, err := s.ExploreWith(ExploreOptions{Entity: "orders topic", Predicate: "ingests from", Direction: "in"})
	if err != nil {
		t.Fatal(err)
	}
	m := out.(map[string]any)
	rels := m["relations"].([]map[string]any)
	if len(rels) != 2 {
		t.Fatalf("who ingests from orders topic: %v", rels)
	}
	out, _ = s.ExploreWith(ExploreOptions{Entity: "orders topic", IncludeHistory: true})
	var former int
	for _, r := range out.(map[string]any)["relations"].([]map[string]any) {
		if r["current"] == false {
			former++
		}
	}
	if former != 1 {
		t.Fatalf("former relation missing: %v", out)
	}
	out, _ = s.ExploreWith(ExploreOptions{Entity: "a", Predicate: "depends on", Direction: "out", Depth: 3})
	lin := out.(map[string]any)["lineage"].([]map[string]any)
	if len(lin) != 2 || lin[1]["name"] != "C" || lin[1]["hops"] != 2 {
		t.Fatalf("lineage: %v", lin)
	}
	out, _ = s.Explore("nothing like this", 1)
	if out.(map[string]any)["found"] != false {
		t.Fatalf("unknown entity: %v", out)
	}
}

func TestSupersedeFlagAndPreferences(t *testing.T) {
	s := newSvc(t)
	a := mustCall(t, s, "record_preference", map[string]any{"subject": "Python packaging", "stance": "use pip"})
	b := mustCall(t, s, "record_preference", map[string]any{"subject": "python packaging", "stance": "use uv"})
	hits, _ := s.Search("python packaging", 5)
	if len(hits) != 1 || hits[0].Summary != "use uv" {
		t.Fatalf("newest preference should win: %+v", hits)
	}
	res, _ := s.SearchWith(SearchOptions{Query: "python packaging", IncludeHistory: true, Limit: 5, ExcerptLimit: -1})
	if len(res.Hits) != 2 {
		t.Fatalf("history missing: %+v", res.Hits)
	}
	x := mustCall(t, s, "record_fact", map[string]any{"statement": "wrong claim"})
	y := mustCall(t, s, "record_fact", map[string]any{"statement": "right claim"})
	if _, err := s.Call("supersede", map[string]any{"old_id": fmt.Sprint(x["id"]), "new_id": fmt.Sprintf("#%v", y["id"]), "reason": "r"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Call("supersede", map[string]any{"old_id": "9999", "new_id": "1"}, false); err == nil {
		t.Fatal("unknown id should error")
	}
	if _, err := s.Call("flag_incorrect", map[string]any{"node_id": fmt.Sprint(b["id"]), "note": "outdated"}, false); err != nil {
		t.Fatal(err)
	}
	rv, _ := s.Review()
	if len(rv.([]map[string]any)) != 1 {
		t.Fatalf("review: %v", rv)
	}
	_ = a
}

func TestToolsMatchReferenceSurface(t *testing.T) {
	want := map[string][]string{
		"memory_context": nil, "memory_search": {"query"}, "memory_explore": {"entity"}, "memory_ingest": {"path"},
		"memory_read_source": {"source_id"}, "memory_sources": nil, "memory_status": nil,
		"record_decision": {"title", "rationale"}, "record_lesson": {"title", "detail"}, "record_problem_solution": {"problem", "solution"},
		"record_preference": {"subject", "stance"}, "record_idea": {"title"}, "record_fact": {"statement"},
		"record_relation": {"subject", "predicate", "object"}, "record_question": {"question"}, "record_batch": {"items"},
		"supersede": {"old_id", "new_id"}, "flag_incorrect": {"node_id"},
	}
	tools := Tools()
	if len(tools) != 18 {
		t.Fatalf("%d tools", len(tools))
	}
	for _, tl := range tools {
		req, ok := want[tl.Name]
		if !ok {
			t.Fatalf("unexpected tool %s", tl.Name)
		}
		got, _ := tl.InputSchema["required"].([]string)
		if strings.Join(got, ",") != strings.Join(req, ",") {
			t.Errorf("%s required = %v, want %v", tl.Name, got, req)
		}
		if tl.InputSchema["type"] != "object" || tl.Description == "" {
			t.Errorf("%s malformed", tl.Name)
		}
	}
}

func TestToolsAcceptReferenceArguments(t *testing.T) {
	s := newSvc(t)
	mustCall(t, s, "record_decision", map[string]any{"title": "Use Postgres", "rationale": "need transactions",
		"selected": []any{map[string]any{"name": "Postgres", "kind": "database"}}, "rejected": []any{"Mongo", map[string]any{"name": "Neo4j", "kind": "database", "reason": "JVM"}}, "component": "billing-api"})
	mustCall(t, s, "record_fact", map[string]any{"statement": "billing-api reads orders", "topic": "data_flow", "about": []any{map[string]any{"name": "billing-api", "type": "system", "aliases": []any{"billing"}}}})
	res := mustCall(t, s, "memory_search", map[string]any{"query": "postgres transactions", "labels": []any{"Decision"}, "limit": float64(3)})
	hits := res["hits"].([]hit)
	if len(hits) != 1 || hits[0].Label != "Decision" || res["remember"] == "" {
		t.Fatalf("%v", res)
	}
	ex := mustCall(t, s, "memory_explore", map[string]any{"entity": "billing"}) // by alias
	if ex["found"] != true || len(ex["facts"].([]map[string]any)) == 0 {
		t.Fatalf("explore by alias: %v", ex)
	}
	if _, err := s.Call("memory_search", map[string]any{}, false); err == nil {
		t.Fatal("missing query should error")
	}
	if _, err := s.Call("record_decision", map[string]any{"rationale": "x"}, false); err == nil || !strings.Contains(err.Error(), "title") {
		t.Fatalf("error should name the field: %v", err)
	}
	st := mustCall(t, s, "memory_status", nil)
	if st["mode"] != "read-write" || st["degraded"] != false {
		t.Fatalf("%v", st)
	}
}

func TestBatchReportsPerItemErrors(t *testing.T) {
	s := newSvc(t)
	res := mustCall(t, s, "record_batch", map[string]any{"items": []any{
		map[string]any{"type": "fact", "text": "synonym field names work"},
		map[string]any{"type": "wat"},
		"not an object",
		map[string]any{"type": "relation", "from": "x", "to": "y", "relation": "uses"},
	}})
	if res["saved"] != 2 || res["failed"] != 2 || res["hint"] == nil {
		t.Fatalf("%v", res)
	}
}

func TestContextSectionsAndCache(t *testing.T) {
	s := newSvc(t)
	mustCall(t, s, "record_preference", map[string]any{"subject": "Editor", "stance": "vim keys everywhere"})
	mustCall(t, s, "record_decision", map[string]any{"title": "Use WAL mode", "rationale": "concurrent readers", "project_key": "alpha"})
	mustCall(t, s, "record_lesson", map[string]any{"title": "Close rows early", "detail": "single connection deadlocks", "project_key": "alpha"})
	mustCall(t, s, "record_decision", map[string]any{"title": "Pin the toolchain", "rationale": "reproducible builds", "project_key": "alpha"})
	text, err := s.Context("alpha", "wal mode readers")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"<memory", "Relevant to this task", "Preferences (global)", "Decisions in alpha", "Lessons and fixes in alpha", "Use WAL mode", "vim keys", "</memory>"} {
		if !strings.Contains(text, w) {
			t.Errorf("context lacks %q:\n%s", w, text)
		}
	}
	if len(text) > contextBudget+200 {
		t.Fatalf("over budget: %d", len(text))
	}
	again, _ := s.Context("alpha", "wal mode readers")
	if again != text {
		t.Fatal("cache returned different text")
	}
	mustCall(t, s, "record_lesson", map[string]any{"title": "Fresh lesson", "detail": "appears after write", "project_key": "alpha"})
	after, _ := s.Context("alpha", "wal mode readers")
	if !strings.Contains(after, "Fresh lesson") {
		t.Fatal("cache not invalidated by a write")
	}
	if empty, _ := newSvc(t).Context("nobody", ""); empty != "" {
		t.Fatalf("empty memory should give empty context, got %q", empty)
	}
}

func TestEnqueuedIngestAndRecordsDrain(t *testing.T) {
	s := newSvc(t)
	dir := t.TempDir()
	p := filepath.Join(dir, "notes.md")
	_ = os.WriteFile(p, []byte("We chose sqlite for embedded storage."), 0o600)
	if _, err := s.Call("memory_ingest", map[string]any{"path": p}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Call("record_fact", map[string]any{"statement": "queued fact"}, true); err != nil {
		t.Fatal(err)
	}
	s.drain()
	rows, _ := s.db.Query(`SELECT kind, status, error FROM jobs ORDER BY id`)
	defer rows.Close()
	for rows.Next() {
		var k, st, e string
		_ = rows.Scan(&k, &st, &e)
		if st != "done" {
			t.Errorf("job %s %s %s", k, st, e)
		}
	}
	if src, _ := s.Sources(5); len(src.([]map[string]any)) != 1 {
		t.Fatal("queued ingest not applied")
	}
}

func TestDegradedSchemaNewerSpoolsAndReplays(t *testing.T) {
	isolate(t)
	path := filepath.Join(t.TempDir(), "memory.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	mustCall(t, s, "record_fact", map[string]any{"statement": "kept across the degraded period"})
	_ = s.Close()
	raw, _ := sql.Open("sqlite", "file:"+path)
	_, _ = raw.Exec(`PRAGMA user_version=99`)
	raw.Close()

	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if d.Degraded() == "" || !strings.Contains(d.Degraded(), "newer") {
		t.Fatalf("degraded = %q", d.Degraded())
	}
	if hits, _ := d.Search("kept degraded", 5); len(hits) != 1 {
		t.Fatalf("reads must work while degraded: %+v", hits)
	}
	res := mustCall(t, d, "record_fact", map[string]any{"statement": "written while read-only"})
	if res["status"] != "spooled" || res["degraded"] != true {
		t.Fatalf("%v", res)
	}
	if q := mustCall(t, d, "record_fact", map[string]any{"statement": "queued via daemon-down path"}); q["status"] != "spooled" {
		t.Fatalf("%v", q)
	}
	st := mustCall(t, d, "memory_status", nil)
	if st["mode"] != "read-only" || !strings.Contains(fmt.Sprint(st["degraded_reason"]), "newer") {
		t.Fatalf("status must report degraded: %v", st)
	}
	_ = d.Close()

	raw, _ = sql.Open("sqlite", "file:"+path)
	_, _ = raw.Exec(`PRAGMA user_version=2`)
	raw.Close()
	h, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if h.Degraded() != "" {
		t.Fatal(h.Degraded())
	}
	h.drain()
	if hits, _ := h.Search("written while read-only", 5); len(hits) != 1 {
		t.Fatalf("spool not replayed: %+v", hits)
	}
}

func TestDegradedReadOnlyFilesystem(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	isolate(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "memory.db")
	s, _ := Open(path)
	mustCall(t, s, "record_fact", map[string]any{"statement": "survives read-only mount"})
	_ = s.Close()
	_ = os.Remove(path + "-wal")
	_ = os.Remove(path + "-shm")
	_ = os.Chmod(path, 0o400)
	_ = os.Chmod(dir, 0o500)
	defer os.Chmod(dir, 0o700)
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.Degraded() == "" {
		t.Fatal("expected degraded mode")
	}
	if hits, _ := d.Search("survives", 5); len(hits) != 1 {
		t.Fatalf("reads must work: %+v", hits)
	}
	res := mustCall(t, d, "record_fact", map[string]any{"statement": "nope"})
	if res["status"] != "degraded" || res["saved"] != false {
		t.Fatalf("clear degraded status expected: %v", res)
	}
}

func TestProjectIdentity(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git missing")
	}
	isolate(t)
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	root, _ := filepath.EvalSymlinks(t.TempDir())
	repo := filepath.Join(root, "checkout")
	_ = os.MkdirAll(repo, 0o755)
	run(repo, "init", "-q")
	run(repo, "remote", "add", "origin", "git@github.com:Acme/Widgets.git")
	run(repo, "commit", "-q", "--allow-empty", "-m", "x")
	wt := filepath.Join(root, "wt")
	run(repo, "worktree", "add", "-q", wt, "-b", "feature")

	a, b := ResolveProject(repo), ResolveProject(wt)
	if a.Key != "github.com/acme/widgets" || a.Key != b.Key || a.Name != "widgets" {
		t.Fatalf("clone and worktree must share identity: %+v %+v", a, b)
	}
	sub := filepath.Join(repo, "pkg")
	_ = os.MkdirAll(sub, 0o755)
	if ResolveProject(sub).Key != a.Key {
		t.Fatal("subdirectory must resolve to the repo")
	}
	if NormalizeRemote("https://user@GitHub.com:443/Acme/Widgets.git") != "github.com/acme/widgets" {
		t.Fatal(NormalizeRemote("https://user@GitHub.com:443/Acme/Widgets.git"))
	}

	// projects.toml groups repos, maps paths, adds aliases and excludes.
	cfg := fmt.Sprintf(`exclude = ["github.com/acme/secret"]
[[project]]
key = "acme-platform"
name = "Acme Platform"
repos = ["github.com/acme/widgets",
  "git@github.com:acme/gadgets.git"]
aliases = ["platform"]

[[project]]
key = "scratch"
paths = ["%s/scratch"]
`, root)
	_ = os.WriteFile(os.Getenv("GUILD_PROJECTS_FILE"), []byte(cfg), 0o600)
	projectMu.Lock()
	projectCache = map[string]cachedRef{}
	projectMu.Unlock()
	if r := ResolveProject(repo); r.Key != "acme-platform" || r.Name != "Acme Platform" {
		t.Fatalf("mapping: %+v", r)
	}
	if r := ResolveProject("platform"); r.Key != "acme-platform" {
		t.Fatalf("alias: %+v", r)
	}
	if r := ResolveProject(filepath.Join(root, "scratch", "x")); r.Key != "scratch" {
		t.Fatalf("path mapping: %+v", r)
	}
	secret := filepath.Join(root, "secret")
	_ = os.MkdirAll(secret, 0o755)
	run(secret, "init", "-q")
	run(secret, "remote", "add", "origin", "https://github.com/acme/secret")
	if !ResolveProject(secret).Ignored {
		t.Fatal("excluded remote must be ignored")
	}

	// .memoryignore with no rules excludes the whole repo; with rules, only matching paths from ingest.
	_ = os.WriteFile(filepath.Join(repo, ".memoryignore"), []byte("# nothing\n"), 0o600)
	projectMu.Lock()
	projectCache = map[string]cachedRef{}
	projectMu.Unlock()
	if !ResolveProject(repo).Ignored || !PathIgnored(filepath.Join(sub, "a.md")) {
		t.Fatal("empty .memoryignore excludes the repo")
	}
	s := newSvc(t)
	res, err := s.Call("record_fact", map[string]any{"statement": "never stored", "repo_path": repo}, false)
	if err != nil || res.(map[string]any)["status"] != "skipped" {
		t.Fatalf("%v %v", res, err)
	}
	if hits, _ := s.Search("never stored", 3); len(hits) != 0 {
		t.Fatal("ignored project leaked into memory")
	}
	_ = os.WriteFile(filepath.Join(repo, ".memoryignore"), []byte("private/\n*.draft.md\n"), 0o600)
	if ResolveProject(repo).Ignored && !strings.Contains(repo, "ignored") {
		projectMu.Lock()
		projectCache = map[string]cachedRef{}
		projectMu.Unlock()
	}
	if !PathIgnored(filepath.Join(repo, "private", "x.md")) || !PathIgnored(filepath.Join(repo, "docs", "a.draft.md")) || PathIgnored(filepath.Join(repo, "docs", "ok.md")) {
		t.Fatal("ignore globs")
	}
}

func TestBareNameFindsStoredRemoteKey(t *testing.T) {
	s := newSvc(t)
	_, _ = s.db.Exec(`INSERT INTO nodes(label,key,name,summary,scope,project_key,created_at,updated_at) VALUES('Fact','k','n','', 'project','github.com/acme/widgets',1,1)`)
	if r := s.project("widgets"); r.Key != "github.com/acme/widgets" {
		t.Fatalf("%+v", r)
	}
}
