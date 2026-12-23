//go:build integration

package work

import (
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/store"
)

// manageSession calls manage_session as the planner.
func (f *orchFixture) manageSession(t *testing.T, args map[string]any) map[string]any {
	t.Helper()
	return f.manager(t, "manage_session", args).(map[string]any)
}

// outcomes are the titles of the planner's message about how a session action went.
func (f *orchFixture) outcomes() []string {
	var out []string
	for _, e := range f.entriesOfKind(KindDirective) {
		if _, ok := e.Data["session_action"]; ok {
			out = append(out, e.Title)
		}
	}
	return out
}

func TestOnlyThePlannerHasTheSessionTools(t *testing.T) {
	for _, tool := range []string{"message_reviewer", "manage_session", "retry_piece"} {
		if !ToolAllowed(RoleManager, tool) {
			t.Errorf("the planner lacks %s", tool)
		}
		if ToolAllowed(RoleWorker, tool) || ToolAllowed(RoleReviewer, tool) {
			t.Errorf("%s must not reach builders or reviewers", tool)
		}
	}
}

func TestThePlannerMessagesAReviewerWhileItsReviewIsOpen(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	if _, err := f.svc.CallSession("w1", RoleManager, "m1", "message_reviewer", map[string]any{"piece": "a", "message": "look at the tests"}, ""); err == nil {
		t.Fatal("a piece whose reviewer is not claimed has nobody to message")
	}
	f.orch.Reconcile("w1")
	reviewer := f.piece(t, "a").ReviewerSession
	f.manager(t, "message_reviewer", map[string]any{"piece": "a", "message": "also check the empty case"})
	f.orch.Reconcile("w1")
	var got bool
	for _, s := range f.agents.sendsTo(reviewer) {
		got = got || strings.Contains(s.text, "also check the empty case")
	}
	if !got {
		t.Fatalf("the reviewer was not told: %+v", f.agents.sendsTo(reviewer))
	}
}

func TestThePlannerRestartsABuilder(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	sid := f.piece(t, "a").SessionID
	if r := f.manageSession(t, map[string]any{"action": "restart", "role": "builder", "piece": "a", "reason": "it is going in circles"}); r["status"] != "queued" {
		t.Fatalf("%+v", r)
	}
	f.orch.Reconcile("w1")
	if len(f.agents.restartIDs) != 1 || f.agents.restartIDs[0] != sid {
		t.Fatalf("the same session is relaunched: %v", f.agents.restartIDs)
	}
	if got := f.outcomes(); len(got) != 1 || !strings.HasPrefix(got[0], "Done: restarted the builder of a") {
		t.Fatalf("%v", got)
	}
	f.orch.Reconcile("w1")
	if len(f.agents.restartIDs) != 1 {
		t.Fatalf("it ran once: %v", f.agents.restartIDs)
	}
}

func TestThePlannerRestartsAReviewerThatWasNeverCreated(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	// A reviewer was claimed and its request delivered, but its session does not exist.
	if _, won, err := f.svc.ClaimReviewer("w1", "a", "rev-lost"); err != nil || !won {
		t.Fatalf("%v %v", won, err)
	}
	for _, e := range f.entriesOfKind(KindReviewRequested) {
		_, _ = f.st.ClaimDelivery(e.ID, f.orch.o.Now())
	}
	f.orch.Reconcile("w1")
	if n := len(f.agents.reviewerSpecs()); n != 0 {
		t.Fatalf("nothing starts it: %d", n)
	}
	f.manageSession(t, map[string]any{"action": "restart", "role": "reviewer", "piece": "a", "reason": "its session never started"})
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	specs := f.agents.reviewerSpecs()
	p := f.piece(t, "a")
	if len(specs) != 1 || specs[0].SessionID != p.ReviewerSession || p.ReviewerSession == "rev-lost" || !strings.Contains(specs[0].Kickoff, "Review request, round 1") {
		t.Fatalf("a new reviewer starts on the open request: %+v %+v", p, specs)
	}
	f.reviewer(t, p.ReviewerSession, "submit_review", f.reviewArgsFor(t, p.ReviewerSession, true))
	if f.piece(t, "a").Status != store.PieceStatusVerifying {
		t.Fatalf("%+v", f.piece(t, "a"))
	}
}

func TestThePlannerReplacesABuilderOnAnotherModel(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	old := f.piece(t, "a")
	f.manageSession(t, map[string]any{"action": "replace", "role": "builder", "piece": "a", "reason": "wrong model", "model": "opus", "effort": "high"})
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	p := f.piece(t, "a")
	if p.Status != store.PieceStatusBuilding || p.SessionID == "" || p.SessionID == old.SessionID || p.Branch != old.Branch || p.Model != "opus" || p.Effort != "high" {
		t.Fatalf("a new builder continues on the same branch: %+v (was %+v)", p, old)
	}
	var closed bool
	for _, id := range f.agents.closed {
		closed = closed || id == old.SessionID
	}
	if !closed || len(f.agents.startedPieces()) != 2 {
		t.Fatalf("closed %v, started %v", f.agents.closed, f.agents.startedPieces())
	}
	if w, _ := f.st.GetWork("w1"); w.Paused {
		t.Fatal("replacing a session is not the owner's problem: the work is not paused")
	}
}

func TestThePlannerReplacesAReviewer(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.orch.Reconcile("w1")
	old := f.piece(t, "a").ReviewerSession
	f.manageSession(t, map[string]any{"action": "replace", "role": "reviewer", "piece": "a", "reason": "it stopped answering"})
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	specs := f.agents.reviewerSpecs()
	p := f.piece(t, "a")
	if len(specs) != 2 || p.ReviewerSession == old || specs[1].SessionID != p.ReviewerSession || !strings.Contains(specs[1].Kickoff, "Review request, round 1") {
		t.Fatalf("%+v %+v", p, specs)
	}
	if w, _ := f.st.GetWork("w1"); w.Paused {
		t.Fatal("the work is not paused")
	}
	f.reviewer(t, p.ReviewerSession, "submit_review", f.reviewArgsFor(t, p.ReviewerSession, true))
	if f.piece(t, "a").Status != store.PieceStatusVerifying {
		t.Fatalf("%+v", f.piece(t, "a"))
	}
}

func TestThePlannerRetriesAFailedPiece(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 3, nil})
	f.orch.o.ReviewRounds = func() int { return 1 }
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "try"})
	f.review(t, "a", false)
	f.manager(t, "instruct_worker", map[string]any{"piece": "a", "message": "fix it"})
	f.orch.Reconcile("w1")
	if f.piece(t, "a").Status != store.PieceStatusFailed {
		t.Fatalf("%+v", f.piece(t, "a"))
	}
	if _, err := f.svc.CallSession("w1", RoleManager, "m1", "retry_piece", map[string]any{"piece": "a"}, ""); err == nil {
		t.Fatal("a reason is required")
	}
	f.manager(t, "retry_piece", map[string]any{"piece": "a", "reason": "the failure was a fluke"})
	f.orch.Reconcile("w1")
	if p := f.piece(t, "a"); p.Status != store.PieceStatusBuilding || p.ReviewRound != 1 || len(f.agents.startedPieces()) != 2 {
		t.Fatalf("%+v %v", p, f.agents.startedPieces())
	}
	if _, err := f.svc.CallSession("w1", RoleManager, "m1", "retry_piece", map[string]any{"piece": "a", "reason": "again"}, ""); err == nil {
		t.Fatal("a piece that is being built cannot be retried")
	}
}

func TestSessionActionsAskTheOwnerWhereThePolicyAsks(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.setLevel(t, 7) // approach: ask
	f.orch.Reconcile("w1")
	args := map[string]any{"action": "restart", "role": "builder", "piece": "a", "reason": "stuck"}
	r := f.manageSession(t, args)
	if r["status"] != "held" {
		t.Fatalf("%+v", r)
	}
	if again := f.manageSession(t, args); again["status"] != "held" || again["question"] != r["question"] {
		t.Fatalf("one question, not two: %+v", again)
	}
	items, _ := f.st.OwnerItems("w1")
	if len(items) != 1 || items[0].Data["kind"] != "session_action" {
		t.Fatalf("%+v", items)
	}
	f.orch.Reconcile("w1")
	if len(f.agents.restartIDs) != 0 {
		t.Fatal("nothing happens before the owner answers")
	}

	// "Don't": nothing is queued, and asking again is a new question.
	q := r["question"].(int64)
	if _, err := f.svc.AnswerQuestion("w1", q, Answer{Answers: map[string]string{items[0].Title: sessionActionStop}}); err != nil {
		t.Fatal(err)
	}
	r2 := f.manageSession(t, args)
	if r2["status"] != "held" || r2["question"] == r["question"] {
		t.Fatalf("a declined action asks again: %+v", r2)
	}
	f.orch.Reconcile("w1")
	if len(f.agents.restartIDs) != 0 {
		t.Fatal("a declined action does not run")
	}

	// "Go ahead": the next call is queued and runs once.
	items, _ = f.st.OwnerItems("w1")
	if _, err := f.svc.AnswerQuestion("w1", r2["question"].(int64), Answer{Answers: map[string]string{items[0].Title: sessionActionGo}}); err != nil {
		t.Fatal(err)
	}
	if r3 := f.manageSession(t, args); r3["status"] != "queued" {
		t.Fatalf("%+v", r3)
	}
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if len(f.agents.restartIDs) != 1 {
		t.Fatalf("%v", f.agents.restartIDs)
	}
	// The approval was used up: the same request needs a new one.
	if r4 := f.manageSession(t, args); r4["status"] != "held" {
		t.Fatalf("%+v", r4)
	}
}

func TestSessionActionsRunAtOnceWhereThePolicyAllowsIt(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.setLevel(t, 1)
	f.orch.Reconcile("w1")
	if r := f.manageSession(t, map[string]any{"action": "restart", "role": "builder", "piece": "a", "reason": "stuck"}); r["status"] != "queued" {
		t.Fatalf("%+v", r)
	}
	if items, _ := f.st.OwnerItems("w1"); len(items) != 0 {
		t.Fatalf("%+v", items)
	}
	f.orch.Reconcile("w1")
	if len(f.agents.restartIDs) != 1 {
		t.Fatalf("%v", f.agents.restartIDs)
	}
}

func TestSessionActionsRefuseWhatCannotBeDone(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	for name, args := range map[string]map[string]any{
		"no reason":      {"action": "restart", "role": "builder", "piece": "a"},
		"bad action":     {"action": "kill", "role": "builder", "piece": "a", "reason": "x"},
		"unknown model":  {"action": "replace", "role": "builder", "piece": "a", "reason": "x", "model": "no-such-model"},
		"no reviewer":    {"action": "restart", "role": "reviewer", "piece": "a", "reason": "x"},
		"model restart":  {"action": "restart", "role": "builder", "piece": "a", "reason": "x", "model": "opus"},
		"integration":    {"action": "replace", "role": "builder", "integration": true, "reason": "x"},
		"unknown piece":  {"action": "restart", "role": "builder", "piece": "zzz", "reason": "x"},
		"effort alone":   {"action": "replace", "role": "builder", "piece": "a", "reason": "x", "effort": "high"},
		"whole, no revw": {"action": "restart", "role": "reviewer", "integration": true, "reason": "x"},
	} {
		if _, err := f.svc.CallSession("w1", RoleManager, "m1", "manage_session", args, ""); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if es := f.entriesOfKind(KindSessionAction); len(es) != 0 {
		t.Fatalf("%+v", es)
	}
}
