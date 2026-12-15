package spend

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBackfillReadsBackToPeriodStartAndIsIncremental(t *testing.T) {
	dir := t.TempDir()
	proj := filepath.Join(dir, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	since := now.Add(-48 * time.Hour)
	tr := filepath.Join(proj, "S1.jsonl")
	appendTo(t, tr,
		line("old", "claude-opus-5-5", since.Add(-time.Hour), 10, 10, 0, 0, 0)+
			line("in1", "claude-opus-5-5", since.Add(time.Hour), 10, 10, 0, 0, 0))
	// a transcript untouched since before the period is not read at all
	stale := filepath.Join(proj, "S2.jsonl")
	appendTo(t, stale, line("stale", "claude-opus-5-5", since.Add(-5*time.Hour), 1, 1, 0, 0, 0))
	if err := os.Chtimes(stale, since.Add(-5*time.Hour), since.Add(-5*time.Hour)); err != nil {
		t.Fatal(err)
	}

	b := NewBackfill(nil)
	rows, err := b.Scan(dir, since)
	if err != nil {
		t.Fatal(err)
	}
	got := byKey(rows)
	if len(got) != 1 || got["claude:in1"].SessionID != "S1" {
		t.Fatalf("want only in1 under session S1, got %+v", got)
	}
	if got["claude:in1"].CostMicros == nil {
		t.Fatal("backfilled row should be priced")
	}

	if rows, _ := b.Scan(dir, since); len(rows) != 0 {
		t.Fatalf("unchanged transcripts must yield nothing, got %d", len(rows))
	}
	appendTo(t, tr, line("in2", "claude-opus-5-5", now, 5, 5, 0, 0, 0))
	rows, _ = b.Scan(dir, since)
	if got := byKey(rows); len(got) != 1 || got["claude:in2"].SessionID != "S1" {
		t.Fatalf("want only the new message, got %+v", got)
	}
}
