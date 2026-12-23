//go:build integration

package work

import (
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/store"
)

// verifyingFixture is a commission whose three pieces are all merged and whose whole change the
// reviewer approved: the state a commission is in between two milestones.
func verifyingFixture(t *testing.T) *orchFixture {
	t.Helper()
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, nil}, pieceSpec{"c", 1, []string{"a"}})
	f.setLevel(t, 1) // a revision after the hand-off needs no approval
	f.orch.Reconcile("w1")
	f.finishPiece(t, "a")
	f.finishPiece(t, "b")
	f.orch.Reconcile("w1")
	f.finishPiece(t, "c")
	f.orch.Reconcile("w1")
	if w, _ := f.st.GetWork("w1"); w.Phase != PhaseVerifying || w.IntegrationReviewer == "" {
		t.Fatalf("setup: every piece is merged and the whole change is under review: %+v", w)
	}
	f.reviewWhole(t, true)
	return f
}

// submitRevision submits a new plan version whose graph is the given pieces.
func (f *orchFixture) submitRevision(t *testing.T, note string, specs ...pieceSpec) {
	t.Helper()
	f.manager(t, "update_plan", map[string]any{"body": "Plan, next version.", "change_note": note, "change_class": "plan_revision"})
	f.manager(t, "submit_plan_graph", multiGraphArgs(specs...))
}

// A plan approved after every piece merged adds a piece: the commission leaves verifying, says why,
// and the new piece gets a builder.
func TestAPlanThatAddsPiecesReopensAVerifyingCommission(t *testing.T) {
	f := verifyingFixture(t)
	oldReviewer := func() string { w, _ := f.st.GetWork("w1"); return w.IntegrationReviewer }()

	f.submitRevision(t, "add d", pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, nil}, pieceSpec{"c", 1, []string{"a"}}, pieceSpec{"d", 1, []string{"c"}})
	f.orch.Reconcile("w1")

	w, _ := f.st.GetWork("w1")
	if w.Phase != PhaseImplementing {
		t.Fatalf("the new piece is not built yet: the phase is %q", w.Phase)
	}
	if w.IntegrationReviewer != "" {
		t.Fatalf("the review of the old round is let go: %q", w.IntegrationReviewer)
	}
	if !f.wasClosed(oldReviewer) {
		t.Fatalf("the old whole-change reviewer %s is closed", oldReviewer)
	}
	found := false
	entries, _ := f.st.EntriesOfKind("w1", KindPhase)
	for _, e := range entries {
		if strings.Contains(e.Body+e.Title, "adds pieces that are not built yet") || e.Data["note"] == "the approved plan adds pieces that are not built yet" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the ledger says why the phase moved: %+v", entries)
	}
	if d := f.execPiece(t, "d"); d.Status != store.PieceStatusBuilding || d.SessionID == "" {
		t.Fatalf("d gets a builder: %+v", d)
	}
	if _, ok := f.agents.specFor("d"); !ok {
		t.Fatalf("d was started: %v", f.agents.startedPieces())
	}
}

// A new graph version that adds nothing leaves a verifying commission verifying.
func TestAPlanWithNoNewPiecesLeavesVerifyingAlone(t *testing.T) {
	f := verifyingFixture(t)
	reviewer := func() string { w, _ := f.st.GetWork("w1"); return w.IntegrationReviewer }()

	f.submitRevision(t, "reword", pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, nil}, pieceSpec{"c", 1, []string{"a"}})
	f.orch.Reconcile("w1")

	w, _ := f.st.GetWork("w1")
	if w.Phase != PhaseVerifying || w.IntegrationReviewer != reviewer {
		t.Fatalf("nothing new to build: %+v", w)
	}
}

// The old round's approval of the whole change does not let complete_work through while the new
// piece is unbuilt, and the review of the new tip starts only once it is merged.
func TestCompleteWorkIsRefusedWhileANewPieceIsUnbuilt(t *testing.T) {
	f := verifyingFixture(t)
	f.submitRevision(t, "add d", pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, nil}, pieceSpec{"c", 1, []string{"a"}}, pieceSpec{"d", 1, []string{"c"}})
	f.orch.Reconcile("w1")

	_, err := f.svc.CallSession("w1", RoleManager, "m1", "complete_work", map[string]any{"type": "feature", "report": "done"}, "")
	if err == nil || !strings.Contains(err.Error(), "d (") {
		t.Fatalf("complete_work with d unbuilt: %v", err)
	}
	if w, _ := f.st.GetWork("w1"); w.Phase == PhaseDone || w.IntegrationReviewer != "" {
		t.Fatalf("no review of the whole change runs before d is merged: %+v", w)
	}

	f.finishPieceNow(t, "d")
	f.orch.Reconcile("w1")
	w, _ := f.st.GetWork("w1")
	if w.Phase != PhaseVerifying || w.IntegrationReviewer == "" {
		t.Fatalf("d merged: the whole change is reviewed again: %+v", w)
	}
	if _, err := f.svc.CallSession("w1", RoleManager, "m1", "complete_work", map[string]any{"type": "feature", "report": "done"}, ""); err == nil || !strings.Contains(err.Error(), "has not been reviewed") {
		t.Fatalf("the old verdict is for the old tip: %v", err)
	}
}
