package eval_test

import (
	"encoding/json"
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
)

// lines decodes a JSON-lines file.
func lines(t *testing.T, data []byte) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("%q: %v", l, err)
		}
		out = append(out, m)
	}
	return out
}

// historyExport captures asoftest.History up to its end and exports one target.
func historyExport(t *testing.T, p eval.ExportParams) (eval.Bundle, eval.Extras) {
	t.Helper()
	e := asoftest.New(t)
	asoftest.History(e)
	src := load(t, e)
	es := openRecords(t)
	captureEverything(t, src, es, asoftest.HistoryAsOf)
	fs, err := es.List(record.Filter{Provenance: record.ProvenanceRecorded})
	if err != nil {
		t.Fatal(err)
	}
	b, ex, err := eval.Export(src, fs, p)
	if err != nil {
		t.Fatal(err)
	}
	return b, ex
}

var november = eval.ExportParams{From: at(11, 1, 0, 0), To: at(12, 1, 0, 0), AsOf: asoftest.HistoryAsOf}

func TestTheCancelledRequestIsOnlyCounted(t *testing.T) {
	b, ex := goldenBundle(t)
	for name, data := range b.Files() {
		if strings.Contains(string(data), "c1") {
			t.Errorf("%s mentions the cancelled request", name)
		}
	}
	want := eval.Counts{Delivered: 2, OpenPending: 2, CancelledExcluded: 1, NoForecast: 3}
	if ex.Counts != want || ex.CostGap != nil {
		t.Errorf("extras %+v, want counts %+v and no cost gap", ex, want)
	}
}

// horizonsOf maps each trial's work, piece and trigger to its horizon.
func horizonsOf(t *testing.T, b eval.Bundle) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, tr := range lines(t, b.Trials) {
		tags := tr["tags"].(map[string]any)
		out[tr["task_id"].(string)+" "+tr["at"].(string)[11:16]+" "+tr["id"].(string)] = tags["horizon"].(string)
	}
	return out
}

func TestCostHeadlinesAreTheEstimateInForceAtApprovalAndAtStart(t *testing.T) {
	p := november
	p.Target = record.TargetRequestCost
	b, ex := historyExport(t, p)
	got := map[string]string{}
	for k, v := range horizonsOf(t, b) {
		if strings.HasPrefix(k, "w5|") {
			got[k[:strings.LastIndex(k, " ")]] = v
		}
	}
	// w5 was approved at 12:00; the plan revised at 13:00 is a revision.
	if want := map[string]string{"w5||request_cost_usd 10:00": "at_plan", "w5||request_cost_usd 13:00": "revised"}; !reflect.DeepEqual(got, want) {
		t.Errorf("w5 request horizons %v, want %v", got, want)
	}
	var suite map[string]any
	if err := json.Unmarshal(b.Suite, &suite); err != nil {
		t.Fatal(err)
	}
	report := suite["report"].(map[string]any)
	if !reflect.DeepEqual(report["where"], map[string]any{"horizon": []any{"at_plan"}}) || report["pct_floor"] != 0.5 || report["compare"] != nil {
		t.Errorf("request cost report config %v", report)
	}
	// Plan-time points: h1 1, h2 1.5, h3 0.1 (derived from its range), h4 3, w5 1.5: 7.1 / 5.
	// Actuals: h1 1 + 2, h2 3 + 1.5 rework, h3 0, h4 0, w5 2.25 + 4 rework: 13.75 / 5.
	wantGap := eval.CostGap{Requests: 5, EstimateUSD: 1.42, ActualUSD: 2.75, BuildingUSD: 1.45, ReworkUSD: 1.1, PlanningUSD: 0.2}
	if ex.CostGap == nil || *ex.CostGap != wantGap {
		t.Errorf("cost gap %+v, want %+v", ex.CostGap, wantGap)
	}
	if want := (eval.Counts{Delivered: 5, OpenPending: 2, CancelledExcluded: 1}); ex.Counts != want {
		t.Errorf("counts %+v, want %+v", ex.Counts, want)
	}

	p.Target = record.TargetPieceCost
	b, ex = historyExport(t, p)
	got = map[string]string{}
	for k, v := range horizonsOf(t, b) {
		if strings.HasPrefix(k, "w5|p2|") {
			got[k] = v
		}
	}
	// p2's first builder started at 12:00 with the estimate the entry recorded; the re-routing at
	// 13:00, the escalation and the second builder at 14:00 are revisions.
	if len(got) != 5 {
		t.Fatalf("w5 p2 forecasts %v, want five", got)
	}
	heads := 0
	for k, v := range got {
		if v == "at_start" {
			heads++
			if !strings.Contains(k, " 12:00 ") {
				t.Errorf("the headline is %s, want the 12:00 start", k)
			}
		} else if v != "revised" {
			t.Errorf("%s: horizon %q", k, v)
		}
	}
	if heads != 1 {
		t.Errorf("%d headlines for w5 p2: %v", heads, got)
	}
	for _, task := range lines(t, b.Tasks) {
		if task["id"] == "w5|p2|piece_cost_usd" {
			want := map[string]any{"target": "piece_cost_usd", "work_id": "w5", "piece_id": "p2"}
			if !reflect.DeepEqual(task["input"], want) || task["tags"].(map[string]any)["grade"] != "2" || task["tags"].(map[string]any)["size"] != "$1-5" {
				t.Errorf("piece task %v", task)
			}
		}
	}
	// Every piece of the ended requests was merged, so none is left out.
	if ex.Counts.PieceNotMergedExcluded != 0 || ex.CostGap != nil {
		t.Errorf("piece extras %+v", ex)
	}
}

func TestTheCohortIsDeliveredInTheWindowOrOpenAtItsEnd(t *testing.T) {
	e := asoftest.New(t)
	plan := func(id string, at time.Time) {
		e.Plan(id, at, 1, 2, asoftest.Piece{ID: "p1", Kind: "backend", Grade: 2, Model: "sonnet", Low: 600_000, High: 2_000_000, Base: 1_000_000})
	}
	request := func(id string, created, delivered time.Time) {
		e.Work(id, created)
		plan(id, created.Add(time.Hour))
		e.Spend(asoftest.ManagerSession(id), created.Add(2*time.Hour), 1)
		if !delivered.IsZero() {
			e.Deliver(id, delivered, "fix")
		}
	}
	request("before", at(11, 5, 0, 0), at(11, 9, 0, 0))     // delivered before the window
	request("first", at(11, 8, 0, 0), at(11, 10, 0, 0))     // delivered at the window's first instant
	request("inside", at(11, 12, 0, 0), at(11, 14, 0, 0))   // delivered inside
	request("atend", at(11, 15, 0, 0), at(11, 20, 0, 0))    // delivered at the window's end: open until then
	request("late", at(11, 16, 0, 0), at(11, 22, 0, 0))     // open at the end, delivered before the actuals are read
	request("open", at(11, 17, 0, 0), time.Time{})          // still open
	request("future", at(11, 21, 0, 0), at(11, 21, 12, 0))  // created after the window
	request("unpriced", at(11, 11, 0, 0), at(11, 13, 0, 0)) // spend without a price
	e.Unpriced(asoftest.ManagerSession("unpriced"), at(11, 11, 3, 0))
	e.Work("gone", at(11, 11, 0, 0))
	plan("gone", at(11, 11, 1, 0))
	e.Cancel("gone", at(11, 12, 0, 0))
	e.Work("bare", at(11, 11, 0, 0)) // no ledger at all

	src := load(t, e)
	es := openRecords(t)
	asOf := at(11, 25, 0, 0)
	captureEverything(t, src, es, asOf)
	fs, _ := es.List(record.Filter{})
	b, ex, err := eval.Export(src, fs, eval.ExportParams{Target: record.TargetRequestCost, From: at(11, 10, 0, 0), To: at(11, 20, 0, 0), AsOf: asOf})
	if err != nil {
		t.Fatal(err)
	}
	var units []string
	for _, task := range lines(t, b.Tasks) {
		units = append(units, task["unit"].(string))
	}
	if want := []string{"atend", "first", "inside", "late", "open"}; !reflect.DeepEqual(units, want) {
		t.Errorf("requests %v, want %v", units, want)
	}
	if want := (eval.Counts{Delivered: 4, OpenPending: 1, CancelledExcluded: 1, UnpricedExcluded: 1, NoLedger: 1}); ex.Counts != want {
		t.Errorf("counts %+v, want %+v", ex.Counts, want)
	}
	refs := lines(t, b.References)
	statuses := map[string]int{}
	for _, r := range refs {
		statuses[r["status"].(string)]++
	}
	if want := map[string]int{"final": 4, "pending": 1}; !reflect.DeepEqual(statuses, want) {
		t.Errorf("reference statuses %v, want %v", statuses, want)
	}

	// Read on Nov 21, the late request is still open: pending, with what it had spent as the bound.
	b, ex, err = eval.Export(src, fs, eval.ExportParams{Target: record.TargetRequestCost, From: at(11, 10, 0, 0), To: at(11, 20, 0, 0), AsOf: at(11, 21, 0, 0)})
	if err != nil {
		t.Fatal(err)
	}
	if ex.Counts.OpenPending != 2 {
		t.Errorf("counts %+v, want the late request pending", ex.Counts)
	}
}

func TestAnActualNotKnownYetIsPendingWithItsBound(t *testing.T) {
	p := november
	p.Target, p.AsOf = record.TargetRemainingSec, at(11, 9, 16, 30)
	b, ex := historyExport(t, p)
	trials, refs := lines(t, b.Trials), lines(t, b.References)
	found := false
	for i, tr := range trials {
		if tr["task_id"] != "w5||remaining_sec" {
			continue
		}
		at := tr["at"].(string)
		if at > "2026-11-09T16:30:00Z" {
			t.Errorf("a forecast made after the actuals were read is in the bundle: %v", tr)
		}
		if at == "2026-11-09T09:00:00Z" {
			found = true
			// Made at 09:00, still open at 16:30: at least 7.5 hours to go.
			if want := map[string]any{"trial_id": tr["id"], "status": "pending", "lower_bound": 27000.0}; !reflect.DeepEqual(refs[i], want) {
				t.Errorf("reference %v, want %v", refs[i], want)
			}
		}
	}
	if !found {
		t.Fatal("no forecast of w5 at its creation")
	}
	if ex.Counts.OpenPending != 1 { // w5; w6 and w7 did not exist yet
		t.Errorf("counts %+v", ex.Counts)
	}
}

func TestExportReportsBadParameters(t *testing.T) {
	e := asoftest.New(t)
	src := load(t, e)
	for name, p := range map[string]eval.ExportParams{
		"unknown target":  {Target: "happiness", From: at(11, 1, 0, 0), To: at(12, 1, 0, 0), AsOf: at(12, 1, 0, 0)},
		"inverted window": {Target: record.TargetRemainingSec, From: at(12, 1, 0, 0), To: at(11, 1, 0, 0), AsOf: at(12, 1, 0, 0)},
		"no as-of":        {Target: record.TargetRemainingSec, From: at(11, 1, 0, 0), To: at(12, 1, 0, 0)},
	} {
		if _, _, err := eval.Export(src, nil, p); !errors.Is(err, eval.ErrBadParams) {
			t.Errorf("%s: err = %v, want ErrBadParams", name, err)
		}
	}
	mixed := []record.Forecast{{ID: 1, Provenance: record.ProvenanceRecorded}, {ID: 2, Provenance: record.ProvenanceReconstructed, RunID: "r"}}
	ok := eval.ExportParams{Target: record.TargetRemainingSec, From: at(11, 1, 0, 0), To: at(12, 1, 0, 0), AsOf: at(12, 1, 0, 0)}
	if _, _, err := eval.Export(src, mixed, ok); !errors.Is(err, eval.ErrBadParams) {
		t.Errorf("recorded and reconstructed together: err = %v, want ErrBadParams", err)
	}
}

func TestAnEmptyExportIsAValidBundle(t *testing.T) {
	e := asoftest.New(t)
	b, ex, err := eval.Export(load(t, e), nil, eval.ExportParams{Target: record.TargetPieceCost, From: at(11, 1, 0, 0), To: at(12, 1, 0, 0), AsOf: at(12, 1, 0, 0)})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Tasks) != 0 || len(b.Trials) != 0 || len(b.References) != 0 || len(lines(t, b.Suite)) != 1 || ex.Counts != (eval.Counts{}) {
		t.Errorf("bundle %+v, extras %+v", b, ex)
	}
	validateBundle(t, b)
}

// comparedIn is the predictor pairs the suite of a bundle compares.
func comparedIn(t *testing.T, b eval.Bundle) any {
	t.Helper()
	var suite map[string]any
	if err := json.Unmarshal(b.Suite, &suite); err != nil {
		t.Fatal(err)
	}
	report := suite["report"].(map[string]any)
	if (report["compare"] == nil) != (report["compare_metrics"] == nil) {
		t.Errorf("compare %v and compare_metrics %v must come together", report["compare"], report["compare_metrics"])
	}
	return report["compare"]
}

// recordedHistory is asoftest.History captured up to its end, with its forecasts.
func recordedHistory(t *testing.T) (*asof.Source, []record.Forecast) {
	t.Helper()
	e := asoftest.New(t)
	asoftest.History(e)
	src := load(t, e)
	es := openRecords(t)
	captureEverything(t, src, es, asoftest.HistoryAsOf)
	fs, err := es.List(record.Filter{Provenance: record.ProvenanceRecorded})
	if err != nil {
		t.Fatal(err)
	}
	return src, fs
}

func TestTheSuiteComparesOnlyPredictorsThatHaveTrials(t *testing.T) {
	src, fs := recordedHistory(t)
	export := func(target string, forecasts []record.Forecast, p eval.ExportParams) eval.Bundle {
		t.Helper()
		p.Target = target
		b, _, err := eval.Export(src, forecasts, p)
		if err != nil {
			t.Fatal(err)
		}
		validateBundle(t, b)
		return b
	}
	only := func(predictor string) []record.Forecast {
		var out []record.Forecast
		for _, f := range fs {
			if f.Predictor == predictor {
				out = append(out, f)
			}
		}
		return out
	}

	both := comparedIn(t, export(record.TargetRemainingSec, fs, november))
	if want := []any{[]any{"delivery.expected_finish@1", "delivery.remaining@2"}}; !reflect.DeepEqual(both, want) {
		t.Errorf("finish suite compares %v, want %v", both, want)
	}
	for name, b := range map[string]eval.Bundle{
		"a window with no forecasts":         export(record.TargetRemainingSec, fs, eval.ExportParams{From: at(10, 1, 0, 0), To: at(11, 1, 0, 0), AsOf: asoftest.HistoryAsOf}),
		"no forecasts at all":                export(record.TargetRemainingSec, nil, november),
		"only the current finish forecast":   export(record.TargetRemainingSec, only("delivery.expected_finish"), november),
		"only the stage-aware forecast":      export(record.TargetRemainingSec, only("delivery.remaining"), november),
		"recorded piece costs, no re-priced": export(record.TargetPieceCost, fs, november),
		"recorded request costs":             export(record.TargetRequestCost, fs, november),
	} {
		if got := comparedIn(t, b); got != nil {
			t.Errorf("%s: the suite compares %v, want nothing", name, got)
		}
	}
}

// trialsOf is the trials of a task, with each one's variant, horizon and pair tag ("" when it has
// none).
type trialInfo struct{ variant, horizon, pair string }

func trialsOf(t *testing.T, b eval.Bundle, task string) []trialInfo {
	t.Helper()
	var out []trialInfo
	for _, tr := range lines(t, b.Trials) {
		if tr["task_id"] != task {
			continue
		}
		tags := tr["tags"].(map[string]any)
		pair, _ := tags["pair"].(string)
		out = append(out, trialInfo{tr["variant"].(string), tags["horizon"].(string), pair})
	}
	return out
}

func TestEachPredictorHasItsOwnHeadlineEstimateAndTheHeadlinesArePaired(t *testing.T) {
	src, fs := recordedHistory(t)
	var base []record.Forecast
	for _, f := range fs {
		if f.Target == record.TargetPieceCost && f.WorkID == "w5" && f.PieceID == "p2" {
			base = append(base, f)
		}
	}
	if len(base) < 2 {
		t.Fatalf("want at least two recorded forecasts of w5 p2, have %d", len(base))
	}
	// A re-priced forecast made only after the piece started: for its predictor it is the only
	// estimate, so it is that predictor's headline although the recorded one has an earlier headline.
	late := base[len(base)-1]
	late.ID, late.Predictor, late.PredictorVersion = 9000, predict.RepricedPieceCost.Name, predict.RepricedPieceCost.Version
	p := november
	p.Target = record.TargetPieceCost
	b, _, err := eval.Export(src, append(base, late), p)
	if err != nil {
		t.Fatal(err)
	}
	headlines, revised := map[string]int{}, 0
	for _, tr := range trialsOf(t, b, "w5|p2|piece_cost_usd") {
		switch {
		case tr.horizon == "at_start" && tr.pair == "at_start":
			headlines[tr.variant]++
		case tr.horizon == "revised" && tr.pair == "":
			revised++
		default:
			t.Errorf("trial %+v: a headline pairs on its horizon, a revised estimate on nothing", tr)
		}
	}
	if want := map[string]int{"factory.estimate@1": 1, "factory.estimate.current_table@1": 1}; !reflect.DeepEqual(headlines, want) || revised != len(base)-1 {
		t.Errorf("headlines %v and %d revised, want %v and %d", headlines, revised, want, len(base)-1)
	}
	if got, want := comparedIn(t, b), []any{[]any{"factory.estimate@1", "factory.estimate.current_table@1"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("compares %v, want %v", got, want)
	}
	validateBundle(t, b)
}

func TestFinishForecastsStillPairOnTheirTrigger(t *testing.T) {
	p := november
	p.Target = record.TargetRemainingSec
	b, _ := historyExport(t, p)
	for _, tr := range lines(t, b.Trials) {
		if pair, _ := tr["tags"].(map[string]any)["pair"].(string); pair != "created" && !strings.HasPrefix(pair, "ledger:") {
			t.Fatalf("finish trial %v pairs on %q, want its trigger", tr["id"], pair)
		}
	}
}

// repriced is a backtest of the re-priced estimate over November, with its run's forecasts.
func repriced(t *testing.T, src *asof.Source, es *record.Store) []record.Forecast {
	t.Helper()
	res, err := eval.Backtest(src, es, eval.BacktestParams{From: at(11, 1, 0, 0), To: at(12, 1, 0, 0), AsOf: asoftest.HistoryAsOf,
		Predictors: []string{predict.RepricedPieceCost.Name},
		CostTable:  &predict.CurrentTable{Estimates: factory.DefaultEstimates(), Prices: factory.CatalogPrices{}}}, asoftest.HistoryAsOf)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := es.List(record.Filter{RunID: res.Run.ID})
	if err != nil || len(fs) == 0 {
		t.Fatalf("the backtest's forecasts: %d, %v", len(fs), err)
	}
	return fs
}

func variantsOf(t *testing.T, b eval.Bundle) map[any]bool {
	t.Helper()
	out := map[any]bool{}
	for _, tr := range lines(t, b.Trials) {
		out[tr["variant"]] = true
	}
	return out
}

func TestABacktestsReEstimatesAreComparedWithTheRecordedOnes(t *testing.T) {
	e := asoftest.New(t)
	asoftest.History(e)
	src := load(t, e)
	es := openRecords(t)
	captureEverything(t, src, es, asoftest.HistoryAsOf)
	recorded, err := es.List(record.Filter{Provenance: record.ProvenanceRecorded})
	if err != nil {
		t.Fatal(err)
	}
	run := repriced(t, src, es)
	p := november
	p.Target = record.TargetPieceCost

	// Alone, a backtest's bundle has one variant and nothing to compare.
	alone, _, err := eval.Export(src, run, p)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[any]bool{"factory.estimate.current_table@1": true}; !reflect.DeepEqual(variantsOf(t, alone), want) || comparedIn(t, alone) != nil {
		t.Errorf("alone: variants %v, compares %v", variantsOf(t, alone), comparedIn(t, alone))
	}

	// With the recorded estimates of the same pieces as the baseline, the pair is compared and each
	// predictor has exactly one headline estimate per piece.
	var baseline []record.Forecast
	for _, f := range recorded {
		if f.Target == record.TargetPieceCost {
			baseline = append(baseline, f)
		}
	}
	both, _, err := eval.Export(src, append(baseline, run...), p)
	if err != nil {
		t.Fatal(err)
	}
	want := map[any]bool{"factory.estimate@1": true, "factory.estimate.current_table@1": true}
	if !reflect.DeepEqual(variantsOf(t, both), want) {
		t.Errorf("variants %v, want %v", variantsOf(t, both), want)
	}
	if got, want := comparedIn(t, both), []any{[]any{"factory.estimate@1", "factory.estimate.current_table@1"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("compares %v, want %v", got, want)
	}
	perTask := map[string]map[string]int{}
	for _, tr := range lines(t, both.Trials) {
		if tr["tags"].(map[string]any)["horizon"] == "at_start" {
			task := tr["task_id"].(string)
			if perTask[task] == nil {
				perTask[task] = map[string]int{}
			}
			perTask[task][tr["variant"].(string)]++
		}
	}
	for task, counts := range perTask {
		if counts["factory.estimate@1"] != 1 || (counts["factory.estimate.current_table@1"] > 1) {
			t.Errorf("%s: headlines per predictor %v, want one each", task, counts)
		}
	}
	validateBundle(t, both)
}

func TestAPredictorIsNeverScoredFromTwoSources(t *testing.T) {
	e := asoftest.New(t)
	asoftest.History(e)
	src := load(t, e)
	es := openRecords(t)
	captureEverything(t, src, es, asoftest.HistoryAsOf)
	recorded, err := es.List(record.Filter{Provenance: record.ProvenanceRecorded, Target: record.TargetPieceCost})
	if err != nil {
		t.Fatal(err)
	}
	run := repriced(t, src, es)
	p := november
	p.Target = record.TargetPieceCost

	twice := append([]record.Forecast(nil), recorded...)
	again := recorded[0]
	again.ID, again.Provenance, again.RunID = 99999, record.ProvenanceReconstructed, "somerun"
	twice = append(twice, again)
	if _, _, err := eval.Export(src, twice, p); !errors.Is(err, eval.ErrBadParams) || !strings.Contains(err.Error(), "factory.estimate@1") {
		t.Errorf("one predictor recorded and reconstructed: err = %v, want ErrBadParams naming it", err)
	}
	otherRun := append([]record.Forecast(nil), run...)
	extra := run[0]
	extra.ID, extra.RunID = 99998, "anotherrun"
	otherRun = append(otherRun, extra)
	if _, _, err := eval.Export(src, otherRun, p); !errors.Is(err, eval.ErrBadParams) {
		t.Errorf("one predictor from two runs: err = %v, want ErrBadParams", err)
	}
}
