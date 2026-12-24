//go:build integration

package work

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// projectsPR is a commission in the primary project r, mobile and cloud whose pieces a (in r) and m
// (in mobile, depending on a) are merged and completed: its draft pull requests #1 (r) and #2
// (mobile) are open and linked. Cloud has no piece.
func projectsPR(t *testing.T) *orchFixture {
	t.Helper()
	f := newOrch(t)
	f.clocked()
	f.setLevel(t, levelWhere(t, false))
	f.inProjects(t, factory.DefaultRubrics())
	f.graphWorkIn(t, map[string]string{"m": "mobile"}, pieceSpec{"a", 1, nil}, pieceSpec{"m", 1, []string{"a"}})
	f.orch.Reconcile("w1")
	f.finishPiece(t, "a")
	f.orch.Reconcile("w1")
	f.finishPiece(t, "m")
	f.completeAcrossProjects(t)
	if p := f.phase(t); p != PhasePROpen {
		t.Fatalf("setup: phase %s", p)
	}
	return f
}

// completeAcrossProjects has the whole change reviewed and the master complete the work, then
// reconciles so its pull requests open.
func (f *orchFixture) completeAcrossProjects(t *testing.T) {
	t.Helper()
	waitFor(t, "the whole-change reviewer", func() bool {
		f.orch.Reconcile("w1")
		return f.work(t).IntegrationReviewer != ""
	})
	f.reviewWhole(t, true)
	f.manager(t, "complete_work", map[string]any{"type": "feature", "report": "Both verified.", "labels": []any{"minor"}})
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
}

// snapIn is an open pull request n of a project at sha, a draft or not, with the CI state given.
func snapIn(repo string, n int, sha, ci string, draft bool) PRSnapshot {
	return PRSnapshot{Repo: repo, Number: n, URL: "https://example.test/pull/" + string(rune('0'+n)), State: PRStateOpen, Draft: draft, HeadSHA: sha, CI: ci}
}

// ended is s merged or closed.
func ended(s PRSnapshot, state string) PRSnapshot {
	s.State = state
	return s
}

func (f *fakeAgents) prRequests() []PRRequest {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	return append([]PRRequest(nil), f.prReqs...)
}

// A commission in two projects opens one draft pull request in each project with a merged piece,
// from that project's integration worktree; the primary project's deliverable keeps its old key.
// The bodies are then rewritten once to link each other with the merge order, and the master is
// told about both.
func TestACommissionOpensAPullRequestInEachProjectWithPieces(t *testing.T) {
	f := projectsPR(t)
	w := f.work(t)
	reqs := f.agents.prRequests()
	if len(reqs) != 2 || reqs[0].Dir != "/int/"+w.IntegrationBranch || reqs[1].Dir != "/int/mobile/"+w.IntegrationBranch || reqs[1].Branch != w.IntegrationBranch {
		t.Fatalf("one pull request per project, primary first: %+v", reqs)
	}
	if !strings.Contains(reqs[0].Body, "**a: Piece a**") || strings.Contains(reqs[0].Body, "**m: ") || !strings.Contains(reqs[1].Body, "**m: Piece m**") || strings.Contains(reqs[1].Body, "**a: ") {
		t.Fatalf("each body lists its own project's pieces:\n%s\n---\n%s", reqs[0].Body, reqs[1].Body)
	}
	ds := f.svc.PRDeliverables("w1")
	if len(ds) != 2 || ds[0].Repo != "" || ds[0].Number != 1 || ds[1].Repo != "mobile" || ds[1].Number != 2 {
		t.Fatalf("%+v", ds)
	}
	if e, ok, _ := f.st.EntryByIdem("deliverable:pr:w1"); !ok || e.Data["repo"] != nil {
		t.Fatalf("the primary project's deliverable keeps its key and data: %+v %v", e.Data, ok)
	}
	if e, ok, _ := f.st.EntryByIdem("deliverable:pr:w1:mobile"); !ok || e.Data["repo"] != "mobile" {
		t.Fatalf("mobile's deliverable: %+v %v", e.Data, ok)
	}
	ups := f.agents.prUpdates()
	if len(ups) != 2 || ups[0].Number != 1 || ups[1].Number != 2 || ups[1].Dir != "/int/mobile/"+w.IntegrationBranch {
		t.Fatalf("each body is rewritten once: %+v", ups)
	}
	for i, up := range ups {
		if !strings.Contains(up.Body, "- r: #1 https://example.test/pull/1") || !strings.Contains(up.Body, "- mobile: #2 https://example.test/pull/2") ||
			!strings.Contains(up.Body, "Merge r's #1 before mobile's #2: pieces of mobile build on pieces of r.") {
			t.Fatalf("body %d links both and says which merges first:\n%s", i, up.Body)
		}
	}
	f.orch.Reconcile("w1")
	if len(f.agents.prUpdates()) != 2 || len(f.agents.prRequests()) != 2 {
		t.Fatal("nothing is opened or rewritten again")
	}
	if f.toldManager(t, "The draft pull requests #1 (r) and #2 (mobile) are open: https://example.test/pull/1, https://example.test/pull/2.") != 1 {
		t.Fatalf("the master is told about both: %+v", f.agents.sendsTo("m1"))
	}
	f.agents.gmu.Lock()
	removed, dropped := append([]string(nil), f.agents.removedIn...), append([]string(nil), f.agents.droppedIn...)
	f.agents.gmu.Unlock()
	if !slices.Equal(removed, []string{"", "mobile"}) || !slices.Equal(dropped, []string{"cloud"}) {
		t.Fatalf("the worktrees of the projects with pull requests are removed (%q), cloud's dropped (%q)", removed, dropped)
	}
}

// Each transition of the aggregated phase: the least advanced open pull request sets it, one that
// ended no longer counts, and the work closes only when both ended: merged when both merged, else
// not_merged.
func TestThePhaseIsTheLeastAdvancedOpenPullRequest(t *testing.T) {
	steps := func(f *orchFixture, t *testing.T, s PRSnapshot, want string, closed bool) PRObservation {
		t.Helper()
		obs := f.observe(t, s)
		if w := f.work(t); w.Phase != want || w.Closed != closed || obs.Ended != closed {
			t.Fatalf("after %s #%d %s draft=%v %s: phase %s closed %v ended %v, want %s closed %v", s.Repo, s.Number, s.State, s.Draft, s.CI, w.Phase, w.Closed, obs.Ended, want, closed)
		}
		return obs
	}
	t.Run("merged when both merged", func(t *testing.T) {
		f := projectsPR(t)
		steps(f, t, snapIn("", 1, "a1", CIPassing, true), PhasePROpen, false) // mobile not read yet: pr_open
		steps(f, t, snapIn("mobile", 2, "m1", CIPending, true), PhasePROpen, false)
		steps(f, t, snapIn("mobile", 2, "m1", CIPassing, true), PhaseDraftReady, false)
		steps(f, t, snapIn("", 1, "a1", CIPassing, false), PhaseDraftReady, false)
		steps(f, t, snapIn("mobile", 2, "m1", CIPassing, false), PhaseInReview, false)
		steps(f, t, snapIn("mobile", 2, "m2", CIPending, true), PhasePROpen, false) // back to draft
		steps(f, t, snapIn("mobile", 2, "m2", CIPassing, false), PhaseInReview, false)
		steps(f, t, ended(snapIn("", 1, "a1", CIPassing, false), PRStateMerged), PhaseInReview, false)
		if es := f.entriesOfKind(KindPRMerged); len(es) != 1 || !strings.Contains(es[0].Body, "stays open until the other pull requests end") || es[0].Data["repo"] != nil {
			t.Fatalf("the master hears one merged and the work stays: %+v", es)
		}
		if ds := f.svc.PRDeliverables("w1"); ds[0].State != PRStateMerged || ds[1].State != PRStateOpen {
			t.Fatalf("%+v", ds)
		}
		steps(f, t, ended(snapIn("mobile", 2, "m2", CIPassing, false), PRStateMerged), PhaseMerged, true)
		if es := f.entriesOfKind(KindPRMerged); len(es) != 2 || !strings.Contains(es[1].Body, "the work is closed") || es[1].Data["repo"] != "mobile" {
			t.Fatalf("%+v", es)
		}
	})
	t.Run("not_merged when one was closed", func(t *testing.T) {
		f := projectsPR(t)
		steps(f, t, snapIn("", 1, "a1", CIPassing, false), PhasePROpen, false)
		steps(f, t, ended(snapIn("mobile", 2, "m1", CIPassing, true), PRStateClosed), PhaseInReview, false)
		steps(f, t, ended(snapIn("", 1, "a1", CIPassing, false), PRStateMerged), PhaseNotMerged, true)
	})
	t.Run("a snapshot of a project the work does not change", func(t *testing.T) {
		f := projectsPR(t)
		if _, err := f.svc.ObservePR("w1", snapIn("elsewhere", 3, "x", CIPassing, true)); !errors.Is(err, ErrBadRequest) {
			t.Fatalf("%v", err)
		}
	})
}

// Ready, merge, cancel and Mend act on the pull request of the project named, and are refused for a
// project the work does not change and for a pull request not in the phase they need. A merge waits
// for its own pull request's snapshot; red CI starts a Mend run on each pull request.
func TestOwnerActionsActOnOnePullRequest(t *testing.T) {
	f := projectsPR(t)
	if err := f.svc.CheckReady("w1", "elsewhere"); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("ready elsewhere: %v", err)
	}
	if _, err := f.svc.RequestMerge("w1", "elsewhere"); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("merge elsewhere: %v", err)
	}
	if err := f.svc.CancelMerge("w1", "elsewhere"); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("cancel elsewhere: %v", err)
	}
	if err := f.svc.MendStarted("w1", MendRun{Repo: "elsewhere", Session: "x"}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("Mend elsewhere: %v", err)
	}

	f.observe(t, snapIn("", 1, "a1", CIPassing, false))
	f.observe(t, snapIn("mobile", 2, "m1", CIPassing, true))
	if _, err := f.svc.RequestMerge("w1", "mobile"); !errors.Is(err, ErrConflict) {
		t.Fatalf("mobile's draft is not merged: %v", err)
	}
	if err := f.svc.CheckReady("w1", "r"); !errors.Is(err, ErrConflict) {
		t.Fatalf("r's pull request is in review already: %v", err)
	}
	if err := f.svc.RecordReady("w1", "mobile"); err != nil {
		t.Fatal(err)
	}
	if es := f.entriesOfKind(KindPRReady); len(es) != 1 || es[0].Data["repo"] != "mobile" || es[0].Data["number"] != 2.0 || es[0].Data["from_phase"] != PhaseDraftReady {
		t.Fatalf("%+v", es)
	}
	req, err := f.svc.RequestMerge("w1", "r")
	if err != nil || req.Repo != "" {
		t.Fatalf("r's pull request is in review: %+v %v", req, err)
	}
	if _, waiting := f.svc.PendingMergeIn("w1", "mobile"); waiting {
		t.Fatal("mobile's pull request has no merge waiting")
	}
	clean := snapIn("mobile", 2, "m1", CIPassing, false)
	clean.MergeState = "CLEAN"
	if obs := f.observe(t, clean); obs.Merge {
		t.Fatal("r's merge does not merge mobile's pull request")
	}
	clean = snapIn("", 1, "a1", CIPassing, false)
	clean.MergeState = "CLEAN"
	if obs := f.observe(t, clean); !obs.Merge {
		t.Fatal("r's merge goes ahead on r's snapshot")
	}
	if err := f.svc.MergeFailed("w1", "", errors.New("policy")); err != nil {
		t.Fatal(err)
	}
	if qs := f.ownerItemsOfKind("merge_failed"); len(qs) != 1 || qs[0].Data["repo"] != nil {
		t.Fatalf("the refused merge's question is r's: %+v", qs)
	}
	req, err = f.svc.RequestMerge("w1", "mobile")
	if err != nil || req.Repo != "mobile" {
		t.Fatalf("%+v %v", req, err)
	}
	if err := f.svc.CancelMerge("w1", "mobile"); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.CancelMerge("w1", "mobile"); !errors.Is(err, ErrConflict) {
		t.Fatalf("nothing waits: %v", err)
	}

	failing := snapIn("mobile", 2, "m2", CIFailing, false)
	if obs := f.observe(t, failing); !obs.AutoMend {
		t.Fatal("red CI on mobile starts a Mend run")
	}
	if err := f.svc.MendStarted("w1", MendRun{Repo: "mobile", Session: "mend1", Auto: true, HeadSHA: "m2"}); err != nil {
		t.Fatal(err)
	}
	if obs := f.observe(t, snapIn("", 1, "a2", CIFailing, false)); !obs.AutoMend {
		t.Fatal("mobile's open Mend run does not hold back r's")
	}
	if runs := f.svc.MendRuns("w1"); len(runs) != 1 || runs[0].Repo != "mobile" {
		t.Fatalf("%+v", runs)
	}
	if obs := f.observe(t, failing); obs.AutoMend {
		t.Fatal("mobile's open run holds back another on mobile")
	}
}

// A tweak round brings the branch of each open pull request up to date, then pushes only the
// projects a piece of the round was merged in.
func TestATweakRoundPushesTheProjectsThatMoved(t *testing.T) {
	f := projectsPR(t)
	repoOf := map[string]string{"m": "mobile", "m2": "mobile"}
	f.manager(t, "update_plan", map[string]any{"body": "Plan body: do X.\n\nTweak round 1: add m2.", "change_note": "tweak round 1", "change_class": "plan_revision"})
	f.manager(t, "submit_plan_graph", multiGraphArgsIn(repoOf, pieceSpec{"a", 1, nil}, pieceSpec{"m", 1, []string{"a"}}, pieceSpec{"m2", 1, nil}))
	f.manager(t, "submit_plan", nil)
	before := len(f.agents.prUpdates())
	f.runRound(t, "Round one.", "m2")
	f.agents.gmu.Lock()
	synced := append([]string(nil), f.agents.syncedIn...)
	f.agents.gmu.Unlock()
	if !slices.Equal(synced, []string{"", "mobile"}) {
		t.Fatalf("both open pull requests' branches are brought up to date: %q", synced)
	}
	ups := f.agents.prUpdates()[before:]
	if len(ups) != 1 || ups[0].Number != 2 || !slices.Equal(ups[0].Labels, []string{"minor"}) {
		t.Fatalf("only mobile moved, so only #2 is pushed: %+v", ups)
	}
	fin := f.entriesOfKind(KindTweakFinished)
	if len(fin) != 1 || fin[0].Data["number"] != 2.0 || !strings.Contains(fin[0].Title, "#2 (mobile)") {
		t.Fatalf("%+v", fin)
	}
	if p := f.phase(t); p != PhasePROpen {
		t.Fatalf("phase %s", p)
	}
}

// A tweak round whose piece is the first in a project opens that project's pull request, and the
// three pull requests are linked again.
func TestATweakRoundOpensAPullRequestForAProjectsFirstPiece(t *testing.T) {
	f := projectsPR(t)
	repoOf := map[string]string{"m": "mobile", "c": "cloud"}
	f.manager(t, "update_plan", map[string]any{"body": "Plan body: do X.\n\nTweak round 1: add c.", "change_note": "tweak round 1", "change_class": "plan_revision"})
	f.manager(t, "submit_plan_graph", multiGraphArgsIn(repoOf, pieceSpec{"a", 1, nil}, pieceSpec{"m", 1, []string{"a"}}, pieceSpec{"c", 1, nil}))
	f.manager(t, "submit_plan", nil)
	f.runRound(t, "Round one.", "c")
	w := f.work(t)
	reqs := f.agents.prRequests()
	if len(reqs) != 3 || reqs[2].Dir != "/int/cloud/"+w.IntegrationBranch {
		t.Fatalf("cloud's pull request is opened: %+v", reqs)
	}
	if ds := f.svc.PRDeliverables("w1"); len(ds) != 3 || ds[2].Repo != "cloud" || ds[2].Number != 3 {
		t.Fatalf("%+v", ds)
	}
	linked := 0
	for _, up := range f.agents.prUpdates() {
		if strings.Contains(up.Body, "- cloud: #3 https://example.test/pull/3") {
			linked++
		}
	}
	if linked < 3 {
		t.Fatalf("all three bodies link cloud's pull request: %d", linked)
	}
	if p := f.phase(t); p != PhasePROpen {
		t.Fatalf("phase %s", p)
	}
}

// No piece can be added to a project whose pull request ended already.
func TestATweakRoundCannotChangeAProjectWhosePullRequestEnded(t *testing.T) {
	f := projectsPR(t)
	f.observe(t, ended(snapIn("mobile", 2, "m1", CIPassing, false), PRStateMerged))
	f.manager(t, "update_plan", map[string]any{"body": "Plan body: do X.\n\nTweak round 1: add m2.", "change_note": "tweak round 1", "change_class": "plan_revision"})
	f.manager(t, "submit_plan_graph", multiGraphArgsIn(map[string]string{"m": "mobile", "m2": "mobile"}, pieceSpec{"a", 1, nil}, pieceSpec{"m", 1, []string{"a"}}, pieceSpec{"m2", 1, nil}))
	if _, err := f.svc.CallSession("w1", RoleManager, "m1", "submit_plan", nil, ""); err == nil || !strings.Contains(err.Error(), "piece m2 changes mobile, whose pull request #2 is merged already") {
		t.Fatalf("%v", err)
	}
	if f.phase(t) == PhaseTweaking {
		t.Fatal("no round started")
	}
}

// A commission whose pieces all change mobile opens one pull request, there; the primary project's
// integration branch, with no piece, is dropped rather than kept. The commission ends with that
// pull request.
func TestACommissionWithPiecesInTheExtraProjectOnlyOpensOnePullRequest(t *testing.T) {
	f := newOrch(t)
	f.clocked()
	f.inProjects(t, factory.DefaultRubrics())
	f.graphWorkIn(t, map[string]string{"m": "mobile"}, pieceSpec{"m", 1, nil})
	f.orch.Reconcile("w1")
	f.finishPiece(t, "m")
	f.manager(t, "complete_work", map[string]any{"type": "feature", "report": "Mobile only."})
	f.orch.Reconcile("w1")
	w := f.work(t)
	if reqs := f.agents.prRequests(); len(reqs) != 1 || reqs[0].Dir != "/int/mobile/"+w.IntegrationBranch {
		t.Fatalf("one pull request, in mobile: %+v", reqs)
	}
	if ds := f.svc.PRDeliverables("w1"); len(ds) != 1 || ds[0].Repo != "mobile" {
		t.Fatalf("%+v", ds)
	}
	if _, ok, _ := f.st.EntryByIdem("deliverable:pr:w1:mobile"); !ok {
		t.Fatal("mobile's deliverable key")
	}
	f.agents.gmu.Lock()
	removed, dropped := append([]string(nil), f.agents.removedIn...), append([]string(nil), f.agents.droppedIn...)
	f.agents.gmu.Unlock()
	if !slices.Equal(removed, []string{"mobile"}) || !slices.Equal(dropped, []string{"", "cloud"}) {
		t.Fatalf("mobile's worktree removed (%q); the primary project's and cloud's dropped with their empty branches (%q)", removed, dropped)
	}
	if len(f.agents.prUpdates()) != 0 {
		t.Fatal("one pull request links nothing")
	}
	if p, err := f.svc.PRProject(w, ""); err != nil || p != "mobile" {
		t.Fatalf("an action naming no project is about mobile's pull request: %q %v", p, err)
	}
	if obs := f.observe(t, ended(snapIn("mobile", 1, "m1", CIPassing, false), PRStateMerged)); !obs.Ended {
		t.Fatal("the commission ends with its one pull request")
	}
	if w := f.work(t); !w.Closed || w.Phase != PhaseMerged {
		t.Fatalf("%s %v", w.Phase, w.Closed)
	}
}

// A commission in one project opens and watches its pull request as before projects: the old
// deliverable key, no pull request phases of its own, and its integration worktree removed (the
// branch kept).
func TestACommissionInOneProjectKeepsItsPullRequestAsBefore(t *testing.T) {
	f := graphPR(t)
	if _, ok, _ := f.st.EntryByIdem("deliverable:pr:w1"); !ok {
		t.Fatal("the deliverable key")
	}
	f.observe(t, snapIn("", 1, "a1", CIPassing, true))
	if len(f.entriesOfKind(KindPRPhase)) != 0 || f.phase(t) != PhaseDraftReady {
		t.Fatalf("no pull request phase is recorded; the phase is the pull request's: %s", f.phase(t))
	}
	f.agents.gmu.Lock()
	removed, dropped := append([]string(nil), f.agents.removedIn...), append([]string(nil), f.agents.droppedIn...)
	f.agents.gmu.Unlock()
	if !slices.Equal(removed, []string{""}) || len(dropped) != 0 {
		t.Fatalf("removed %q dropped %q", removed, dropped)
	}
	if _, err := f.svc.RequestMerge("w1", "elsewhere"); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("a project the work does not change: %v", err)
	}
}

// Deliverables of two projects with the same number are two pull requests, each with its own state.
func TestDeliverablesAreToldApartByProject(t *testing.T) {
	f := newOrch(t)
	f.inProjects(t, factory.DefaultRubrics())
	for _, repo := range []string{"", "mobile"} {
		if err := f.svc.RecordDeliverable("w1", repo, "agent/x", PR{URL: "https://example.test/" + repo + "/pull/5", Number: 5, State: PRStateOpen}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := f.svc.Record("w1", store.WorkEntry{Kind: KindDeliverableState, FromRole: RoleSystem, Data: map[string]any{"number": 5, "state": PRStateMerged, "repo": "mobile"}}); err != nil {
		t.Fatal(err)
	}
	ds := f.svc.PRDeliverables("w1")
	if len(ds) != 2 || ds[0].State != PRStateOpen || ds[1].State != PRStateMerged || ds[1].Repo != "mobile" {
		t.Fatalf("%+v", ds)
	}
	if open := f.svc.OpenPRs("w1"); len(open) != 1 || open[0].Repo != "" {
		t.Fatalf("%+v", open)
	}
}
