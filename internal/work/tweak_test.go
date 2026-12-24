//go:build integration

package work

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/store"
)

func (f *fakeAgents) SyncIntegration(w store.Work, repo string) (string, error) {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	f.buildersAtSync = append(f.buildersAtSync, len(f.specs))
	f.syncedIn = append(f.syncedIn, repo)
	if f.syncErr != nil {
		return "", f.syncErr
	}
	return "origin-tip", nil
}

func (f *fakeAgents) UpdatePR(w store.Work, req PRUpdate) error {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	if f.updateErr != nil {
		return f.updateErr
	}
	f.updates = append(f.updates, req)
	return nil
}

func (f *fakeAgents) syncCount() []int {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	return append([]int(nil), f.buildersAtSync...)
}

func (f *fakeAgents) prUpdates() []PRUpdate {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	return append([]PRUpdate(nil), f.updates...)
}

// levelWhere is an autonomy level whose handoff waits for the owner (ask) or does not.
func levelWhere(t *testing.T, ask bool) int {
	t.Helper()
	for level := MinLevel; level <= MaxLevel; level++ {
		if (Resolve(level).Disposition(ClassHandoff) == Ask) == ask {
			return level
		}
	}
	t.Fatalf("no level whose handoff asks is %v", ask)
	return 0
}

// graphPR is a commission built in one piece, a, whose draft pull request #1 is open (pr_open), at an
// autonomy level that hands off without asking.
func graphPR(t *testing.T) *orchFixture {
	t.Helper()
	f := newOrch(t)
	f.clocked()
	f.setLevel(t, levelWhere(t, false))
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	f.finishPiece(t, "a")
	f.manager(t, "complete_work", map[string]any{"type": "feature", "report": "First report."})
	f.orch.Reconcile("w1")
	if p := f.phase(t); p != PhasePROpen {
		t.Fatalf("setup: phase %s", p)
	}
	return f
}

// planTweak revises the plan for tweak round n and slices it into the merged pieces plus the new
// ones, as the master does when the owner asks for a change.
func (f *orchFixture) planTweak(t *testing.T, n int, kept []string, added ...string) {
	t.Helper()
	f.manager(t, "update_plan", map[string]any{"body": fmt.Sprintf("Plan body: do X.\n\nTweak round %d: add %s.", n, strings.Join(added, ", ")),
		"change_note": fmt.Sprintf("tweak round %d", n), "change_class": "plan_revision"})
	var specs []pieceSpec
	for _, id := range append(append([]string(nil), kept...), added...) {
		specs = append(specs, pieceSpec{id, 1, nil})
	}
	f.manager(t, "submit_plan_graph", multiGraphArgs(specs...))
}

// runRound takes a started tweak round through its new pieces, the review of the whole change and
// complete_work, to its push.
func (f *orchFixture) runRound(t *testing.T, report string, added ...string) {
	t.Helper()
	f.orch.Reconcile("w1")
	for _, id := range added {
		if _, ok := f.agents.specFor(id); !ok {
			t.Fatalf("no builder for %s: %v", id, f.agents.startedPieces())
		}
		f.finishPieceNow(t, id)
	}
	f.orch.Reconcile("w1")
	f.reviewWhole(t, true)
	f.manager(t, "complete_work", map[string]any{"type": "feature", "report": report, "labels": []any{"minor"}})
	f.orch.Reconcile("w1")
}

// finishPieceNow is finishPiece for a piece of the executing graph, whatever its version.
func (f *orchFixture) finishPieceNow(t *testing.T, id string) {
	t.Helper()
	sid := f.execPiece(t, id).SessionID
	if _, err := f.svc.CallSession("w1", RoleWorker, sid, "report_done", map[string]any{"summary": "built " + id, "verification": "go test"}, ""); err != nil {
		t.Fatal(err)
	}
	f.orch.Reconcile("w1")
	rv := f.execPiece(t, id).ReviewerSession
	if rv == "" {
		t.Fatalf("piece %s has no reviewer", id)
	}
	f.reviewer(t, rv, "submit_review", f.reviewArgsFor(t, rv, true))
	f.manager(t, "accept_piece", map[string]any{"piece": id, "note": "ok"})
	f.orch.Reconcile("w1")
}

func (f *orchFixture) execPiece(t *testing.T, id string) store.WorkPiece {
	t.Helper()
	_, ps := f.execPieces(t)
	p, ok := ps[id]
	if !ok {
		t.Fatalf("no piece %s in the executing graph", id)
	}
	return p
}

// (a) Under a policy that hands off without asking, submit_plan in pr_open starts the round at once;
// a waiting merge is withdrawn.
func TestSubmitPlanInAnOpenPullRequestStartsATweakRound(t *testing.T) {
	f := graphPR(t)
	f.observe(t, PRSnapshot{Number: 1, State: PRStateOpen, Draft: false, HeadSHA: "sha0", CI: CIPending})
	if _, err := f.svc.RequestMerge("w1", ""); err != nil {
		t.Fatal(err)
	}
	f.planTweak(t, 1, []string{"a"}, "b")
	out := f.manager(t, "submit_plan", nil).(map[string]any)
	if out["status"] != PhaseTweaking {
		t.Fatalf("the round starts at once: %v", out)
	}
	w := f.work(t)
	if w.Phase != PhaseTweaking || w.ApprovedVersion != 2 {
		t.Fatalf("phase %s approved %d", w.Phase, w.ApprovedVersion)
	}
	started := f.entriesOfKind(KindTweakStarted)
	if len(started) != 1 || started[0].Data["round"] != float64(1) || started[0].Data["version"] != float64(2) || started[0].ToRole != RoleManager {
		t.Fatalf("the round is in the ledger for the master: %+v", started)
	}
	if _, waiting := f.svc.PendingMerge("w1"); waiting || len(f.entriesOfKind(KindMergeCancelled)) != 1 {
		t.Fatal("the waiting merge is withdrawn when the round starts")
	}
	if _, err := f.svc.RequestMerge("w1", ""); err == nil {
		t.Fatal("no merge is accepted while the round builds")
	}
}

// (a) Under a policy that asks, submit_plan files the approval request with its cost and stays in the
// pull request phase, so the pull request is still watched; the owner's approval starts the round.
func TestATweakRoundWaitsForTheOwnersApprovalInThePullRequestPhase(t *testing.T) {
	f := graphPR(t)
	f.setLevel(t, levelWhere(t, true))
	f.planTweak(t, 1, []string{"a"}, "b")
	out := f.manager(t, "submit_plan", nil).(map[string]any)
	if out["status"] != "awaiting_approval" || f.phase(t) != PhasePROpen {
		t.Fatalf("asked, not started: %v, phase %s", out, f.phase(t))
	}
	reqs := f.ownerItemsOfKind("handoff")
	if len(reqs) != 1 || reqs[0].Data["tweak"] != true || reqs[0].Data["version"] != float64(2) {
		t.Fatalf("one tweak approval request for version 2: %+v", reqs)
	}
	f.now = f.now.Add(NoChecksGrace)
	f.observe(t, snap("sha1", CINone))
	if f.phase(t) != PhaseDraftReady {
		t.Fatalf("the pull request is watched while the owner decides: %s", f.phase(t))
	}
	if _, err := f.svc.Approve("w1", 2); err != nil {
		t.Fatal(err)
	}
	if w := f.work(t); w.Phase != PhaseTweaking || w.ApprovedVersion != 2 || len(f.entriesOfKind(KindTweakStarted)) != 1 {
		t.Fatalf("approval starts the round: %+v", w)
	}
}

// (b) A declined tweak round leaves the pull request phase and what was approved as they were.
func TestADeclinedTweakRoundLeavesThePullRequestAsItIs(t *testing.T) {
	f := graphPR(t)
	f.setLevel(t, levelWhere(t, true))
	f.planTweak(t, 1, []string{"a"}, "b")
	f.manager(t, "submit_plan", nil)
	if _, err := f.svc.Reject("w1", 2, "not now"); err != nil {
		t.Fatal(err)
	}
	if w := f.work(t); w.Phase != PhasePROpen || w.ApprovedVersion != 1 || len(f.entriesOfKind(KindTweakStarted)) != 0 {
		t.Fatalf("nothing changes: %+v", w)
	}
	f.orch.Reconcile("w1")
	if got := f.agents.startedPieces(); len(got) != 1 {
		t.Fatalf("no builder starts: %v", got)
	}
}

// (c) The round's new piece gets a builder cut from the integration branch only after the branch was
// brought up to date, once per round; the merged piece stays merged and is not built again.
func TestATweakRoundSyncsTheBranchBeforeItsFirstBuilder(t *testing.T) {
	f := graphPR(t)
	prepared := f.agents.prepared
	f.planTweak(t, 1, []string{"a"}, "b")
	f.manager(t, "submit_plan", nil)
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	f.newOrchestrator() // a restart does not sync again
	f.orch.Reconcile("w1")
	if got := f.agents.syncCount(); len(got) != 1 || got[0] != 1 {
		t.Fatalf("one sync, after a's builder and before b's: %v", got)
	}
	if f.agents.prepared <= prepared {
		t.Fatal("the integration worktree is attached again for the round")
	}
	if got := f.agents.startedPieces(); strings.Join(got, ",") != "a,b" {
		t.Fatalf("only the new piece gets a builder: %v", got)
	}
	w := f.work(t)
	if spec, _ := f.agents.specFor("b"); spec.Base != w.IntegrationBranch {
		t.Fatalf("b is cut from the pull request's branch: %+v", spec)
	}
	if a := f.execPiece(t, "a"); a.Status != store.PieceStatusMerged || a.MergedSHA != "sha-a" {
		t.Fatalf("a stays merged: %+v", a)
	}
	if synced := f.entriesOfKind(KindTweakSynced); len(synced) != 1 || synced[0].Data["sha"] != "origin-tip" {
		t.Fatalf("the sync is recorded once: %+v", synced)
	}
}

// (d) complete_work in a round pushes the branch to the same pull request, records the round and
// returns to pr_open; a second round works the same way, with nothing deduplicated away.
func TestCompletedTweakRoundsPushToTheSamePullRequest(t *testing.T) {
	f := graphPR(t)
	for round, piece := range []string{"b", "c"} {
		n := round + 1
		kept := []string{"a", "b"}[:n]
		f.planTweak(t, n, kept, piece)
		f.manager(t, "submit_plan", nil)
		report := fmt.Sprintf("Report of round %d.", n)
		f.runRound(t, report, piece)
		f.orch.Reconcile("w1")

		if p := f.phase(t); p != PhasePROpen {
			t.Fatalf("round %d: back to pr_open, got %s", n, p)
		}
		ups := f.agents.prUpdates()
		if len(ups) != n {
			t.Fatalf("round %d: %d pushes to the pull request", n, len(ups))
		}
		up := ups[n-1]
		if w := f.work(t); up.Number != 1 || up.Branch != w.IntegrationBranch || !strings.Contains(up.Body, report) || !strings.Contains(up.Body, piece+": Piece "+piece) || strings.Join(up.Labels, ",") != "minor" {
			t.Fatalf("round %d: the body is rewritten from the new plan and report: %+v", n, up)
		}
		finished := f.entriesOfKind(KindTweakFinished)
		if len(finished) != n || finished[n-1].Data["round"] != float64(n) || finished[n-1].Data["sha"] != "sha-"+piece {
			t.Fatalf("round %d: %+v", n, finished)
		}
		if f.toldManager(t, "The tweak was pushed to pull request #1") != n {
			t.Fatalf("round %d: the master is told the tweak is on the pull request", n)
		}
	}
	if len(f.agents.prReqs) != 1 || len(f.svc.Deliverables("w1")) != 1 {
		t.Fatalf("no second pull request: %d opened", len(f.agents.prReqs))
	}
	completions := 0
	for _, e := range f.entriesOfKind(KindCheckpoint) {
		if c, _ := e.Data["completion"].(bool); c {
			completions++
		}
	}
	if completions != 3 || f.svc.CompletionReport("w1") != "Report of round 2." {
		t.Fatalf("each completion is its own entry: %d, newest %q", completions, f.svc.CompletionReport("w1"))
	}
	if f.wasClosed("m1") {
		t.Fatal("the master stays")
	}
	if !f.wasClosed(f.execPiece(t, "c").SessionID) {
		t.Fatal("the round's builder is closed once it is pushed")
	}
}

// A push that fails is told to the owner once and tried again; the work stays done until it lands.
func TestAFailedTweakPushIsRetried(t *testing.T) {
	f := graphPR(t)
	f.planTweak(t, 1, []string{"a"}, "b")
	f.manager(t, "submit_plan", nil)
	f.agents.updateErr = errors.New("rejected: non-fast-forward")
	f.runRound(t, "Round report.", "b")
	f.orch.Reconcile("w1")
	if p := f.phase(t); p != PhaseDone || len(f.entriesOfKind(KindTweakFinished)) != 0 {
		t.Fatalf("not pushed, not back in pr_open: %s", p)
	}
	stalls := 0
	for _, e := range f.entriesOfKind(KindStalled) {
		if e.Data["cause"] == "tweak_push" && strings.Contains(e.Body, "non-fast-forward") {
			stalls++
		}
	}
	if stalls != 1 {
		t.Fatalf("the owner is told once: %d", stalls)
	}
	_, err := f.svc.Call("w1", RoleManager, "complete_work", map[string]any{"type": "feature", "report": "A different report."}, "")
	if err == nil || !strings.Contains(err.Error(), "being pushed to pull request #1") {
		t.Fatalf("the report of a round being pushed cannot change: %v", err)
	}
	if f.svc.CompletionReport("w1") != "Round report." {
		t.Fatalf("the pushed report stays: %q", f.svc.CompletionReport("w1"))
	}
	f.agents.gmu.Lock()
	f.agents.updateErr = nil
	f.agents.gmu.Unlock()
	f.orch.Reconcile("w1")
	if p := f.phase(t); p != PhasePROpen || len(f.agents.prUpdates()) != 1 {
		t.Fatalf("the retry pushes it: %s", p)
	}
}

// (e) A round is refused while a Mend run works on the pull request, also at the owner's approval.
func TestATweakRoundWaitsForAnOpenMendRun(t *testing.T) {
	f := graphPR(t)
	f.planTweak(t, 1, []string{"a"}, "b")
	if err := f.svc.MendStarted("w1", MendRun{Session: "mend0"}); err != nil {
		t.Fatal(err)
	}
	_, err := f.svc.Call("w1", RoleManager, "submit_plan", nil, "")
	if err == nil || !strings.Contains(err.Error(), "Mend run") || f.phase(t) != PhasePROpen {
		t.Fatalf("refused while Mend runs: %v, phase %s", err, f.phase(t))
	}
	if err := f.svc.MendFinished("w1", "mend0"); err != nil {
		t.Fatal(err)
	}

	f.setLevel(t, levelWhere(t, true))
	f.manager(t, "submit_plan", nil)
	if err := f.svc.MendStarted("w1", MendRun{Session: "mend1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Approve("w1", 2); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "Mend run") || f.phase(t) != PhasePROpen {
		t.Fatalf("approval waits for the Mend run: %v", err)
	}
	if err := f.svc.MendFinished("w1", "mend1"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Approve("w1", 2); err != nil {
		t.Fatal(err)
	}
	if f.phase(t) != PhaseTweaking {
		t.Fatalf("once it finished the round starts: %s", f.phase(t))
	}
}

// (e) A round with nothing new to build is refused: no revision at all, or a graph of merged pieces.
func TestATweakRoundWithNothingNewIsRefused(t *testing.T) {
	f := graphPR(t)
	if _, err := f.svc.Call("w1", RoleManager, "submit_plan", nil, ""); err == nil || !strings.Contains(err.Error(), "nothing new to build") {
		t.Fatalf("no revision: %v", err)
	}
	f.planTweak(t, 1, []string{"a"})
	if _, err := f.svc.Call("w1", RoleManager, "submit_plan", nil, ""); err == nil || !strings.Contains(err.Error(), "nothing new to build") {
		t.Fatalf("only merged pieces: %v", err)
	}
	if w := f.work(t); w.Phase != PhasePROpen || w.ApprovedVersion != 1 {
		t.Fatalf("%+v", w)
	}
}

// (e) A round needs a graph for the revised plan.
func TestATweakRoundNeedsItsGraph(t *testing.T) {
	f := graphPR(t)
	f.manager(t, "update_plan", map[string]any{"body": "Plan body: do X.\n\nTweak round 1: add b.", "change_note": "tweak", "change_class": "plan_revision"})
	if _, err := f.svc.Call("w1", RoleManager, "submit_plan", nil, ""); err == nil || !strings.Contains(err.Error(), "submit_plan_graph") {
		t.Fatalf("no graph: %v", err)
	}
}

// (e) Work built by a single worker has no integration branch, so it cannot run a round.
func TestSingleWorkerWorkRefusesATweakRound(t *testing.T) {
	f := openPR(t)
	f.manager(t, "update_plan", map[string]any{"body": "Plan body: do X and Y.", "change_note": "tweak", "change_class": "plan_revision"})
	if _, err := f.svc.Call("w1", RoleManager, "submit_plan", nil, ""); err == nil || !strings.Contains(err.Error(), "built in pieces") {
		t.Fatalf("refused: %v", err)
	}
	if p := f.phase(t); p != PhasePROpen {
		t.Fatalf("phase %s", p)
	}
}

// (e) update_plan in a pull request phase saves the current plan without approving it, even under a
// policy that has the owner approve revisions: only submit_plan starts a round.
func TestUpdatePlanInAnOpenPullRequestApprovesNothing(t *testing.T) {
	for _, ask := range []bool{false, true} {
		t.Run(fmt.Sprintf("ask=%v", ask), func(t *testing.T) {
			f := graphPR(t)
			f.setLevel(t, levelWhere(t, ask))
			out := f.manager(t, "update_plan", map[string]any{"body": "Plan body: do X.\n\nTweak round 1.", "change_note": "tweak", "change_class": "plan_revision"}).(map[string]any)
			if out["state"] != store.PlanCurrent {
				t.Fatalf("the revision is the current plan: %v", out)
			}
			if w := f.work(t); w.ApprovedVersion != 1 || w.Phase != PhasePROpen {
				t.Fatalf("nothing approved: %+v", w)
			}
			if items := f.ownerItemsOfKind("plan_revision"); len(items) != 0 {
				t.Fatalf("no approval is asked for the revision alone: %+v", items)
			}
		})
	}
}

// (f) While a round builds, the watcher records pushes, CI and comments for the master but neither
// moves the phase nor asks for a Mend run or a merge; a merged pull request still ends the work and
// closes the round's builder.
func TestObservePRDuringATweakRound(t *testing.T) {
	f := graphPR(t)
	f.planTweak(t, 1, []string{"a"}, "b")
	f.manager(t, "submit_plan", nil)
	f.orch.Reconcile("w1")
	builder := f.execPiece(t, "b").SessionID
	if builder == "" {
		t.Fatal("b has a builder")
	}
	s := PRSnapshot{Number: 1, State: PRStateOpen, Draft: false, HeadSHA: "sha9", CI: CIFailing, MergeState: "CLEAN",
		Comments: []PRComment{{ID: "c1", Author: "owner", Body: "Rename the flag"}}}
	obs := f.observe(t, s)
	if obs.AutoMend || obs.Merge || obs.Ended || f.phase(t) != PhaseTweaking {
		t.Fatalf("no Mend, no merge, the phase stays: %+v %s", obs, f.phase(t))
	}
	if len(f.entriesOfKind(KindCIFailed)) != 1 || len(f.entriesOfKind(KindPRComments)) != 1 || len(f.entriesOfKind(KindPRPushed)) != 1 {
		t.Fatal("CI, comments and the push are recorded")
	}
	if ci := f.entriesOfKind(KindCIFailed)[0]; !strings.Contains(ci.Body, "tweak round") || len(f.ownerItemsOfKind("mend_offer")) != 0 {
		t.Fatalf("the master is told no Mend starts: %s", ci.Body)
	}
	s.State = PRStateMerged
	if obs := f.observe(t, s); !obs.Ended || f.phase(t) != PhaseMerged {
		t.Fatalf("a merge ends the work: %+v %s", obs, f.phase(t))
	}
	removed := f.agents.removed
	f.orch.Reconcile("w1")
	if !f.wasClosed(builder) || !f.wasClosed("m1") {
		t.Fatalf("the round's builder and the master are closed: %v", f.agents.closed)
	}
	if f.agents.removed != removed+1 {
		t.Fatalf("the integration worktree the round attached is removed: %d removals, was %d", f.agents.removed, removed)
	}
}

// (g) A branch that cannot be brought up to date stalls the round for the owner with git's message
// and starts no builder; once it can, the round goes on.
func TestASyncFailureStallsTheTweakRound(t *testing.T) {
	f := graphPR(t)
	f.agents.syncErr = errors.New("agent/x has diverged from origin/agent/x")
	f.planTweak(t, 1, []string{"a"}, "b")
	f.manager(t, "submit_plan", nil)
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if got := f.agents.startedPieces(); len(got) != 1 {
		t.Fatalf("no builder for the round: %v", got)
	}
	stalls := 0
	for _, e := range f.entriesOfKind(KindStalled) {
		if e.Data["cause"] == "tweak_sync" && strings.Contains(e.Body, "diverged") {
			stalls++
		}
	}
	if stalls != 1 || f.phase(t) != PhaseTweaking || len(f.entriesOfKind(KindTweakSynced)) != 0 {
		t.Fatalf("the owner is told once: %d, phase %s", stalls, f.phase(t))
	}
	f.agents.gmu.Lock()
	f.agents.syncErr = nil
	f.agents.gmu.Unlock()
	f.orch.Reconcile("w1")
	if _, ok := f.agents.specFor("b"); !ok {
		t.Fatal("once the branch is up to date, b starts")
	}
}

// A revision during a round works as during implementing: a piece added mid-round gets built, the
// running one keeps its builder, the merged one stays merged, and the round is pushed with all of them.
func TestARevisionDuringATweakRoundAddsAPiece(t *testing.T) {
	f := graphPR(t)
	level := MinLevel
	for ; level <= MaxLevel; level++ {
		if p := Resolve(level); p.Disposition(ClassHandoff) != Ask && p.Disposition(ClassPlanRevision) != Ask {
			break
		}
	}
	if level > MaxLevel {
		t.Fatal("no level makes revisions without asking")
	}
	f.setLevel(t, level)
	f.planTweak(t, 1, []string{"a"}, "b")
	f.manager(t, "submit_plan", nil)
	f.orch.Reconcile("w1")
	builderB := f.execPiece(t, "b").SessionID
	f.planTweak(t, 1, []string{"a", "b"}, "c")
	if w := f.work(t); w.Phase != PhaseTweaking || w.ApprovedVersion != 3 {
		t.Fatalf("the revision runs at once in the round: %+v", w)
	}
	f.orch.Reconcile("w1")
	if _, ok := f.agents.specFor("c"); !ok {
		t.Fatalf("c gets a builder: %v", f.agents.startedPieces())
	}
	if b := f.execPiece(t, "b"); b.SessionID != builderB || b.Status != store.PieceStatusBuilding {
		t.Fatalf("b keeps its builder: %+v", b)
	}
	if a := f.execPiece(t, "a"); a.Status != store.PieceStatusMerged {
		t.Fatalf("a stays merged: %+v", a)
	}
	if got := f.agents.syncCount(); len(got) != 1 {
		t.Fatalf("the round syncs once: %v", got)
	}
	f.finishPieceNow(t, "b")
	f.runRound(t, "Round with c.", "c")
	ups := f.agents.prUpdates()
	if f.phase(t) != PhasePROpen || len(ups) != 1 || !strings.Contains(ups[0].Body, "c: Piece c") || !strings.Contains(ups[0].Body, "b: Piece b") {
		t.Fatalf("the round is pushed with both pieces: phase %s, %+v", f.phase(t), ups)
	}
}
