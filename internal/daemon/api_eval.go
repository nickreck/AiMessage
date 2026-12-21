package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/nickreck/guild/internal/eval"
	"github.com/nickreck/guild/internal/eval/asof"
	"github.com/nickreck/guild/internal/eval/kit"
	"github.com/nickreck/guild/internal/eval/predict"
	"github.com/nickreck/guild/internal/eval/record"
	"github.com/nickreck/guild/internal/factory"
)

// forecastStore is the forecast database, or a 503 that says why there is none.
func (s *Server) forecastStore(w http.ResponseWriter) (*record.Store, bool) {
	if s.forecasts.store == nil {
		writeErr(w, http.StatusServiceUnavailable, fmt.Sprintf("Forecasts are unavailable: the forecast database could not be opened (%v).", s.forecasts.err))
		return nil, false
	}
	return s.forecasts.store, true
}

// analyticsForecasts is the forecast accuracy report for a period, scored by evalkit. run scores
// the forecasts of a backtest instead of the recorded ones. format=csv returns one row per scored
// forecast.
func (s *Server) analyticsForecasts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, ok := reportPage(w, q)
	if !ok {
		return
	}
	if f := q.Get("format"); f != "" && f != "csv" {
		writeErr(w, http.StatusBadRequest, "format must be csv")
		return
	}
	now := s.forecasts.clock()
	win, err := kit.PeriodWindow(q.Get("period"), page, now)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	es, ok := s.forecastStore(w)
	if !ok {
		return
	}
	which := record.Filter{Provenance: record.ProvenanceRecorded}
	if run := q.Get("run"); run != "" {
		if _, err := es.Run(run); err != nil {
			evalErr(w, err)
			return
		}
		which = record.Filter{Provenance: record.ProvenanceReconstructed, RunID: run}
	}
	src, err := asof.Load(s.store)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	ev, err := kit.Evaluate(kit.Runner{Command: configOf(s.store).EvalkitArgs(), Timeout: s.forecasts.engineTimeout}, src, es, which, win, now)
	if err != nil {
		evalErr(w, err)
		return
	}
	if q.Get("format") == "csv" {
		out, err := ev.CSV()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.Header().Set("Content-Type", "text/csv")
		_, _ = w.Write([]byte(out))
		return
	}
	writeJSON(w, http.StatusOK, ev.Report)
}

// evalErr answers a failure of the forecast code: 503 when the report cannot be made right now,
// 404 for an unknown backtest run, 400 for unusable parameters, otherwise 500.
func evalErr(w http.ResponseWriter, err error) {
	switch {
	case kit.IsUnavailable(err):
		writeErr(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, record.ErrNoRun):
		writeErr(w, http.StatusNotFound, "there is no such backtest")
	case errors.Is(err, eval.ErrBadParams):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

// ForecastList is the reply of GET /v1/eval/forecasts.
type ForecastList struct {
	Forecasts []record.Forecast `json:"forecasts"`
}

// evalForecasts lists raw forecast records of one request or one backtest run, oldest first. The
// recorded and the reconstructed are never mixed: provenance defaults to recorded, or to
// reconstructed when a run is named.
func (s *Server) evalForecasts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := record.Filter{WorkID: q.Get("work"), RunID: q.Get("run"), Provenance: q.Get("provenance")}
	if f.Provenance == "" {
		f.Provenance = record.ProvenanceRecorded
		if f.RunID != "" {
			f.Provenance = record.ProvenanceReconstructed
		}
	}
	switch {
	case f.WorkID == "" && f.RunID == "":
		writeErr(w, http.StatusBadRequest, "work or run is required")
		return
	case f.Provenance != record.ProvenanceRecorded && f.Provenance != record.ProvenanceReconstructed:
		writeErr(w, http.StatusBadRequest, "provenance must be recorded or reconstructed")
		return
	}
	es, ok := s.forecastStore(w)
	if !ok {
		return
	}
	list, err := es.List(f)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := ForecastList{Forecasts: []record.Forecast{}}
	for _, fc := range list {
		if fc.Quantiles == nil {
			fc.Quantiles = []record.Quantile{}
		}
		if fc.Inputs == nil {
			fc.Inputs = map[string]any{}
		}
		out.Forecasts = append(out.Forecasts, fc)
	}
	writeJSON(w, http.StatusOK, out)
}

// BacktestRequest is the body of POST /v1/eval/backtests. Every field is optional: from and to are
// dates (YYYY-MM-DD, to inclusive; default all of history), predictors name what to replay
// (default every finish predictor).
type BacktestRequest struct {
	From       string   `json:"from"`
	To         string   `json:"to"`
	Predictors []string `json:"predictors"`
}

// BacktestRun is one backtest: what it replayed and what it made.
type BacktestRun struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	// From and To are the window of the requests replayed (RFC 3339; To exclusive).
	From       string   `json:"from"`
	To         string   `json:"to"`
	Predictors []string `json:"predictors"`
	// Forecasts is how many the run holds; Requests how many requests it replayed; NoLedger how
	// many it skipped for having no ledger.
	Forecasts int `json:"forecasts"`
	Requests  int `json:"requests"`
	NoLedger  int `json:"no_ledger"`
	// Inserted is how many forecasts this call wrote; only POST sets it, and repeating a backtest
	// over the same history writes none.
	Inserted *int `json:"inserted,omitempty"`
}

// BacktestList is the reply of GET /v1/eval/backtests, newest first.
type BacktestList struct {
	Runs []BacktestRun `json:"runs"`
}

func backtestRun(run record.Run) (BacktestRun, error) {
	var params struct {
		From       string   `json:"from"`
		To         string   `json:"to"`
		Predictors []string `json:"predictors"`
	}
	var result struct {
		Forecasts int `json:"forecasts"`
		Requests  int `json:"requests"`
		NoLedger  int `json:"no_ledger"`
	}
	if err := json.Unmarshal([]byte(run.ParamsJSON), &params); err != nil {
		return BacktestRun{}, fmt.Errorf("run %s: %w", run.ID, err)
	}
	if err := json.Unmarshal([]byte(run.ResultJSON), &result); err != nil {
		return BacktestRun{}, fmt.Errorf("run %s: %w", run.ID, err)
	}
	return BacktestRun{ID: run.ID, CreatedAt: run.CreatedAt, From: params.From, To: params.To, Predictors: params.Predictors,
		Forecasts: result.Forecasts, Requests: result.Requests, NoLedger: result.NoLedger}, nil
}

// postBacktest replays history with the chosen predictors, using only what was known at each
// moment, and saves the forecasts as reconstructed.
func (s *Server) postBacktest(w http.ResponseWriter, r *http.Request) {
	var req BacktestRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	now := s.forecasts.clock()
	p := eval.BacktestParams{From: time.Unix(0, 0), To: now, Predictors: req.Predictors}
	if req.From != "" {
		from, err := time.ParseInLocation("2006-01-02", req.From, time.Local)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "from must be YYYY-MM-DD")
			return
		}
		p.From = from
	}
	if req.To != "" {
		to, err := time.ParseInLocation("2006-01-02", req.To, time.Local)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "to must be YYYY-MM-DD")
			return
		}
		p.To = to.AddDate(0, 0, 1) // to is inclusive
	}
	es, ok := s.forecastStore(w)
	if !ok {
		return
	}
	src, err := asof.Load(s.store)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	p.CostTable = &predict.CurrentTable{Estimates: configOf(s.store).RoutingConfig().Estimates, Prices: factory.CatalogPrices{}}
	res, err := eval.Backtest(src, es, p, now)
	if err != nil {
		evalErr(w, err)
		return
	}
	run, err := backtestRun(res.Run)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	run.Inserted = &res.Inserted
	writeJSON(w, http.StatusOK, run)
}

// listBacktests lists the saved backtests, newest first (the order the database gives).
func (s *Server) listBacktests(w http.ResponseWriter, r *http.Request) {
	es, ok := s.forecastStore(w)
	if !ok {
		return
	}
	runs, err := es.Runs()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := BacktestList{Runs: []BacktestRun{}}
	for _, run := range runs {
		b, err := backtestRun(run)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		out.Runs = append(out.Runs, b)
	}
	writeJSON(w, http.StatusOK, out)
}

// getBacktest is one saved backtest.
func (s *Server) getBacktest(w http.ResponseWriter, r *http.Request) {
	es, ok := s.forecastStore(w)
	if !ok {
		return
	}
	run, err := es.Run(r.PathValue("id"))
	if err != nil {
		evalErr(w, err)
		return
	}
	b, err := backtestRun(run)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, b)
}
