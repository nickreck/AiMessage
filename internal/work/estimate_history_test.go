//go:build integration

package work

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/nickreck/guild/cloudapi/forecast"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

var historyBase = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)

// pastPiece is a piece of an earlier work item: its grade, when its builder started and when it
// was merged (zero for a piece that was never merged).
type pastPiece struct {
	id      string
	grade   int
	started time.Time
	merged  time.Time
}

// addPast stores a work item with a graph of the given pieces and the ledger entries of their
// lifecycle, as the daemon wrote them.
func (f *svcFixture) addPast(t *testing.T, workID string, closed bool, pieces ...pastPiece) {
	t.Helper()
	f.addWork(t, workID, nil)
	if closed {
		if _, err := f.st.UpdateWork(workID, func(w *store.Work) error { w.Closed = true; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	var g factory.Graph
	var rows []store.WorkPiece
	for _, p := range pieces {
		g.Pieces = append(g.Pieces, factory.Piece{ID: p.id, Title: p.id, Kind: factory.KindBackend})
		rows = append(rows, store.WorkPiece{ID: p.id, Kind: "backend", Grade: p.grade, Status: store.PieceStatusMerged})
	}
	raw, _ := json.Marshal(g)
	if err := f.st.SaveGraph(store.WorkGraph{WorkID: workID, Version: 1, GraphJSON: string(raw)}, rows); err != nil {
		t.Fatal(err)
	}
	for _, p := range pieces {
		if !p.started.IsZero() {
			f.entry(t, workID, KindPieceStarted, p.id, p.started, "s-"+p.id)
		}
		if !p.merged.IsZero() {
			f.entry(t, workID, KindPieceMerged, p.id, p.merged, "")
		}
	}
}

func (f *svcFixture) entry(t *testing.T, workID, kind, piece string, at time.Time, session string) {
	t.Helper()
	data := map[string]any{"piece": piece}
	if session != "" {
		data["session"] = session
	}
	idem := fmt.Sprintf("%s:%s:%s:%s", workID, kind, piece, at.Format(time.RFC3339))
	if _, _, err := f.st.AppendEntry(store.WorkEntry{WorkID: workID, At: at, Kind: kind, FromRole: RoleSystem, ToRole: RoleOwner, Data: data, IdemKey: idem}); err != nil {
		t.Fatal(err)
	}
}

// The reply of submit_plan_graph, the graph view, the plan_graded entry and the approval request
// all carry the same time estimate, from the grades of the stored graph.
func TestTheTimeEstimateReachesTheReplyTheViewTheLedgerAndTheApproval(t *testing.T) {
	f := newSvc(t, 5)
	f.Routing = func(store.Work) RoutingEnv { return newTestEnv(factory.Budget{}) }
	f.call(t, "update_plan", map[string]any{"body": "Plan.", "change_note": "first", "change_class": "plan_revision"}, "")
	// Two pieces in a chain: b waits for a.
	reply := f.call(t, "submit_plan_graph", multiGraphArgs(pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, []string{"a"}}), "")
	gv, err := f.Graph("w1")
	if err != nil || gv == nil || len(gv.Pieces) != 2 {
		t.Fatalf("%v %+v", err, gv)
	}
	p50, p85 := gv.EstP50Sec, gv.EstP85Sec
	if p50 <= 0 || p85 <= p50 || gv.EstTimeBasis != "defaults" {
		t.Fatalf("view: %d %d %q, want a positive range from the defaults", p50, p85, gv.EstTimeBasis)
	}
	check := func(where string, get func(string) any) {
		t.Helper()
		if fmt.Sprint(get("estimate_p50_sec")) != fmt.Sprint(p50) || fmt.Sprint(get("estimate_p85_sec")) != fmt.Sprint(p85) || get("estimate_time_basis") != "defaults" {
			t.Errorf("%s: p50 %v, p85 %v, basis %v; want %d, %d, defaults", where, get("estimate_p50_sec"), get("estimate_p85_sec"), get("estimate_time_basis"), p50, p85)
		}
	}
	check("the submit_plan_graph reply", func(k string) any { return reply[k] })

	graded, _ := f.st.EntriesOfKind("w1", KindPlanGraded)
	if len(graded) != 1 {
		t.Fatalf("plan_graded: %d", len(graded))
	}
	check("plan_graded", func(k string) any { return graded[0].Data[k] })

	f.call(t, "submit_plan", nil, "")
	req := requested(t, f)
	if req == nil {
		t.Fatal("no approval request")
	}
	check("the approval request", func(k string) any { return req.Data[k] })
}

// With a model from the Guild cloud the estimate comes from it and says it was fitted on history;
// nothing is fitted on this Mac.
func TestTheTimeEstimateUsesTheCloudsModel(t *testing.T) {
	estimate := func(cloud func() (forecast.Models, bool)) map[string]any {
		f := newSvc(t, 5)
		f.Forecast = cloud
		f.Routing = func(store.Work) RoutingEnv { return newTestEnv(factory.Budget{}) }
		f.call(t, "update_plan", map[string]any{"body": "Plan.", "change_note": "first", "change_class": "plan_revision"}, "")
		return f.call(t, "submit_plan_graph", multiGraphArgs(pieceSpec{"a", 1, nil}), "")
	}
	slower := forecast.DefaultModels()
	slower.Duration.Coef = append([]float64(nil), slower.Duration.Coef...)
	slower.Duration.Coef[0]++ // every piece takes e times as long
	slower.Duration.Basis = forecast.BasisHistory
	defaults := estimate(nil)
	cloud := estimate(func() (forecast.Models, bool) { return slower, true })
	d, _ := defaults["estimate_p50_sec"].(int64)
	c, _ := cloud["estimate_p50_sec"].(int64)
	if defaults["estimate_time_basis"] != "defaults" || cloud["estimate_time_basis"] != "history" || float64(c) < 2.5*float64(d) {
		t.Fatalf("defaults %v, cloud %v", defaults, cloud)
	}
}

// work_max_builders limits how many pieces overlap in the estimate.
func TestTheTimeEstimateUsesWorkMaxBuilders(t *testing.T) {
	f := newSvc(t, 5)
	f.Routing = func(store.Work) RoutingEnv { return newTestEnv(factory.Budget{}) }
	cfg, err := f.st.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.WorkMaxBuilders = 1
	if err := f.st.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	f.call(t, "update_plan", map[string]any{"body": "Plan.", "change_note": "first", "change_class": "plan_revision"}, "")
	// Three independent pieces of the same grade: one builder does them one after another.
	reply := f.call(t, "submit_plan_graph", multiGraphArgs(pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, nil}, pieceSpec{"c", 1, nil}), "")
	cfg.WorkMaxBuilders = 3
	if err := f.st.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	gv, _ := f.Graph("w1") // three builders do the three pieces at once
	if want := 3 * gv.EstP50Sec; gv.EstP50Sec <= 0 || reply["estimate_p50_sec"] != want {
		t.Fatalf("p50 %v, want %d (three pieces of %d s one after another)", reply["estimate_p50_sec"], want, gv.EstP50Sec)
	}
}

// Once every piece is finished there is nothing left to estimate, and the ledger is not read.
func TestAFinishedGraphHasNoTimeEstimate(t *testing.T) {
	f := newSvc(t, 5)
	f.addPast(t, "w1done", false, pastPiece{id: "a", grade: 1, started: historyBase, merged: historyBase.Add(time.Hour)})
	gv, err := f.Graph("w1done")
	if err != nil || gv == nil {
		t.Fatalf("%v %v", gv, err)
	}
	if gv.EstP50Sec != 0 || gv.EstP85Sec != 0 || gv.EstTimeBasis != "" {
		t.Fatalf("%+v", gv)
	}
}

// A graph that is partly built estimates only what is left: merged and skipped pieces take no time
// and the pieces that waited for them can start at once.
func TestTheTimeEstimateOfAPartBuiltGraphCountsOnlyWhatIsLeft(t *testing.T) {
	f := newSvc(t, 5)
	g := factory.Graph{Pieces: []factory.Piece{
		{ID: "a", Title: "A", Kind: factory.KindBackend},
		{ID: "b", Title: "B", Kind: factory.KindBackend, DependsOn: []string{"a"}},
		{ID: "c", Title: "C", Kind: factory.KindBackend, DependsOn: []string{"b"}},
	}}
	raw, _ := json.Marshal(g)
	rows := []store.WorkPiece{
		{ID: "a", Kind: "backend", Grade: 1, Status: store.PieceStatusMerged},
		{ID: "b", Kind: "backend", Grade: 2, Status: store.PieceStatusBuilding},
		{ID: "c", Kind: "backend", Grade: 3, Status: store.PieceStatusPlanned},
	}
	if err := f.st.SaveGraph(store.WorkGraph{WorkID: "w1", Version: 1, GraphJSON: string(raw)}, rows); err != nil {
		t.Fatal(err)
	}
	gv, err := f.Graph("w1")
	if err != nil || gv == nil {
		t.Fatalf("%v %v", gv, err)
	}
	// Piece a is merged: b (in progress and counted in full) and c are left, one after the other.
	p50, p85 := forecast.PieceTimes(forecast.DefaultModels().Duration, []forecast.Traits{traitsOf(g.Pieces[1], rows[1]), traitsOf(g.Pieces[2], rows[2])})
	if gv.EstP50Sec != int64((p50[0]+p50[1])/time.Second) || gv.EstP85Sec != int64((p85[0]+p85[1])/time.Second) || gv.EstTimeBasis != "defaults" {
		t.Fatalf("%d %d %q, want %v %v", gv.EstP50Sec, gv.EstP85Sec, gv.EstTimeBasis, p50, p85)
	}
}

// planned stores a plan with a one-piece graph for the work item.
func (f *svcFixture) planned(t *testing.T) {
	t.Helper()
	f.Routing = func(store.Work) RoutingEnv { return newTestEnv(factory.Budget{}) }
	f.call(t, "update_plan", map[string]any{"body": "Plan.", "change_note": "first", "change_class": "plan_revision"}, "")
	f.call(t, "submit_plan_graph", multiGraphArgs(pieceSpec{"a", 1, nil}), "")
}

func (f *svcFixture) basis(t *testing.T) string {
	t.Helper()
	gv, err := f.Graph("w1")
	if err != nil || gv == nil {
		t.Fatalf("%v %v", gv, err)
	}
	return gv.EstTimeBasis
}
