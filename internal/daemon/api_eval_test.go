package daemon

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/eval"
	"github.com/nickreck/guild/internal/eval/asof"
	"github.com/nickreck/guild/internal/eval/asof/asoftest"
	"github.com/nickreck/guild/internal/eval/kit"
	"github.com/nickreck/guild/internal/eval/record"
	"github.com/nickreck/guild/internal/paths"
)

// needPython skips a test that runs the built-in evalkit on a machine without Python 3.9 or newer;
// CI has one. The harness's PATH is already in place when this is called.
func needPython(t *testing.T) {
	t.Helper()
	if _, err := (kit.Runner{}).Check(); err != nil {
		t.Skipf("no python3 3.9 or newer on PATH (%v)", err)
	}
}

// openRecorded opens the daemon's forecast database without the capture loop and records, as the
// loop would have, the forecasts of every moment of the history up to its clock.
func (fe forecastEnv) openRecorded() *record.Store {
	fe.t.Helper()
	es, err := record.Open(paths.EvalDB())
	if err != nil {
		fe.t.Fatal(err)
	}
	fe.t.Cleanup(func() { es.Close() })
	fe.srv.forecasts.store = es
	src, err := asof.Load(fe.srv.store)
	if err != nil {
		fe.t.Fatal(err)
	}
	until := src.At(fe.srv.forecasts.clock())
	seen := map[time.Time]bool{}
	for _, id := range src.RequestIDs() {
		r, _ := until.Request(id)
		times := []time.Time{r.CreatedAt}
		for _, en := range until.Entries(id) {
			times = append(times, en.At)
		}
		for _, at := range times {
			if seen[at] {
				continue
			}
			seen[at] = true
			for _, other := range src.RequestIDs() {
				if _, ok := src.At(at).Request(other); ok {
					if _, err := eval.Capture(src, es, other, at); err != nil {
						fe.t.Fatal(err)
					}
				}
			}
		}
	}
	return es
}

// evalkitCommand makes the settings use a command that runs the script body.
func (fe forecastEnv) evalkitCommand(body string) {
	fe.t.Helper()
	path := filepath.Join(fe.t.TempDir(), "evalkit")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		fe.t.Fatal(err)
	}
	cfg := configOf(fe.srv.store)
	cfg.EvalkitCommand = path
	if err := fe.srv.store.SaveConfig(cfg); err != nil {
		fe.t.Fatal(err)
	}
}

func TestForecastEndpointsRefuseBadRequests(t *testing.T) {
	fe := newForecastEnv(t, asoftest.HistoryAsOf)
	fe.openRecorded()
	for _, tc := range []struct {
		method, path string
		body         any
		want         int
		say          string
	}{
		{"GET", "/v1/analytics/forecasts?period=fortnight", nil, 400, "fortnight"},
		{"GET", "/v1/analytics/forecasts?page=-1", nil, 400, "page"},
		{"GET", "/v1/analytics/forecasts?page=abc", nil, 400, "page"},
		{"GET", "/v1/analytics/forecasts?format=xml", nil, 400, "csv"},
		{"GET", "/v1/analytics/forecasts?run=nosuchrun", nil, 404, "no such backtest"},
		{"GET", "/v1/eval/forecasts", nil, 400, "work or run"},
		{"GET", "/v1/eval/forecasts?work=w5&provenance=guessed", nil, 400, "provenance"},
		{"GET", "/v1/eval/backtests/nosuchrun", nil, 404, "no such backtest"},
		{"POST", "/v1/eval/backtests", map[string]any{"from": "last week"}, 400, "from must be"},
		{"POST", "/v1/eval/backtests", map[string]any{"to": "2026-13-45"}, 400, "to must be"},
		{"POST", "/v1/eval/backtests", map[string]any{"predictors": []string{"astrology"}}, 400, "astrology"},
		{"POST", "/v1/eval/backtests", map[string]any{"from": "2026-12-01", "to": "2026-11-01"}, 400, "start before it ends"},
	} {
		var body map[string]string
		if got := fe.call(tc.method, tc.path, tc.body, &body); got != tc.want || !strings.Contains(body["error"], tc.say) {
			t.Errorf("%s %s = %d %q, want %d saying %q", tc.method, tc.path, got, body["error"], tc.want, tc.say)
		}
	}
}

func TestForecastEndpointsSayWhyTheyAreUnavailable(t *testing.T) {
	h := newHarness(t) // no forecast database
	h.srv.forecasts.err = os.ErrPermission
	for _, tc := range []struct{ method, path string }{
		{"GET", "/v1/analytics/forecasts"}, {"GET", "/v1/analytics/forecasts?format=csv"}, {"GET", "/v1/eval/forecasts?work=w1"},
		{"POST", "/v1/eval/backtests"}, {"GET", "/v1/eval/backtests"}, {"GET", "/v1/eval/backtests/x"},
	} {
		var body map[string]string
		if got := h.call(tc.method, tc.path, nil, &body); got != 503 || !strings.Contains(body["error"], "Forecasts are unavailable") || !strings.Contains(body["error"], os.ErrPermission.Error()) {
			t.Errorf("%s %s = %d %q, want 503 saying forecasts are unavailable and why", tc.method, tc.path, got, body["error"])
		}
	}
	// A bad request is still a bad request, and the rest of the daemon works.
	h.want(400, "GET", "/v1/analytics/forecasts?period=fortnight", nil, nil)
	h.want(200, "GET", "/v1/health", nil, nil)
	h.want(200, "GET", "/v1/analytics/delivery", nil, nil)
}

func TestTheForecastReportsFailuresInPlainWords(t *testing.T) {
	for name, tc := range map[string]struct {
		script  string
		timeout time.Duration
		path    string
		say     string
	}{
		"a command that fails":       {script: "echo 'trials.jsonl:3: attempt: expected integer' >&2\nexit 2\n", say: "trials.jsonl:3: attempt: expected integer"},
		"a command with garbage out": {script: "mkdir -p \"$4\"\necho garbage > \"$4/report.json\"\n", say: "could not be read"},
		"a command that hangs":       {script: "exec sleep 30\n", timeout: 300 * time.Millisecond, say: "longer than 300ms"},
		"the csv as well":            {script: "exit 1\n", path: "/v1/analytics/forecasts?format=csv", say: "could not be made"},
	} {
		t.Run(name, func(t *testing.T) {
			fe := newForecastEnv(t, asoftest.HistoryAsOf)
			fe.openRecorded()
			fe.evalkitCommand(tc.script)
			fe.srv.forecasts.engineTimeout = tc.timeout
			path := tc.path
			if path == "" {
				path = "/v1/analytics/forecasts"
			}
			var body map[string]string
			if got := fe.call("GET", path, nil, &body); got != 503 || !strings.Contains(body["error"], tc.say) {
				t.Fatalf("GET %s = %d %q, want 503 saying %q", path, got, body["error"], tc.say)
			}
			fe.want(200, "GET", "/v1/health", nil, nil)
			fe.want(200, "GET", "/v1/eval/forecasts?work=w5", nil, nil)
		})
	}
}

func TestWithoutPythonTheForecastReportSaysSo(t *testing.T) {
	fe := newForecastEnv(t, asoftest.HistoryAsOf)
	fe.openRecorded()
	t.Setenv("PATH", t.TempDir())
	var body map[string]string
	if got := fe.call("GET", "/v1/analytics/forecasts", nil, &body); got != 503 || !strings.Contains(body["error"], "Python 3.9 or newer") || !strings.Contains(body["error"], "evalkit_command") {
		t.Fatalf("GET = %d %q, want 503 naming Python 3.9 and evalkit_command", got, body["error"])
	}
	fe.want(200, "GET", "/v1/analytics/delivery", nil, nil)
}

func TestTheOwnersEvalkitCommandIsUsedForTheReport(t *testing.T) {
	fe := newForecastEnv(t, asoftest.HistoryAsOf)
	fe.openRecorded()
	fe.evalkitCommand(`mkdir -p "$4"
echo '{"schema_version":1,"suite":"s","run_id":"from-the-owners-command","variants":[],"comparisons":[],"notes":[]}' > "$4/report.json"
: > "$4/scores.jsonl"
`)
	var rep kit.ForecastReport
	fe.want(200, "GET", "/v1/analytics/forecasts", nil, &rep)
	if len(rep.Targets) != 3 || rep.Targets[0].Report.RunID != "from-the-owners-command" {
		t.Fatalf("report %s", fe.lastBody)
	}
}

func TestTheForecastReportHasEveryDocumentedKey(t *testing.T) {
	needPython(t) // real evalkit here: the shape is what it writes
	fe := newForecastEnv(t, asoftest.HistoryAsOf)
	fe.openRecorded()
	var raw map[string]json.RawMessage
	fe.want(200, "GET", "/v1/analytics/forecasts?period=month", nil, &raw)
	for _, key := range []string{"period", "from", "to", "previous_from", "previous_to", "as_of", "provenance", "targets", "cost_gap", "counts", "notes"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("the report lacks %q: %s", key, fe.lastBody)
		}
	}
	for _, null := range []string{`"targets":null`, `"notes":null`, `"previous":null`, `"variants":null`, `"comparisons":null`} {
		if strings.Contains(fe.lastBody, null) {
			t.Errorf("the report has %s", null)
		}
	}
	var rep kit.ForecastReport
	if err := json.Unmarshal([]byte(fe.lastBody), &rep); err != nil {
		t.Fatal(err)
	}
	// The clock stands at Nov 12, so the month is November and the one before is October, empty.
	if rep.From != "2026-11-01" || rep.PreviousFrom != "2026-10-01" || rep.AsOf != "2026-11-12T12:00:00Z" || rep.Provenance != "recorded" {
		t.Errorf("header %+v", rep)
	}
	if len(rep.Targets) != 3 || rep.Targets[0].Target != "remaining_sec" || len(rep.Targets[0].Report.Variants) != 2 || len(rep.Targets[0].Previous) != 0 {
		t.Errorf("targets %+v", rep.Targets)
	}
	if rep.CostGap == nil || rep.CostGap.Requests != 5 || rep.Counts.Delivered != 2 || rep.Counts.CancelledExcluded != 1 || len(rep.Notes) != 3 {
		t.Errorf("cost gap %+v, counts %+v, notes %q", rep.CostGap, rep.Counts, rep.Notes)
	}
	// Next page back is October: nothing forecast, still valid.
	fe.want(200, "GET", "/v1/analytics/forecasts?period=month&page=1", nil, &rep)
	if rep.From != "2026-10-01" || rep.CostGap != nil || len(rep.Targets) != 3 {
		t.Errorf("October %s", fe.lastBody)
	}
}

func TestTheForecastReportAsCSV(t *testing.T) {
	needPython(t)
	fe := newForecastEnv(t, asoftest.HistoryAsOf)
	fe.openRecorded()
	resp, err := fe.http.Client().Get(fe.http.URL + "/v1/analytics/forecasts?format=csv")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/csv" {
		t.Fatalf("status %d, content type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	text, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(text)), "\n")
	if lines[0] != "work_id,piece_id,target,predictor,predictor_version,made_at,trigger,horizon,point,low,high,p50,p85,status,actual,error" {
		t.Errorf("header %q", lines[0])
	}
	if want := "h4,,remaining_sec,delivery.expected_finish,1,2026-11-05T09:00:00Z,created,planning,,,,25200,32400,final,57600,-32400"; lines[1] != want {
		t.Errorf("first row %q, want %q", lines[1], want)
	}
	if len(lines) < 36 {
		t.Errorf("%d rows, want at least the 35 finish forecasts", len(lines)-1)
	}
}

var runID = regexp.MustCompile(`^[0-9a-f]{16}$`)

func TestBacktestsAreSavedListedAndScoredApartFromRecordedForecasts(t *testing.T) {
	needPython(t)
	fe := newForecastEnv(t, asoftest.HistoryAsOf)
	es := fe.openRecorded()
	recorded, err := es.List(record.Filter{WorkID: "w5", Provenance: record.ProvenanceRecorded})
	if err != nil || len(recorded) == 0 {
		t.Fatalf("recorded forecasts of w5: %d, %v", len(recorded), err)
	}

	var run BacktestRun
	fe.want(200, "POST", "/v1/eval/backtests", map[string]any{}, &run)
	if !runID.MatchString(run.ID) || run.Requests != 8 || run.Forecasts == 0 || run.Inserted == nil || *run.Inserted != run.Forecasts ||
		len(run.Predictors) != 2 || run.Predictors[0] != "delivery.expected_finish" || run.Predictors[1] != "delivery.remaining" {
		t.Fatalf("backtest %s", fe.lastBody)
	}
	// The same backtest over the same history is the same run and writes nothing.
	var again BacktestRun
	fe.want(200, "POST", "/v1/eval/backtests", map[string]any{}, &again)
	if again.ID != run.ID || again.Inserted == nil || *again.Inserted != 0 {
		t.Errorf("repeated backtest %s, want run %s and nothing inserted", fe.lastBody, run.ID)
	}

	var list BacktestList
	fe.want(200, "GET", "/v1/eval/backtests", nil, &list)
	if len(list.Runs) != 1 || list.Runs[0].ID != run.ID || list.Runs[0].Inserted != nil {
		t.Errorf("list %s", fe.lastBody)
	}
	var one BacktestRun
	fe.want(200, "GET", "/v1/eval/backtests/"+run.ID, nil, &one)
	if one.ID != run.ID || one.Forecasts != run.Forecasts || one.Requests != 8 {
		t.Errorf("get %s", fe.lastBody)
	}

	// Raw forecasts never mix the two kinds.
	var reconstructed, live ForecastList
	fe.want(200, "GET", "/v1/eval/forecasts?run="+run.ID, nil, &reconstructed)
	fe.want(200, "GET", "/v1/eval/forecasts?work=w5", nil, &live)
	if len(reconstructed.Forecasts) != run.Forecasts || len(live.Forecasts) != len(recorded) {
		t.Fatalf("%d reconstructed, %d recorded; want %d and %d", len(reconstructed.Forecasts), len(live.Forecasts), run.Forecasts, len(recorded))
	}
	for _, f := range reconstructed.Forecasts {
		if f.Provenance != record.ProvenanceReconstructed || f.RunID != run.ID {
			t.Fatalf("a backtest forecast is %+v", f)
		}
	}
	for _, f := range live.Forecasts {
		if f.Provenance != record.ProvenanceRecorded || f.Quantiles == nil || f.Inputs == nil {
			t.Fatalf("a recorded forecast is %+v", f)
		}
	}
	fe.want(200, "GET", "/v1/eval/forecasts?work=nobody", nil, &live)
	if live.Forecasts == nil || len(live.Forecasts) != 0 {
		t.Errorf("a request with no forecasts: %s, want an empty list", fe.lastBody)
	}

	// Its accuracy is scored from its own forecasts.
	var rep kit.ForecastReport
	fe.want(200, "GET", "/v1/analytics/forecasts?run="+run.ID, nil, &rep)
	if rep.Provenance != record.ProvenanceReconstructed || len(rep.Targets[0].Report.Variants) != 2 || len(rep.Targets[1].Report.Variants) != 0 {
		t.Errorf("backtest report %s", fe.lastBody)
	}
}

func TestABacktestCoversTheDatesItIsGiven(t *testing.T) {
	fe := newForecastEnv(t, asoftest.HistoryAsOf)
	fe.openRecorded()
	// The window is parsed in local time, as the server does it; count the requests created in it.
	from, _ := time.ParseInLocation("2006-01-02", "2026-11-03", time.Local)
	to, _ := time.ParseInLocation("2006-01-02", "2026-11-05", time.Local)
	works, err := fe.srv.store.ListWork(true)
	if err != nil {
		t.Fatal(err)
	}
	want := 0
	for _, w := range works {
		if !w.CreatedAt.Before(from) && w.CreatedAt.Before(to.AddDate(0, 0, 1)) {
			want++
		}
	}
	var run BacktestRun
	fe.want(200, "POST", "/v1/eval/backtests", map[string]any{"from": "2026-11-03", "to": "2026-11-05", "predictors": []string{"delivery.remaining"}}, &run)
	if want == 0 || want == 8 || run.Requests != want || len(run.Predictors) != 1 {
		t.Errorf("backtest %s covers %d requests, want %d (of 8)", fe.lastBody, run.Requests, want)
	}
}
