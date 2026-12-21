package cli

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/daemon"
	"github.com/nickreck/guild/internal/eval"
	"github.com/nickreck/guild/internal/eval/kit"
	"github.com/nickreck/guild/internal/eval/predict"
	"github.com/nickreck/guild/internal/ipc"
	"github.com/nickreck/guild/internal/paths"
)

func f64(v float64) *float64 { return &v }

// hitStats are the stats of a 0-or-1 score that was 1 for hit of n requests.
func hitStats(hit, n int) kit.ScoreStats {
	return kit.ScoreStats{Mean: f64(float64(hit) / float64(n)), N: n, NUnits: n}
}

// costTarget is a cost report in which requests cost 1.4 times their estimate (a typical ratio of
// estimate over actual of 1/1.4) and 7 of 12 landed inside the range.
func costTarget(target, variant string, units int, lowSample bool) kit.TargetReport {
	g := kit.ScoreGroup{NUnits: units, LowSample: lowSample,
		Forecast: &kit.ForecastMetrics{TypicalRatio: f64(1 / 1.4), NUnitsRatio: units},
		Scores:   map[string]kit.ScoreStats{"interval_hit": hitStats(7, units)}}
	return kit.TargetReport{Target: target, Report: kit.Report{Variants: []kit.VariantReport{{Variant: variant, Overall: g}}}}
}

func finishTarget() kit.TargetReport {
	horizon := []kit.ScoreGroup{
		{Key: "planning", Forecast: &kit.ForecastMetrics{NUnits: 11, MAE: f64(2 * 86400)}},
		{Key: "awaiting_approval", Forecast: &kit.ForecastMetrics{NUnits: 0}},
		{Key: "building_late", Forecast: &kit.ForecastMetrics{NUnits: 4, MAE: f64(3 * 3600)}},
	}
	g := kit.ScoreGroup{NUnits: 11, Forecast: &kit.ForecastMetrics{NUnits: 11, Bias: f64(86400), MAE: f64(1.5 * 86400)},
		Scores: map[string]kit.ScoreStats{"q50_hit": hitStats(6, 11), "q85_hit": hitStats(9, 11)}}
	return kit.TargetReport{Target: "remaining_sec", Report: kit.Report{
		Variants: []kit.VariantReport{
			{Variant: "delivery.expected_finish@1", Overall: g, By: map[string][]kit.ScoreGroup{"horizon": horizon}},
			{Variant: "delivery.remaining@2", Overall: g},
		},
		Comparisons: []kit.Comparison{
			{A: "delivery.expected_finish@1", B: "delivery.remaining@2", Metric: "q50_pinball", NUnits: 11, WinsB: 1},
			{A: "delivery.expected_finish@1", B: "delivery.remaining@2", Metric: "abs_error", NUnits: 11, WinsB: 8, LossesB: 2, Ties: 1},
		}}}
}

func fixtureReport() kit.ForecastReport {
	return kit.ForecastReport{Period: "month", From: "2026-11-01", To: "2026-11-30", Provenance: "recorded",
		Targets: []kit.TargetReport{finishTarget(), costTarget("request_cost_usd", "factory.estimate@1", 12, false), costTarget("piece_cost_usd", "factory.estimate@1", 30, false)},
		CostGap: &eval.CostGap{Requests: 12, EstimateUSD: 10, ActualUSD: 14, BuildingUSD: 8, ReworkUSD: 3, PlanningUSD: 2, CheckingUSD: 1, AfterDeliveryUSD: 0.5},
		Counts:  eval.Counts{Delivered: 11, OpenPending: 2, CancelledExcluded: 1},
		Notes:   []string{"2 requests are still in progress."}}
}

func TestTheForecastReportIsPlainSentencesWithSampleSizes(t *testing.T) {
	var b strings.Builder
	printForecasts(&b, fixtureReport())
	out := b.String()
	for _, want := range []string{
		"Forecast accuracy, 2026-11-01 to 2026-11-30 (month), recorded forecasts",
		"Cost: requests came in at 1.4x the estimate (12 requests). 7 of 12 landed inside the range.",
		"Cost of tasks: tasks came in at 1.4x the estimate (30 requests). 7 of 30 landed inside the range.",
		"Finish date: the likely finish date held for 6 of 11 requests; the latest date held for 9 of 11.",
		"On average a forecast was 1.5 days off, usually later than the real finish (11 requests).",
		"planning             off by 2.0 days on average (11 requests)",
		"awaiting approval    no finished requests yet",
		"building late        off by 3.0h on average (4 requests)",
		"closer to the real finish than the current one for 8 of 11 requests (further for 2, the same for 1).",
		"Estimate against actual, per request (12 requests): estimated $10.00, spent $14.00 (building $8.00, redoing work $3.00, planning $2.00, checking $1.00). A further $0.50 was spent after delivery and is not counted.",
		"Note: 2 requests are still in progress.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	for _, bad := range []string{"e+", "NaN", "<nil>", "0x"} {
		if strings.Contains(out, bad) {
			t.Errorf("the text contains %q:\n%s", bad, out)
		}
	}
}

func TestTheForecastTextCoversTheEdges(t *testing.T) {
	// Nothing finished yet, a reconstructed set and a single request.
	empty := kit.ForecastReport{Period: "week", From: "2026-11-02", To: "2026-11-08", Provenance: "reconstructed", Targets: []kit.TargetReport{
		{Target: "remaining_sec"}, {Target: "request_cost_usd"}, {Target: "piece_cost_usd"}}}
	var b strings.Builder
	printForecasts(&b, empty)
	for _, want := range []string{"(week), forecasts reconstructed by a backtest", "Cost: no requests with a known cost and an estimate yet.",
		"Cost of tasks: no tasks with a known cost and an estimate yet.", "Finish date: no finished requests with a forecast yet."} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("empty report lacks %q:\n%s", want, b.String())
		}
	}
	if strings.Contains(b.String(), "Estimate against actual") {
		t.Errorf("an empty report has a cost gap:\n%s", b.String())
	}

	low := fixtureReport()
	low.Targets[1] = costTarget("request_cost_usd", "factory.estimate@1", 1, true)
	low.Targets[0].Report.Variants[0].Overall.LowSample = true
	low.Targets[0].Report.Comparisons[1].LowSample = true
	low.CostGap = &eval.CostGap{Requests: 1, EstimateUSD: 1, ActualUSD: 2}
	low.Targets[0].Report.Variants[0].Overall.Forecast.Bias = f64(-3600)
	b.Reset()
	printForecasts(&b, low)
	for _, want := range []string{"came in at 1.4x the estimate (1 request). 7 of 1 landed", "Too few requests to be sure.", "usually earlier than the real finish",
		"Estimate against actual, per request (1 request)"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("low-sample report lacks %q:\n%s", want, b.String())
		}
	}
	if strings.Contains(b.String(), "after delivery") {
		t.Errorf("no spend after delivery, yet:\n%s", b.String())
	}

	exact := fixtureReport()
	exact.Targets[0].Report.Variants[0].Overall.Forecast.Bias = f64(0)
	b.Reset()
	printForecasts(&b, exact)
	if !strings.Contains(b.String(), "neither earlier nor later") {
		t.Errorf("a zero bias:\n%s", b.String())
	}
}

func TestACostRatioThatIsNotAboveZeroIsNotShown(t *testing.T) {
	for _, ratio := range []float64{0, -0.5, math.NaN()} {
		target := costTarget("request_cost_usd", "factory.estimate@1", 12, false)
		target.Report.Variants[0].Overall.Forecast.TypicalRatio = f64(ratio)
		got := costSentence("Cost", "requests", target, predict.RecordedRequestCost)
		if got != "Cost: no requests with a known cost and an estimate yet." {
			t.Errorf("ratio %v: %q", ratio, got)
		}
	}
}

func TestForecastCommandsRefuseBadFlags(t *testing.T) {
	for _, args := range [][]string{{"--fortnight"}, {"-p"}, {"-p", "x"}, {"--csv", "--json"}, {"--run"}} {
		if err := forecastsCmd(args); err != errUsage {
			t.Errorf("analytics forecasts %v: err = %v, want a usage error", args, err)
		}
	}
	for _, args := range [][]string{{"--fortnight"}, {"--from"}, {"--to"}, {"--predictor"}, {"--run"}, {"--list", "--run", "x"}, {"--list", "--from", "2026-11-01"},
		{"--run", "x", "--predictor", "delivery.remaining"}} {
		if err := backtestCmd(args); err != errUsage {
			t.Errorf("analytics backtest %v: err = %v, want a usage error", args, err)
		}
	}
}

// fakeDaemon serves the forecast routes on the daemon's socket and records what it was asked.
type fakeForecastDaemon struct {
	mu    sync.Mutex
	asked []string
	body  string
}

func (f *fakeForecastDaemon) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.asked...)
}

func startForecastDaemon(t *testing.T) *fakeForecastDaemon {
	t.Helper()
	home, err := os.MkdirTemp("", "g")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("GUILD_HOME", home)
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	f := &fakeForecastDaemon{}
	ln, err := ipc.Listen(paths.Socket())
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	record := func(r *http.Request) {
		f.mu.Lock()
		f.asked = append(f.asked, r.Method+" "+r.URL.RequestURI())
		f.mu.Unlock()
	}
	mux.HandleFunc("GET /v1/analytics/forecasts", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		if r.URL.Query().Get("format") == "csv" {
			w.Header().Set("Content-Type", "text/csv")
			_, _ = io.WriteString(w, "work_id,target\nw1,remaining_sec\n")
			return
		}
		_ = json.NewEncoder(w).Encode(fixtureReport())
	})
	one := daemon.BacktestRun{ID: "0123456789abcdef", CreatedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), From: "1970-01-01T00:00:00Z", To: "2026-12-20T00:00:00Z",
		Predictors: []string{"delivery.expected_finish", "delivery.remaining"}, Forecasts: 40, Requests: 8, NoLedger: 2}
	mux.HandleFunc("POST /v1/eval/backtests", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		raw, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.body = string(raw)
		f.mu.Unlock()
		inserted := 40
		run := one
		run.Inserted = &inserted
		_ = json.NewEncoder(w).Encode(run)
	})
	mux.HandleFunc("GET /v1/eval/backtests", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		_ = json.NewEncoder(w).Encode(daemon.BacktestList{Runs: []daemon.BacktestRun{one}})
	})
	mux.HandleFunc("GET /v1/eval/backtests/{id}", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		if r.PathValue("id") != one.ID {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":"there is no such backtest"}`)
			return
		}
		_ = json.NewEncoder(w).Encode(one)
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return f
}

// stdout runs fn and returns what it printed to the standard output.
func stdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() {
		out, _ := io.ReadAll(r)
		done <- string(out)
	}()
	runErr := fn()
	os.Stdout = saved
	w.Close()
	out := <-done
	r.Close()
	return out, runErr
}

func TestForecastsCommandPrintsTextJSONAndCSV(t *testing.T) {
	f := startForecastDaemon(t)
	out, err := stdout(t, func() error { return forecastsCmd([]string{"--month", "-p", "1"}) })
	if err != nil || !strings.Contains(out, "Cost: requests came in at 1.4x the estimate (12 requests).") {
		t.Fatalf("text: %v\n%s", err, out)
	}
	out, err = stdout(t, func() error { return forecastsCmd([]string{"--json"}) })
	var rep kit.ForecastReport
	if err != nil || json.Unmarshal([]byte(out), &rep) != nil || rep.Period != "month" || len(rep.Targets) != 3 {
		t.Fatalf("json: %v\n%s", err, out)
	}
	out, err = stdout(t, func() error { return forecastsCmd([]string{"--csv", "--run", "abc"}) })
	if err != nil || out != "work_id,target\nw1,remaining_sec\n" {
		t.Fatalf("csv: %v %q", err, out)
	}
	want := []string{"GET /v1/analytics/forecasts?page=1&period=month", "GET /v1/analytics/forecasts?", "GET /v1/analytics/forecasts?format=csv&run=abc"}
	if got := f.requests(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("asked %q, want %q", got, want)
	}
}

func TestForecastsCommandReportsTheDaemonsError(t *testing.T) {
	home, err := os.MkdirTemp("", "g")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("GUILD_HOME", home)
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	ln, err := ipc.Listen(paths.Socket())
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"error":"Forecast reports need Python 3.9 or newer (python3), and it was not found."}`)
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	if _, err := stdout(t, func() error { return forecastsCmd(nil) }); err == nil || !strings.Contains(err.Error(), "Python 3.9 or newer") {
		t.Errorf("err = %v, want the daemon's plain sentence", err)
	}
}

func TestBacktestCommand(t *testing.T) {
	f := startForecastDaemon(t)
	out, err := stdout(t, func() error {
		return backtestCmd([]string{"--from", "2026-11-01", "--to", "2026-11-30", "--predictor", "delivery.remaining", "--predictor", "delivery.expected_finish"})
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Backtest 0123456789abcdef: replayed 8 requests created before " + time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC).Local().Format(time.DateOnly) + ",", "made 40 forecasts (delivery.expected_finish, delivery.remaining)",
		"40 forecasts written. Repeating it over the same history writes none.", "2 requests skipped because they have no ledger.",
		"These forecasts are reconstructed, not what Guild said at the time. How close they came: guild analytics forecasts --run 0123456789abcdef"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if body := f.body; body != `{"from":"2026-11-01","to":"2026-11-30","predictors":["delivery.remaining","delivery.expected_finish"]}` {
		t.Errorf("the request body was %s", body)
	}

	out, err = stdout(t, func() error { return backtestCmd([]string{"--list"}) })
	if err != nil || !strings.Contains(out, "0123456789abcdef  2026-12-01  8 requests, 40 forecasts, delivery.expected_finish, delivery.remaining") {
		t.Errorf("list: %v\n%s", err, out)
	}
	out, err = stdout(t, func() error { return backtestCmd([]string{"--run", "0123456789abcdef"}) })
	if err != nil || strings.Contains(out, "written. Repeating") || !strings.Contains(out, "Backtest 0123456789abcdef") {
		t.Errorf("show: %v\n%s", err, out)
	}
	out, err = stdout(t, func() error { return backtestCmd([]string{"--run", "0123456789abcdef", "--json"}) })
	var run daemon.BacktestRun
	if err != nil || json.Unmarshal([]byte(out), &run) != nil || run.ID != "0123456789abcdef" {
		t.Errorf("show as JSON: %v\n%s", err, out)
	}
	out, err = stdout(t, func() error { return backtestCmd([]string{"--list", "--json"}) })
	var list daemon.BacktestList
	if err != nil || json.Unmarshal([]byte(out), &list) != nil || len(list.Runs) != 1 {
		t.Errorf("list as JSON: %v\n%s", err, out)
	}
	if _, err := stdout(t, func() error { return backtestCmd([]string{"--run", "nosuchrun"}) }); err == nil || !strings.Contains(err.Error(), "no such backtest") {
		t.Errorf("an unknown run gave %v", err)
	}
}

func TestBacktestTextForNothingAndForWindows(t *testing.T) {
	var b strings.Builder
	printBacktests(&b, nil)
	if b.String() != "No backtests yet. Run one with guild analytics backtest.\n" {
		t.Errorf("empty list: %q", b.String())
	}
	if got := span("2026-11-01T00:00:00Z", "2026-12-01T00:00:00Z"); !strings.HasPrefix(got, "from 2026-") || !strings.Contains(got, "until 2026-") {
		t.Errorf("span = %q", got)
	}
	if got := span("not a time", "2026-12-01T00:00:00Z"); got != "from not a time until 2026-12-01T00:00:00Z" {
		t.Errorf("span of a bad time = %q", got)
	}
}
