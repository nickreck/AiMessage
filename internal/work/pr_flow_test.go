//go:build integration

package work

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
)

// clocked makes the service read the fixture's clock, so the grace for checks runs on f.now.
func (f *orchFixture) clocked() {
	f.svc.Now = func() time.Time { return f.now }
}

// singlePR takes a single-builder work item through complete_work to its open draft pull request and
// returns the worker's session.
func (f *orchFixture) singlePR(t *testing.T, args map[string]any) string {
	t.Helper()
	f.clocked()
	wid := f.startedWork(t)
	if args == nil {
		args = map[string]any{}
	}
	args["type"], args["report"] = "feature", "All criteria hold."
	f.callAs(t, RoleManager, "complete_work", args, "")
	f.orch.Reconcile("w1")
	return wid
}

// openPR is a work item in pr_open with pull request #1, whose head is sha0.
func openPR(t *testing.T) *orchFixture {
	t.Helper()
	f := newOrch(t)
	f.singlePR(t, nil)
	if w, _ := f.st.GetWork("w1"); w.Phase != PhasePROpen {
		t.Fatalf("not in pr_open: %+v", w)
	}
	return f
}

// snap is an open draft pull request at sha with the CI state given.
func snap(sha, ci string) PRSnapshot {
	return PRSnapshot{Number: 1, URL: "https://example.test/pull/1", State: PRStateOpen, Draft: true, HeadSHA: sha, CI: ci}
}

func (f *orchFixture) observe(t *testing.T, s PRSnapshot) PRObservation {
	t.Helper()
	obs, err := f.svc.ObservePR("w1", s)
	if err != nil {
		t.Fatalf("ObservePR: %v", err)
	}
	return obs
}

func (f *orchFixture) phase(t *testing.T) string {
	t.Helper()
	w, err := f.st.GetWork("w1")
	if err != nil {
		t.Fatal(err)
	}
	return w.Phase
}

func (f *orchFixture) entryCount(t *testing.T) int {
	t.Helper()
	es, err := f.st.LastEntries("w1", 10_000)
	if err != nil {
		t.Fatal(err)
	}
	return len(es)
}

func (f *orchFixture) ownerItemsOfKind(kind string) []store.WorkEntry {
	items, _ := f.st.OwnerItems("w1")
	var out []store.WorkEntry
	for _, it := range items {
		if it.Data["kind"] == kind {
			out = append(out, it)
		}
	}
	return out
}

func (f *orchFixture) wasClosed(id string) bool {
	f.agents.mu.Lock()
	defer f.agents.mu.Unlock()
	return slices.Contains(f.agents.closed, id)
}

func (f *orchFixture) toldManager(t *testing.T, sub string) int {
	t.Helper()
	n := 0
	for _, s := range f.agents.sendsTo("m1") {
		if strings.Contains(s.text, sub) {
			n++
		}
	}
	return n
}

// (a) Work built by pieces: complete_work opens the draft pull request of the integration branch, closes
// the builders and reviewers, keeps the master and moves to pr_open, not closed.
func TestCompletedPiecesOpenTheirPullRequestAndKeepTheMaster(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.orch.Reconcile("w1")
	builder := f.piece(t, "a").SessionID
	f.finishPiece(t, "a")
	reviewer := f.piece(t, "a").ReviewerSession
	if builder == "" || reviewer == "" {
		t.Fatalf("builder %q reviewer %q", builder, reviewer)
	}
	f.manager(t, "complete_work", map[string]any{"type": "feature", "report": "All good."})
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")

	w, _ := f.st.GetWork("w1")
	if w.Phase != PhasePROpen || w.Closed {
		t.Fatalf("phase %s closed %v", w.Phase, w.Closed)
	}
	if len(f.agents.prReqs) != 1 || f.agents.prReqs[0].Branch != w.IntegrationBranch || f.agents.prReqs[0].Dir != "/int/"+w.IntegrationBranch {
		t.Fatalf("one pull request from the integration worktree: %+v", f.agents.prReqs)
	}
	if f.wasClosed("m1") || !f.wasClosed(builder) || !f.wasClosed(reviewer) || f.agents.removed != 1 {
		t.Fatalf("closed %v removed %d", f.agents.closed, f.agents.removed)
	}
	if ds := f.svc.Deliverables("w1"); len(ds) != 1 || ds[0].Number != 1 || ds[0].State != PRStateOpen {
		t.Fatalf("%+v", ds)
	}
	if f.toldManager(t, "The draft pull request #1 is open") != 1 {
		t.Fatalf("the master is told it stays: %+v", f.agents.sendsTo("m1"))
	}
	// The master is still driven: the owner's words reach it.
	if _, err := f.svc.SendMessage("w1", "Looks good so far"); err != nil {
		t.Fatal(err)
	}
	f.orch.Reconcile("w1")
	if f.toldManager(t, "Looks good so far") != 1 {
		t.Fatal("the owner's message reaches the master in pr_open")
	}
}

// After done the master talks and may plan a tweak round; it cannot build or complete outside one.
func TestTheMastersToolsInAnOpenPullRequestTalkAndPlan(t *testing.T) {
	f := openPR(t)
	for _, tool := range []string{"complete_work", "instruct_worker", "accept_piece", "refresh_workspace"} {
		if _, err := f.svc.CallSession("w1", RoleManager, "m1", tool, map[string]any{"body": "x", "message": "x", "type": "fix", "report": "r"}, ""); err == nil || !strings.Contains(err.Error(), "pull request is open") {
			t.Errorf("%s: %v", tool, err)
		}
	}
	for _, tool := range []string{"get_work_state"} {
		if _, err := f.svc.CallSession("w1", RoleManager, "m1", tool, map[string]any{}, ""); err != nil {
			t.Errorf("%s: %v", tool, err)
		}
	}
	if _, err := f.svc.CallSession("w1", RoleManager, "m1", "reply_owner", map[string]any{"text": "CI is running."}, ""); err != nil {
		t.Fatal(err)
	}
}

// (b) A single-builder work item pushes the worker's branch, saving what it left uncommitted first, and
// opens a draft pull request with the planner's report.
func TestSingleBuilderWorkOpensADraftPRFromTheWorkerBranch(t *testing.T) {
	f := newOrch(t)
	f.agents.salvageNote = "Uncommitted work was committed."
	wid := f.singlePR(t, nil)
	f.orch.Reconcile("w1")

	if len(f.agents.prReqs) != 1 {
		t.Fatalf("%+v", f.agents.prReqs)
	}
	req := f.agents.prReqs[0]
	if req.Dir != "/wt/"+wid || req.Branch != "agent/branch-"+wid || !strings.Contains(req.Body, "All criteria hold.") || !strings.Contains(req.Body, "ship the thing") {
		t.Fatalf("%+v", req)
	}
	if !slices.Contains(f.agents.salvaged, wid) {
		t.Fatal("the worker's uncommitted work is committed before the push")
	}
	if notes := f.entriesOfKind(KindProgress); !slices.ContainsFunc(notes, func(e store.WorkEntry) bool { return e.Body == f.agents.salvageNote }) {
		t.Fatalf("the salvage is told to the owner: %+v", notes)
	}
	ds := f.entriesOfKind(KindDeliverable)
	if len(ds) != 1 || ds[0].Data["branch"] != "agent/branch-"+wid {
		t.Fatalf("%+v", ds)
	}
	w, _ := f.st.GetWork("w1")
	if w.Phase != PhasePROpen || w.Closed || !f.wasClosed(wid) || f.wasClosed("m1") {
		t.Fatalf("%+v closed %v", w, f.agents.closed)
	}
}

func TestSingleBuilderWorkAdoptsAnOpenPullRequestOfItsBranch(t *testing.T) {
	f := newOrch(t)
	f.clocked()
	wid := f.startedWork(t)
	f.agents.openPRs = map[string]PR{"agent/branch-" + wid: {URL: "https://example.test/pull/42", Number: 42, Title: "Earlier", State: "OPEN"}}
	f.callAs(t, RoleManager, "complete_work", map[string]any{"type": "fix", "report": "r"}, "")
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if len(f.agents.prs) != 0 {
		t.Fatalf("no second pull request: %v", f.agents.prs)
	}
	if ds := f.svc.Deliverables("w1"); len(ds) != 1 || ds[0].Number != 42 || ds[0].Title != "Earlier" {
		t.Fatalf("%+v", ds)
	}
	if len(f.agents.prReqs) != 1 {
		t.Fatalf("once recorded it is not opened again: %+v", f.agents.prReqs)
	}
}

func TestSingleBuilderWorkWithoutAWorktreeAsksTheOwnerThenRetries(t *testing.T) {
	f := newOrch(t)
	f.clocked()
	wid := f.startedWork(t)
	f.agents.gmu.Lock()
	delete(f.agents.placed, wid)
	f.agents.gmu.Unlock()
	f.callAs(t, RoleManager, "complete_work", map[string]any{"type": "fix", "report": "r"}, "")
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if len(f.agents.prReqs) != 0 || len(f.ownerItemsOfKind("pr_failed")) != 1 || f.phase(t) != PhaseDone {
		t.Fatalf("reqs %+v phase %s", f.agents.prReqs, f.phase(t))
	}
	if f.wasClosed(wid) {
		t.Fatal("the worker stays until its pull request is open")
	}
	f.agents.gmu.Lock()
	f.agents.placed[wid] = [2]string{"/wt/" + wid, "agent/branch-" + wid}
	f.agents.gmu.Unlock()
	if _, err := f.svc.RetryPR("w1"); err != nil {
		t.Fatal(err)
	}
	f.orch.Reconcile("w1")
	if len(f.agents.prReqs) != 1 || f.phase(t) != PhasePROpen {
		t.Fatalf("reqs %+v phase %s", f.agents.prReqs, f.phase(t))
	}
}

func TestASalvageFailureAsksTheOwnerAndPushesNothing(t *testing.T) {
	f := newOrch(t)
	f.agents.salvageErr = errors.New("disk full")
	f.singlePR(t, nil)
	items := f.ownerItemsOfKind("pr_failed")
	if len(f.agents.prReqs) != 0 || len(items) != 1 || !strings.Contains(items[0].Body, "disk full") {
		t.Fatalf("reqs %+v items %+v", f.agents.prReqs, items)
	}
}

// (d) complete_work's labels.
func TestCompleteWorkLabels(t *testing.T) {
	for _, tc := range []struct {
		name   string
		labels any
		want   []string
		err    string
	}{
		{"omitted means none", nil, nil, ""},
		{"trimmed and deduped", []any{" minor ", "minor", "Minor", "ui"}, []string{"minor", "ui"}, ""},
		{"empty list", []any{}, nil, ""},
		{"not a list", "minor", nil, "list of label names"},
		{"a number", []any{"minor", 3.0}, nil, "strings"},
		{"blank", []any{"  "}, nil, "empty"},
		{"a comma", []any{"a,b"}, nil, "comma"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newOrch(t)
			f.startedWork(t)
			args := map[string]any{"type": "fix", "report": "r"}
			if tc.labels != nil {
				args["labels"] = tc.labels
			}
			out, err := f.svc.Call("w1", RoleManager, "complete_work", args, "")
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("want an error with %q, got %v", tc.err, err)
				}
				if f.phase(t) == PhaseDone {
					t.Fatal("a refused complete_work changes nothing")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := f.svc.CompletionLabels("w1"); !slices.Equal(got, tc.want) {
				t.Fatalf("labels %v, want %v", got, tc.want)
			}
			f.orch.Reconcile("w1")
			if len(f.agents.prReqs) != 1 || !slices.Equal(f.agents.prReqs[0].Labels, tc.want) {
				t.Fatalf("%+v", f.agents.prReqs)
			}
			note, _ := out.(map[string]any)["note"].(string)
			if len(tc.want) > 0 && !strings.Contains(note, "labelled minor, ui") {
				t.Fatalf("%q", note)
			}
		})
	}
}

func TestLabelsThatCannotBeAddedAreANoteAndThePRStays(t *testing.T) {
	f := newOrch(t)
	f.agents.labelErr = "could not add label: 'minor' not found"
	f.singlePR(t, map[string]any{"labels": []any{"minor"}})
	if f.phase(t) != PhasePROpen {
		t.Fatalf("phase %s", f.phase(t))
	}
	var notes []store.WorkEntry
	for _, e := range f.entriesOfKind(KindProgress) {
		if e.Data["pr_labels_failed"] == true {
			notes = append(notes, e)
		}
	}
	if len(notes) != 1 || !strings.Contains(notes[0].Body, "'minor' not found") || notes[0].ToRole != RoleOwner {
		t.Fatalf("%+v", notes)
	}
	if ds := f.entriesOfKind(KindDeliverable); len(ds) != 1 || fmt.Sprint(ds[0].Data["labels"]) != "[minor]" {
		t.Fatalf("%+v", ds)
	}
}

// (c) ObservePR's transitions.
func TestObservePRPhases(t *testing.T) {
	t.Run("pending stays pr_open, green is draft_ready", func(t *testing.T) {
		f := openPR(t)
		if obs := f.observe(t, snap("sha1", CIPending)); obs != (PRObservation{}) || f.phase(t) != PhasePROpen {
			t.Fatalf("%+v %s", obs, f.phase(t))
		}
		f.observe(t, snap("sha1", CIPassing))
		if f.phase(t) != PhaseDraftReady || len(f.entriesOfKind(KindCIPassed)) != 1 {
			t.Fatalf("%s", f.phase(t))
		}
		f.orch.Reconcile("w1")
		if f.toldManager(t, "CI passed on commit sha1") != 1 {
			t.Fatal("the master is told CI passed")
		}
	})
	t.Run("no checks wait 2 minutes after the opening", func(t *testing.T) {
		f := openPR(t)
		f.now = f.now.Add(NoChecksGrace - time.Second)
		f.observe(t, snap("sha1", CINone))
		if f.phase(t) != PhasePROpen {
			t.Fatalf("before the grace: %s", f.phase(t))
		}
		f.now = f.now.Add(time.Second)
		f.observe(t, snap("sha1", CINone))
		if f.phase(t) != PhaseDraftReady {
			t.Fatalf("after the grace: %s", f.phase(t))
		}
		// A new push starts the grace again.
		f.now = f.now.Add(time.Hour)
		f.observe(t, snap("sha2", CINone))
		if f.phase(t) != PhasePROpen {
			t.Fatalf("after a push: %s", f.phase(t))
		}
		f.now = f.now.Add(NoChecksGrace)
		f.observe(t, snap("sha2", ""))
		if f.phase(t) != PhaseDraftReady {
			t.Fatalf("after the push's grace: %s", f.phase(t))
		}
		if ps := f.entriesOfKind(KindPRPushed); len(ps) != 2 || ps[0].Data["opening"] != true || ps[1].Data["opening"] != false {
			t.Fatalf("%+v", ps)
		}
	})
	t.Run("ready for review and back to draft", func(t *testing.T) {
		f := openPR(t)
		s := snap("sha1", CIPending)
		s.Draft = false
		f.observe(t, s)
		if f.phase(t) != PhaseInReview {
			t.Fatalf("%s", f.phase(t))
		}
		f.observe(t, snap("sha1", CIPassing))
		if f.phase(t) != PhaseDraftReady {
			t.Fatalf("back to draft with green CI: %s", f.phase(t))
		}
		s.Draft = false
		f.observe(t, s)
		f.observe(t, snap("sha2", CIFailing))
		if f.phase(t) != PhasePROpen {
			t.Fatalf("back to draft with red CI: %s", f.phase(t))
		}
	})
	t.Run("the same snapshot twice adds nothing", func(t *testing.T) {
		f := openPR(t)
		s := snap("sha1", CIFailing)
		s.FailingChecks = []string{"test"}
		s.Comments = []PRComment{{ID: "c1", Author: "ann", Kind: "comment", Body: "Why?"}, {ID: "r1", Author: "bob", Kind: "inline", Path: "a.go", Body: "Nit."}}
		first := f.observe(t, s)
		n := f.entryCount(t)
		second := f.observe(t, s)
		if first != second || f.entryCount(t) != n {
			t.Fatalf("first %+v second %+v entries %d -> %d", first, second, n, f.entryCount(t))
		}
	})
	t.Run("before the pull request is open nothing happens", func(t *testing.T) {
		f := newOrch(t)
		f.startedWork(t)
		n := f.entryCount(t)
		if obs := f.observe(t, snap("sha1", CIFailing)); obs != (PRObservation{}) || f.entryCount(t) != n || f.phase(t) != PhaseImplementing {
			t.Fatalf("%+v %s", obs, f.phase(t))
		}
	})
}

func TestObservePRCommentsGoToTheMasterOncePerSnapshot(t *testing.T) {
	f := openPR(t)
	s := snap("sha1", CIPending)
	s.Comments = []PRComment{{ID: "c1", Author: "ann", Kind: "comment", Body: "Why?"}, {Author: "bob", Kind: "review", Body: "Approve with nits."}}
	f.observe(t, s)
	s.Comments = append(s.Comments, PRComment{URL: "https://example.test/c3", Author: "cy", Kind: "inline", Path: "a.go", Body: "Rename."})
	f.observe(t, s)
	f.observe(t, s)
	es := f.entriesOfKind(KindPRComments)
	if len(es) != 2 || es[0].Data["count"] != 2.0 || es[1].Data["count"] != 1.0 || !strings.Contains(es[1].Body, "cy (inline on a.go): Rename.") {
		t.Fatalf("%+v", es)
	}
	f.orch.Reconcile("w1")
	if f.toldManager(t, "ann (comment): Why?") != 1 {
		t.Fatal("the master is told about the comments")
	}
}

func TestObservePRAutoMend(t *testing.T) {
	t.Run("red CI starts one", func(t *testing.T) {
		f := openPR(t)
		if obs := f.observe(t, snap("sha1", CIFailing)); !obs.AutoMend {
			t.Fatalf("%+v", obs)
		}
		if es := f.entriesOfKind(KindCIFailed); len(es) != 1 || es[0].ToRole != RoleManager || !strings.Contains(es[0].Body, "starts a Mend run") {
			t.Fatalf("%+v", es)
		}
	})
	t.Run("not while a Mend run is open", func(t *testing.T) {
		f := openPR(t)
		f.observe(t, snap("sha1", CIFailing))
		if err := f.svc.MendStarted("w1", MendRun{Session: "mend1", Auto: true, HeadSHA: "sha1"}); err != nil {
			t.Fatal(err)
		}
		if obs := f.observe(t, snap("sha2", CIFailing)); obs.AutoMend {
			t.Fatal("a Mend run is already working")
		}
		if len(f.ownerItemsOfKind("mend_offer")) != 0 {
			t.Fatal("the owner is not asked while a Mend run works")
		}
		if err := f.svc.MendFinished("w1", "mend1"); err != nil {
			t.Fatal(err)
		}
		if obs := f.observe(t, snap("sha3", CIFailing)); !obs.AutoMend {
			t.Fatal("once it finished the next red CI starts another")
		}
	})
	t.Run("at most two, then the owner is offered one", func(t *testing.T) {
		f := openPR(t)
		for i, sid := range []string{"mend1", "mend2"} {
			sha := fmt.Sprintf("sha%d", i)
			if obs := f.observe(t, snap(sha, CIFailing)); !obs.AutoMend {
				t.Fatalf("run %d: %+v", i, obs)
			}
			if err := f.svc.MendStarted("w1", MendRun{Session: sid, Auto: true, HeadSHA: sha}); err != nil {
				t.Fatal(err)
			}
			if err := f.svc.MendFinished("w1", sid); err != nil {
				t.Fatal(err)
			}
		}
		if obs := f.observe(t, snap("sha9", CIFailing)); obs.AutoMend {
			t.Fatal("the cap is two")
		}
		f.observe(t, snap("sha9", CIFailing))
		if offers := f.ownerItemsOfKind("mend_offer"); len(offers) != 1 {
			t.Fatalf("one offer per commit: %+v", offers)
		}
	})
	t.Run("the owner's runs do not count", func(t *testing.T) {
		f := openPR(t)
		for _, sid := range []string{"m-a", "m-b", "m-c"} {
			if err := f.svc.MendStarted("w1", MendRun{Session: sid, Fix: MendFixComments}); err != nil {
				t.Fatal(err)
			}
			if err := f.svc.MendFinished("w1", sid); err != nil {
				t.Fatal(err)
			}
		}
		if obs := f.observe(t, snap("sha1", CIFailing)); !obs.AutoMend {
			t.Fatal("manual runs have no cap and use none of the automatic ones")
		}
	})
}

func TestObservePRMergedAndClosedEndTheWork(t *testing.T) {
	for _, tc := range []struct {
		state, phase string
	}{{PRStateMerged, PhaseMerged}, {PRStateClosed, PhaseNotMerged}} {
		t.Run(tc.state, func(t *testing.T) {
			f := openPR(t)
			f.observe(t, snap("sha1", CIPassing))
			// Something still waits on the owner: it is withdrawn.
			if _, _, err := f.svc.Record("w1", store.WorkEntry{Kind: KindOwnerQuestion, FromRole: RoleManager, ToRole: RoleOwner, Title: "Rename it?"}); err != nil {
				t.Fatal(err)
			}
			s := snap("sha1", CIPassing)
			s.State = tc.state
			obs := f.observe(t, s)
			w, _ := f.st.GetWork("w1")
			if !obs.Ended || w.Phase != tc.phase || !w.Closed {
				t.Fatalf("%+v %+v", obs, w)
			}
			if items, _ := f.st.OwnerItems("w1"); len(items) != 0 {
				t.Fatalf("withdrawn: %+v", items)
			}
			if ds := f.svc.Deliverables("w1"); len(ds) != 1 || ds[0].State != tc.state {
				t.Fatalf("%+v", ds)
			}
			endKind := map[string]string{PRStateMerged: KindPRMerged, PRStateClosed: KindPRClosed}[tc.state]
			if es := f.entriesOfKind(endKind); len(es) != 1 || es[0].ToRole != RoleManager || es[0].Data["state"] != tc.state || es[0].Data["number"] != 1.0 {
				t.Fatalf("the master is told: %+v", es)
			}
			if es := f.entriesOfKind(KindDeliverable); len(es) != 1 || es[0].Data["state"] != PRStateOpen {
				t.Fatalf("the deliverable entry is never rewritten: %+v", es)
			}
			f.orch.Reconcile("w1")
			if !f.wasClosed("m1") {
				t.Fatalf("the master closes with the work: %v", f.agents.closed)
			}
			if f.toldManager(t, "your session ends now") != 1 {
				t.Fatalf("the master hears why before it is closed: %+v", f.agents.sendsTo("m1"))
			}
			for _, e := range f.entriesOfKind(endKind) {
				if e.DeliveredAt == nil {
					t.Fatalf("the news counts as delivered: %+v", e)
				}
			}
			n := f.entryCount(t)
			if _, err := f.svc.ObservePR("w1", s); !errors.Is(err, ErrClosed) || f.entryCount(t) != n {
				t.Fatalf("a closed work item takes no more snapshots: %v", err)
			}
		})
	}
}

func TestMergeWaitsForGitHub(t *testing.T) {
	inReview := func(t *testing.T) (*orchFixture, PRSnapshot) {
		f := openPR(t)
		if _, err := f.svc.RequestMerge("w1", ""); !errors.Is(err, ErrConflict) {
			t.Fatalf("a draft is not merged: %v", err)
		}
		s := snap("sha1", CIPassing)
		s.Draft = false
		f.observe(t, s)
		req, err := f.svc.RequestMerge("w1", "")
		if err != nil {
			t.Fatal(err)
		}
		if again, err := f.svc.RequestMerge("w1", ""); err != nil || again.EntryID != req.EntryID {
			t.Fatalf("asking again returns the waiting one: %+v %v", again, err)
		}
		return f, s
	}
	t.Run("blocked waits with the reason, clean merges", func(t *testing.T) {
		f, s := inReview(t)
		s.MergeState = "BLOCKED"
		if obs := f.observe(t, s); obs.Merge {
			t.Fatal("blocked does not merge")
		}
		f.observe(t, s)
		if req, ok := f.svc.PendingMerge("w1"); !ok || req.State != "BLOCKED" || len(f.entriesOfKind(KindMergeWaited)) != 1 {
			t.Fatalf("%+v %v", req, ok)
		}
		for _, st := range []string{"CLEAN", "HAS_HOOKS"} {
			s.MergeState = st
			if obs := f.observe(t, s); !obs.Merge {
				t.Fatalf("%s merges", st)
			}
		}
		f.orch.Reconcile("w1")
		if f.toldManager(t, "required reviews or checks are missing") != 1 {
			t.Fatal("the master is told why the merge waits")
		}
	})
	t.Run("conflicts stop it and ask the owner", func(t *testing.T) {
		f, s := inReview(t)
		s.MergeState = "DIRTY"
		if obs := f.observe(t, s); obs.Merge {
			t.Fatal("a conflicting branch is not merged")
		}
		f.observe(t, s)
		if _, ok := f.svc.PendingMerge("w1"); ok {
			t.Fatal("the merge stopped waiting")
		}
		if len(f.entriesOfKind(KindMergeBlocked)) != 1 || len(f.ownerItemsOfKind("merge_conflict")) != 1 {
			t.Fatalf("blocked %d", len(f.entriesOfKind(KindMergeBlocked)))
		}
	})
	t.Run("the owner cancels it", func(t *testing.T) {
		f, s := inReview(t)
		if err := f.svc.CancelMerge("w1", ""); err != nil {
			t.Fatal(err)
		}
		if err := f.svc.CancelMerge("w1", ""); !errors.Is(err, ErrConflict) {
			t.Fatalf("nothing waits: %v", err)
		}
		s.MergeState = "CLEAN"
		if obs := f.observe(t, s); obs.Merge {
			t.Fatal("a cancelled merge does not happen")
		}
	})
	t.Run("back to draft withdraws it", func(t *testing.T) {
		f, _ := inReview(t)
		s := snap("sha1", CIPassing)
		s.MergeState = "CLEAN"
		if obs := f.observe(t, s); obs.Merge {
			t.Fatal("a draft is not merged")
		}
		if _, ok := f.svc.PendingMerge("w1"); ok || len(f.entriesOfKind(KindMergeCancelled)) != 1 {
			t.Fatal("withdrawn")
		}
	})
	t.Run("a refused merge asks the owner once", func(t *testing.T) {
		f, _ := inReview(t)
		if err := f.svc.MergeFailed("w1", "", errors.New("base branch policy")); err != nil {
			t.Fatal(err)
		}
		if err := f.svc.MergeFailed("w1", "", errors.New("again")); err != nil {
			t.Fatal(err)
		}
		if _, ok := f.svc.PendingMerge("w1"); ok || len(f.entriesOfKind(KindMergeFailed)) != 1 || len(f.ownerItemsOfKind("merge_failed")) != 1 {
			t.Fatal("withdrawn and asked once")
		}
	})
	t.Run("a refusal without a reason", func(t *testing.T) {
		f, _ := inReview(t)
		if err := f.svc.MergeFailed("w1", "", nil); err != nil {
			t.Fatal(err)
		}
		if es := f.entriesOfKind(KindMergeFailed); len(es) != 1 || !strings.Contains(es[0].Body, "GitHub gave no reason") {
			t.Fatalf("%+v", es)
		}
	})
	t.Run("merged settles it", func(t *testing.T) {
		f, s := inReview(t)
		s.State = PRStateMerged
		f.observe(t, s)
		if _, ok := f.svc.PendingMerge("w1"); ok {
			t.Fatal("settled")
		}
	})
}

func TestReadyForReview(t *testing.T) {
	f := openPR(t)
	if err := f.svc.CheckReady("w1", ""); err != nil {
		t.Fatalf("pr_open: %v", err)
	}
	f.observe(t, snap("sha1", CIPassing))
	if err := f.svc.CheckReady("w1", ""); err != nil {
		t.Fatalf("draft_ready: %v", err)
	}
	if err := f.svc.RecordReady("w1", ""); err != nil {
		t.Fatal(err)
	}
	if es := f.entriesOfKind(KindPRReady); len(es) != 1 || es[0].Data["from_phase"] != PhaseDraftReady || es[0].Data["number"] != 1.0 {
		t.Fatalf("%+v", es)
	}
	s := snap("sha1", CIPassing)
	s.Draft = false
	f.observe(t, s)
	if err := f.svc.CheckReady("w1", ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("in_review: %v", err)
	}
	if err := f.svc.RecordReady("w1", ""); !errors.Is(err, ErrConflict) || len(f.entriesOfKind(KindPRReady)) != 1 {
		t.Fatalf("RecordReady checks the phase again: %v", err)
	}
	if _, err := f.svc.Finish("w1", false); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.RecordReady("w1", ""); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
	g := newOrch(t)
	g.startedWork(t)
	if err := g.svc.CheckReady("w1", ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("implementing: %v", err)
	}
}

func TestMendRunRecords(t *testing.T) {
	f := openPR(t)
	if err := f.svc.MendStarted("w1", MendRun{}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("no session: %v", err)
	}
	if err := f.svc.MendStarted("w1", MendRun{Session: "x", Fix: "everything"}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("bad focus: %v", err)
	}
	if err := f.svc.MendFinished("w1", "nobody"); !errors.Is(err, ErrConflict) {
		t.Fatalf("not a Mend run: %v", err)
	}
	run := MendRun{Session: "mend1", Fix: MendFixCI, Model: "sonnet", Note: "only the lint job", HeadSHA: "sha1"}
	for i := 0; i < 2; i++ {
		if err := f.svc.MendStarted("w1", run); err != nil {
			t.Fatal(err)
		}
	}
	runs := f.svc.MendRuns("w1")
	if len(runs) != 1 || runs[0].Session != "mend1" || runs[0].Fix != MendFixCI || runs[0].Model != "sonnet" || runs[0].Note != "only the lint job" || runs[0].HeadSHA != "sha1" || runs[0].Auto || runs[0].FinishedAt != nil {
		t.Fatalf("%+v", runs)
	}
	f.now = f.now.Add(time.Minute)
	if err := f.svc.MendFinished("w1", "mend1"); err != nil {
		t.Fatal(err)
	}
	if runs := f.svc.MendRuns("w1"); runs[0].FinishedAt == nil || !runs[0].FinishedAt.Equal(f.now) {
		t.Fatalf("%+v", runs)
	}
	f.orch.Reconcile("w1")
	if f.toldManager(t, "fix the failing checks (session mend1)") != 1 || f.toldManager(t, "The Mend run in session mend1 finished") != 1 {
		t.Fatalf("%+v", f.agents.sendsTo("m1"))
	}
	if err := f.svc.MendStarted("w1", MendRun{Session: "mend2"}); err != nil || f.svc.MendRuns("w1")[1].Fix != MendFixBoth {
		t.Fatalf("the focus defaults to both: %v", err)
	}
	g := newOrch(t)
	g.startedWork(t)
	if err := g.svc.MendStarted("w1", MendRun{Session: "m"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("no pull request yet: %v", err)
	}
}

// (e) Cancelling a work item with an open pull request closes its master too.
func TestCancelInPROpenClosesTheMaster(t *testing.T) {
	f := openPR(t)
	if _, err := f.svc.Finish("w1", true); err != nil {
		t.Fatal(err)
	}
	f.orch.Reconcile("w1")
	w, _ := f.st.GetWork("w1")
	if w.Phase != PhaseCancelled || !w.Closed || !f.wasClosed("m1") {
		t.Fatalf("%+v closed %v", w, f.agents.closed)
	}
}

// The orchestrator's sweep closes the master of an item that closed between two reconciles.
func TestSyncClosesTheMasterOfAWorkItemThatClosed(t *testing.T) {
	f := openPR(t)
	quit := make(chan struct{})
	done := make(chan struct{})
	go func() { f.orch.Run(quit); close(done) }()
	t.Cleanup(func() { close(quit); <-done; f.orch.Wait() })
	deadline := time.Now().Add(15 * time.Second)
	// Run takes a tick only after its first sweep, so the item has its goroutine before it closes.
	select {
	case f.tick <- f.now:
	case <-time.After(15 * time.Second):
		t.Fatal("the orchestrator never took a tick")
	}
	if _, err := f.svc.Finish("w1", false); err != nil {
		t.Fatal(err)
	}
	f.tick <- f.now
	for !f.wasClosed("m1") {
		if time.Now().After(deadline) {
			t.Fatalf("the master was not closed: %v", f.agents.closed)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// (f) Work closed before pull requests were watched (phase done, closed) is left alone.
func TestLegacyClosedDoneWorkIsUntouched(t *testing.T) {
	f := newOrch(t)
	if _, err := f.st.UpdateWork("w1", func(w *store.Work) error { w.Phase = PhaseDone; w.Closed = true; return nil }); err != nil {
		t.Fatal(err)
	}
	f.agents.set("m1", SessionInfo{Exists: true, Closed: true})
	n := f.entryCount(t)
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	w, _ := f.st.GetWork("w1")
	if w.Phase != PhaseDone || !w.Closed || f.entryCount(t) != n || len(f.agents.prReqs) != 0 || len(f.agents.closed) != 0 {
		t.Fatalf("%+v entries %d -> %d reqs %v closed %v", w, n, f.entryCount(t), f.agents.prReqs, f.agents.closed)
	}
}

// (g) After done the work's own pull request is watched: the worker-PR path does nothing.
func TestPRMergedAfterDoneDoesNothing(t *testing.T) {
	f := openPR(t)
	w, _ := f.st.GetWork("w1")
	n := f.entryCount(t)
	if err := f.svc.PRMerged("w1", w.WorkerSession, []int{1}); err != nil {
		t.Fatal(err)
	}
	if f.entryCount(t) != n || f.phase(t) != PhasePROpen {
		t.Fatalf("entries %d -> %d phase %s", n, f.entryCount(t), f.phase(t))
	}
}

// A Mend run that the daemon failed to start, or to record, is asked for again on the next snapshot,
// until a run for the commit is recorded.
func TestAutoMendIsAskedAgainUntilARunIsRecorded(t *testing.T) {
	t.Run("the daemon failed after ObservePR", func(t *testing.T) {
		f := openPR(t)
		for i := 0; i < 2; i++ {
			if obs := f.observe(t, snap("sha1", CIFailing)); !obs.AutoMend {
				t.Fatalf("snapshot %d: %+v", i, obs)
			}
		}
		if err := f.svc.MendStarted("w1", MendRun{Session: "mend1", Auto: true, HeadSHA: "sha1"}); err != nil {
			t.Fatal(err)
		}
		if obs := f.observe(t, snap("sha1", CIFailing)); obs.AutoMend {
			t.Fatal("a run for the commit is recorded")
		}
	})
	t.Run("ObservePR stopped right after writing ci_failed", func(t *testing.T) {
		f := openPR(t)
		w, _ := f.st.GetWork("w1")
		if err := f.svc.noteCI(w, snap("sha1", CIFailing)); err != nil { // what a crash mid-ObservePR leaves
			t.Fatal(err)
		}
		if obs := f.observe(t, snap("sha1", CIFailing)); !obs.AutoMend {
			t.Fatal("the failure recorded earlier still asks for a run")
		}
		if n := len(f.entriesOfKind(KindCIFailed)); n != 1 {
			t.Fatalf("%d ci_failed entries", n)
		}
	})
}

// A re-run can flip CI on one commit either way; each flip is recorded, a repeat is not.
func TestCIFlipsOnOneCommitAreRecorded(t *testing.T) {
	f := openPR(t)
	for _, ci := range []string{CIPassing, CIPassing, CIFailing, CIFailing, CIPassing, CIFailing} {
		f.observe(t, snap("sha1", ci))
	}
	failed, passed := f.entriesOfKind(KindCIFailed), f.entriesOfKind(KindCIPassed)
	if len(failed) != 2 || len(passed) != 2 {
		t.Fatalf("failed %d passed %d", len(failed), len(passed))
	}
	if obs := f.observe(t, snap("sha1", CIFailing)); !obs.AutoMend {
		t.Fatal("a failure after a pass on the same commit asks for a run")
	}
	if obs := f.observe(t, snap("sha1", CIPassing)); obs.AutoMend || len(f.entriesOfKind(KindCIPassed)) != 3 {
		t.Fatalf("green again: %+v", obs)
	}
}

// A run nobody recorded as finished holds back automatic runs until MendFinished.
func TestAnUnfinishedMendRunBlocksAutoMendUntilFinished(t *testing.T) {
	f := openPR(t)
	if err := f.svc.MendStarted("w1", MendRun{Session: "m0", Fix: MendFixComments, HeadSHA: "sha0"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if obs := f.observe(t, snap("sha1", CIFailing)); obs.AutoMend {
			t.Fatalf("snapshot %d: an open run blocks", i)
		}
	}
	if err := f.svc.MendFinished("w1", "m0"); err != nil {
		t.Fatal(err)
	}
	if obs := f.observe(t, snap("sha1", CIFailing)); !obs.AutoMend {
		t.Fatal("finished: the failing commit gets its run")
	}
}
