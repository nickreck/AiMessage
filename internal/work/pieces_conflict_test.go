//go:build integration

package work

import (
	"testing"

	"github.com/nickreck/guild/internal/store"
)

// The builder is told about a merge conflict before the piece goes back to it: if telling fails, the
// piece stays where it was and the next attempt tells it, instead of a builder that was sent back
// without a word.
func TestAMergeConflictIsToldToTheBuilderBeforeThePieceGoesBackToIt(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.review(t, "a", true)
	f.manager(t, "accept_piece", map[string]any{"piece": "a"})

	clear := failOn(t, f.st, "BEFORE INSERT ON work_entries WHEN NEW.kind = 'directive' AND NEW.title = 'Merge conflict with the integration branch'")
	if _, err := f.svc.MergeConflict("w1", "a", []string{"f.go"}); err == nil {
		t.Fatal("the injected failure should surface")
	}
	if p := f.piece(t, "a"); p.Status != store.PieceStatusVerifying || p.MergeAttempts != 0 {
		t.Fatalf("the piece must stay put: %+v", p)
	}
	clear()
	if _, err := f.svc.MergeConflict("w1", "a", []string{"f.go"}); err != nil {
		t.Fatal(err)
	}
	if p := f.piece(t, "a"); p.Status != store.PieceStatusBuilding || p.MergeAttempts != 1 {
		t.Fatalf("%+v", p)
	}
	var told int
	for _, e := range f.entriesOfKind(KindDirective) {
		if e.Title == "Merge conflict with the integration branch" {
			told++
		}
	}
	if told != 1 || len(f.entriesOfKind(KindMergeConflict)) != 1 {
		t.Fatalf("told %d times, %d conflict entries", told, len(f.entriesOfKind(KindMergeConflict)))
	}
}

// The planner is told every piece is merged before the work moves to verifying: if telling fails the
// phase stays and the next reconcile tries again.
func TestThePlannerIsToldAllPiecesMergedBeforeThePhaseMoves(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.review(t, "a", true)
	f.manager(t, "accept_piece", map[string]any{"piece": "a"})
	clear := failOn(t, f.st, "BEFORE INSERT ON work_entries WHEN NEW.kind = 'directive' AND NEW.title = 'All pieces merged'")
	f.orch.Reconcile("w1") // merges; telling the planner fails
	if w := f.work(t); w.Phase != PhaseImplementing {
		t.Fatalf("the phase moved without telling the planner: %s", w.Phase)
	}
	clear()
	f.orch.Reconcile("w1")
	if w := f.work(t); w.Phase != PhaseVerifying {
		t.Fatalf("%s", w.Phase)
	}
	var told int
	for _, e := range f.entriesOfKind(KindDirective) {
		if e.Title == "All pieces merged" {
			told++
		}
	}
	if told != 1 {
		t.Fatalf("told %d times", told)
	}
}
