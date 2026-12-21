package kit

import (
	"encoding/csv"
	"encoding/json"
	"math"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/eval"
	"github.com/nickreck/guild/internal/eval/asof"
	"github.com/nickreck/guild/internal/eval/asof/asoftest"
	"github.com/nickreck/guild/internal/eval/predict"
	"github.com/nickreck/guild/internal/eval/record"
)

// november is the window of asoftest.History and october the one before it.
var november = Window{Period: "month", From: asoftest.T(11, 1, 0, 0), To: asoftest.T(12, 1, 0, 0),
	PreviousFrom: asoftest.T(10, 1, 0, 0), PreviousTo: asoftest.T(11, 1, 0, 0)}

// history is the scripted November loaded as a source, with forecasts captured the way the daemon
// does it: for every request, at every moment anything happened.
func history(t *testing.T) (*asof.Source, *record.Store) {
	t.Helper()
	e := asoftest.New(t)
	asoftest.History(e)
	src, err := asof.Load(e.Store)
	if err != nil {
		t.Fatal(err)
	}
	es, err := record.Open(filepath.Join(t.TempDir(), "eval.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { es.Close() })
	until := src.At(asoftest.HistoryAsOf)
	seen := map[time.Time]bool{}
	var moments []time.Time
	for _, id := range src.RequestIDs() {
		r, _ := until.Request(id)
		times := []time.Time{r.CreatedAt}
		for _, en := range until.Entries(id) {
			times = append(times, en.At)
		}
		for _, at := range times {
			if !seen[at] {
				seen[at] = true
				moments = append(moments, at)
			}
		}
	}
	sort.Slice(moments, func(i, j int) bool { return moments[i].Before(moments[j]) })
	for _, at := range moments {
		for _, id := range src.RequestIDs() {
			if _, ok := src.At(at).Request(id); ok {
				if _, err := eval.Capture(src, es, id, at); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	return src, es
}

func recorded() record.Filter { return record.Filter{Provenance: record.ProvenanceRecorded} }

func TestPeriodWindowIsThePeriodAndTheOneBefore(t *testing.T) {
	now := time.Date(2026, 12, 20, 15, 0, 0, 0, time.Local)
	w, err := PeriodWindow("", 0, now)
	if err != nil {
		t.Fatal(err)
	}
	local := func(m time.Month, d int) time.Time { return time.Date(2026, m, d, 0, 0, 0, 0, time.Local) }
	if w.Period != "month" || !w.From.Equal(local(12, 1)) || !w.To.Equal(local(12, 1).AddDate(0, 1, 0)) ||
		!w.PreviousFrom.Equal(local(11, 1)) || !w.PreviousTo.Equal(local(12, 1)) {
		t.Errorf("month window = %+v", w)
	}
	w, err = PeriodWindow("week", 2, now)
	if err != nil || !w.To.Equal(local(12, 14).AddDate(0, 0, -7)) || !w.PreviousTo.Equal(w.From) {
		t.Errorf("week page 2 = %+v, %v", w, err)
	}
	if _, err := PeriodWindow("fortnight", 0, now); err == nil || !strings.Contains(err.Error(), "fortnight") {
		t.Errorf("an unknown period gave %v, want an error naming it", err)
	}
}

func variant(t *testing.T, tr TargetReport, name string) VariantReport {
	t.Helper()
	for _, v := range tr.Report.Variants {
		if v.Variant == name {
			return v
		}
	}
	t.Fatalf("%s has no variant %s: %+v", tr.Target, name, tr.Report.Variants)
	return VariantReport{}
}

func near(t *testing.T, what string, got *float64, want float64) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > 1e-5*math.Max(1, math.Abs(want)) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestTheReportOfAMonthOfRecordedForecasts(t *testing.T) {
	needPython(t)
	isolate(t)
	src, es := history(t)
	ev, err := Evaluate(Runner{}, src, es, recorded(), november, asoftest.HistoryAsOf)
	if err != nil {
		t.Fatal(err)
	}
	r := ev.Report
	if r.Period != "month" || r.From != "2026-11-01" || r.To != "2026-11-30" || r.PreviousFrom != "2026-10-01" || r.PreviousTo != "2026-10-31" ||
		r.AsOf != "2026-11-12T12:00:00Z" || r.Provenance != "recorded" {
		t.Errorf("report header = %+v", r)
	}
	var names []string
	for _, tr := range r.Targets {
		names = append(names, tr.Target)
	}
	if want := []string{"remaining_sec", "request_cost_usd", "piece_cost_usd"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("targets %v, want %v", names, want)
	}

	// Finish forecasts: h4 and w5 were delivered with forecasts. Their errors (predicted minus actual,
	// seconds) average -16875 for the current forecast, as the golden report says.
	finish := r.Targets[0]
	current := variant(t, finish, "delivery.expected_finish@1")
	if current.Overall.NUnits != 4 || current.Overall.NPending != 4 || current.Overall.Forecast.NUnits != 2 || !current.Overall.LowSample {
		t.Errorf("current finish forecast: %+v", current.Overall)
	}
	near(t, "bias", current.Overall.Forecast.Bias, -16875)
	near(t, "mae", current.Overall.Forecast.MAE, 16875)
	if len(finish.Report.Variants) != 2 || len(finish.Previous) != 0 {
		t.Errorf("finish variants %d, previous %v", len(finish.Report.Variants), finish.Previous)
	}
	if c := finish.Report.Comparisons; len(c) != 3 || c[0].Metric != "abs_error" || c[0].WinsB != 2 || c[0].NUnits != 2 || !c[0].LowSample {
		t.Errorf("comparisons %+v", c)
	}
	if len(current.By["horizon"]) == 0 {
		t.Error("no breakdown by the stage the forecast was made at")
	}

	// Cost: estimates 1, 1.5 and 1.5 against actuals 3, 4.5 and 6.25 (h3 and h4 cost nothing and have
	// no ratio): the typical ratio is the geometric mean of 1/3, 1/3 and 0.24.
	request := variant(t, r.Targets[1], "factory.estimate@1")
	near(t, "typical ratio", request.Overall.Forecast.TypicalRatio, 0.2987603)
	if request.Overall.Forecast.NUnitsRatio != 3 {
		t.Errorf("units with a ratio = %d, want 3", request.Overall.Forecast.NUnitsRatio)
	}
	if want := (eval.CostGap{Requests: 5, EstimateUSD: 1.42, ActualUSD: 2.75, BuildingUSD: 1.45, ReworkUSD: 1.1, PlanningUSD: 0.2}); r.CostGap == nil || *r.CostGap != want {
		t.Errorf("cost gap %+v, want %+v", r.CostGap, want)
	}
	if want := (eval.Counts{Delivered: 2, OpenPending: 2, CancelledExcluded: 1, NoForecast: 3}); r.Counts != want {
		t.Errorf("counts %+v, want %+v", r.Counts, want)
	}
	if want := []string{
		"3 requests have no finish forecast, usually because they started before forecasts were recorded.",
		"2 requests are still in progress: their forecasts are scored when they finish, except those already known to have been missed.",
		"1 request was cancelled and left out of every number.",
	}; !reflect.DeepEqual(r.Notes, want) {
		t.Errorf("notes %q, want %q", r.Notes, want)
	}
}

func TestThePreviousPeriodCarriesOverallNumbersOnly(t *testing.T) {
	needPython(t)
	isolate(t)
	src, es := history(t)
	// Looking at October, which holds nothing, November is the period before.
	october := Window{Period: "month", From: november.PreviousFrom, To: november.PreviousTo, PreviousFrom: november.From, PreviousTo: november.To}
	ev, err := Evaluate(Runner{}, src, es, recorded(), october, asoftest.HistoryAsOf)
	if err != nil {
		t.Fatal(err)
	}
	finish := ev.Report.Targets[0]
	if len(finish.Report.Variants) != 0 {
		t.Errorf("October has finish variants %v", finish.Report.Variants)
	}
	var got []string
	for _, p := range finish.Previous {
		got = append(got, p.Variant)
		if p.Overall.Forecast == nil {
			t.Errorf("previous %s has no forecast numbers", p.Variant)
		}
	}
	if want := []string{"delivery.expected_finish@1", "delivery.remaining@2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("previous variants %v, want %v", got, want)
	}
	near(t, "previous bias", finish.Previous[0].Overall.Forecast.Bias, -16875)
}

func TestAnEmptyPeriodAndABundleOfOnePredictorAreValidReports(t *testing.T) {
	needPython(t)
	isolate(t)
	src, es := history(t)
	empty, err := Evaluate(Runner{}, src, es, recorded(), Window{Period: "month", From: asoftest.T(2, 1, 0, 0), To: asoftest.T(3, 1, 0, 0),
		PreviousFrom: asoftest.T(1, 1, 0, 0), PreviousTo: asoftest.T(2, 1, 0, 0)}, asoftest.HistoryAsOf)
	if err != nil {
		t.Fatalf("an empty period: %v", err)
	}
	for _, tr := range empty.Report.Targets {
		if len(tr.Report.Variants) != 0 || len(tr.Report.Comparisons) != 0 || len(tr.Previous) != 0 {
			t.Errorf("%s of an empty period: %+v", tr.Target, tr)
		}
	}
	if empty.Report.CostGap != nil {
		t.Errorf("an empty period has a cost gap %+v", empty.Report.CostGap)
	}

	one := recorded()
	one.Predictor = "delivery.expected_finish"
	single, err := Evaluate(Runner{}, src, es, one, november, asoftest.HistoryAsOf)
	if err != nil {
		t.Fatalf("one predictor: %v", err)
	}
	finish := single.Report.Targets[0]
	if len(finish.Report.Variants) != 1 || len(finish.Report.Comparisons) != 0 {
		t.Errorf("one predictor: variants %v, comparisons %v", finish.Report.Variants, finish.Report.Comparisons)
	}
}

func TestTheReportHasNoNullLists(t *testing.T) {
	needPython(t)
	isolate(t)
	src, es := history(t)
	ev, err := Evaluate(Runner{}, src, es, record.Filter{Provenance: record.ProvenanceRecorded, WorkID: "nobody"}, november, asoftest.HistoryAsOf)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(ev.Report)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"targets":[`, `"previous":[]`, `"variants":[]`, `"comparisons":[]`, `"notes":[`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("the report lacks %s: %s", key, raw)
		}
	}
	if strings.Contains(string(raw), `"notes":null`) || strings.Contains(string(raw), `"targets":null`) {
		t.Errorf("the report has a null list: %s", raw)
	}
}

func TestABacktestsReconstructedForecastsAreScoredApart(t *testing.T) {
	needPython(t)
	isolate(t)
	src, es := history(t)
	res, err := eval.Backtest(src, es, eval.BacktestParams{From: november.From, To: november.To, AsOf: asoftest.HistoryAsOf,
		Predictors: []string{predict.ExpectedFinish.Name, predict.RemainingByMilestone.Name}}, asoftest.HistoryAsOf)
	if err != nil {
		t.Fatal(err)
	}
	ev, err := Evaluate(Runner{}, src, es, record.Filter{Provenance: record.ProvenanceReconstructed, RunID: res.Run.ID}, november, asoftest.HistoryAsOf)
	if err != nil {
		t.Fatal(err)
	}
	if ev.Report.Provenance != "reconstructed" {
		t.Errorf("provenance = %q", ev.Report.Provenance)
	}
	finish := ev.Report.Targets[0]
	if len(finish.Report.Variants) != 2 {
		t.Fatalf("a backtest of both finish predictors gave %d variants", len(finish.Report.Variants))
	}
	if cost := ev.Report.Targets[1]; len(cost.Report.Variants) != 0 {
		t.Errorf("a backtest of finish forecasts has cost variants %v", cost.Report.Variants)
	}
	csvText, err := ev.CSV()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(csvText, "factory.estimate") {
		t.Error("the backtest's rows include recorded cost forecasts")
	}
}

func parseCSV(t *testing.T, ev Evaluation) [][]string {
	t.Helper()
	text, err := ev.CSV()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(strings.NewReader(text)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestTheCSVHasOneRowPerScoredForecast(t *testing.T) {
	needPython(t)
	isolate(t)
	src, es := history(t)
	ev, err := Evaluate(Runner{}, src, es, recorded(), november, asoftest.HistoryAsOf)
	if err != nil {
		t.Fatal(err)
	}
	rows := parseCSV(t, ev)
	if !reflect.DeepEqual(rows[0], csvHeader) {
		t.Fatalf("header %v", rows[0])
	}
	finish := 0
	byKey := map[string][]string{}
	for _, row := range rows[1:] {
		if len(row) != len(csvHeader) {
			t.Fatalf("row %v has %d fields, want %d", row, len(row), len(csvHeader))
		}
		if row[2] == "remaining_sec" {
			finish++
		}
		byKey[strings.Join([]string{row[0], row[2], row[3], row[5]}, " ")] = row
	}
	// 35 finish forecasts (both predictors) are in the golden bundle.
	if finish != 35 {
		t.Errorf("%d finish rows, want 35", finish)
	}
	// h4's first forecast: planning stage, P50 7 h and P85 9 h left, the request took 16 h.
	want := []string{"h4", "", "remaining_sec", "delivery.expected_finish", "1", "2026-11-05T09:00:00Z", "created", "planning", "", "", "", "25200", "32400", "final", "57600", "-32400"}
	if got := byKey["h4 remaining_sec delivery.expected_finish 2026-11-05T09:00:00Z"]; !reflect.DeepEqual(got, want) {
		t.Errorf("h4 row %v, want %v", got, want)
	}
	// w6 is still open: its actual is not known and there is no error yet.
	var pending []string
	for _, row := range rows[1:] {
		if row[0] == "w6" && row[2] == "remaining_sec" {
			pending = row
			break
		}
	}
	if pending == nil || pending[13] != "pending" || pending[14] != "" || pending[15] != "" {
		t.Errorf("w6 row %v: want status pending with no actual and no error", pending)
	}
	// A request cost forecast has its range and a point.
	for _, row := range rows[1:] {
		if row[2] == "request_cost_usd" && row[0] == "h1" {
			if row[8] != "1" || row[9] != "0.6" || row[10] != "2" || row[13] != "final" || row[14] != "3" || row[15] != "-2" {
				t.Errorf("h1 request cost row %v", row)
			}
		}
	}
}

func TestTheCSVOfNothingIsTheHeader(t *testing.T) {
	text, err := Evaluation{}.CSV()
	if err != nil || text != strings.Join(csvHeader, ",")+"\n" {
		t.Errorf("CSV = %q, %v", text, err)
	}
}

func TestNotesSayWhatTheCountsLeaveOut(t *testing.T) {
	for _, tc := range []struct {
		name        string
		counts      eval.Counts
		none, ofRun bool
		want        []string
	}{
		{"nothing to say", eval.Counts{Delivered: 4}, false, false, []string{}},
		{"no forecasts yet", eval.Counts{}, true, false, []string{"No forecasts have been recorded yet. They are recorded as requests make progress; a backtest replays earlier history to show how forecasts made then would have done."}},
		{"a backtest with nothing", eval.Counts{NoForecast: 3}, true, true, []string{"This backtest made no forecasts."}},
		{"one of each", eval.Counts{NoForecast: 1, OpenPending: 1, CancelledExcluded: 1, UnpricedExcluded: 1}, false, false, []string{
			"1 request has no finish forecast, usually because it started before forecasts were recorded.",
			"1 request is still in progress: their forecasts are scored when they finish, except those already known to have been missed.",
			"1 request was cancelled and left out of every number.",
			"1 request is left out of the cost numbers because some of the work has no price.",
		}},
	} {
		if got := notes(tc.counts, tc.none, tc.ofRun); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: notes %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestTheExportedRowsAreCheckedBeforeTheyAreUsed(t *testing.T) {
	known := map[int64]record.Forecast{7: {ID: 7, WorkID: "w"}}
	for name, b := range map[string]eval.Bundle{
		"a trial that is not JSON":        {Trials: []byte("{nope\n")},
		"a trial id that is not a number": {Trials: []byte(`{"id":"x","tags":{}}` + "\n")},
		"a trial of no recorded forecast": {Trials: []byte(`{"id":"8","tags":{}}` + "\n")},
		"a reference that is not JSON":    {Trials: []byte(`{"id":"7","tags":{}}` + "\n"), References: []byte("[\n")},
	} {
		if _, err := rowsOf(b, Scores{}, known); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
