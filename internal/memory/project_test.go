//go:build integration

package memory

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func insertNode(t *testing.T, s *Service, label, key, name, project string) int64 {
	t.Helper()
	var id int64
	scope := "project"
	if project == "" {
		scope = "global"
	}
	if err := s.db.QueryRow(`INSERT INTO nodes(label,key,name,summary,scope,project_key,created_at,updated_at) VALUES(?,?,?,'',?,?,1,1) RETURNING id`,
		label, key, name, scope, project).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func edge(t *testing.T, s *Service, src, dst int64, typ string) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO edges(src,dst,type,created_at) VALUES(?,?,?,1)`, src, dst, typ); err != nil {
		t.Fatal(err)
	}
}

func TestRelatedProjectsSignals(t *testing.T) {
	s := newSvc(t)
	pgres := insertNode(t, s, "Technology", "postgres", "Postgres", "")
	kafka := insertNode(t, s, "Technology", "kafka", "Kafka", "")
	redis := insertNode(t, s, "System", "redis", "Redis", "")
	s3 := insertNode(t, s, "System", "s3", "S3", "")

	// Shared selected technologies: two is enough.
	a := insertNode(t, s, "Decision", "da", "A", "github.com/acme/api")
	b := insertNode(t, s, "Decision", "db", "B", "github.com/other/web")
	edge(t, s, a, pgres, "SELECTED")
	edge(t, s, a, kafka, "SELECTED")
	edge(t, s, a, redis, "INVOLVES")
	edge(t, s, a, s3, "INVOLVES")
	edge(t, s, b, pgres, "SELECTED")
	edge(t, s, b, kafka, "SELECTED")

	// Same organization, nothing else in common.
	insertNode(t, s, "Fact", "fx", "X", "github.com/acme/billing")
	// Same repo name under another org: not related by organization.
	insertNode(t, s, "Fact", "fy", "Y", "github.com/stranger/api")

	// Three shared entities by any reference, but only one chosen technology.
	c := insertNode(t, s, "Lesson", "lc", "C", "github.com/third/jobs")
	d := insertNode(t, s, "Lesson", "ld", "D", "github.com/fourth/etl")
	for _, e := range []int64{pgres, redis, s3} {
		edge(t, s, c, e, "INVOLVES")
	}
	edge(t, s, d, pgres, "ABOUT")
	edge(t, s, d, redis, "ABOUT")
	edge(t, s, d, s3, "AFFECTS")
	// Two shared entities is below the threshold.
	e2 := insertNode(t, s, "Lesson", "le", "E", "github.com/fifth/low")
	edge(t, s, e2, redis, "INVOLVES")
	edge(t, s, e2, s3, "INVOLVES")

	got := s.relatedProjects("github.com/acme/api")
	for _, want := range []string{"github.com/other/web", "github.com/acme/billing", "github.com/third/jobs", "github.com/fourth/etl"} {
		if !got[want] {
			t.Errorf("%s should be related to acme/api: %v", want, got)
		}
	}
	for _, not := range []string{"github.com/stranger/api", "github.com/fifth/low", "github.com/acme/api"} {
		if got[not] {
			t.Errorf("%s must not be related: %v", not, got)
		}
	}
	// Entity overlap works from the other side too, and a below-threshold pair stays apart.
	if g := s.relatedProjects("github.com/third/jobs"); !g["github.com/fourth/etl"] || g["github.com/fifth/low"] {
		t.Errorf("third/jobs related = %v", g)
	}
	if remoteOwner("local/abc123") != "" || remoteOwner("scratch") != "" || remoteOwner("github.com/acme/api") != "github.com/acme" {
		t.Error("remoteOwner")
	}
}

func TestMigrateProjectKeys(t *testing.T) {
	s := newSvc(t)
	old := insertNode(t, s, "Decision", "d1", "Old keyed", "widgets")
	_ = old
	insertNode(t, s, "Decision", "d2", "Already remote", "github.com/acme/widgets")
	insertNode(t, s, "Fact", "f1", "Ambiguous a", "gadgets")
	insertNode(t, s, "Fact", "f2", "Ambiguous b", "github.com/acme/gadgets")
	insertNode(t, s, "Fact", "f3", "Ambiguous c", "github.com/other/gadgets")
	insertNode(t, s, "Fact", "f4", "Unknown repo", "mystery")
	// A row that would collide with one already under the remote key.
	insertNode(t, s, "Decision", "d1", "Collides", "github.com/acme/widgets")
	if _, err := s.db.Exec(`INSERT INTO excerpts(source_id,seq,text,scope,project_key) VALUES(1,0,'x','project','widgets')`); err != nil {
		t.Fatal(err)
	}

	moved, err := s.migrateProjectKeys()
	if err != nil {
		t.Fatal(err)
	}
	if moved != 1 { // the excerpt; the node collides with an existing row and stays
		t.Fatalf("moved %d", moved)
	}
	count := func(key string) (n int) {
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM nodes WHERE project_key=?`, key).Scan(&n)
		return
	}
	if count("gadgets") != 1 || count("mystery") != 1 {
		t.Fatal("ambiguous or unknown names must not move")
	}
	var ex string
	_ = s.db.QueryRow(`SELECT project_key FROM excerpts`).Scan(&ex)
	if ex != "github.com/acme/widgets" {
		t.Fatalf("excerpt key %q", ex)
	}
	// Idempotent.
	if m, _ := s.migrateProjectKeys(); m != 0 {
		t.Fatalf("second run moved %d", m)
	}

	// Without the colliding row the node moves, and a known checkout's remote
	// resolves a name nothing else in the database knows.
	s2 := newSvc(t)
	insertNode(t, s2, "Decision", "d1", "Old keyed", "orders")
	if m, _ := s2.migrateProjectKeys(); m != 0 {
		t.Fatalf("no remote is known yet: %d", m)
	}
	if m, err := s2.migrateProjectKeys("git@host.io:Team/Orders.git"); err != nil || m != 0 {
		t.Fatalf("an unnormalized key is not a remote key: %d %v", m, err)
	}
	if m, err := s2.migrateProjectKeys("host.io/team/orders"); err != nil || m != 1 {
		t.Fatalf("moved %d err %v", m, err)
	}
	var k string
	_ = s2.db.QueryRow(`SELECT project_key FROM nodes WHERE name='Old keyed'`).Scan(&k)
	if k != "host.io/team/orders" {
		t.Fatalf("key %q", k)
	}
}

func TestMigrateKeepsProjectsFileKeys(t *testing.T) {
	s := newSvc(t)
	cfg := "[[project]]\nkey = \"platform\"\nrepos = [\"github.com/acme/widgets\"]\n\n[[project]]\nkey = \"widgets\"\n"
	_ = os.WriteFile(os.Getenv("GUILD_PROJECTS_FILE"), []byte(cfg), 0o600)
	insertNode(t, s, "Fact", "f", "Mapped", "widgets")
	if m, _ := s.migrateProjectKeys(); m != 0 {
		t.Fatalf("a key the user chose in projects.toml must stay: moved %d", m)
	}
}

func TestAdoptProjectOnFirstSight(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git missing")
	}
	s := newSvc(t)
	insertNode(t, s, "Decision", "d1", "Folder keyed", "checkout")
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	repo = filepath.Join(repo, "checkout")
	_ = os.MkdirAll(repo, 0o755)
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "git@github.com:Acme/Checkout.git"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	if r := s.project(repo); r.Key != "github.com/acme/checkout" {
		t.Fatalf("%+v", r)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		var k string
		_ = s.db.QueryRow(`SELECT project_key FROM nodes WHERE name='Folder keyed'`).Scan(&k)
		if k == "github.com/acme/checkout" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("not migrated: %q", k)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestStoredRemoteKeyResolvesToItself(t *testing.T) {
	isolate(t)
	r := ResolveProject("github.com/Acme/Widgets")
	if r.Key != "github.com/acme/widgets" || r.Name != "widgets" || r.Root != "" {
		t.Fatalf("%+v", r)
	}
	if looksLikeRemoteKey("src/pkg/memory") || looksLikeRemoteKey("../a.b/c/d") || !looksLikeRemoteKey("gitlab.example.com/g/sub/repo") {
		t.Fatal("looksLikeRemoteKey")
	}
}
