package eval_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/eval"
	"github.com/nickreck/guild/internal/eval/asof"
	"github.com/nickreck/guild/internal/eval/asof/asoftest"
	"github.com/nickreck/guild/internal/eval/predict"
	"github.com/nickreck/guild/internal/eval/record"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/pricing"
	"github.com/nickreck/guild/internal/store"
)

var at = asoftest.T

// slowHistory is three delivered requests approved at +2h and delivered after two days, so both
// finish predictors have something to say at every step of a request run in a day.
func slowHistory(e *asoftest.Env) {
	for i, lead := range []int{48, 50, 52} {
		id := []string{"ha", "hb", "hc"}[i]
		created := at(11, 2+i, 0, 0)
		e.Work(id, created)
		r := e.AskApproval(id, created.Add(time.Hour), 1)
		e.Approve(id, created.Add(2*time.Hour), r)
		e.Deliver(id, created.Add(time.Duration(lead)*time.Hour), "feature")
	}
}

type step struct {
	at  time.Time
	run func(e *asoftest.Env)
}

// scriptedRequest is a request run through its life on Nov 10.
func scriptedRequest() []step {
	piece := func(id string) asoftest.Piece {
		return asoftest.Piece{ID: id, Kind: "backend", Grade: 3, Model: "sonnet", Effort: "medium", Low: 600_000, High: 2_000_000, Base: 1_000_000}
	}
	var req store.WorkEntry // the approval request, kept for its approval
	return []step{
		{at(11, 10, 0, 0), func(e *asoftest.Env) { e.Work("s", at(11, 10, 0, 0)) }},
		{at(11, 10, 1, 0), func(e *asoftest.Env) {
			e.Plan("s", at(11, 10, 1, 0), 1, 3, piece("p1"), piece("p2"))
			req = e.AskApproval("s", at(11, 10, 1, 0), 1)
		}},
		{at(11, 10, 2, 0), func(e *asoftest.Env) { e.Approve("s", at(11, 10, 2, 0), req) }},
		{at(11, 10, 3, 0), func(e *asoftest.Env) { e.StartPiece("s", "p1", "b1", at(11, 10, 3, 0), 600_000, 2_000_000, 1_000_000) }},
		{at(11, 10, 3, 30), func(e *asoftest.Env) { e.StartPiece("s", "p2", "b2", at(11, 10, 3, 30), 600_000, 2_000_000, 1_000_000) }},
		{at(11, 10, 4, 0), func(e *asoftest.Env) { e.MergePiece("s", "p1", at(11, 10, 4, 0)) }},
		{at(11, 10, 5, 0), func(e *asoftest.Env) { e.Review("s", "p2", "approved", at(11, 10, 5, 0)) }},
		{at(11, 10, 6, 0), func(e *asoftest.Env) { e.MergePiece("s", "p2", at(11, 10, 6, 0)) }},
		{at(11, 10, 7, 0), func(e *asoftest.Env) { e.Deliver("s", at(11, 10, 7, 0), "feature") }},
	}
}

// liveRun runs the scripted request, capturing after each step with the clock at the step.
func liveRun(t *testing.T) (*asoftest.Env, *record.Store) {
	t.Helper()
	e := asoftest.New(t)
	slowHistory(e)
	es := openRecords(t)
	for _, s := range scriptedRequest() {
		s.run(e)
		if _, err := eval.Capture(load(t, e), es, "s", s.at); err != nil {
			t.Fatal(err)
		}
	}
	return e, es
}

func TestCaptureRecordsOneFinishForecastPerPredictorPerEvent(t *testing.T) {
	e, es := liveRun(t)
	got, err := es.List(record.Filter{WorkID: "s", Target: record.TargetRemainingSec})
	if err != nil {
		t.Fatal(err)
	}
	type key struct{ trigger, predictor string }
	count := map[key]int{}
	for _, f := range got {
		count[key{f.Trigger + " " + f.MadeAt.Format("15:04"), f.Predictor}]++
		if f.Provenance != record.ProvenanceRecorded || f.RunID != "" || !f.CapturedAt.Equal(f.MadeAt) {
			t.Errorf("forecast %+v is not a recorded one captured when made", f)
		}
	}
	// The newest triggering event of each step; delivery at 07:00 ends the request.
	triggers := []string{"created 00:00", "approval_request 01:00", "phase 02:00", "piece_started 03:00", "piece_started 03:30",
		"piece_merged 04:00", "review 05:00", "piece_merged 06:00"}
	want := map[key]int{}
	for _, tr := range triggers {
		want[key{tr, "delivery.expected_finish"}] = 1
		want[key{tr, "delivery.remaining"}] = 1
	}
	if !reflect.DeepEqual(count, want) {
		t.Errorf("finish forecasts by trigger:\n got %v\nwant %v", count, want)
	}
	cost, err := es.List(record.Filter{WorkID: "s", Predictor: "factory.estimate"})
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, f := range cost {
		kinds = append(kinds, f.Trigger+":"+f.PieceID)
	}
	if want := []string{"routing:p1", "routing:p2", "plan_graded:", "piece_started:p1", "piece_started:p2"}; !reflect.DeepEqual(kinds, want) {
		t.Errorf("cost forecasts %v, want %v", kinds, want)
	}

	src := load(t, e)
	for _, now := range []time.Time{at(11, 10, 6, 0), at(11, 10, 7, 0), at(11, 10, 8, 0)} {
		if n, err := eval.Capture(src, es, "s", now); err != nil || n != 0 {
			t.Errorf("capturing again at %v added %d (%v), want 0", now.Format("15:04"), n, err)
		}
	}
}

func TestBacktestReplaysWhatCaptureRecorded(t *testing.T) {
	e, es := liveRun(t)
	src := load(t, e)
	now := at(11, 11, 0, 0)
	params := eval.BacktestParams{From: at(11, 10, 0, 0), To: at(11, 11, 0, 0)}
	res, err := eval.Backtest(src, es, params, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Run.ID) != 16 || res.Requests != 1 || res.Inserted != res.Forecasts || res.Forecasts == 0 {
		t.Fatalf("result %+v", res)
	}
	rebuilt, err := es.List(record.Filter{RunID: res.Run.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(rebuilt) != res.Forecasts {
		t.Fatalf("%d forecasts in the run, result says %d", len(rebuilt), res.Forecasts)
	}
	byRef := map[string]record.Forecast{}
	for _, f := range rebuilt {
		if f.Provenance != record.ProvenanceReconstructed || f.WorkID != "s" {
			t.Errorf("forecast %+v is not a reconstructed one of s", f)
		}
		byRef[f.Predictor+" "+f.TriggerRef] = f
	}
	live, err := es.List(record.Filter{WorkID: "s", Target: record.TargetRemainingSec, Provenance: record.ProvenanceRecorded})
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range live {
		r, ok := byRef[l.Predictor+" "+l.TriggerRef]
		if !ok {
			t.Errorf("no reconstructed forecast for %s at %s", l.Predictor, l.TriggerRef)
			continue
		}
		if !r.MadeAt.Equal(l.MadeAt) || !reflect.DeepEqual(r.Quantiles, l.Quantiles) || !reflect.DeepEqual(r.Inputs, l.Inputs) || r.Trigger != l.Trigger {
			t.Errorf("%s at %s:\n reconstructed %+v\n live          %+v", l.Predictor, l.TriggerRef, r, l)
		}
	}

	again, err := eval.Backtest(src, es, params, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if again.Run.ID != res.Run.ID || again.Inserted != 0 || again.Forecasts != res.Forecasts || !again.Run.CreatedAt.Equal(now) {
		t.Errorf("a second backtest over the same data: %+v, first %+v", again, res)
	}
	runs, err := es.Runs()
	if err != nil || len(runs) != 1 {
		t.Errorf("runs %+v, %v; want one", runs, err)
	}

	if recorded, _ := es.List(record.Filter{Provenance: record.ProvenanceRecorded}); containsProvenance(recorded, record.ProvenanceReconstructed) {
		t.Error("the recorded forecasts include reconstructed ones")
	}

	onlyV1 := params
	onlyV1.Predictors = []string{"delivery.expected_finish"}
	other, err := eval.Backtest(src, es, onlyV1, now)
	if err != nil {
		t.Fatal(err)
	}
	if other.Run.ID == res.Run.ID {
		t.Error("other predictors gave the same run id")
	}
	e.Work("later", at(11, 10, 12, 0))
	moreData, err := eval.Backtest(load(t, e), es, params, now)
	if err != nil {
		t.Fatal(err)
	}
	if moreData.Run.ID == res.Run.ID {
		t.Error("different data gave the same run id")
	}
	if moreData.NoLedger != 1 || moreData.Requests != 1 {
		t.Errorf("the request without a ledger: %+v", moreData)
	}
}

func containsProvenance(fs []record.Forecast, provenance string) bool {
	for _, f := range fs {
		if f.Provenance == provenance {
			return true
		}
	}
	return false
}

// flatPrices charges one micro-dollar per token.
type flatPrices struct{}

func (flatPrices) Cost(_ string, u pricing.UsageBreakdown, _ int64) (int64, bool) {
	return u.Input + u.Output + u.CacheReadInput, true
}

func TestBacktestCanRepriceCostWithTheCurrentTable(t *testing.T) {
	e, es := liveRun(t)
	src := load(t, e)
	params := eval.BacktestParams{From: at(11, 10, 0, 0), To: at(11, 11, 0, 0), AsOf: at(11, 10, 12, 0),
		Predictors: []string{"factory.estimate.current_table"}, CostTable: &predict.CurrentTable{Estimates: factory.DefaultEstimates(), Prices: flatPrices{}}}
	res, err := eval.Backtest(src, es, params, at(11, 11, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	fs, _ := es.List(record.Filter{RunID: res.Run.ID})
	if len(fs) != 2 || fs[0].Predictor != "factory.estimate.current_table" || fs[0].Target != record.TargetPieceCost {
		t.Errorf("re-priced forecasts %+v, want one per routed piece", fs)
	}
	if !strings.Contains(res.Run.ParamsJSON, `"estimates"`) || !strings.Contains(res.Run.ParamsJSON, `"as_of"`) {
		t.Errorf("params %s do not name the token table and the time", res.Run.ParamsJSON)
	}
}

func TestBacktestAndCaptureReportBadInput(t *testing.T) {
	e, es := liveRun(t)
	src := load(t, e)
	now := at(11, 11, 0, 0)
	for name, p := range map[string]eval.BacktestParams{
		"inverted window":   {From: now, To: now.Add(-time.Hour)},
		"empty window":      {From: now, To: now},
		"unknown predictor": {From: at(11, 1, 0, 0), To: now, Predictors: []string{"crystal.ball"}},
		"table missing":     {From: at(11, 1, 0, 0), To: now, Predictors: []string{"factory.estimate.current_table"}},
	} {
		if _, err := eval.Backtest(src, es, p, now); !errors.Is(err, eval.ErrBadParams) {
			t.Errorf("%s: err = %v, want ErrBadParams", name, err)
		}
	}
	if _, err := eval.Capture(src, es, "nope", now); err == nil {
		t.Error("capturing an unknown request: no error")
	}
	if _, err := eval.Capture(src, es, "s", at(11, 9, 0, 0)); err == nil {
		t.Error("capturing a request before it existed: no error")
	}
	es.Close()
	if _, err := eval.Capture(src, es, "s", now); err == nil {
		t.Error("capturing into a closed store: no error")
	}
	if _, err := eval.Backtest(src, es, eval.BacktestParams{From: at(11, 1, 0, 0), To: now}, now); err == nil {
		t.Error("backtesting into a closed store: no error")
	}
	e.Store.Close()
	if _, err := asof.Load(e.Store); err == nil {
		t.Error("loading a closed store: no error")
	}
}
