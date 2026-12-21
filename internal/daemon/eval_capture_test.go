package daemon

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/eval/asof/asoftest"
	"github.com/nickreck/guild/internal/eval/record"
	"github.com/nickreck/guild/internal/paths"
)

// forecastEnv is a harness whose store holds asoftest.History and whose clock stands at now.
type forecastEnv struct {
	*harness
	env *asoftest.Env
}

// newForecastEnv gives the harness the scripted November history, a fixed clock, a short settle
// time and a forecast database of its own. The capture loop is not started.
func newForecastEnv(t *testing.T, now time.Time) forecastEnv {
	t.Helper()
	h := newHarness(t)
	e := asoftest.New(t)
	asoftest.History(e)
	h.srv.store = e.Store
	h.srv.forecasts.now = func() time.Time { return now }
	h.srv.forecasts.settle = 5 * time.Millisecond
	return forecastEnv{harness: h, env: e}
}

// startCapture opens the forecast database the way the daemon does and starts capturing; the
// loop is stopped when the test ends.
func (fe forecastEnv) startCapture() {
	fe.t.Helper()
	fe.srv.startForecasts()
	if fe.srv.forecasts.store == nil {
		fe.t.Fatalf("the forecast database did not open: %v", fe.srv.forecasts.err)
	}
	fe.t.Cleanup(func() {
		close(fe.srv.quit)
		fe.srv.forecasts.wait()
		fe.srv.forecasts.close()
	})
}

// waitForecasts polls until the filter selects at least want forecasts, and returns them.
func (fe forecastEnv) waitForecasts(f record.Filter, want int) []record.Forecast {
	fe.t.Helper()
	var got []record.Forecast
	deadline := time.Now().Add(15 * time.Second)
	for {
		var err error
		if got, err = fe.srv.forecasts.store.List(f); err != nil {
			fe.t.Fatal(err)
		}
		if len(got) >= want {
			return got
		}
		if time.Now().After(deadline) {
			fe.t.Fatalf("after 15s there are %d forecasts for %+v, want at least %d", len(got), f, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAWorkChangeCapturesForecasts(t *testing.T) {
	now := asoftest.T(11, 13, 9, 0)
	fe := newForecastEnv(t, now)
	fe.startCapture()

	// The capture at the start recorded what is known of every request: the finish forecasts of
	// the open w7 and the ledger's cost estimates of the delivered h1.
	fe.waitForecasts(record.Filter{WorkID: "w7", Target: record.TargetRemainingSec}, 1)
	fe.waitForecasts(record.Filter{WorkID: "h1", Target: record.TargetRequestCost}, 1)
	if got := fe.waitForecasts(record.Filter{WorkID: "h1"}, 1); len(got) > 0 {
		for _, f := range got {
			if f.Target == record.TargetRemainingSec {
				t.Errorf("the delivered h1 got a finish forecast %+v", f)
			}
		}
	}

	// A new request that asks the owner a question: the change leads to its forecasts, made at the
	// clock's time, for the question that triggered them.
	fe.env.Work("n1", asoftest.T(11, 13, 8, 0))
	q := fe.env.Question("n1", asoftest.T(11, 13, 8, 30))
	fe.srv.workChanged("n1")
	got := fe.waitForecasts(record.Filter{WorkID: "n1", Target: record.TargetRemainingSec}, 2)
	names := map[string]bool{}
	for _, f := range got {
		names[f.Predictor+"@"+f.PredictorVersion] = true
		if !f.MadeAt.Equal(now) || f.Provenance != record.ProvenanceRecorded || f.Trigger != "owner_question" || f.TriggerRef != "ledger:"+strconv.FormatInt(q.ID, 10) {
			t.Errorf("forecast %+v: want made at %s, recorded, triggered by ledger entry %d", f, now, q.ID)
		}
	}
	if !names["delivery.expected_finish@1"] || !names["delivery.remaining@2"] {
		t.Errorf("forecasts of n1 came from %v, want both finish predictors", names)
	}

	// The same change again adds nothing.
	fe.srv.workChanged("n1")
	time.Sleep(200 * time.Millisecond) // a short window to assert that nothing more happens
	if again := fe.waitForecasts(record.Filter{WorkID: "n1", Target: record.TargetRemainingSec}, 2); len(again) != len(got) {
		t.Errorf("a repeated change made %d forecasts, want %d", len(again), len(got))
	}
}

func TestTheCaptureLoopStopsWhenTheDaemonQuits(t *testing.T) {
	fe := newForecastEnv(t, asoftest.T(11, 13, 9, 0))
	fe.srv.startForecasts()
	if fe.srv.forecasts.store == nil {
		t.Fatalf("the forecast database did not open: %v", fe.srv.forecasts.err)
	}
	t.Cleanup(fe.srv.forecasts.close)
	close(fe.srv.quit)
	stopped := make(chan struct{})
	go func() {
		fe.srv.forecasts.wait()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(15 * time.Second):
		t.Fatal("the capture loop was still running 15s after the daemon quit")
	}
	// Asking after the end must neither block nor panic.
	fe.srv.captureForecastsSoon("w7")
}

func TestWithoutADatabaseNothingIsCapturedAndTheDaemonRuns(t *testing.T) {
	h := newHarness(t)
	// A file where the eval folder should be: the database cannot be created.
	if err := os.WriteFile(paths.EvalDir(), []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.srv.startForecasts()
	if h.srv.forecasts.store != nil || h.srv.forecasts.err == nil {
		t.Fatalf("store %v, err %v: want no store and a reason", h.srv.forecasts.store, h.srv.forecasts.err)
	}
	h.srv.captureForecastsSoon("w1") // nothing to capture into: no panic, no block
	h.srv.forecasts.wait()           // no loop was started
	h.srv.forecasts.close()

	var body map[string]string
	h.want(503, "GET", "/v1/analytics/forecasts", nil, &body)
	if !strings.Contains(body["error"], "Forecasts are unavailable") {
		t.Errorf("503 body %v", body)
	}
	h.want(200, "GET", "/v1/health", nil, nil)
}
