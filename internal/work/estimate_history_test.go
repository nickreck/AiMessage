package work

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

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

func durations(h []factory.PieceDuration) map[string][]time.Duration {
	out := map[string][]time.Duration{}
	for _, p := range h {
		k := fmt.Sprint(p.Grade)
		out[k] = append(out[k], p.Duration)
	}
	return out
}

func TestPieceHistoryIsTheTimeFromBuilderStartToMergeWithTheFinalGrade(t *testing.T) {
	f := newSvc(t, 5)
	at := func(m int) time.Time { return historyBase.Add(time.Duration(m) * time.Minute) }
	f.addPast(t, "p1", true,
		pastPiece{id: "a", grade: 2, started: at(0), merged: at(30)},
		pastPiece{id: "b", grade: 3, started: at(5), merged: at(65)},
		pastPiece{id: "open", grade: 1, started: at(5)},                       // never merged: not history
		pastPiece{id: "nostart", grade: 1, merged: at(50)},                    // no piece_started: duration unknown
		pastPiece{id: "backwards", grade: 1, started: at(90), merged: at(80)}, // a clock gone backwards
		pastPiece{id: "nograde", grade: 0, started: at(0), merged: at(10)},
	)
	// A piece sent back and started again counts from its first start.
	f.addPast(t, "p2", false, pastPiece{id: "c", grade: 2, started: at(100), merged: at(160)})
	f.entry(t, "p2", KindPieceStarted, "c", at(140), "s-c-2")

	got := durations(f.pieceHistory())
	want := map[string][]time.Duration{"2": {time.Hour, 30 * time.Minute}, "3": {time.Hour}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestPieceHistoryWithoutWorkIsEmpty(t *testing.T) {
	f := newSvc(t, 5)
	if h := f.pieceHistory(); len(h) != 0 {
		t.Fatalf("%v", h)
	}
}

func TestPieceHistoryKeepsTheNewest200MergedPieces(t *testing.T) {
	f := newSvc(t, 5)
	const n = maxDurationHistory + 5
	// Piece i takes i+1 minutes and is merged i hours after the base, so the newest are the longest.
	var old []pastPiece
	for i := 0; i < n; i++ {
		start := historyBase.Add(time.Duration(i) * time.Hour)
		old = append(old, pastPiece{id: fmt.Sprintf("p%03d", i), grade: 2, started: start, merged: start.Add(time.Duration(i+1) * time.Minute)})
	}
	f.addPast(t, "big", true, old...)
	h := f.pieceHistory()
	if len(h) != maxDurationHistory {
		t.Fatalf("%d pieces, want %d", len(h), maxDurationHistory)
	}
	shortest := h[0].Duration
	for _, p := range h {
		shortest = min(shortest, p.Duration)
	}
	if shortest != 6*time.Minute {
		t.Fatalf("the oldest five were kept: shortest %v", shortest)
	}
}

func TestPieceHistoryReadsEveryWorkItemOpenOrClosed(t *testing.T) {
	f := newSvc(t, 5)
	one := func(workID string, minutes int) {
		f.addPast(t, workID, false, pastPiece{id: "x", grade: 1, started: historyBase, merged: historyBase.Add(time.Duration(minutes) * time.Minute)})
	}
	one("p1", 10)
	one("p2", 20)
	h := f.pieceHistory()
	if len(h) != 2 {
		t.Fatalf("%v", h)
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
	d := factory.EstimateDuration(factory.Graph{Pieces: []factory.Piece{{ID: "a"}, {ID: "b", DependsOn: []string{"a"}}}}, []int{gv.Pieces[0].Grade, gv.Pieces[1].Grade}, nil, nil, 3)
	if d.P50 <= 0 || d.P85 <= d.P50 || d.Basis != factory.BasisDefaults {
		t.Fatalf("setup: %+v", d)
	}
	p50, p85 := int64(d.P50/time.Second), int64(d.P85/time.Second)
	if gv.EstP50Sec != p50 || gv.EstP85Sec != p85 || gv.EstTimeBasis != "defaults" {
		t.Fatalf("view: %d %d %q, want %d %d defaults", gv.EstP50Sec, gv.EstP85Sec, gv.EstTimeBasis, p50, p85)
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

// With three or more merged pieces on this Mac the estimate comes from them and says so.
func TestTheTimeEstimateLearnsFromThisMacsHistory(t *testing.T) {
	f := newSvc(t, 5)
	f.Routing = func(store.Work) RoutingEnv { return newTestEnv(factory.Budget{}) }
	f.pastHistory(t, "past") // every past piece took two hours
	f.call(t, "update_plan", map[string]any{"body": "Plan.", "change_note": "first", "change_class": "plan_revision"}, "")
	reply := f.call(t, "submit_plan_graph", multiGraphArgs(pieceSpec{"a", 1, nil}), "")
	if reply["estimate_time_basis"] != "history" || reply["estimate_p50_sec"] != int64(2*time.Hour/time.Second) || reply["estimate_p85_sec"] != int64(2*time.Hour/time.Second) {
		t.Fatalf("%v", reply)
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
	gv, _ := f.Graph("w1")
	one := factory.EstimateDuration(factory.Graph{Pieces: []factory.Piece{{ID: "a"}}}, []int{gv.Pieces[0].Grade}, nil, nil, 1)
	if want := int64(3 * one.P50 / time.Second); reply["estimate_p50_sec"] != want {
		t.Fatalf("p50 %v, want %d (three pieces of %v one after another)", reply["estimate_p50_sec"], want, one.P50)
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
	// Piece a is merged: b (20 min, in progress and counted in full) and c (40 min) are left.
	if gv.EstP50Sec != int64((20+40)*60) || gv.EstP85Sec != int64((45+90)*60) || gv.EstTimeBasis != "defaults" {
		t.Fatalf("%d %d %q", gv.EstP50Sec, gv.EstP85Sec, gv.EstTimeBasis)
	}
}

func TestHistoryCacheReadsTheLedgerOncePerWindow(t *testing.T) {
	var c historyCache
	loads := 0
	load := func() []factory.PieceDuration {
		loads++
		return []factory.PieceDuration{{Grade: loads, Duration: time.Minute}}
	}
	want := func(now time.Time, loadsAfter int) {
		t.Helper()
		got := c.get(now, load)
		if loads != loadsAfter || got[0].Grade != loadsAfter {
			t.Fatalf("at %v: %d loads (want %d), history %v", now, loads, loadsAfter, got)
		}
	}
	want(historyBase, 1)
	want(historyBase, 1)
	want(historyBase.Add(historyTTL-time.Second), 1)
	want(historyBase.Add(historyTTL), 2) // the window is over
	want(historyBase.Add(historyTTL+time.Minute), 2)
	c.invalidate()
	want(historyBase.Add(historyTTL+time.Minute), 3) // a merge invalidates it
	want(historyBase, 4)                             // a clock that went back does not keep it
}

// pastHistory adds three merged pieces of grade 1 that took two hours each: enough to turn the
// estimate from the defaults to history.
func (f *svcFixture) pastHistory(t *testing.T, workID string) {
	t.Helper()
	var past []pastPiece
	for i := 0; i < 3; i++ {
		start := historyBase.Add(time.Duration(i) * 3 * time.Hour)
		past = append(past, pastPiece{id: fmt.Sprintf("h%d", i), grade: 1, started: start, merged: start.Add(2 * time.Hour)})
	}
	f.addPast(t, workID, true, past...)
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

// Viewing a graph over and over reads the ledger once; the history is read again when the window
// is over and when a piece merges.
func TestViewingAGraphReadsTheHistoryOncePerWindowAndAfterAMerge(t *testing.T) {
	f := newSvc(t, 5)
	now := historyBase
	f.Now = func() time.Time { return now }
	f.planned(t)
	if got := f.basis(t); got != "defaults" {
		t.Fatalf("no history yet: %q", got)
	}
	// History written behind the service's back is not seen while the window lasts.
	f.pastHistory(t, "past")
	now = now.Add(historyTTL - time.Second)
	if got := f.basis(t); got != "defaults" {
		t.Fatalf("inside the window the history is not read again: %q", got)
	}
	now = now.Add(time.Second)
	if got := f.basis(t); got != "history" {
		t.Fatalf("after the window it is: %q", got)
	}

	// A merge through the service shows at once.
	g := newSvc(t, 5)
	g.Now = func() time.Time { return now }
	g.planned(t)
	if got := g.basis(t); got != "defaults" {
		t.Fatalf("%q", got)
	}
	g.pastHistory(t, "past")
	if got := g.basis(t); got != "defaults" {
		t.Fatalf("cached: %q", got)
	}
	g.note(g.work(t), store.WorkEntry{Kind: KindPieceMerged, FromRole: RoleSystem, ToRole: RoleOwner, Data: map[string]any{"piece": "zzz"}, IdemKey: "merged:zzz"})
	if got := g.basis(t); got != "history" {
		t.Fatalf("a merge makes the history be read again: %q", got)
	}
}

func TestACachedHistoryEqualsTheOneReadFromTheLedger(t *testing.T) {
	f := newSvc(t, 5)
	f.pastHistory(t, "past")
	f.addPast(t, "other", false, pastPiece{id: "x", grade: 4, started: historyBase, merged: historyBase.Add(90 * time.Minute)})
	fresh := f.pieceHistoryUncached()
	if len(fresh) != 4 {
		t.Fatalf("%v", fresh)
	}
	for i := 0; i < 2; i++ { // the first read fills the cache, the second is served from it
		if got := f.pieceHistory(); fmt.Sprint(got) != fmt.Sprint(fresh) {
			t.Fatalf("read %d: %v, want %v", i, got, fresh)
		}
	}
}
