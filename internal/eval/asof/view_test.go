package asof_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/eval/asof"
	"github.com/nickreck/guild/internal/eval/asof/asoftest"
	"github.com/nickreck/guild/internal/store"
)

var at = asoftest.T

func load(t *testing.T, e *asoftest.Env) *asof.Source {
	t.Helper()
	src, err := asof.Load(e.Store)
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func find(entries []store.WorkEntry, id int64) (store.WorkEntry, bool) {
	for _, e := range entries {
		if e.ID == id {
			return e, true
		}
	}
	return store.WorkEntry{}, false
}

func TestAViewClearsTimesStampedAfterIt(t *testing.T) {
	e := asoftest.New(t)
	e.Work("w1", at(11, 2, 9, 0))
	q := e.Question("w1", at(11, 2, 10, 0))
	e.Answer("w1", q, at(11, 2, 12, 0))
	src := load(t, e)

	before, _ := find(src.At(at(11, 2, 11, 0)).Entries("w1"), q.ID)
	if before.ResolvedAt != nil {
		t.Errorf("at 11:00 the question answered at 12:00 shows resolved at %v", before.ResolvedAt)
	}
	after, _ := find(src.At(at(11, 2, 12, 0)).Entries("w1"), q.ID)
	if after.ResolvedAt == nil || !after.ResolvedAt.Equal(at(11, 2, 12, 0)) {
		t.Errorf("at 12:00 the question shows resolved at %v, want 12:00", after.ResolvedAt)
	}
	if _, ok := find(src.At(at(11, 2, 9, 30)).Entries("w1"), q.ID); ok {
		t.Error("an entry written at 10:00 is in the view at 09:30")
	}
}

func TestAViewLeavesOutDataMergedLater(t *testing.T) {
	e := asoftest.New(t)
	e.Work("w1", at(11, 2, 9, 0))
	req := e.AskApproval("w1", at(11, 2, 10, 0), 1)
	rr := e.Entry("w1", asof.KindReviewRequested, at(11, 2, 11, 0), map[string]any{"piece": "p1", "round": 1})
	if err := e.Store.MergeEntryData(rr.ID, map[string]any{"sha": "abc"}); err != nil {
		t.Fatal(err)
	}
	src := load(t, e)
	v := src.At(at(11, 3, 0, 0))
	got, _ := find(v.Entries("w1"), req.ID)
	want := map[string]any{"kind": "handoff", "version": 1.0}
	if !reflect.DeepEqual(got.Data, want) {
		t.Errorf("approval request data = %v, want %v (the estimate merged later left out)", got.Data, want)
	}
	if r, _ := find(v.Entries("w1"), rr.ID); r.Data["sha"] != nil || r.Data["piece"] != "p1" {
		t.Errorf("review request data = %v, want the sha left out and the rest kept", r.Data)
	}
	// Leaving keys out of one view must not change the source.
	got.Data["kind"] = "changed"
	if again, _ := find(v.Entries("w1"), req.ID); again.Data["kind"] != "handoff" {
		t.Error("changing a view's entry data changed the source")
	}
}

func TestAViewKnowsARequestOnlyFromItsCreation(t *testing.T) {
	e := asoftest.New(t)
	e.Work("w1", at(11, 2, 9, 0))
	e.Phase("w1", "planning", at(11, 2, 9, 0))
	src := load(t, e)
	v := src.At(at(11, 2, 8, 59))
	if _, ok := v.Request("w1"); ok {
		t.Error("the request is known before it was created")
	}
	if v.State("w1") != "" || len(v.Entries("w1")) != 0 || v.Milestones("w1") != (asof.Milestones{}) {
		t.Error("a request not created yet has a state, entries or milestones")
	}
	r, ok := src.At(at(11, 2, 9, 0)).Request("w1")
	if !ok || r.ID != "w1" || r.Repo != "api" || r.Shape != "commission" || r.Autonomy != 3 || !r.CreatedAt.Equal(at(11, 2, 9, 0)) {
		t.Errorf("Request = %+v, %v", r, ok)
	}
	if got := src.RequestIDs(); !reflect.DeepEqual(got, []string{"w1"}) {
		t.Errorf("RequestIDs = %v", got)
	}
}

func TestPiecesComeFromTheLatestPlanVersionRoutedByThen(t *testing.T) {
	e := asoftest.New(t)
	e.Work("w1", at(11, 2, 9, 0))
	e.Plan("w1", at(11, 2, 10, 0), 1, 2,
		asoftest.Piece{ID: "a", Kind: "backend", Grade: 2, Model: "sonnet", Low: 600_000, High: 2_000_000},
		asoftest.Piece{ID: "b", Kind: "docs", Grade: 1, Model: "haiku", Low: 60_000, High: 200_000})
	e.StartPiece("w1", "a", "b-a", at(11, 2, 11, 0), 600_000, 2_000_000, 1_000_000)
	e.Plan("w1", at(11, 2, 12, 0), 2, 3,
		asoftest.Piece{ID: "a", Kind: "backend", Grade: 3, Model: "opus", Low: 600_000, High: 2_000_000},
		asoftest.Piece{ID: "c", Kind: "docs", Grade: 1, Model: "haiku", Low: 60_000, High: 200_000},
		asoftest.Piece{ID: "d", Kind: "docs", Grade: 1, Model: "haiku", Low: 60_000, High: 200_000})
	e.MergePiece("w1", "a", at(11, 2, 13, 0))
	e.Entry("w1", asof.KindPieceFailed, at(11, 2, 13, 0), map[string]any{"piece": "c"})
	// Rewriting the stored rows must not matter: pieces come from the ledger.
	if err := e.Store.SaveGraph(store.WorkGraph{WorkID: "w1", Version: 2, GraphJSON: "{}"}, nil); err != nil {
		t.Fatal(err)
	}
	src := load(t, e)

	v1 := src.At(at(11, 2, 11, 30)).Pieces("w1")
	want1 := []asof.Piece{{ID: "a", Kind: "backend", Version: 1, Grade: 2, Model: "sonnet", Started: true},
		{ID: "b", Kind: "docs", Version: 1, Grade: 1, Model: "haiku"}}
	if !reflect.DeepEqual(v1, want1) {
		t.Errorf("pieces at 11:30:\n got %+v\nwant %+v", v1, want1)
	}
	v2 := src.At(at(11, 2, 13, 0)).Pieces("w1")
	want2 := []asof.Piece{{ID: "a", Kind: "backend", Version: 2, Grade: 3, Model: "opus", Started: true, Merged: true},
		{ID: "c", Kind: "docs", Version: 2, Grade: 1, Model: "haiku", Failed: true},
		{ID: "d", Kind: "docs", Version: 2, Grade: 1, Model: "haiku"}}
	if !reflect.DeepEqual(v2, want2) {
		t.Errorf("pieces at 13:00:\n got %+v\nwant %+v", v2, want2)
	}
	if g := src.At(at(11, 2, 11, 0)).PlanGrade("w1"); g != 2 {
		t.Errorf("plan grade at 11:00 = %d, want 2", g)
	}
	if g := src.At(at(11, 2, 12, 0)).PlanGrade("w1"); g != 3 {
		t.Errorf("plan grade at 12:00 = %d, want 3", g)
	}
	if g := src.At(at(11, 2, 9, 30)).PlanGrade("w1"); g != 0 {
		t.Errorf("plan grade before grading = %d, want 0", g)
	}
	// backend plus docs is a feature; two docs pieces of three is maintenance.
	if ty := src.At(at(11, 2, 11, 0)).GuessedType("w1"); ty != store.WorkTypeFeature {
		t.Errorf("guessed type at 11:00 = %q", ty)
	}
	if ty := src.At(at(11, 2, 12, 0)).GuessedType("w1"); ty != store.WorkTypeMaintenance {
		t.Errorf("guessed type at 12:00 = %q", ty)
	}
}

func TestStateComesFromTheLedgerOnly(t *testing.T) {
	e := asoftest.New(t)
	e.Work("open", at(11, 2, 9, 0))
	e.Phase("open", "planning", at(11, 2, 9, 0))
	e.Work("pr", at(11, 2, 9, 0))
	e.Deliver("pr", at(11, 2, 12, 0), "fix")
	e.Work("doneonly", at(11, 2, 9, 0))
	e.Phase("doneonly", "done", at(11, 2, 13, 0))
	e.Work("cancelled", at(11, 2, 9, 0))
	e.Deliver("cancelled", at(11, 2, 10, 0), "")
	e.Cancel("cancelled", at(11, 2, 11, 0))
	e.Work("bare", at(11, 2, 9, 0))
	// The mutable phase says done; the ledger says nothing yet.
	if _, err := e.Store.UpdateWork("open", func(w *store.Work) error { w.Phase = "done"; return nil }); err != nil {
		t.Fatal(err)
	}
	src := load(t, e)
	v := src.At(at(11, 3, 0, 0))
	for id, want := range map[string]string{"open": asof.StateOpen, "pr": asof.StateDelivered, "doneonly": asof.StateDelivered,
		"cancelled": asof.StateCancelled, "bare": asof.StateOpen} {
		if got := v.State(id); got != want {
			t.Errorf("%s: state %q, want %q", id, got, want)
		}
	}
	if got := src.At(at(11, 2, 11, 0)).State("pr"); got != asof.StateOpen {
		t.Errorf("pr before delivery: %q", got)
	}
	o := src.Outcomes(at(11, 3, 0, 0))
	for id, want := range map[string]string{"bare": asof.StateNoLedger, "doneonly": asof.StateDelivered, "missing": ""} {
		if got, _ := o.State(id); got != want {
			t.Errorf("outcome state of %s = %q, want %q", id, got, want)
		}
	}
	if _, when := o.State("doneonly"); !when.Equal(at(11, 2, 13, 0)) {
		t.Errorf("delivered without a pull request at %v, want the done phase", when)
	}
}

func TestHistoryHoldsOnlyRequestsDeliveredByThenAndNeverACancelledOne(t *testing.T) {
	e := asoftest.New(t)
	e.Work("a", at(11, 2, 9, 0))
	e.Deliver("a", at(11, 2, 14, 0), "fix")
	e.Work("b", at(11, 2, 8, 0))
	e.Deliver("b", at(11, 2, 12, 0), "feature")
	e.Work("c", at(11, 2, 9, 0))
	e.Cancel("c", at(11, 2, 10, 0))
	e.Work("d", at(11, 2, 9, 0))
	e.Deliver("d", at(11, 2, 18, 0), "fix")
	src := load(t, e)
	ids := func(t time.Time) []string {
		out := []string{}
		for _, h := range src.At(t).History() {
			out = append(out, h.ID)
		}
		return out
	}
	if got := ids(at(11, 2, 14, 0)); !reflect.DeepEqual(got, []string{"b", "a"}) {
		t.Errorf("history at 14:00 = %v, want [b a] (in delivery order)", got)
	}
	if got := ids(at(11, 2, 11, 0)); len(got) != 0 {
		t.Errorf("history at 11:00 = %v, want none", got)
	}
	h := src.At(at(11, 3, 0, 0)).History()
	if len(h) != 3 || h[0].LeadTime() != 4*time.Hour {
		t.Errorf("history = %+v", h)
	}
}

func TestHistoryMilestonesStopAtDelivery(t *testing.T) {
	e := asoftest.New(t)
	e.Work("a", at(11, 2, 9, 0))
	e.Deliver("a", at(11, 2, 12, 0), "fix")
	e.Phase("a", "verifying", at(11, 2, 13, 0))
	src := load(t, e)
	h := src.At(at(11, 3, 0, 0)).History()
	if len(h) != 1 {
		t.Fatalf("history = %+v", h)
	}
	if want := (asof.Milestones{at(11, 2, 9, 0)}); h[0].Milestones != want {
		t.Errorf("milestones = %v, want only planning", h[0].Milestones)
	}
}

func TestLoadReportsAClosedStore(t *testing.T) {
	e := asoftest.New(t)
	e.Store.Close()
	if _, err := asof.Load(e.Store); err == nil {
		t.Error("Load on a closed store: no error")
	}
}
