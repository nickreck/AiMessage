package kit

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/nickreck/guild/internal/analytics"
	"github.com/nickreck/guild/internal/eval"
	"github.com/nickreck/guild/internal/eval/asof"
	"github.com/nickreck/guild/internal/eval/predict"
	"github.com/nickreck/guild/internal/eval/record"
)

// ForecastReport is the accuracy of Guild's forecasts for the requests of one period, scored by
// evalkit: recorded forecasts only, never reconstructed ones.
type ForecastReport struct {
	Period string `json:"period"`
	// From and To are the first and last day of the period; PreviousFrom and PreviousTo those of
	// the period before it.
	From         string `json:"from"`
	To           string `json:"to"`
	PreviousFrom string `json:"previous_from"`
	PreviousTo   string `json:"previous_to"`
	// AsOf is the moment the actuals are read at: what was known then.
	AsOf       string `json:"as_of"`
	Provenance string `json:"provenance"`
	// Targets are the time to finish, the cost of a request and the cost of a task, in that order.
	Targets []TargetReport `json:"targets"`
	// CostGap compares the estimate at plan approval with what delivered requests cost, split by
	// stage. Null when no request was delivered with an estimate.
	CostGap *eval.CostGap `json:"cost_gap"`
	// Counts say how many requests the period holds and why some are not scored: the request
	// counts of the finish forecasts, with the unpriced and unmerged ones from the cost forecasts.
	Counts eval.Counts `json:"counts"`
	Notes  []string    `json:"notes"`
}

// TargetReport is the accuracy of the forecasts of one target.
type TargetReport struct {
	// Target is record.TargetRemainingSec (seconds to finish), TargetRequestCost (US dollars for a
	// request) or TargetPieceCost (US dollars for a task).
	Target string `json:"target"`
	// Report is evalkit's report for the period.
	Report Report `json:"report"`
	// Previous is each predictor's overall numbers for the period before.
	Previous []PreviousVariant `json:"previous"`
}

// PreviousVariant is one predictor's overall numbers for the period before.
type PreviousVariant struct {
	Variant string     `json:"variant"`
	Overall ScoreGroup `json:"overall"`
}

// Window is a report period and the one before it, as half-open ranges.
type Window struct {
	Period                   string
	From, To                 time.Time
	PreviousFrom, PreviousTo time.Time
}

// PeriodWindow is the period (day, week, month, quarter or year; empty is month) at page (0 is the
// current one, 1 the one before) and the period before that.
func PeriodWindow(period string, page int, now time.Time) (Window, error) {
	if period == "" {
		period = "month"
	}
	w := Window{Period: period}
	var err error
	if w.From, w.To, err = analytics.BusinessRange(period, page, now); err != nil {
		return Window{}, err
	}
	w.PreviousFrom, w.PreviousTo, err = analytics.BusinessRange(period, page+1, now)
	return w, err
}

// targets are the forecast targets in the order the report lists them.
var targets = []string{record.TargetRemainingSec, record.TargetRequestCost, record.TargetPieceCost}

// Evaluation is the report of a period and the rows behind it.
type Evaluation struct {
	Report ForecastReport
	rows   [][]string
}

// csvHeader is the header of Evaluation.CSV.
var csvHeader = []string{"work_id", "piece_id", "target", "predictor", "predictor_version", "made_at", "trigger", "horizon",
	"point", "low", "high", "p50", "p85", "status", "actual", "error"}

// CSV is one row per scored forecast of the period: the forecast, when and why it was made, the
// stage of the request then (horizon), whether the actual is known (status final or pending), the
// actual and the error (predicted minus actual) where it is.
func (e Evaluation) CSV() (string, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	if err := w.Write(csvHeader); err != nil {
		return "", err
	}
	if err := w.WriteAll(e.rows); err != nil {
		return "", err
	}
	return buf.String(), w.Error()
}

// Evaluate scores the forecasts the filter selects (the recorded ones, or those of one backtest
// run) for the requests of the period w with evalkit, as known at now. A target with nothing to
// score still gets a report, with zero counts. Evalkit is found once and the whole report has one
// deadline (the Runner's Timeout, ReportTimeout when zero).
//
// A backtest of re-priced cost estimates is scored beside the estimates Guild recorded at the time,
// as the baseline they are compared with. A backtest's finish forecasts are never mixed with
// recorded ones.
func Evaluate(r Runner, src *asof.Source, es *record.Store, forecastsOf record.Filter, w Window, now time.Time) (Evaluation, error) {
	eng, err := r.engine()
	if err != nil {
		return Evaluation{}, err
	}
	limit := r.limit(ReportTimeout)
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	forecasts, err := es.List(forecastsOf)
	if err != nil {
		return Evaluation{}, err
	}
	byTarget, baseline, err := forecastsByTarget(es, forecasts, forecastsOf)
	if err != nil {
		return Evaluation{}, err
	}
	byID := make(map[int64]record.Forecast, len(forecasts))
	for _, fs := range byTarget {
		for _, f := range fs {
			byID[f.ID] = f
		}
	}
	const day = "2006-01-02"
	rep := ForecastReport{Period: w.Period, From: w.From.Format(day), To: w.To.AddDate(0, 0, -1).Format(day),
		PreviousFrom: w.PreviousFrom.Format(day), PreviousTo: w.PreviousTo.AddDate(0, 0, -1).Format(day),
		AsOf: now.UTC().Format(time.RFC3339), Provenance: forecastsOf.Provenance, Targets: []TargetReport{}, Notes: []string{}}
	ev := Evaluation{}
	extras := map[string]eval.Extras{}
	for _, target := range targets {
		cur, ex, err := run(ctx, eng, limit, src, byTarget[target], target, w.From, w.To, now)
		if err != nil {
			return Evaluation{}, err
		}
		prev, _, err := run(ctx, eng, limit, src, byTarget[target], target, w.PreviousFrom, w.PreviousTo, now)
		if err != nil {
			return Evaluation{}, err
		}
		extras[target] = ex
		tr := TargetReport{Target: target, Report: cur.Report, Previous: []PreviousVariant{}}
		for _, v := range prev.Report.Variants {
			tr.Previous = append(tr.Previous, PreviousVariant{Variant: v.Variant, Overall: v.Overall})
		}
		rep.Targets = append(rep.Targets, tr)
		rows, err := rowsOf(cur.bundle, cur.Scores, byID)
		if err != nil {
			return Evaluation{}, err
		}
		ev.rows = append(ev.rows, rows...)
	}
	if g := extras[record.TargetRequestCost].CostGap; g != nil && g.Requests > 0 {
		rep.CostGap = g
	}
	rep.Counts = extras[record.TargetRemainingSec].Counts
	rep.Counts.UnpricedExcluded = extras[record.TargetRequestCost].Counts.UnpricedExcluded
	rep.Counts.PieceNotMergedExcluded = extras[record.TargetPieceCost].Counts.PieceNotMergedExcluded
	rep.Notes = notes(rep.Counts, len(forecasts) == 0, forecastsOf.RunID != "")
	if baseline {
		rep.Notes = append(rep.Notes, "The cost numbers put the estimates Guild recorded at the time beside this backtest's re-priced ones. "+
			"The re-priced ones use today's token table and prices; the recorded ones are what Guild said then.")
	}
	ev.Report = rep
	return ev, nil
}

// forecastsByTarget is the forecasts to score for each target. For a backtest run that holds
// re-priced estimates for a cost target, that target also gets the recorded estimates as the
// baseline; baseline says whether any did.
func forecastsByTarget(es *record.Store, forecasts []record.Forecast, forecastsOf record.Filter) (byTarget map[string][]record.Forecast, baseline bool, err error) {
	byTarget = map[string][]record.Forecast{}
	repriced := map[string]bool{}
	for _, f := range forecasts {
		byTarget[f.Target] = append(byTarget[f.Target], f)
		repriced[f.Target] = repriced[f.Target] || f.Predictor == predict.RepricedPieceCost.Name
	}
	if forecastsOf.RunID == "" {
		return byTarget, false, nil
	}
	for _, target := range []string{record.TargetRequestCost, record.TargetPieceCost} {
		if !repriced[target] {
			continue
		}
		recorded, err := es.List(record.Filter{Target: target, Provenance: record.ProvenanceRecorded, Predictor: predict.RecordedPieceCost.Name})
		if err != nil {
			return nil, false, err
		}
		byTarget[target] = append(byTarget[target], recorded...)
		baseline = baseline || len(recorded) > 0
	}
	return byTarget, baseline, nil
}

// exported is an evalkit run of one export.
type exported struct {
	Result
	bundle eval.Bundle
}

// run exports one target's forecasts for a window and has evalkit score them.
func run(ctx context.Context, eng engine, limit time.Duration, src *asof.Source, forecasts []record.Forecast, target string, from, to, asOf time.Time) (exported, eval.Extras, error) {
	b, ex, err := eval.Export(src, forecasts, eval.ExportParams{Target: target, From: from, To: to, AsOf: asOf})
	if err != nil {
		return exported{}, eval.Extras{}, fmt.Errorf("exporting %s forecasts: %w", target, err)
	}
	res, err := eng.run(ctx, limit, b)
	if err != nil {
		return exported{}, eval.Extras{}, err
	}
	return exported{Result: res, bundle: b}, ex, nil
}

// notes say, in plain sentences, what the counts leave out.
func notes(c eval.Counts, none, ofRun bool) []string {
	out := []string{}
	switch {
	case none && ofRun:
		out = append(out, "This backtest made no forecasts.")
	case none:
		out = append(out, "No forecasts have been recorded yet. They are recorded as requests make progress; a backtest replays earlier history to show how forecasts made then would have done.")
	}
	if c.NoForecast > 0 && !none {
		out = append(out, fmt.Sprintf("%s no finish forecast, usually because %s started before forecasts were recorded.",
			plural(c.NoForecast, "request has", "requests have"), their(c.NoForecast)))
	}
	if c.OpenPending > 0 {
		out = append(out, fmt.Sprintf("%s still in progress: their forecasts are scored when they finish, except those already known to have been missed.",
			plural(c.OpenPending, "request is", "requests are")))
	}
	if c.CancelledExcluded > 0 {
		out = append(out, fmt.Sprintf("%s cancelled and left out of every number.", plural(c.CancelledExcluded, "request was", "requests were")))
	}
	if c.UnpricedExcluded > 0 {
		out = append(out, fmt.Sprintf("%s left out of the cost numbers because some of the work has no price.", plural(c.UnpricedExcluded, "request is", "requests are")))
	}
	return out
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

func their(n int) string {
	if n == 1 {
		return "it"
	}
	return "they"
}

// rowsOf makes the CSV rows of an exported bundle: its trials in order, with each forecast's
// reference and score.
func rowsOf(b eval.Bundle, scores Scores, forecasts map[int64]record.Forecast) ([][]string, error) {
	type reference struct {
		Status string   `json:"status"`
		Trial  string   `json:"trial_id"`
		Value  *float64 `json:"value"`
	}
	refs := map[string]reference{}
	if err := eachLine(b.References, func(line []byte) error {
		var ref reference
		if err := json.Unmarshal(line, &ref); err != nil {
			return err
		}
		refs[ref.Trial] = ref
		return nil
	}); err != nil {
		return nil, fmt.Errorf("reading the exported references: %w", err)
	}
	var rows [][]string
	err := eachLine(b.Trials, func(line []byte) error {
		var t struct {
			ID   string            `json:"id"`
			Tags map[string]string `json:"tags"`
		}
		if err := json.Unmarshal(line, &t); err != nil {
			return err
		}
		id, err := strconv.ParseInt(t.ID, 10, 64)
		if err != nil {
			return err
		}
		f, ok := forecasts[id]
		if !ok {
			return fmt.Errorf("trial %s is no recorded forecast", t.ID)
		}
		ref := refs[t.ID]
		row := []string{f.WorkID, f.PieceID, f.Target, f.Predictor, f.PredictorVersion, f.MadeAt.UTC().Format(time.RFC3339), f.Trigger, t.Tags["horizon"],
			number(f.Point), number(f.Low), number(f.High), quantileOf(f, 0.5), quantileOf(f, 0.85), ref.Status, number(ref.Value), ""}
		if e, ok := scores[t.ID]["error"]; ok {
			row[len(row)-1] = formatNumber(e)
		}
		rows = append(rows, row)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("reading the exported forecasts: %w", err)
	}
	return rows, nil
}

// eachLine calls fn with each non-empty line of JSON lines.
func eachLine(data []byte, fn func(line []byte) error) error {
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if err := fn(line); err != nil {
			return err
		}
	}
	return nil
}

func quantileOf(f record.Forecast, p float64) string {
	for _, q := range f.Quantiles {
		if q.P == p {
			return formatNumber(q.Value)
		}
	}
	return ""
}

func number(v *float64) string {
	if v == nil {
		return ""
	}
	return formatNumber(*v)
}

func formatNumber(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
