//go:build integration

package work

import (
	"fmt"
	"strings"
	"testing"
)

// setJobLimits gives w1 its own review_rounds and consult_limit. They are set once, when an item is
// created (SaveWork never updates them), so the test writes the columns directly.
func (f *orchFixture) setJobLimits(t *testing.T, rounds, consults int) {
	t.Helper()
	if _, err := f.st.DB.Exec(`UPDATE work SET review_rounds = ?, consult_limit = ? WHERE id = 'w1'`, rounds, consults); err != nil {
		t.Fatal(err)
	}
}

// sendBack has the piece's builder report done, the reviewer ask for changes and the planner send
// it back once.
func (f *orchFixture) sendBack(t *testing.T, piece string, i int) {
	t.Helper()
	f.builder(t, piece, "report_done", map[string]any{"summary": "done?"})
	f.review(t, piece, false)
	f.manager(t, "instruct_worker", map[string]any{"piece": piece, "message": fmt.Sprintf("not yet, round %d", i)})
}

func TestJobReviewRoundsOverrideTheSetting(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 3, nil})
	f.setJobLimits(t, 1, 0)
	f.orch.o.ReviewRounds = func() int { return 3 }
	f.svc.ReviewRounds = func() int { return 3 }
	f.orch.Reconcile("w1")
	old := f.piece(t, "a")
	f.sendBack(t, "a", 0)
	reviews := f.entriesOfKind(KindReview)
	if len(reviews) != 1 || !strings.Contains(reviews[0].Body, "1 more send-backs") {
		t.Fatalf("the planner is told the job's own rounds left: %+v", reviews)
	}
	f.orch.Reconcile("w1")
	p := f.piece(t, "a")
	if p.Status != "failed" || p.SessionID == old.SessionID {
		t.Fatalf("one send-back is the job's limit: %+v", p)
	}
	if es := f.entriesOfKind(KindPieceFailed); len(es) != 1 || !strings.Contains(fmt.Sprint(es[0].Data["reason"]), "1 times") {
		t.Fatalf("%+v", es)
	}
}

func TestJobWithoutReviewRoundsKeepsTheSetting(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 3, nil})
	f.orch.o.ReviewRounds = func() int { return 2 }
	f.svc.ReviewRounds = func() int { return 2 }
	f.orch.Reconcile("w1")
	f.sendBack(t, "a", 0)
	if reviews := f.entriesOfKind(KindReview); len(reviews) != 1 || !strings.Contains(reviews[0].Body, "2 more send-backs") {
		t.Fatalf("the setting's rounds left: %+v", reviews)
	}
	f.orch.Reconcile("w1")
	if p := f.piece(t, "a"); p.Status == "failed" {
		t.Fatalf("one send-back is under the setting of 2: %+v", p)
	}
	f.sendBack(t, "a", 1)
	f.orch.Reconcile("w1")
	if p := f.piece(t, "a"); p.Status != "failed" {
		t.Fatalf("two send-backs reach the setting: %+v", p)
	}
}

func TestJobConsultLimitOverridesTheSetting(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 3, nil})
	f.setJobLimits(t, 0, 2)
	f.orch.o.ConsultLimit = func() int { return 4 }
	f.svc.ConsultWait = 1
	f.orch.Reconcile("w1")
	for i := 0; i < 2; i++ {
		f.builder(t, "a", "consult_manager", map[string]any{"kind": "ambiguity", "question": fmt.Sprintf("q%d", i)})
	}
	f.orch.Reconcile("w1")
	if p := f.piece(t, "a"); p.Status == "failed" {
		t.Fatalf("two consults are within the job's limit: %+v", p)
	}
	f.builder(t, "a", "consult_manager", map[string]any{"kind": "ambiguity", "question": "q2"})
	f.orch.Reconcile("w1")
	if p := f.piece(t, "a"); p.Status != "failed" {
		t.Fatalf("the third consult is over the job's limit of 2: %+v", p)
	}
	if es := f.entriesOfKind(KindPieceFailed); len(es) != 1 || !strings.Contains(fmt.Sprint(es[0].Data["reason"]), "limit of 2") {
		t.Fatalf("%+v", es)
	}
}

func TestJobWithoutConsultLimitKeepsTheSetting(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 3, nil})
	f.orch.o.ConsultLimit = func() int { return 4 }
	f.svc.ConsultWait = 1
	f.orch.Reconcile("w1")
	for i := 0; i < 3; i++ {
		f.builder(t, "a", "consult_manager", map[string]any{"kind": "ambiguity", "question": fmt.Sprintf("q%d", i)})
	}
	f.orch.Reconcile("w1")
	if p := f.piece(t, "a"); p.Escalations != 0 {
		t.Fatalf("three consults are within the setting of 4: %+v", p)
	}
}
