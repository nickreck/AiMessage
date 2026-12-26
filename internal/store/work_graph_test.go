//go:build integration

package store

import (
	"testing"
)

func TestGraphAndPiecesRoundTripAndReplace(t *testing.T) {
	st := openTest(t)
	g := WorkGraph{WorkID: "w1", Version: 2, GraphJSON: `{"pieces":[]}`, PlanGrade: 3}
	pieces := []WorkPiece{
		{ID: "b", Kind: "backend", Grade: 2, Tier: 2, Model: "haiku", Effort: "medium", EstLowMicros: 10, EstHighMicros: 40, Status: PieceStatusPlanned},
		{ID: "a", Kind: "ui", Grade: 4, Tier: 4, Status: PieceStatusBlocked, BlockedReason: "nothing fits", Overridden: true},
	}
	if err := st.SaveGraph(g, pieces); err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.GetGraph("w1", 2)
	if err != nil || !ok || got.PlanGrade != 3 || got.GraphJSON != g.GraphJSON {
		t.Fatalf("%+v %v %v", got, ok, err)
	}
	if _, ok, _ := st.GetGraph("w1", 1); ok {
		t.Fatal("no graph for version 1")
	}
	list, _ := st.Pieces("w1", 2)
	if len(list) != 2 || list[0].ID != "b" || list[1].ID != "a" || list[1].BlockedReason != "nothing fits" || !list[1].Overridden {
		t.Fatalf("pieces keep graph order: %+v", list)
	}
	// Saving the version again replaces its pieces and keeps created_at.
	if err := st.SaveGraph(WorkGraph{WorkID: "w1", Version: 2, GraphJSON: `{"pieces":[1]}`, PlanGrade: 5}, pieces[:1]); err != nil {
		t.Fatal(err)
	}
	again, _, _ := st.GetGraph("w1", 2)
	if again.PlanGrade != 5 || !again.CreatedAt.Equal(got.CreatedAt) {
		t.Fatalf("%+v vs %+v", again, got)
	}
	if list, _ = st.Pieces("w1", 2); len(list) != 1 {
		t.Fatalf("%+v", list)
	}
	// LatestGraph honours the version ceiling.
	if err := st.SaveGraph(WorkGraph{WorkID: "w1", Version: 4, GraphJSON: "{}", PlanGrade: 1}, nil); err != nil {
		t.Fatal(err)
	}
	if l, _, _ := st.LatestGraph("w1", 0); l.Version != 4 {
		t.Fatalf("latest: %d", l.Version)
	}
	if l, _, _ := st.LatestGraph("w1", 3); l.Version != 2 {
		t.Fatalf("latest at most 3: %d", l.Version)
	}
	if _, ok, _ := st.LatestGraph("other", 0); ok {
		t.Fatal("another work item has no graph")
	}
}

func TestPieceOverridesNewestVersionWinsAndUpdate(t *testing.T) {
	st := openTest(t)
	for v, model := range map[int]string{1: "haiku", 2: "opus"} {
		if err := st.SaveGraph(WorkGraph{WorkID: "w", Version: v, GraphJSON: "{}"}, []WorkPiece{{ID: "a", Model: model, Overridden: true, Status: PieceStatusPlanned}, {ID: "b", Status: PieceStatusPlanned}}); err != nil {
			t.Fatal(err)
		}
	}
	o, err := st.PieceOverrides("w")
	if err != nil || len(o) != 1 || o["a"].Model != "opus" {
		t.Fatalf("%+v %v", o, err)
	}
	p, ok, _ := st.GetPiece("w", 2, "b")
	if !ok {
		t.Fatal("no piece")
	}
	p.Model, p.Overridden = "sonnet", true
	if err := st.UpdatePiece(p); err != nil {
		t.Fatal(err)
	}
	if o, _ = st.PieceOverrides("w"); len(o) != 2 || o["b"].Model != "sonnet" {
		t.Fatalf("%+v", o)
	}
	p.ID = "zzz"
	if err := st.UpdatePiece(p); err == nil {
		t.Fatal("updating a missing piece must fail")
	}
}

func TestMergeEntryDataKeepsOtherKeysAndDeleteWorkRemovesGraphs(t *testing.T) {
	st := openTest(t)
	if err := st.SaveWork(Work{ID: "w", Title: "t", Phase: "planning"}); err != nil {
		t.Fatal(err)
	}
	e, _, err := st.AppendEntry(WorkEntry{WorkID: "w", Kind: "approval_request", Data: map[string]any{"kind": "handoff", "version": 1}})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.MergeEntryData(e.ID, map[string]any{"plan_grade": 3, "version": 2}); err != nil {
		t.Fatal(err)
	}
	got, _ := st.GetEntry(e.ID)
	if got.Data["kind"] != "handoff" || got.Data["plan_grade"] != float64(3) || got.Data["version"] != float64(2) {
		t.Fatalf("%v", got.Data)
	}
	if err := st.SaveGraph(WorkGraph{WorkID: "w", Version: 1, GraphJSON: "{}"}, []WorkPiece{{ID: "a", Status: PieceStatusPlanned}}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteWork("w"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.GetGraph("w", 1); ok {
		t.Fatal("deleting the work must delete its graph")
	}
	if list, _ := st.Pieces("w", 1); len(list) != 0 {
		t.Fatalf("pieces left behind: %+v", list)
	}
}

// FirstPieces gives each piece as the first graph version that had it stored it, so a later
// regrade does not show, and a piece added by a revised plan is as that plan graded it.
func TestFirstPiecesAreAsTheFirstPlanGradedThem(t *testing.T) {
	st := openTest(t)
	save := func(version int, pieces ...WorkPiece) {
		t.Helper()
		if err := st.SaveGraph(WorkGraph{WorkID: "w1", Version: version, GraphJSON: "{}"}, pieces); err != nil {
			t.Fatal(err)
		}
	}
	save(1, WorkPiece{ID: "a", Grade: 2, Tier: 2})
	save(2, WorkPiece{ID: "a", Grade: 4, Tier: 4}, WorkPiece{ID: "b", Grade: 3, Tier: 3})
	save(3, WorkPiece{ID: "a", Grade: 5, Tier: 5}, WorkPiece{ID: "b", Grade: 1, Tier: 1})
	other := WorkGraph{WorkID: "w2", Version: 1, GraphJSON: "{}"}
	if err := st.SaveGraph(other, []WorkPiece{{ID: "a", Grade: 1}}); err != nil {
		t.Fatal(err)
	}
	got, err := st.FirstPieces("w1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["a"].Grade != 2 || got["a"].Version != 1 || got["b"].Grade != 3 || got["b"].Version != 2 {
		t.Fatalf("got %+v, want a as graded in version 1 (2) and b as in version 2 (3)", got)
	}
	if none, err := st.FirstPieces("none"); err != nil || len(none) != 0 {
		t.Fatalf("a work item without pieces: %v %v", none, err)
	}
}
