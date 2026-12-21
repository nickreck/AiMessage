// Package eval captures Guild's forecasts as immutable records, reconstructs past ones in
// backtests, and exports forecasts with their outcomes as evalkit bundles for scoring. It is
// synchronous and takes the time as a parameter: callers decide when to run it.
package eval

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/nickreck/guild/internal/eval/asof"
	"github.com/nickreck/guild/internal/eval/predict"
	"github.com/nickreck/guild/internal/eval/record"
	"github.com/nickreck/guild/internal/store"
)

// timeTriggers are the ledger kinds after which a request gets new finish forecasts.
var timeTriggers = map[string]bool{
	asof.KindPhase: true, asof.KindApprovalRequest: true, asof.KindApproval: true, asof.KindOwnerQuestion: true, asof.KindOwnerAnswer: true,
	asof.KindPieceStarted: true, asof.KindPieceMerged: true, asof.KindPieceFailed: true, asof.KindReview: true, asof.KindPlanGraded: true,
}

// latestTrigger is the newest entry that triggers finish forecasts, or the request's creation.
func latestTrigger(entries []store.WorkEntry) (trigger, ref string) {
	for i := len(entries) - 1; i >= 0; i-- {
		if timeTriggers[entries[i].Kind] {
			return entries[i].Kind, predict.LedgerRef(entries[i].ID)
		}
	}
	return record.TriggerCreated, record.TriggerCreated
}

// Capture records what Guild forecasts for a request at now: the cost estimates its ledger
// holds and, while it is open, one finish forecast per finish predictor for the newest event that
// triggers one. Capturing again for the same events adds nothing. It reports how many forecasts
// were new.
func Capture(src *asof.Source, es *record.Store, workID string, now time.Time) (int, error) {
	v := src.At(now)
	if _, ok := v.Request(workID); !ok {
		return 0, fmt.Errorf("no request %s at %s", workID, now.UTC().Format(time.RFC3339))
	}
	entries := v.Entries(workID)
	fs := predict.IngestCost(workID, entries)
	if v.State(workID) == asof.StateOpen {
		trigger, ref := latestTrigger(entries)
		for _, p := range predict.TimePredictors() {
			for _, f := range p.Forecast(v, workID) {
				f.MadeAt, f.Trigger, f.TriggerRef, f.Provenance = now, trigger, ref, record.ProvenanceRecorded
				fs = append(fs, f)
			}
		}
	}
	for i := range fs {
		fs[i].CapturedAt = now
	}
	return es.Append(fs)
}

// BacktestParams say what a backtest replays: the finish predictors (and, with CostTable, the
// re-priced cost estimate) named in Predictors, over the requests created in [From, To), at every
// event up to AsOf (zero: the time the backtest runs).
type BacktestParams struct {
	From, To   time.Time
	AsOf       time.Time
	Predictors []string
	// CostTable is the token table and prices that factory.estimate.current_table re-prices with.
	CostTable *predict.CurrentTable
}

// BacktestResult is what a backtest did.
type BacktestResult struct {
	Run record.Run
	// Forecasts is how many forecasts the run holds; Inserted how many of them were new.
	Forecasts, Inserted int
	// Requests is how many requests were replayed; NoLedger how many were skipped for having no
	// ledger entry.
	Requests, NoLedger int
}

// ErrBadParams is returned for backtest or export parameters that cannot be used.
var ErrBadParams = errors.New("bad parameters")

func badParams(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrBadParams, fmt.Sprintf(format, a...))
}

// replay is what a backtest runs, from its checked parameters.
type replay struct {
	// params is the canonical form of the parameters the run id is computed from.
	params  []byte
	finish  []predict.TimePredictor
	reprice bool
}

// plan checks the parameters and says what to replay.
func (p BacktestParams) plan() (replay, error) {
	if !p.From.Before(p.To) {
		return replay{}, badParams("the window must start before it ends")
	}
	names := append([]string(nil), p.Predictors...)
	if len(names) == 0 {
		for _, tp := range predict.TimePredictors() {
			names = append(names, tp.Info().Name)
		}
	}
	sort.Strings(names)
	var r replay
	var unique []string
	for i, n := range names {
		if i > 0 && n == names[i-1] {
			continue
		}
		unique = append(unique, n)
		if n == predict.RepricedPieceCost.Name {
			if p.CostTable == nil {
				return replay{}, badParams("%s needs a token table and prices", n)
			}
			r.reprice = true
			continue
		}
		tp, ok := predict.TimePredictorNamed(n)
		if !ok {
			return replay{}, badParams("unknown predictor %q", n)
		}
		r.finish = append(r.finish, tp)
	}
	c := map[string]any{"from": utc(p.From), "to": utc(p.To), "predictors": unique}
	if !p.AsOf.IsZero() {
		c["as_of"] = utc(p.AsOf)
	}
	if r.reprice {
		// The prices are code, not data; the token table is what an owner changes.
		c["estimates"] = p.CostTable.Estimates
	}
	var err error
	r.params, err = json.Marshal(c)
	return r, err
}

func utc(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// inputDigest is a digest of every row a replay up to asOf can read: each request's id and
// creation, and each ledger entry's id, kind and time.
func inputDigest(src *asof.Source, asOf time.Time) string {
	h := sha256.New()
	v := src.At(asOf)
	for _, id := range src.RequestIDs() {
		r, ok := v.Request(id)
		if !ok {
			continue
		}
		fmt.Fprintf(h, "w %s %d\n", id, r.CreatedAt.UnixMilli())
		for _, e := range v.Entries(id) {
			fmt.Fprintf(h, "e %d %s %d\n", e.ID, e.Kind, e.At.UnixMilli())
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Backtest replays history: for every request created in the window, at its creation and at
// every event that triggers a finish forecast, it runs the chosen predictors on the history as it
// stood then and records their forecasts as reconstructed, under a run whose id is a hash of the
// parameters and of the rows read. The same parameters over the same data are the same run and
// add nothing.
func Backtest(src *asof.Source, es *record.Store, p BacktestParams, now time.Time) (BacktestResult, error) {
	rp, err := p.plan()
	if err != nil {
		return BacktestResult{}, err
	}
	asOf := p.AsOf
	if asOf.IsZero() {
		asOf = now
	}
	digest := inputDigest(src, asOf)
	sum := sha256.Sum256(append(append(rp.params, '\n'), digest...))
	runID := hex.EncodeToString(sum[:])[:16]

	var res BacktestResult
	var fs []record.Forecast
	final := src.At(asOf)
	for _, id := range src.RequestIDs() {
		r, ok := final.Request(id)
		if !ok || r.CreatedAt.Before(p.From) || !r.CreatedAt.Before(p.To) {
			continue
		}
		entries := final.Entries(id)
		if len(entries) == 0 {
			res.NoLedger++
			continue
		}
		res.Requests++
		moments := []moment{{r.CreatedAt, record.TriggerCreated, record.TriggerCreated}}
		for _, e := range entries {
			if timeTriggers[e.Kind] {
				moments = append(moments, moment{e.At, e.Kind, predict.LedgerRef(e.ID)})
			}
		}
		for _, m := range moments {
			v := src.At(m.at)
			if v.State(id) != asof.StateOpen {
				continue
			}
			for _, tp := range rp.finish {
				for _, f := range tp.Forecast(v, id) {
					f.MadeAt, f.Trigger, f.TriggerRef = m.at, m.trigger, m.ref
					fs = append(fs, f)
				}
			}
		}
		if rp.reprice {
			fs = append(fs, p.CostTable.Reprice(id, entries)...)
		}
	}
	for i := range fs {
		fs[i].Provenance, fs[i].RunID, fs[i].CapturedAt = record.ProvenanceReconstructed, runID, now
	}
	res.Forecasts = len(fs)
	if res.Inserted, err = es.Append(fs); err != nil {
		return BacktestResult{}, err
	}
	result, err := json.Marshal(map[string]int{"forecasts": res.Forecasts, "requests": res.Requests, "no_ledger": res.NoLedger})
	if err != nil {
		return BacktestResult{}, err
	}
	res.Run = record.Run{ID: runID, Kind: "backtest", CreatedAt: now, ParamsJSON: string(rp.params), InputDigest: digest, ResultJSON: string(result)}
	if err := es.SaveRun(res.Run); err != nil {
		return BacktestResult{}, err
	}
	saved, err := es.Run(runID)
	if err != nil {
		return BacktestResult{}, err
	}
	res.Run = saved
	return res, nil
}

// moment is a time a request is replayed at and the event that triggered it.
type moment struct {
	at           time.Time
	trigger, ref string
}
