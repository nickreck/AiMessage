package predict_test

import (
	"reflect"
	"testing"

	"github.com/nickreck/guild/internal/eval/asof/asoftest"
	"github.com/nickreck/guild/internal/eval/predict"
	"github.com/nickreck/guild/internal/eval/record"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/pricing"
)

func num(v float64) *float64 { return &v }

// costView is a forecast's cost part, for comparing.
type costView struct {
	Target, Piece, Trigger, Ref string
	Point, Low, High            *float64
	PointSource                 any
}

func costViews(fs []record.Forecast) []costView {
	out := []costView{}
	for _, f := range fs {
		out = append(out, costView{f.Target, f.PieceID, f.Trigger, f.TriggerRef, f.Point, f.Low, f.High, f.Inputs["point_source"]})
	}
	return out
}

func TestIngestCostReadsEveryEstimateTheLedgerRecorded(t *testing.T) {
	e := asoftest.New(t)
	e.Work("w", at(11, 2, 9, 0))
	routed := e.Entry("w", "routing", at(11, 2, 10, 0), map[string]any{"piece": "a", "version": 1, "kind": "backend", "grade": 3, "tier": 3,
		"model": "sonnet", "effort": "high", "status": "routed", "est_low_micros": 600_000, "est_high_micros": 2_000_000, "est_base_micros": 1_000_000})
	derived := e.Entry("w", "routing", at(11, 2, 10, 0), map[string]any{"piece": "b", "status": "routed", "est_low_micros": 300_000, "est_high_micros": 1_000_000})
	odd := e.Entry("w", "routing", at(11, 2, 10, 0), map[string]any{"piece": "c", "status": "routed", "est_low_micros": 500_000, "est_high_micros": 2_000_000})
	e.Entry("w", "routing", at(11, 2, 10, 0), map[string]any{"piece": "d", "status": "blocked", "est_low_micros": 0, "est_high_micros": 0})
	e.Entry("w", "routing", at(11, 2, 10, 0), map[string]any{"piece": "e", "status": "routed"}) // from before estimates were recorded
	graded := e.Entry("w", "plan_graded", at(11, 2, 10, 0), map[string]any{"plan_grade": 3, "pieces": 5, "estimate_low_micros": 1_400_000,
		"estimate_high_micros": 5_000_000, "estimate_base_micros": 2_000_000})
	e.Entry("w", "piece_started", at(11, 2, 11, 0), map[string]any{"piece": "a", "session": "s1"}) // from before estimates were recorded
	started := e.StartPiece("w", "b", "s2", at(11, 2, 11, 0), 300_000, 1_000_000, 500_000)
	escalated := e.Entry("w", "piece_escalated", at(11, 2, 12, 0), map[string]any{"piece": "b", "to_tier": 4, "model": "opus",
		"est_low_micros": 900_000, "est_high_micros": 3_000_000})
	e.Entry("w", "phase", at(11, 2, 12, 0), map[string]any{"to": "implementing"})
	src := load(t, e)

	fs := predict.IngestCost("w", src.At(at(11, 3, 0, 0)).Entries("w"))
	want := []costView{
		{record.TargetPieceCost, "a", "routing", predict.LedgerRef(routed.ID), num(1), num(0.6), num(2), nil},
		// No point recorded, but the range is 0.6 and 2.0 times one: the default factors were in force.
		{record.TargetPieceCost, "b", "routing", predict.LedgerRef(derived.ID), num(0.5), num(0.3), num(1), "derived_default_factors"},
		// Another shape: no point can be derived.
		{record.TargetPieceCost, "c", "routing", predict.LedgerRef(odd.ID), nil, num(0.5), num(2), nil},
		{record.TargetRequestCost, "", "plan_graded", predict.LedgerRef(graded.ID), num(2), num(1.4), num(5), nil},
		{record.TargetPieceCost, "b", "piece_started", predict.LedgerRef(started.ID), num(0.5), num(0.3), num(1), nil},
		{record.TargetPieceCost, "b", "piece_escalated", predict.LedgerRef(escalated.ID), num(1.5), num(0.9), num(3), "derived_default_factors"},
	}
	if got := costViews(fs); !reflect.DeepEqual(got, want) {
		t.Errorf("forecasts:\n got %+v\nwant %+v", got, want)
	}
	first := fs[0]
	if first.Predictor != "factory.estimate" || first.PredictorVersion != "1" || first.Provenance != record.ProvenanceRecorded ||
		!first.MadeAt.Equal(at(11, 2, 10, 0)) || first.WorkID != "w" {
		t.Errorf("first forecast %+v", first)
	}
	wantInputs := map[string]any{"version": 1.0, "kind": "backend", "grade": 3.0, "tier": 3.0, "model": "sonnet", "effort": "high"}
	if !reflect.DeepEqual(first.Inputs, wantInputs) {
		t.Errorf("inputs %v, want %v", first.Inputs, wantInputs)
	}
	if fs[3].Inputs["plan_grade"] != 3.0 || fs[3].Inputs["pieces"] != 5.0 {
		t.Errorf("plan inputs %v", fs[3].Inputs)
	}
	if again := predict.IngestCost("w", src.At(at(11, 3, 0, 0)).Entries("w")); !reflect.DeepEqual(again, fs) {
		t.Error("ingesting twice gave different forecasts")
	}
	if fs := predict.IngestCost("w", nil); fs != nil {
		t.Errorf("no entries: %+v", fs)
	}
}

// flatPrices charges one micro-dollar per token, so estimates follow the token table.
type flatPrices struct{}

func (flatPrices) Cost(model string, u pricing.UsageBreakdown, requests int64) (int64, bool) {
	if model == "unpriced" {
		return 0, false
	}
	return u.Input + u.Output + u.CacheReadInput, true
}

func TestCurrentTableRepricesEachRoutedPiece(t *testing.T) {
	e := asoftest.New(t)
	e.Work("w", at(11, 2, 9, 0))
	e.Plan("w", at(11, 2, 10, 0), 1, 2,
		asoftest.Piece{ID: "a", Kind: "backend", Grade: 1, Model: "sonnet", Effort: "medium", Low: 1, High: 2},
		asoftest.Piece{ID: "b", Kind: "backend", Grade: 1, Blocked: true},
		asoftest.Piece{ID: "c", Kind: "backend", Grade: 1, Model: "unpriced", Low: 1, High: 2})
	e.Entry("w", "routing", at(11, 2, 11, 0), map[string]any{"piece": "d", "status": "routed"}) // no assignment recorded
	src := load(t, e)
	table := factory.DefaultEstimates()
	fs := predict.CurrentTable{Estimates: table, Prices: flatPrices{}}.Reprice("w", src.At(at(11, 3, 0, 0)).Entries("w"))
	// Grade 1, backend, medium context and effort: 20k + 5k + 150k tokens = $0.175; range 0.6 and 2.0 times.
	if len(fs) != 1 {
		t.Fatalf("forecasts %+v, want one (blocked, unpriced and unrecorded pieces skipped)", fs)
	}
	f := fs[0]
	if f.PieceID != "a" || *f.Point != 0.175 || *f.Low != 0.105 || *f.High != 0.35 || f.Trigger != "routing" || f.Provenance != record.ProvenanceReconstructed ||
		f.Predictor != "factory.estimate.current_table" || !f.MadeAt.Equal(at(11, 2, 10, 0)) {
		t.Errorf("forecast %+v (point %v low %v high %v)", f, *f.Point, *f.Low, *f.High)
	}
	if f.Inputs["prices"] != "current" || f.Inputs["model"] != "sonnet" || f.Inputs["grade"] != 1 {
		t.Errorf("inputs %v", f.Inputs)
	}
	if (predict.CurrentTable{}).Info() != predict.RepricedPieceCost || !predict.RepricedPieceCost.Shadow {
		t.Error("the re-priced estimate must be the shadow piece cost predictor")
	}
}
