//go:build integration

package memory

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestSpoolReplaysWhileRunning(t *testing.T) {
	isolate(t)
	old := recoverEvery
	recoverEvery = 30 * time.Millisecond
	t.Cleanup(func() { recoverEvery = old })

	path := filepath.Join(t.TempDir(), "memory.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	mustCall(t, s, "record_fact", map[string]any{"statement": "seed row"})
	_ = s.Close()
	setVersion := func(v string) {
		raw, _ := sql.Open("sqlite", "file:"+path)
		_, _ = raw.Exec(`PRAGMA user_version=` + v)
		raw.Close()
	}
	setVersion("99")

	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.Degraded() == "" {
		t.Fatal("expected degraded mode")
	}
	if res := mustCall(t, d, "record_fact", map[string]any{"statement": "written while newer schema blocked us"}); res["status"] != "spooled" {
		t.Fatalf("%v", res)
	}
	time.Sleep(100 * time.Millisecond)
	if d.Degraded() == "" {
		t.Fatal("must stay degraded while the cause remains")
	}

	// The cause goes away while the service keeps running.
	setVersion("2")
	deadline := time.Now().Add(15 * time.Second)
	for {
		if d.Degraded() == "" {
			if hits, _ := d.Search("written newer schema blocked", 5); len(hits) == 1 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("not recovered: degraded=%q", d.Degraded())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if res := mustCall(t, d, "record_fact", map[string]any{"statement": "direct write after recovery"}); res["status"] == "spooled" || res["status"] == "degraded" {
		t.Fatalf("writes must work again: %v", res)
	}
}

func TestExploreListsEvidenceSources(t *testing.T) {
	s := newSvc(t)
	src := func(name string) float64 {
		t.Helper()
		var id int64
		if err := s.db.QueryRow(`INSERT INTO nodes(label,key,name,props,created_at,updated_at) VALUES('Source',?,?,?,1,1) RETURNING id`,
			name, name, `{"path":"/docs/`+name+`.md"}`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return float64(id)
	}
	a, b := src("design-doc"), src("meeting-notes")
	mustCall(t, s, "record_relation", map[string]any{"subject": "Risk Analytics", "predicate": "ingests from", "object": "orders topic", "source_ids": []any{a}})
	mustCall(t, s, "record_relation", map[string]any{"subject": "Risk Analytics", "predicate": "ingests from", "object": "orders topic", "source_ids": []any{a, b}})
	mustCall(t, s, "record_relation", map[string]any{"subject": "Risk Analytics", "predicate": "depends on", "object": "billing"})

	out, err := s.ExploreWith(ExploreOptions{Entity: "orders topic"})
	if err != nil {
		t.Fatal(err)
	}
	rels := out.(map[string]any)["relations"].([]map[string]any)
	if len(rels) != 1 {
		t.Fatalf("%v", rels)
	}
	srcs := rels[0]["sources"].([]map[string]any)
	if len(srcs) != 2 || srcs[0]["title"] != "design-doc" || srcs[1]["path"] != "/docs/meeting-notes.md" {
		t.Fatalf("sources = %v", srcs)
	}
	if rels[0]["evidence_count"] != 2 {
		t.Fatalf("evidence_count = %v", rels[0]["evidence_count"])
	}
	out, _ = s.ExploreWith(ExploreOptions{Entity: "billing"})
	rels = out.(map[string]any)["relations"].([]map[string]any)
	if got := rels[0]["sources"].([]map[string]any); len(got) != 0 {
		t.Fatalf("a relation without sources lists none: %v", got)
	}
}
