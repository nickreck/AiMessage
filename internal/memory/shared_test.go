//go:build integration

package memory

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"
)

const appKey = "github.com/acme/app"

func projectRecord(t *testing.T, s *Service, project, key string) Record {
	t.Helper()
	recs, err := s.ProjectRecords(project)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if r.Key == key {
			return r
		}
	}
	t.Fatalf("no record %s in %s: %+v", key, project, recs)
	return Record{}
}

func TestProjectRecordsAreTheProjectsOwnOnly(t *testing.T) {
	s := newSvc(t)
	insertNode(t, s, "Decision", "mine", "Ours", appKey)
	insertNode(t, s, "Fact", "global", "Everyone's", "")
	insertNode(t, s, "Decision", "theirs", "Another project's", "github.com/acme/site")
	insertNode(t, s, "Source", "file", "notes.md", appKey)
	recs, err := s.ProjectRecords(appKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].Key != "mine" || recs[0].Name != "Ours" || recs[0].Status != "active" {
		t.Fatalf("records %+v", recs)
	}
	if recs[0].Aliases == nil || recs[0].Props == nil {
		t.Fatalf("lists and maps must not be nil: %+v", recs[0])
	}
}

func TestImportRecordKeepsTheNewerCopy(t *testing.T) {
	s := newSvc(t)
	at := time.Unix(1_800_000_000, 0).UTC()
	in := Record{Label: "Decision", Key: "k1", Name: "Use SQLite", Summary: "one file", Aliases: []string{"sqlite"},
		Props: map[string]any{"origin_login": "bob", "n": 2}, Status: "active", Confidence: 0.8, CreatedAt: at.Add(-time.Hour), UpdatedAt: at}
	if got, err := s.ImportRecord(appKey, in); err != nil || got != Imported {
		t.Fatalf("new record: %v %v", got, err)
	}
	kept := projectRecord(t, s, appKey, "k1")
	want := in
	want.Props = map[string]any{"origin_login": "bob", "n": float64(2)}
	if !reflect.DeepEqual(kept, want) {
		t.Fatalf("kept %+v, want %+v", kept, want)
	}
	if got, err := s.ImportRecord(appKey, in); err != nil || got != AlreadyKept {
		t.Fatalf("the same again: %v %v", got, err)
	}

	older := in
	older.Summary, older.UpdatedAt = "stale", at.Add(-time.Minute)
	if got, err := s.ImportRecord(appKey, older); err != nil || got != KeptNewer {
		t.Fatalf("older copy: %v %v", got, err)
	}
	if projectRecord(t, s, appKey, "k1").Summary != "one file" {
		t.Fatal("an older copy replaced the newer one")
	}

	sameSecond := in
	sameSecond.Summary = "edited in the same second"
	if got, err := s.ImportRecord(appKey, sameSecond); err != nil || got != Imported {
		t.Fatalf("same second, other content: %v %v", got, err)
	}
	newer := in
	newer.Summary, newer.Status, newer.UpdatedAt = "superseded elsewhere", "superseded", at.Add(time.Minute)
	if got, err := s.ImportRecord(appKey, newer); err != nil || got != Imported {
		t.Fatalf("newer copy: %v %v", got, err)
	}
	kept = projectRecord(t, s, appKey, "k1")
	if kept.Summary != "superseded elsewhere" || kept.Status != "superseded" || !kept.UpdatedAt.Equal(newer.UpdatedAt) || !kept.CreatedAt.Equal(in.CreatedAt) {
		t.Fatalf("after the newer copy: %+v", kept)
	}
	if recs, _ := s.ProjectRecords(appKey); len(recs) != 1 {
		t.Fatalf("one record is kept once: %+v", recs)
	}
}

func TestImportRecordRefusesWhatIsNotAProjectRecord(t *testing.T) {
	s := newSvc(t)
	for _, r := range []Record{{Key: "k"}, {Label: "Decision"}, {Label: "Source", Key: "k"}} {
		if _, err := s.ImportRecord(appKey, r); err == nil {
			t.Errorf("%+v was imported", r)
		}
	}
	if _, err := s.ImportRecord("", Record{Label: "Decision", Key: "k"}); err == nil {
		t.Error("a record without a project was imported")
	}
}

// An imported copy keeps its older time, which the vector index's refresh would skip: its vector
// must still be the new text's.
func TestImportRecordRefreshesTheVectorIndex(t *testing.T) {
	s := newSvc(t)
	at := time.Unix(1_700_000_000, 0).UTC()
	in := Record{Label: "Decision", Key: "k1", Name: "Use SQLite", Summary: "one file", Status: "active", Confidence: 0.8, CreatedAt: at, UpdatedAt: at}
	if _, err := s.ImportRecord(appKey, in); err != nil {
		t.Fatal(err)
	}
	vecOf := func() []float32 {
		ix, err := s.index()
		if err != nil {
			t.Fatal(err)
		}
		var id int64
		if err := s.db.QueryRow(`SELECT id FROM nodes WHERE key='k1'`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return ix.nvec[ix.byID[id]]
	}
	before := vecOf()
	in.Name, in.Summary, in.UpdatedAt = "Use Postgres", "a server", at.Add(time.Second)
	if _, err := s.ImportRecord(appKey, in); err != nil {
		t.Fatal(err)
	}
	if after := vecOf(); slices.Equal(before, after) {
		t.Fatal("the index kept the old text's vector")
	}
}

func TestSupersedeAndFlagAreEdits(t *testing.T) {
	s := newSvc(t)
	old := insertNode(t, s, "Decision", "old", "Old way", appKey)
	nw := insertNode(t, s, "Decision", "new", "New way", appKey)
	flagged := insertNode(t, s, "Decision", "wrong", "Wrong", appKey)
	mustCall(t, s, "supersede", map[string]any{"old_id": old, "new_id": nw})
	mustCall(t, s, "flag_incorrect", map[string]any{"node_id": flagged})
	for key, status := range map[string]string{"old": "superseded", "wrong": "flagged"} {
		r := projectRecord(t, s, appKey, key)
		if r.Status != status || r.UpdatedAt.Unix() <= 1 {
			t.Errorf("%s: status %s at %v; want %s, moved on", key, r.Status, r.UpdatedAt, status)
		}
	}
}

func TestSharedProjectRulesResolveTheirRepo(t *testing.T) {
	isolate(t)
	if err := WriteSharedProjects([]SharedProject{{Key: appKey, Name: "The App", Aliases: []string{"appy"}}}); err != nil {
		t.Fatal(err)
	}
	if r := ResolveProject("appy"); r.Key != appKey || r.Name != "The App" || r.Ignored {
		t.Fatalf("alias: %+v", r)
	}
	if r := ResolveProject(appKey); r.Name != "The App" || r.Ignored {
		t.Fatalf("key: %+v", r)
	}
	if r := ResolveProject("github.com/acme/site"); r.Name != "site" || r.Ignored {
		t.Fatalf("another repo: %+v", r)
	}

	if err := WriteSharedProjects([]SharedProject{{Key: appKey, Excluded: true}}); err != nil {
		t.Fatal(err)
	}
	if !ResolveProject(appKey).Ignored {
		t.Fatal("an excluding rule left the repo in memory")
	}
	if ResolveProject("github.com/acme/site").Ignored {
		t.Fatal("a rule excluded another repo")
	}

	if err := WriteSharedProjects(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(SharedProjectsFile()); !os.IsNotExist(err) {
		t.Fatalf("no rules should remove the file: %v", err)
	}
	if ResolveProject(appKey).Ignored {
		t.Fatal("a removed rule still applies")
	}
}

func TestLocalProjectEntryWinsOverASharedRule(t *testing.T) {
	isolate(t)
	writeProjects(t, "[[project]]\nname = \"Ours\"\nrepos = [\"git@github.com:acme/app.git\"]\naliases = [\"mine\"]\n")
	if err := WriteSharedProjects([]SharedProject{{Key: appKey, Name: "Theirs", Aliases: []string{"theirs"}, Excluded: true}}); err != nil {
		t.Fatal(err)
	}
	r := ResolveProject(appKey)
	if r.Name != "Ours" || r.Ignored {
		t.Fatalf("the local entry should win: %+v", r)
	}
	if r := ResolveProject("theirs"); r.Key == appKey {
		t.Fatalf("the shared alias applies despite the local entry: %+v", r)
	}
}

func TestBrokenSharedRulesAreIgnored(t *testing.T) {
	isolate(t)
	writeProjects(t, "[[project]]\nname = \"Ours\"\nrepos = [\"github.com/acme/app\"]\n")
	if err := os.WriteFile(SharedProjectsFile(), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := ResolveProject(appKey); r.Name != "Ours" {
		t.Fatalf("a broken shared file broke projects.toml: %+v", r)
	}
	// A rule that is not for a GitHub-style repo key is skipped.
	if err := WriteSharedProjects([]SharedProject{{Key: "/Users/me/app", Aliases: []string{"x"}}}); err != nil {
		t.Fatal(err)
	}
	if r := ResolveProject("x"); r.Key != "x" {
		t.Fatalf("a rule with a path for a key applied: %+v", r)
	}
}

func TestProjectRuleLeavesPathsAndOtherReposOut(t *testing.T) {
	isolate(t)
	writeProjects(t, `exclude = ["github.com/acme/site", "/Users/me/secret"]
[[project]]
key = "custom"
name = "The App"
repos = ["git@github.com:acme/app.git"]
paths = ["/Users/me/app"]
aliases = ["appy"]
`)
	rule, ok := ProjectRule(appKey)
	if !ok || !reflect.DeepEqual(rule, SharedProject{Key: appKey, Name: "The App", Aliases: []string{"appy"}}) {
		t.Fatalf("rule %+v %v", rule, ok)
	}
	if rule, ok := ProjectRule("github.com/acme/site"); !ok || !rule.Excluded || rule.Name != "" {
		t.Fatalf("excluded repo: %+v %v", rule, ok)
	}
	if _, ok := ProjectRule("github.com/acme/other"); ok {
		t.Fatal("a repo projects.toml says nothing of has a rule")
	}
}

func writeProjects(t *testing.T, src string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(ProjectsFile()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ProjectsFile(), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Superseding a record moves its updated_at so other Macs take the change; it must not make the
// record rank as fresh.
func TestAStatusChangeDoesNotLiftARecordInSearch(t *testing.T) {
	s := newSvc(t)
	month := time.Now().Add(-30 * 24 * time.Hour).UTC()
	for _, key := range []string{"live", "old"} {
		r := Record{Label: "Decision", Key: key, Name: "Sessions use worktrees", Summary: "each session gets its own worktree",
			Status: "active", Confidence: 0.9, CreatedAt: month, UpdatedAt: month}
		if _, err := s.ImportRecord(appKey, r); err != nil {
			t.Fatal(err)
		}
	}
	idOf := func(key string) int64 {
		var id int64
		if err := s.db.QueryRow(`SELECT id FROM nodes WHERE key=?`, key).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	successor := insertNode(t, s, "Decision", "successor", "Unrelated successor", appKey)
	mustCall(t, s, "supersede", map[string]any{"old_id": idOf("old"), "new_id": successor})
	res, err := s.SearchWith(SearchOptions{Query: "sessions use worktrees", IncludeHistory: true, Limit: 5, ExcerptLimit: -1})
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, h := range res.Hits {
		if h.Name == "Sessions use worktrees" {
			order = append(order, h.Status)
		}
	}
	if len(order) != 2 || order[0] != "active" {
		t.Fatalf("hits by status %v; the live record must rank first", order)
	}
}
