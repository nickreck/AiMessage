package memory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSearchAndRedact(t *testing.T) {
	s := openMem(t)
	if _, err := s.Record("record_decision", map[string]any{"name": "Use worktrees", "summary": "Each session gets its own worktree", "scope": "project", "project_key": "aimessage"}); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Search("worktree", 5)
	if err != nil || len(hits) == 0 || !strings.Contains(hits[0].Name, "worktree") && !strings.Contains(hits[0].Summary, "worktree") {
		t.Fatalf("%+v %v", hits, err)
	}
	got := Redact("token=abcdEFGH1234 and user@example.com")
	if strings.Contains(got, "abcdEFGH") || strings.Contains(got, "user@example.com") {
		t.Fatalf("redact failed: %s", got)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(path, []byte("api_key=supersecretvalue\n\nWe picked sqlite."), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Ingest(path); err != nil {
		t.Fatal(err)
	}
	src, err := s.Sources(10)
	if err != nil {
		t.Fatal(err)
	}
	list := src.([]map[string]any)
	if len(list) != 1 {
		t.Fatalf("%v", list)
	}
}

func TestBatchAndTidy(t *testing.T) {
	s := openMem(t)
	res, err := s.Record("record_batch", map[string]any{"items": []any{
		map[string]any{"kind": "record_fact", "name": "SQLite", "summary": "local database"},
		map[string]any{"kind": "record_lesson", "name": "Copy ignored files", "summary": "secrets stay out of git but the session needs them"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	m := res.(map[string]any)
	if m["saved"] != 2 {
		t.Fatalf("%v", m)
	}
	out, err := s.Tidy(true)
	if err != nil {
		t.Fatal(err)
	}
	if out.(map[string]any)["apply"] != true {
		t.Fatal(out)
	}
}

func openMem(t *testing.T) *Service {
	t.Helper()
	t.Setenv("AIMESSAGE_EMBEDDER", "hash")
	s, err := Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}
