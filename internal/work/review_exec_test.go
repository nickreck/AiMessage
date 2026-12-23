//go:build integration

package work

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// reviewer calls a tool as the reviewer session sid.
func (f *orchFixture) reviewer(t *testing.T, sid, tool string, args map[string]any) any {
	t.Helper()
	out, err := f.svc.CallSession("w1", RoleReviewer, sid, tool, args, "")
	if err != nil {
		t.Fatalf("%s as the reviewer %s: %v", tool, sid, err)
	}
	return out
}

// reviewArgsFor answers every item of get_plan's review: pass, or (approve false) fail the first
// required item with a major finding.
func (f *orchFixture) reviewArgsFor(t *testing.T, sid string, approve bool) map[string]any {
	t.Helper()
	plan := f.reviewer(t, sid, "get_plan", nil).(map[string]any)
	var raw []map[string]any
	if rv, ok := plan["review"].(map[string]any); ok {
		raw = rv["items"].([]map[string]any)
	} else {
		raw = plan["items"].([]map[string]any)
	}
	var items []any
	failed := false
	for _, it := range raw {
		res := "pass"
		if !approve && !failed && it["required"] == true {
			res, failed = "fail", true
		}
		items = append(items, map[string]any{"id": it["id"], "result": res, "evidence": "ran go test; read the diff"})
	}
	findings := []any{}
	if !approve {
		findings = append(findings, map[string]any{"severity": "major", "file": "pkg/a/a.go", "line": 7, "requirement": "acceptance_met", "what": "the criterion does not hold", "fix": "handle the empty case"})
	}
	return map[string]any{"items": items, "findings": findings, "summary": "reviewed"}
}

// review reconciles (which starts the reviewer and delivers the request) and has the reviewer of
// the piece submit a review.
func (f *orchFixture) review(t *testing.T, id string, approve bool) {
	t.Helper()
	f.orch.Reconcile("w1")
	sid := f.piece(t, id).ReviewerSession
	if sid == "" {
		t.Fatalf("piece %s has no reviewer: %+v", id, f.piece(t, id))
	}
	f.reviewer(t, sid, "submit_review", f.reviewArgsFor(t, sid, approve))
}

// reviewWhole has the reviewer of the whole change submit a review.
func (f *orchFixture) reviewWhole(t *testing.T, approve bool) {
	t.Helper()
	w, _ := f.st.GetWork("w1")
	if w.IntegrationReviewer == "" {
		t.Fatalf("no whole-change reviewer: %+v", w)
	}
	f.reviewer(t, w.IntegrationReviewer, "submit_review", f.reviewArgsFor(t, w.IntegrationReviewer, approve))
}

func TestReportDoneGoesToReviewThenVerifying(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 3, nil})
	f.orch.Reconcile("w1")
	builder := f.piece(t, "a").SessionID
	f.builder(t, "a", "report_done", map[string]any{"summary": "built a", "verification": "go test ./..."})
	p := f.piece(t, "a")
	if p.Status != store.PieceStatusReviewing || p.ReviewRound != 1 || p.ReviewerSession != "" {
		t.Fatalf("done moves the piece to reviewing, round 1, reviewer not yet claimed: %+v", p)
	}
	reqs := f.entriesOfKind(KindReviewRequested)
	if len(reqs) != 1 || reqs[0].ToRole != RoleReviewer || reqs[0].FromRole != RoleSystem || reqs[0].Data["piece"] != "a" || reqs[0].Data["round"].(float64) != 1 {
		t.Fatalf("%+v", reqs)
	}
	for _, want := range []string{"round 1", "acceptance_met (required)", "tests for a pass", "built a", "pkg/a/**"} {
		if !strings.Contains(reqs[0].Body, want) {
			t.Errorf("the request lacks %q:\n%s", want, reqs[0].Body)
		}
	}
	// The planner is told the builder is done, to wait for the review, and cannot accept before it.
	done := f.entriesOfKind(KindPieceDone)
	if len(done) != 1 || !strings.Contains(done[0].Body, "wait for the reviewer") {
		t.Fatalf("%+v", done)
	}
	if _, err := f.svc.CallSession("w1", RoleManager, "m1", "accept_piece", map[string]any{"piece": "a"}, ""); err == nil || !strings.Contains(err.Error(), "under review") {
		t.Fatalf("accept while reviewing: %v", err)
	}

	f.orch.Reconcile("w1")
	p = f.piece(t, "a")
	specs := f.agents.reviewerSpecs()
	if p.ReviewerSession == "" || len(specs) != 1 || specs[0].SessionID != p.ReviewerSession || specs[0].Ref != p.Branch || specs[0].Piece != "a" || specs[0].Model != "sonnet" || specs[0].Effort != "medium" {
		t.Fatalf("one reviewer, claimed on the piece and started on its branch: %+v %+v", p, specs)
	}
	if !strings.Contains(specs[0].Kickoff, "Review request, round 1") {
		t.Fatalf("the request is the reviewer's first message: %s", specs[0].Kickoff)
	}
	if len(f.agents.salvaged) == 0 || f.agents.salvaged[0] != builder {
		t.Fatalf("the builder's uncommitted work is saved before the review: %v", f.agents.salvaged)
	}
	if started := f.entriesOfKind(KindReviewStarted); len(started) != 1 || started[0].Data["session"] != p.ReviewerSession || started[0].Data["piece"] != "a" {
		t.Fatalf("%+v", started)
	}
	// The first request was the kickoff: it is not sent a second time.
	for _, s := range f.agents.sendsTo(p.ReviewerSession) {
		if strings.Contains(s.text, "Review request") {
			t.Fatalf("sent twice: %+v", s)
		}
	}

	// get_plan for the reviewer carries the piece, the requirements and the items.
	plan := f.reviewer(t, p.ReviewerSession, "get_plan", nil).(map[string]any)
	if plan["piece"].(map[string]any)["id"] != "a" || plan["review"].(map[string]any)["round"] != 1 {
		t.Fatalf("%+v", plan)
	}

	// An incomplete review is refused with every problem listed.
	_, err := f.svc.CallSession("w1", RoleReviewer, p.ReviewerSession, "submit_review", map[string]any{
		"items": []any{map[string]any{"id": "acceptance_met", "result": "na", "evidence": "x"}, map[string]any{"id": "nope", "result": "pass", "evidence": "x"}}}, "")
	if err == nil || !strings.Contains(err.Error(), "cannot be na") || !strings.Contains(err.Error(), "has no result") || !strings.Contains(err.Error(), "not an item") || !strings.Contains(err.Error(), "summary is required") {
		t.Fatalf("%v", err)
	}
	if f.piece(t, "a").Status != store.PieceStatusReviewing {
		t.Fatal("a refused review changes nothing")
	}

	f.reviewer(t, p.ReviewerSession, "submit_review", f.reviewArgsFor(t, p.ReviewerSession, true))
	if p = f.piece(t, "a"); p.Status != store.PieceStatusVerifying {
		t.Fatalf("%+v", p)
	}
	rs := f.entriesOfKind(KindReview)
	if len(rs) != 1 || rs[0].FromRole != RoleReviewer || rs[0].ToRole != RoleManager || rs[0].Data["verdict"] != "approved" || rs[0].Data["round"].(float64) != 1 ||
		rs[0].Data["reviewer_session"] != p.ReviewerSession || rs[0].Data["model"] != "sonnet" || rs[0].Data["piece"] != "a" {
		t.Fatalf("%+v", rs)
	}
	for _, want := range []string{"APPROVED", "instruct_worker(piece=\"a\"", "accept_piece(piece=\"a\""} {
		if !strings.Contains(rs[0].Body, want) {
			t.Errorf("the planner's text lacks %q:\n%s", want, rs[0].Body)
		}
	}
	// A repeat of the same call changes nothing.
	f.reviewer(t, p.ReviewerSession, "submit_review", f.reviewArgsFor(t, p.ReviewerSession, true))
	if n := len(f.entriesOfKind(KindReview)); n != 1 {
		t.Fatalf("%d reviews", n)
	}
	// Accepting now works and merges.
	f.manager(t, "accept_piece", map[string]any{"piece": "a", "note": "reviewed"})
	f.orch.Reconcile("w1")
	if f.piece(t, "a").Status != store.PieceStatusMerged {
		t.Fatalf("%+v", f.piece(t, "a"))
	}
	// The merged piece's reviewer is closed.
	closed := false
	for _, id := range f.agents.closed {
		closed = closed || id == p.ReviewerSession
	}
	if !closed {
		t.Fatalf("closed: %v", f.agents.closed)
	}
}

func TestAcceptIsRefusedWithoutAReviewOfTheCurrentRound(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.review(t, "a", true)
	f.manager(t, "instruct_worker", map[string]any{"piece": "a", "message": "also do y"})
	f.builder(t, "a", "report_done", map[string]any{"summary": "y too"})
	// Round 2 has no review yet: round 1's approval does not count.
	if p := f.piece(t, "a"); p.ReviewRound != 2 || p.Status != store.PieceStatusReviewing {
		t.Fatalf("%+v", p)
	}
	if _, err := f.svc.CallSession("w1", RoleManager, "m1", "accept_piece", map[string]any{"piece": "a"}, ""); err == nil {
		t.Fatal("accepted without a review of round 2")
	}
	f.review(t, "a", true)
	f.manager(t, "accept_piece", map[string]any{"piece": "a"})
}

func TestAcceptingAChangesRequestedReviewNeedsAWaiveThatIsRecorded(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.review(t, "a", false)
	rs := f.entriesOfKind(KindReview)
	if len(rs) != 1 || rs[0].Data["verdict"] != "changes_requested" || !strings.Contains(rs[0].Body, "waive") || !strings.Contains(rs[0].Body, "the criterion does not hold") {
		t.Fatalf("%+v", rs)
	}
	_, err := f.svc.CallSession("w1", RoleManager, "m1", "accept_piece", map[string]any{"piece": "a", "note": "fine"}, "")
	if err == nil || !strings.Contains(err.Error(), "waive") {
		t.Fatalf("%v", err)
	}
	if f.piece(t, "a").Accepted {
		t.Fatal("not accepted")
	}
	f.manager(t, "accept_piece", map[string]any{"piece": "a", "waive": "the empty case cannot happen: the caller validates"})
	acc := f.entriesOfKind(KindPieceAccepted)
	if len(acc) != 1 || acc[0].Data["waived"] != true || acc[0].Data["waive_reason"] != "the empty case cannot happen: the caller validates" || acc[0].ToRole != RoleOwner || acc[0].Data["notify"] != true {
		t.Fatalf("%+v", acc)
	}
}

func TestInstructSendsTheSameBuilderBackAndTheNextRoundReusesTheReviewer(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	builder := f.piece(t, "a").SessionID
	f.builder(t, "a", "report_done", map[string]any{"summary": "first try"})
	f.review(t, "a", false)
	reviewer := f.piece(t, "a").ReviewerSession
	if len(f.agents.refreshLog()) != 0 {
		t.Fatalf("round 1 starts at the tip: %v", f.agents.refreshLog())
	}

	f.manager(t, "instruct_worker", map[string]any{"piece": "a", "message": "handle the empty case"})
	p := f.piece(t, "a")
	if p.Status != store.PieceStatusBuilding || p.SessionID != builder || p.Rejections != 1 {
		t.Fatalf("the same builder session goes back to work: %+v (builder %s)", p, builder)
	}
	f.orch.Reconcile("w1")
	var told bool
	for _, s := range f.agents.sendsTo(builder) {
		told = told || strings.Contains(s.text, "handle the empty case")
	}
	if !told {
		t.Fatal("the builder receives the fix in its own session")
	}
	if len(f.agents.startedPieces()) != 1 {
		t.Fatalf("no new builder: %v", f.agents.startedPieces())
	}

	f.builder(t, "a", "report_done", map[string]any{"summary": "fixed"})
	p = f.piece(t, "a")
	if p.ReviewRound != 2 || p.Status != store.PieceStatusReviewing || p.ReviewerSession != reviewer {
		t.Fatalf("round 2, same reviewer: %+v", p)
	}
	f.orch.Reconcile("w1")
	if n := len(f.agents.reviewerSpecs()); n != 1 {
		t.Fatalf("the reviewer is started once per piece: %d", n)
	}
	if log := f.agents.refreshLog(); len(log) != 1 || log[0] != reviewer+" "+p.Branch {
		t.Fatalf("the reviewer's checkout is refreshed to the branch tip before the round: %v", log)
	}
	if len(f.agents.salvaged) < 2 || f.agents.salvaged[len(f.agents.salvaged)-1] != builder {
		t.Fatalf("the builder's uncommitted work is saved first: %v", f.agents.salvaged)
	}
	var sent []sentRecord
	for _, s := range f.agents.sendsTo(reviewer) {
		if strings.Contains(s.text, "Review request, round 2") {
			sent = append(sent, s)
		}
	}
	if len(sent) != 1 || !strings.Contains(sent[0].text, "the criterion does not hold") || !strings.Contains(sent[0].text, "commit tip1") || sent[0].source != RoleSystem {
		t.Fatalf("round 2 is delivered to the same reviewer with the earlier findings: %+v", sent)
	}
	// Acknowledged, it is not sent again.
	f.agents.ack(sent[0].id)
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if n := len(f.agents.refreshLog()); n != 1 {
		t.Fatalf("refreshed once: %d", n)
	}
	f.reviewer(t, reviewer, "submit_review", f.reviewArgsFor(t, reviewer, true))
	if rs := f.svc.Reviews("w1", "a"); len(rs) != 2 || rs[0].Round != 1 || rs[1].Round != 2 || rs[1].Verdict != "approved" {
		t.Fatalf("%+v", rs)
	}
	f.manager(t, "accept_piece", map[string]any{"piece": "a"})
	f.orch.Reconcile("w1")
	if f.piece(t, "a").Status != store.PieceStatusMerged {
		t.Fatalf("%+v", f.piece(t, "a"))
	}
}

func TestTheReviewRoundLimitFailsThePieceAndKeepsTheReviewer(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 3, nil})
	f.orch.o.ReviewRounds = func() int { return 2 }
	f.orch.Reconcile("w1")
	for i := 0; i < 2; i++ {
		f.builder(t, "a", "report_done", map[string]any{"summary": "try"})
		f.review(t, "a", false)
		f.manager(t, "instruct_worker", map[string]any{"piece": "a", "message": fmt.Sprintf("fix %d", i)})
	}
	reviewer := f.piece(t, "a").ReviewerSession
	f.orch.Reconcile("w1")
	p := f.piece(t, "a")
	if p.Status != store.PieceStatusFailed || p.SessionID != "" || p.Escalations != 0 {
		t.Fatalf("after the limit the piece fails for the owner to decide: %+v", p)
	}
	if p.ReviewerSession != reviewer || p.ReviewRound != 2 {
		t.Fatalf("the reviewer and the round count are kept: %+v", p)
	}
	if es := f.entriesOfKind(KindPieceFailed); len(es) != 1 || !strings.Contains(fmt.Sprint(es[0].Data["reason"]), "2 times") {
		t.Fatalf("%+v", es)
	}
}

func TestMergeConflictReReportSkipsReview(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.agents.mergeQueue = map[string][]MergeOutcome{"a": {{Conflict: true, Files: []string{"x.go"}}, {SHA: "sha-resolved"}}}
	f.orch.Reconcile("w1")
	f.finishPiece(t, "a") // reviewed, accepted, conflicts
	if p := f.piece(t, "a"); p.Status != store.PieceStatusBuilding || !p.Accepted || p.ReviewRound != 1 {
		t.Fatalf("%+v", p)
	}
	f.builder(t, "a", "report_done", map[string]any{"summary": "resolved"})
	p := f.piece(t, "a")
	if p.Status != store.PieceStatusVerifying || p.ReviewRound != 1 {
		t.Fatalf("a conflict re-report skips review: %+v", p)
	}
	if n := len(f.entriesOfKind(KindReviewRequested)); n != 1 {
		t.Fatalf("%d review requests", n)
	}
	f.orch.Reconcile("w1")
	if p = f.piece(t, "a"); p.Status != store.PieceStatusMerged || p.MergedSHA != "sha-resolved" {
		t.Fatalf("%+v", p)
	}
}

func TestRestartWithAReviewerClaimedButNotCreatedStartsItOnce(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	// The daemon claimed the reviewer and died before creating its session.
	row, won, err := f.svc.ClaimReviewer("w1", "a", "rev-claimed")
	if err != nil || !won || row.ReviewerSession != "rev-claimed" {
		t.Fatalf("%+v %v %v", row, won, err)
	}
	if _, won, _ := f.svc.ClaimReviewer("w1", "a", "rev-other"); won {
		t.Fatal("a piece has one reviewer")
	}
	f.newOrchestrator()
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	specs := f.agents.reviewerSpecs()
	if len(specs) != 1 || specs[0].SessionID != "rev-claimed" || f.piece(t, "a").ReviewerSession != "rev-claimed" {
		t.Fatalf("the claimed session is the one created, once: %+v", specs)
	}
	if n := len(f.entriesOfKind(KindReviewStarted)); n != 1 {
		t.Fatalf("%d review_started entries", n)
	}
}

func TestRestartWithARunningReviewerNeitherDuplicatesNorLosesTheRequest(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.orch.Reconcile("w1")
	reviewer := f.piece(t, "a").ReviewerSession
	f.newOrchestrator() // a daemon restart: memory gone, the reviewer's session stays
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if n := len(f.agents.reviewerSpecs()); n != 1 {
		t.Fatalf("%d reviewers started", n)
	}
	if got := f.piece(t, "a").ReviewerSession; got != reviewer {
		t.Fatalf("%s != %s", got, reviewer)
	}
	// Still reviewing: the reviewer reports after the restart and the piece moves on.
	f.reviewer(t, reviewer, "submit_review", f.reviewArgsFor(t, reviewer, true))
	if f.piece(t, "a").Status != store.PieceStatusVerifying {
		t.Fatalf("%+v", f.piece(t, "a"))
	}
	// A missing request (the daemon stopped between the status change and the entry) is written again.
	f2 := newOrch(t)
	f2.graphWork(t, pieceSpec{"a", 1, nil})
	f2.orch.Reconcile("w1")
	f2.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	reqs := f2.entriesOfKind(KindReviewRequested)
	if len(reqs) != 1 {
		t.Fatal("no request")
	}
	if _, err := f2.st.DB.Exec(`DELETE FROM work_entries WHERE id = ?`, reqs[0].ID); err != nil {
		t.Fatal(err)
	}
	f2.orch.Reconcile("w1")
	if n := len(f2.entriesOfKind(KindReviewRequested)); n != 1 {
		t.Fatalf("the request is written again: %d", n)
	}
	if n := len(f2.agents.reviewerSpecs()); n != 1 {
		t.Fatalf("%d", n)
	}
}

func TestReviewerExitRelaunchesWithABootstrapAndStallsAfterTooManyFailures(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.orch.Reconcile("w1")
	reviewer := f.piece(t, "a").ReviewerSession
	f.agents.set(reviewer, SessionInfo{Exists: true, Exited: true, ChatID: "dead"})
	f.agents.resumeErr = fmt.Errorf("cannot resume")
	for i := 0; i < 4 && len(f.agents.restarts) == 0; i++ {
		f.orch.Reconcile("w1")
	}
	if len(f.agents.restarts) != 1 || f.agents.restartIDs[0] != reviewer || !strings.Contains(f.agents.restarts[0], "independent reviewer") || !strings.Contains(f.agents.restarts[0], "Review request, round 1") {
		t.Fatalf("restarts %v", f.agents.restarts)
	}
	if len(f.agents.reviewerSpecs()) != 1 {
		t.Fatal("relaunching is not starting another reviewer")
	}
	// Every relaunch dies again: after maxFailures the owner is told.
	for i := 0; i < 20; i++ {
		f.agents.set(reviewer, SessionInfo{Exists: true, Exited: true, ChatID: fmt.Sprintf("dead%d", i)})
		f.orch.Reconcile("w1")
	}
	stalled := 0
	for _, e := range f.entriesOfKind(KindStalled) {
		if strings.Contains(e.Title, "reviewer") {
			stalled++
		}
	}
	if stalled != 1 {
		t.Fatalf("%d stalled entries: %+v", stalled, f.entriesOfKind(KindStalled))
	}
}

func TestReviewerConsultIsAnsweredToTheReviewerNotTheBuilder(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.svc.ConsultWait = 1
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.orch.Reconcile("w1")
	reviewer := f.piece(t, "a").ReviewerSession
	f.reviewer(t, reviewer, "consult_manager", map[string]any{"kind": "ambiguity", "question": "is the empty case in scope?"})
	cs := f.entriesOfKind(KindConsult)
	if len(cs) != 1 || cs[0].FromRole != RoleReviewer || cs[0].Data["role"] != RoleReviewer || cs[0].Data["piece"] != "a" || cs[0].Data["session"] != reviewer {
		t.Fatalf("%+v", cs)
	}
	if !strings.Contains(EntryText(cs[0]), "from the reviewer of piece a") {
		t.Fatalf("%s", EntryText(cs[0]))
	}
	// The consult does not count against the builder's limit.
	if n := f.svc.PieceConsults("w1", "a"); n != 0 {
		t.Fatalf("%d", n)
	}
	// The planner answers through the same gated answer_worker.
	f.manager(t, "answer_worker", map[string]any{"consult_id": float64(cs[0].ID), "answer": "yes, in scope", "class": "none",
		"facts": map[string]any{"changes_acceptance_or_scope": false, "irreversible_or_external": false, "security_relevant": false, "adds_cost": false, "owner_preference_only": false}})
	ans := f.entriesOfKind(KindConsultAnswer)
	if len(ans) != 1 || ans[0].ToRole != RoleReviewer || ans[0].Data["piece"] != "a" {
		t.Fatalf("%+v", ans)
	}
	f.orch.Reconcile("w1")
	var toReviewer, toBuilder int
	for _, s := range f.agents.sends {
		if strings.Contains(s.text, "yes, in scope") {
			switch s.session {
			case reviewer:
				toReviewer++
			case f.piece(t, "a").SessionID:
				toBuilder++
			}
		}
	}
	if toReviewer != 1 || toBuilder != 0 {
		t.Fatalf("answer to the reviewer %d, to the builder %d", toReviewer, toBuilder)
	}
	// A reviewer cannot use the builder's or the planner's tools.
	if _, err := f.svc.CallSession("w1", RoleReviewer, reviewer, "report_done", map[string]any{"summary": "x"}, ""); err == nil {
		t.Fatal("a reviewer has no report_done")
	}
	if _, err := f.svc.CallSession("w1", RoleReviewer, "ghost", "get_plan", nil, ""); err == nil {
		t.Fatal("an unknown reviewer session has no tools")
	}
}

func TestWholeChangeReviewGatesCompleteWork(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, nil})
	f.orch.Reconcile("w1")
	f.finishPiece(t, "a")
	f.finishPiece(t, "b")
	f.orch.Reconcile("w1")
	w, _ := f.st.GetWork("w1")
	if w.Phase != PhaseVerifying || w.IntegrationReviewer == "" {
		t.Fatalf("every piece merged: the whole change is reviewed next: %+v", w)
	}
	if _, err := f.svc.CallSession("w1", RoleManager, "m1", "complete_work", map[string]any{"type": "feature", "report": "done"}, ""); err == nil || !strings.Contains(err.Error(), "has not been reviewed") {
		t.Fatalf("%v", err)
	}
	var spec *ReviewerSpec
	for _, s := range f.agents.reviewerSpecs() {
		if s.Piece == "" {
			s := s
			spec = &s
		}
	}
	if spec == nil || spec.SessionID != w.IntegrationReviewer || spec.Ref != w.IntegrationBranch || !strings.Contains(spec.Kickoff, "WHOLE integrated change") {
		t.Fatalf("%+v", spec)
	}
	if !strings.Contains(strings.Join(func() []string {
		var out []string
		for _, e := range f.entriesOfKind(KindDirective) {
			out = append(out, e.Body)
		}
		return out
	}(), "\n"), "checking the whole integrated change") {
		t.Fatal("the planner is told a whole-change review is under way")
	}
	rev := w.IntegrationReviewer
	plan := f.reviewer(t, rev, "get_plan", nil).(map[string]any)
	if len(plan["pieces"].([]map[string]any)) != 2 {
		t.Fatalf("%+v", plan)
	}
	// Changes requested: completing needs a waiver, which is recorded.
	f.reviewer(t, rev, "submit_review", f.reviewArgsFor(t, rev, false))
	rv := f.entriesOfKind(KindReview)
	last := rv[len(rv)-1]
	if last.Data["integration"] != true || last.Data["verdict"] != "changes_requested" || last.Data["tip"] != "sha-b" {
		t.Fatalf("%+v", last)
	}
	if _, err := f.svc.CallSession("w1", RoleManager, "m1", "complete_work", map[string]any{"type": "feature", "report": "done"}, ""); err == nil || !strings.Contains(err.Error(), "waive") {
		t.Fatalf("%v", err)
	}
	f.manager(t, "complete_work", map[string]any{"type": "feature", "report": "done", "waive": "the finding is out of scope; the owner is told"})
	cp := f.entriesOfKind(KindCheckpoint)
	done := cp[len(cp)-1]
	if done.Data["completion"] != true || done.Data["waived"] != true || done.Data["waive_reason"] == "" {
		t.Fatalf("%+v", done)
	}
	// Finishing closes the whole-change reviewer.
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	closed := false
	for _, id := range f.agents.closed {
		closed = closed || id == rev
	}
	if !closed {
		t.Fatalf("closed: %v", f.agents.closed)
	}
}

func TestWholeChangeReviewApprovedCompletesWithoutAWaiverAndOnePieceHasNone(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, []string{"a"}})
	f.orch.Reconcile("w1")
	f.finishPiece(t, "a")
	f.finishPiece(t, "b")
	f.orch.Reconcile("w1")
	rev := func() string { w, _ := f.st.GetWork("w1"); return w.IntegrationReviewer }()
	f.reviewer(t, rev, "submit_review", f.reviewArgsFor(t, rev, true))
	f.manager(t, "complete_work", map[string]any{"type": "feature", "report": "done"})

	// A graph with a single piece is reviewed as that piece only.
	g := newOrch(t)
	g.graphWork(t, pieceSpec{"a", 1, nil})
	g.orch.Reconcile("w1")
	g.finishPiece(t, "a")
	g.orch.Reconcile("w1")
	if w, _ := g.st.GetWork("w1"); w.IntegrationReviewer != "" {
		t.Fatalf("no whole-change reviewer for one piece: %+v", w)
	}
	g.manager(t, "complete_work", map[string]any{"type": "feature", "report": "done"})
}

func TestReviewerInstructionsLiveInTheirOwnTools(t *testing.T) {
	names := func(role string) string {
		var out []string
		for _, tl := range ToolsFor(role) {
			out = append(out, tl.Name)
		}
		return strings.Join(out, ",")
	}
	if names(RoleReviewer) != "get_plan,consult_manager,submit_review" {
		t.Fatalf("%s", names(RoleReviewer))
	}
	if ToolAllowed(RoleReviewer, "report_done") || ToolAllowed(RoleReviewer, "accept_piece") || ToolAllowed(RoleWorker, "submit_review") || ToolAllowed(RoleManager, "submit_review") {
		t.Fatal("submit_review is the reviewer's alone")
	}
	prompt := ReviewerPrompt(store.Work{Title: "T", Objective: "o"}, store.WorkPlan{Version: 2, Body: "the plan"}, nil)
	for _, want := range []string{"independent REVIEWER", "never edit", "submit_review", "consult_manager", "cannot reach the owner or the builder", "the plan", "mark the item unverified", "never mark it pass", "preview environments", "end to end"} {
		if !strings.Contains(strings.ReplaceAll(prompt, "You never edit", "never edit"), want) {
			t.Errorf("the reviewer prompt lacks %q", want)
		}
	}
	mgr := ManagerPrompt(store.Work{Title: "T", Objective: "o"}, Policy{})
	for _, want := range []string{"scripts and go run", "preview environment on localhost", "comes back unverified", "unverified_note"} {
		if !strings.Contains(mgr, want) {
			t.Errorf("the planner prompt lacks %q", want)
		}
	}
	v := ReviewView{Round: 1, Verdict: "approved", Items: []factory.ItemResult{{ID: "acceptance_met", Result: "unverified", Evidence: "scripts/up.sh was refused"}},
		Unverified: []string{"acceptance_met"}, UnverifiedRequired: []string{"acceptance_met"}}
	text := ReviewResultText("a", "A", v, 2)
	for _, want := range []string{"The reviewer could not check:", "acceptance_met (required): scripts/up.sh was refused", "note=<how you covered them>"} {
		if !strings.Contains(text, want) {
			t.Errorf("the review message lacks %q: %s", want, text)
		}
	}
}

func TestPieceCountsAndLoopRoundsKnowReview(t *testing.T) {
	c := CountPieces([]store.WorkPiece{{Status: store.PieceStatusReviewing}, {Status: store.PieceStatusVerifying}, {Status: store.PieceStatusBuilding}})
	if c.Reviewing != 1 || c.Verifying != 1 || c.Building != 1 {
		t.Fatalf("%+v", c)
	}
	if !factory.Running(store.PieceStatusReviewing) {
		t.Fatal("a reviewing piece still holds its builder")
	}
	if RoundKind(store.WorkEntry{Kind: KindReview}) != "review" {
		t.Fatal("a review ends a round for the loop guard")
	}
}

func TestReviewerThatEndsItsTurnWithoutReportingIsNudgedTwiceThenTheOwnerIsTold(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.orch.Reconcile("w1")
	reviewer := f.piece(t, "a").ReviewerSession
	nudges := func() []store.WorkEntry {
		var out []store.WorkEntry
		for _, e := range f.entriesOfKind(KindDirective) {
			if e.ToRole == RoleReviewer {
				out = append(out, e)
			}
		}
		return out
	}
	stalled := func() int {
		n := 0
		for _, e := range f.entriesOfKind(KindStalled) {
			if e.Data["cause"] == "reviewer" {
				n++
			}
		}
		return n
	}
	for turn := 1; turn <= 3; turn++ {
		f.agents.set(reviewer, SessionInfo{Exists: true, Settled: true, ChatID: "rchat-" + reviewer})
		f.agents.mu.Lock()
		f.agents.last[reviewer] = [2]string{fmt.Sprintf("msg%d", turn), "I looked at it."}
		f.agents.mu.Unlock()
		f.orch.Reconcile("w1")
		f.orch.Reconcile("w1") // delivers the nudge
		for _, s := range f.agents.sendsTo(reviewer) {
			f.agents.ack(s.id)
		}
		f.orch.Reconcile("w1")
	}
	if n := len(nudges()); n != 2 || stalled() != 1 {
		t.Fatalf("%d nudges, %d stalled: %+v", n, stalled(), nudges())
	}
}

func TestReviewerClosedByHandPausesTheWorkForTheOwner(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.orch.Reconcile("w1")
	reviewer := f.piece(t, "a").ReviewerSession
	f.agents.set(reviewer, SessionInfo{Exists: true, Closed: true, ChatID: "c"})
	f.orch.Reconcile("w1")
	w, _ := f.st.GetWork("w1")
	items, _ := f.st.OwnerItems("w1")
	if !w.Paused || len(items) != 1 || items[0].Data["kind"] != "session_closed" || items[0].Data["role"] != RoleReviewer {
		t.Fatalf("%+v %+v", w, items)
	}
	// "Restart the session" relaunches the reviewer on a fresh conversation built from its request.
	if err := f.orch.RestartSession("w1", reviewer); err != nil {
		t.Fatal(err)
	}
	if len(f.agents.restarts) != 1 || f.agents.restartIDs[0] != reviewer || !strings.Contains(f.agents.restarts[0], "Review request, round 1") {
		t.Fatalf("%v", f.agents.restarts)
	}
}

// A failure between the two writes of a review verdict must not wedge the piece: it stays under
// review until the verdict is recorded, so the reviewer can submit again and the planner can decide.
func TestReviewVerdictSurvivesAFailureBetweenItsTwoWrites(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.orch.Reconcile("w1")
	sid := f.piece(t, "a").ReviewerSession
	if sid == "" {
		t.Fatalf("no reviewer: %+v", f.piece(t, "a"))
	}
	args := f.reviewArgsFor(t, sid, true)

	clear := failOn(t, f.st, "BEFORE INSERT ON work_entries WHEN NEW.kind = 'review'")
	if _, err := f.svc.CallSession("w1", RoleReviewer, sid, "submit_review", args, ""); err == nil {
		t.Fatal("the injected failure should surface")
	}
	clear()
	if _, err := f.svc.CallSession("w1", RoleReviewer, sid, "submit_review", args, ""); err != nil {
		t.Fatalf("the reviewer could not submit again: %v", err)
	}
	if p := f.piece(t, "a"); p.Status != store.PieceStatusVerifying {
		t.Fatalf("the piece should be waiting for the planner: %+v", p)
	}
	f.manager(t, "accept_piece", map[string]any{"piece": "a"})
	if n := len(f.entriesOfKind(KindReview)); n != 1 {
		t.Fatalf("%d review entries", n)
	}

	// The other order: the verdict is written, flipping the piece fails; a retry finishes it.
	f2 := newOrch(t)
	f2.graphWork(t, pieceSpec{"a", 1, nil})
	f2.orch.Reconcile("w1")
	f2.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f2.orch.Reconcile("w1")
	sid2 := f2.piece(t, "a").ReviewerSession
	args2 := f2.reviewArgsFor(t, sid2, true)
	clear = failOn(t, f2.st, "BEFORE UPDATE OF status ON work_pieces WHEN NEW.status = 'verifying'")
	if _, err := f2.svc.CallSession("w1", RoleReviewer, sid2, "submit_review", args2, ""); err == nil {
		t.Fatal("the injected failure should surface")
	}
	clear()
	if _, err := f2.svc.CallSession("w1", RoleReviewer, sid2, "submit_review", args2, ""); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if n := len(f2.entriesOfKind(KindReview)); n != 1 || f2.piece(t, "a").Status != store.PieceStatusVerifying {
		t.Fatalf("%d review entries, piece %+v", n, f2.piece(t, "a"))
	}
}

// failRetryAndReportDone runs piece "a" through reviews until the review-round limit fails it, then has the
// owner retry it and the new builder report done.
func (f *orchFixture) failRetryAndReportDone(t *testing.T) (oldReviewer string) {
	t.Helper()
	f.orch.o.ReviewRounds = func() int { return 1 }
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "try"})
	f.review(t, "a", false)
	f.manager(t, "instruct_worker", map[string]any{"piece": "a", "message": "fix it"})
	oldReviewer = f.piece(t, "a").ReviewerSession
	f.orch.Reconcile("w1")
	if p := f.piece(t, "a"); p.Status != store.PieceStatusFailed {
		t.Fatalf("the round limit fails the piece: %+v", p)
	}
	if _, err := f.svc.RetryPiece("w1", "a"); err != nil {
		t.Fatal(err)
	}
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "second try"})
	return oldReviewer
}

func TestARetriedPieceIsReviewedInANewRound(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 3, nil})
	old := f.failRetryAndReportDone(t)
	p := f.piece(t, "a")
	if p.Status != store.PieceStatusReviewing || p.ReviewRound != 2 || p.ReviewerSession != "" {
		t.Fatalf("the retry keeps counting rounds and claims a new reviewer: %+v", p)
	}
	f.orch.Reconcile("w1")
	p = f.piece(t, "a")
	specs := f.agents.reviewerSpecs()
	if len(specs) != 2 || p.ReviewerSession == "" || p.ReviewerSession == old || specs[1].SessionID != p.ReviewerSession ||
		!strings.Contains(specs[1].Kickoff, "Review request, round 2") {
		t.Fatalf("a new reviewer starts on the new round's request: %+v %+v", p, specs)
	}
	f.reviewer(t, p.ReviewerSession, "submit_review", f.reviewArgsFor(t, p.ReviewerSession, true))
	rs := f.svc.Reviews("w1", "a")
	if p = f.piece(t, "a"); p.Status != store.PieceStatusVerifying || len(rs) != 2 || rs[1].Round != 2 || rs[1].Reviewer != p.ReviewerSession {
		t.Fatalf("%+v %+v", p, rs)
	}
}

func TestAPieceStuckOnACollidedRoundIsRenumbered(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 3, nil})
	f.orch.o.ReviewRounds = func() int { return 1 }
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "try"})
	f.review(t, "a", false)
	f.manager(t, "instruct_worker", map[string]any{"piece": "a", "message": "fix it"})
	f.orch.Reconcile("w1")
	if _, err := f.svc.RetryPiece("w1", "a"); err != nil {
		t.Fatal(err)
	}
	// What an earlier release left: the retry restarted the count, so the new round 1 collides.
	if _, _, err := f.st.ChangePiece("w1", 1, "a", nil, func(p *store.WorkPiece) bool { p.ReviewRound = 0; return true }); err != nil {
		t.Fatal(err)
	}
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "second try"})
	if p := f.piece(t, "a"); p.ReviewRound != 1 || p.Status != store.PieceStatusReviewing {
		t.Fatalf("%+v", p)
	}
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	p := f.piece(t, "a")
	if p.ReviewRound != 2 || len(f.agents.reviewerSpecs()) != 2 || !strings.Contains(f.agents.reviewerSpecs()[1].Kickoff, "Review request, round 2") {
		t.Fatalf("the collided round is renumbered and the reviewer starts: %+v %+v", p, f.agents.reviewerSpecs())
	}
	var notes int
	for _, e := range f.entriesOfKind(KindProgress) {
		if strings.Contains(e.Title, "starts again as round 2") {
			notes++
		}
	}
	if notes != 1 {
		t.Fatalf("%d notes", notes)
	}
	f.reviewer(t, p.ReviewerSession, "submit_review", f.reviewArgsFor(t, p.ReviewerSession, true))
	if p = f.piece(t, "a"); p.Status != store.PieceStatusVerifying {
		t.Fatalf("%+v", p)
	}
}

func TestARoundReviewedByThePiecesOwnReviewerIsNotRenumbered(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 3, nil})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.review(t, "a", true)
	// The crash window: the verdict is written, the piece has not moved on yet.
	if _, _, err := f.st.ChangePiece("w1", 1, "a", nil, func(p *store.WorkPiece) bool { p.Status = store.PieceStatusReviewing; return true }); err != nil {
		t.Fatal(err)
	}
	if renumbered, err := f.svc.RenumberCollidedRound("w1", "a"); err != nil || renumbered {
		t.Fatalf("%v %v", renumbered, err)
	}
	if p := f.piece(t, "a"); p.ReviewRound != 1 {
		t.Fatalf("%+v", p)
	}
}
