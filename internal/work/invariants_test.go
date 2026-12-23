//go:build integration

package work

import (
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/store"
)

// A piece that waits for the planner on a review that does not exist (left by a failure between the
// review's two writes, in a release before they were reordered) goes back to its reviewer.
func TestAPieceWaitingOnAMissingReviewGoesBackToItsReviewer(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.orch.Reconcile("w1")
	sid := f.piece(t, "a").ReviewerSession
	if _, _, err := f.st.ChangePiece("w1", 1, "a", []string{store.PieceStatusReviewing}, func(p *store.WorkPiece) bool { p.Status = store.PieceStatusVerifying; return true }); err != nil {
		t.Fatal(err)
	}
	f.orch.Reconcile("w1")
	if p := f.piece(t, "a"); p.Status != store.PieceStatusReviewing {
		t.Fatalf("the piece should be under review again: %+v", p)
	}
	f.orch.Reconcile("w1") // delivers the reviewer's reminder
	var told bool
	for _, s := range f.agents.sendsTo(sid) {
		told = told || strings.Contains(s.text, "was not recorded")
	}
	if !told {
		t.Fatalf("the reviewer was not asked to submit again: %+v", f.agents.sendsTo(sid))
	}
	f.reviewer(t, sid, "submit_review", f.reviewArgsFor(t, sid, true))
	f.orch.Reconcile("w1")
	if p := f.piece(t, "a"); p.Status != store.PieceStatusVerifying {
		t.Fatalf("the verdict arrived: %+v", p)
	}
	// A piece whose review exists is left alone.
	f.orch.Reconcile("w1")
	if p := f.piece(t, "a"); p.Status != store.PieceStatusVerifying {
		t.Fatalf("%+v", p)
	}
}

// A piece recorded as merged whose merge commit is not in the integration branch (it was reset
// outside) is reported to the owner, once.
func TestAMergedPieceMissingFromTheIntegrationBranchIsReported(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, nil})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.review(t, "a", true)
	f.manager(t, "accept_piece", map[string]any{"piece": "a"})
	f.orch.Reconcile("w1")
	if f.piece(t, "a").Status != "merged" {
		t.Fatal("setup")
	}
	f.agents.gmu.Lock()
	f.agents.notAncestor = map[string]bool{"sha-a": true}
	f.agents.gmu.Unlock()
	f.newOrchestrator() // the check runs once per start of the daemon
	for i := 0; i < 3; i++ {
		f.orch.Reconcile("w1")
	}
	stalled := f.entriesOfKind(KindStalled)
	if len(stalled) != 1 || !strings.Contains(stalled[0].Body, "a") || !strings.Contains(stalled[0].Body, "integration branch") {
		t.Fatalf("%+v", stalled)
	}
}
