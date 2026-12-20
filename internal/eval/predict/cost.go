package predict

import (
	"encoding/json"
	"math"
	"strconv"

	"github.com/nickreck/guild/internal/eval/asof"
	"github.com/nickreck/guild/internal/eval/record"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// The factors production used to build a range around its point estimate before the point was
// recorded. An entry without a point whose range has exactly this shape had its point at low/0.6.
const (
	defaultLowFactor  = 0.6
	defaultHighFactor = 2.0
	// factorTolerance is how far high/low may be from 2.0/0.6 (relative) for the default factors
	// to be taken as in force: the micro-dollar rounding of each end moves it by far less.
	factorTolerance = 0.01
)

// The inputs copied from a ledger entry's data into a recorded cost forecast, when present.
var costInputKeys = []string{"version", "kind", "grade", "tier", "model", "effort", "plan_grade", "pieces", "attempt", "from_tier", "to_tier"}

// IngestCost reads the cost estimates production recorded in a request's ledger as forecasts:
// each routing entry and each piece_started or piece_escalated entry with an estimate is a piece
// cost forecast, each plan_graded entry a request cost forecast. Blocked pieces and entries
// without an estimate are skipped. The forecasts are recorded ones, made when the entry was written.
func IngestCost(workID string, entries []store.WorkEntry) []record.Forecast {
	var out []record.Forecast
	for _, e := range entries {
		var f record.Forecast
		var low, high, base string
		switch e.Kind {
		case asof.KindRouting, asof.KindPieceStarted, asof.KindPieceEscalated:
			if s, _ := e.Data["status"].(string); s == factory.StatusBlocked {
				continue
			}
			f, low, high, base = RecordedPieceCost.forecast(workID, pieceOf(e)), "est_low_micros", "est_high_micros", "est_base_micros"
		case asof.KindPlanGraded:
			f, low, high, base = RecordedRequestCost.forecast(workID, ""), "estimate_low_micros", "estimate_high_micros", "estimate_base_micros"
		default:
			continue
		}
		if f.Target == record.TargetPieceCost && f.PieceID == "" {
			continue
		}
		lo, hi, pt := micros(e, low), micros(e, high), micros(e, base)
		if hi <= 0 {
			continue
		}
		f.Low, f.High = usdPtr(lo), usdPtr(hi)
		f.Inputs = map[string]any{}
		for _, k := range costInputKeys {
			if v, ok := e.Data[k]; ok {
				f.Inputs[k] = v
			}
		}
		switch {
		case pt > 0:
			f.Point = usdPtr(pt)
		case lo > 0 && math.Abs(float64(hi)/float64(lo)/(defaultHighFactor/defaultLowFactor)-1) <= factorTolerance:
			f.Point = usdPtr(int64(math.Round(float64(lo) / defaultLowFactor)))
			f.Inputs["point_source"] = "derived_default_factors"
		}
		out = append(out, stamp(f, e, record.ProvenanceRecorded))
	}
	return out
}

func pieceOf(e store.WorkEntry) string {
	p, _ := e.Data["piece"].(string)
	return p
}

// micros reads a micro-dollar amount from entry data (0 when absent).
func micros(e store.WorkEntry, key string) int64 {
	f, _ := e.Data[key].(float64)
	return int64(math.Round(f))
}

func usdPtr(micros int64) *float64 {
	v := float64(micros) / 1e6
	return &v
}

// stamp sets what a forecast read from a ledger entry was made at and triggered by.
func stamp(f record.Forecast, e store.WorkEntry, provenance string) record.Forecast {
	f.MadeAt, f.Trigger, f.TriggerRef, f.Provenance = e.At, e.Kind, LedgerRef(e.ID), provenance
	return f
}

// LedgerRef is the trigger reference of a ledger entry: "ledger:<id>".
func LedgerRef(id int64) string { return "ledger:" + strconv.FormatInt(id, 10) }

// CurrentTable re-prices every routed piece of a request with a token table and prices, for
// backtests: what the estimate would have been had today's table been in force. Its forecasts are
// reconstructed; the engine adds their run.
type CurrentTable struct {
	Estimates factory.Estimates
	Prices    factory.Prices
}

// Info names the predictor.
func (CurrentTable) Info() Info { return RepricedPieceCost }

// Reprice is a piece cost forecast for each routing entry that routed a piece to a priced model,
// made when the entry was written.
func (c CurrentTable) Reprice(workID string, entries []store.WorkEntry) []record.Forecast {
	var out []record.Forecast
	for _, e := range entries {
		if e.Kind != asof.KindRouting || pieceOf(e) == "" {
			continue
		}
		// The assignment was decoded from JSON, so it encodes again; one that does not decode as an
		// assignment (or is missing) is an entry from before assignments were recorded.
		raw, err := json.Marshal(e.Data["assignment"])
		if err != nil {
			continue
		}
		var a factory.Assignment
		if json.Unmarshal(raw, &a) != nil || a.Blocked() || a.Model == "" {
			continue
		}
		r, ok := factory.EstimateCost(a.Request, a.Model, a.Effort, c.Estimates, c.Prices)
		if !ok {
			continue
		}
		f := RepricedPieceCost.forecast(workID, pieceOf(e))
		f.Point, f.Low, f.High = usdPtr(r.BaseMicros), usdPtr(r.LowMicros), usdPtr(r.HighMicros)
		f.Inputs = map[string]any{"prices": "current", "kind": string(a.Request.Kind), "grade": a.Request.Grade, "model": a.Model, "effort": a.Effort}
		out = append(out, stamp(f, e, record.ProvenanceReconstructed))
	}
	return out
}
