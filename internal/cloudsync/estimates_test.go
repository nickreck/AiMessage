//go:build integration

package cloudsync

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/cloudapi/forecast"
	"github.com/nickreck/guild/cloudapi/wire"
	"github.com/nickreck/guild/internal/cloudsync/cloudsynctest"
	"github.com/nickreck/guild/internal/config"
)

// fakeEstimates is the daemon's cost history as a test sets it.
type fakeEstimates struct {
	mu     sync.Mutex
	pieces []wire.PieceRecord
	comms  []wire.CommissionRecord
}

func (f *fakeEstimates) EstimateRecords() ([]wire.PieceRecord, []wire.CommissionRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.pieces), slices.Clone(f.comms), nil
}

// change edits the piece at i.
func (f *fakeEstimates) change(i int, edit func(*wire.PieceRecord)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	edit(&f.pieces[i])
}

// history is n merged pieces and c commissions, each with its own cost.
func history(n, c int) *fakeEstimates {
	f := &fakeEstimates{}
	for i := range n {
		f.pieces = append(f.pieces, wire.PieceRecord{WorkID: fmt.Sprintf("w-%d", i%c), PieceID: fmt.Sprintf("p-%d", i),
			Status: wire.PieceMerged, Kind: "backend", Grade: 3, Categories: map[string]int{"novelty": 2},
			Builder: "opus", BuilderRatio: 5, BuilderMicros: int64(1000 + i), DurationSec: int64(60 + i)})
	}
	for i := range c {
		f.comms = append(f.comms, wire.CommissionRecord{WorkID: fmt.Sprintf("w-%d", i), Phase: "merged", Finished: true,
			Pieces: 3, Planner: "opus", PlannerRatio: 5, TotalMicros: int64(9000 + i)})
	}
	return f
}

// withEstimates gives m the cost history f. m must not be started yet.
func (m *mac) withEstimates(f *fakeEstimates) *fakeEstimates {
	m.o.Estimates = f
	return f
}

// estimatesTap passes every request on to the cloud but keeps the cost record PUTs it saw and
// counts the model GETs, answering both itself with status when it is set.
type estimatesTap struct {
	mu     sync.Mutex
	status int
	refuse map[int]bool // the PUTs (counted from 0) answered 400
	puts   []wire.EstimateRecords
	gets   int
}

func (e *estimatesTap) RoundTrip(r *http.Request) (*http.Response, error) {
	if !strings.HasPrefix(r.URL.Path, "/v1/estimates/") {
		return http.DefaultTransport.RoundTrip(r)
	}
	e.mu.Lock()
	status := e.status
	if r.Method == http.MethodGet {
		e.gets++
	}
	e.mu.Unlock()
	if r.Method == http.MethodPut {
		raw, err := io.ReadAll(r.Body)
		_ = r.Body.Close()
		if err != nil {
			return nil, err
		}
		var in wire.EstimateRecords
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, fmt.Errorf("unreadable cost records: %w", err)
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		e.mu.Lock()
		if e.refuse[len(e.puts)] {
			status = http.StatusBadRequest
		}
		e.puts = append(e.puts, in)
		e.mu.Unlock()
	}
	if status != 0 {
		return &http.Response{StatusCode: status, Header: http.Header{}, Request: r,
			Body: io.NopCloser(strings.NewReader(`{"error":"no such route"}`))}, nil
	}
	return http.DefaultTransport.RoundTrip(r)
}

// answer makes the tap answer every cost record call with status, or pass them on with 0.
func (e *estimatesTap) answer(status int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.status = status
}

// refusePut makes the tap answer the PUT at index (counted from 0) with 400.
func (e *estimatesTap) refusePut(index int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.refuse == nil {
		e.refuse = map[int]bool{}
	}
	e.refuse[index] = true
}

// sent are the PUTs seen so far.
func (e *estimatesTap) sent() []wire.EstimateRecords {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.puts)
}

func (e *estimatesTap) fetches() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.gets
}

// tapEstimates sends m's requests through an estimatesTap. m must not be started yet.
func (m *mac) tapEstimates() *estimatesTap {
	tap := &estimatesTap{}
	m.o.HTTP = &http.Client{Transport: tap}
	return tap
}

// fittedModel is a valid model the cloud fitted on history at fitted, told apart from the
// shipped defaults by its builder intercept.
func fittedModel(intercept float64, fitted time.Time) wire.EstimateModel {
	m := forecast.DefaultModels()
	m.Builder.Coef = slices.Clone(m.Builder.Coef)
	m.Builder.Coef[0] = intercept
	m.Builder.Basis = forecast.BasisHistory
	return wire.EstimateModel{Models: m, FittedAt: fitted, Pieces: 250, Commissions: 120}
}

func TestCostRecordsAreSentInChunksThenOnlyWhatChanged(t *testing.T) {
	w := newWorld(t)
	m := w.newMac("alice")
	hist := m.withEstimates(history(250, 120))
	tap := m.tapEstimates()

	m.sync()
	puts := tap.sent()
	if len(puts) != 3 || w.cloud.EstimatePuts() != 3 {
		t.Fatalf("the first pass sent %d PUTs (the cloud took %d), want 3", len(puts), w.cloud.EstimatePuts())
	}
	for i, want := range [][2]int{{100, 100}, {100, 20}, {50, 0}} {
		if got := [2]int{len(puts[i].Pieces), len(puts[i].Commissions)}; got != want || puts[i].MachineID != m.machine(t) {
			t.Errorf("PUT %d holds %v pieces and commissions of %q, want %v of %q", i, got, puts[i].MachineID, want, m.machine(t))
		}
	}
	pieces, comms := w.cloud.EstimateRecords(w.ids["alice"])
	if len(pieces) != 250 || len(comms) != 120 {
		t.Fatalf("the cloud holds %d pieces and %d commissions, want 250 and 120", len(pieces), len(comms))
	}
	wantP, wantC, _ := hist.EstimateRecords()
	if p := pieces[slices.IndexFunc(pieces, func(p wire.PieceRecord) bool { return p.PieceID == "p-7" })]; !reflect.DeepEqual(p, wantP[7]) {
		t.Errorf("the cloud holds piece p-7 as\n %+v\nwant %+v", p, wantP[7])
	}
	if c := comms[slices.IndexFunc(comms, func(c wire.CommissionRecord) bool { return c.WorkID == "w-7" })]; !reflect.DeepEqual(c, wantC[7]) {
		t.Errorf("the cloud holds commission w-7 as\n %+v\nwant %+v", c, wantC[7])
	}

	hist.change(7, func(p *wire.PieceRecord) { p.ReviewerMicros = 4242 })
	m.sync()
	if n := len(tap.sent()); n != 3 {
		t.Errorf("a pass within five minutes sent %d PUTs in all, want still 3", n)
	}
	m.advance(5 * time.Minute)
	m.sync()
	puts = tap.sent()
	if len(puts) != 4 {
		t.Fatalf("after one record changed, %d PUTs in all, want 4", len(puts))
	}
	if last := puts[3]; len(last.Pieces) != 1 || last.Pieces[0].PieceID != "p-7" || last.Pieces[0].ReviewerMicros != 4242 || len(last.Commissions) != 0 {
		t.Errorf("after one record changed, the PUT held %+v", last)
	}
	m.advance(5 * time.Minute)
	m.sync()
	if n := len(tap.sent()); n != 4 {
		t.Errorf("a pass with nothing changed sent %d PUTs in all, want still 4", n)
	}
	if n := tap.fetches(); n != 3 {
		t.Errorf("the model was fetched %d times, want once per due pass (3)", n)
	}
}

func TestACloudWithoutCostRecordsIsLoggedOnceAndDoesNotFailThePass(t *testing.T) {
	logs := captureLogs(t)
	const msg = "the cloud does not take cost records yet; estimates use the model held"
	w := newWorld(t)
	m := w.newMac("alice")
	m.withEstimates(history(3, 2))
	tap := m.tapEstimates()
	tap.answer(http.StatusNotFound)

	m.sync() // fails the test if the pass fails
	if st, _ := m.Status(); st.Error != "" {
		t.Errorf("the status shows the missing route: %q", st.Error)
	}
	m.sync()
	if n := len(tap.sent()); n != 1 {
		t.Errorf("a pass right after a 404 sent %d PUTs in all, want 1: it waits five minutes", n)
	}
	m.advance(5 * time.Minute)
	m.sync()
	if n := len(tap.sent()); n != 2 {
		t.Errorf("five minutes on, %d PUTs in all, want 2", n)
	}
	if n := logs.count(msg); n != 1 {
		t.Errorf("the missing route was logged %d times, want once", n)
	}
	if n := logs.count("cloud cost records not sent"); n != 0 {
		t.Errorf("the missing route was logged as a failure %d times", n)
	}
	if _, ok := m.EstimateModel(); ok {
		t.Error("a cloud without the routes left this Mac a model")
	}
	if p, err := m.Telemetry(); err != nil || p.Estimates.LastSentAt != nil {
		t.Errorf("records the cloud refused count as sent: %+v %v", p.Estimates, err)
	}
}

func TestAFailedCostRecordSendIsRetriedAndLoggedOnce(t *testing.T) {
	logs := captureLogs(t)
	w := newWorld(t)
	m := w.newMac("alice")
	m.withEstimates(history(3, 2))
	tap := m.tapEstimates()
	tap.answer(http.StatusInternalServerError)

	m.sync()
	m.sync()
	if n := len(tap.sent()); n != 2 {
		t.Errorf("%d PUTs after two failing passes, want 2: a failure is tried again on the next pass", n)
	}
	if n := logs.count("cloud cost records not sent"); n != 1 {
		t.Errorf("the same failure was logged %d times, want once", n)
	}
	tap.answer(0)
	m.sync()
	if pieces, _ := w.cloud.EstimateRecords(w.ids["alice"]); len(pieces) != 3 {
		t.Errorf("once the cloud is back it holds %d pieces, want 3", len(pieces))
	}
}

func TestTheEstimateModelIsKeptAcrossRestarts(t *testing.T) {
	w := newWorld(t)
	m := w.newMac("alice")
	m.withEstimates(history(3, 2))
	if _, ok := m.EstimateModel(); ok {
		t.Fatal("a Mac that never synced holds a model")
	}
	fitted := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	served := fittedModel(-1.5, fitted)
	w.cloud.SetEstimateModel(served)

	m.sync()
	if got, ok := m.EstimateModel(); !ok || !reflect.DeepEqual(got, served.Models) {
		t.Fatalf("after a pass the Mac holds %+v (%v), want the served %+v", got, ok, served.Models)
	}
	raw, ok, err := m.st.KVGet(estimateModelKey)
	if err != nil || !ok {
		t.Fatalf("the model is not saved under %s: %v", estimateModelKey, err)
	}
	var saved wire.EstimateModel
	if err := json.Unmarshal([]byte(raw), &saved); err != nil || !reflect.DeepEqual(saved.Models, served.Models) || !saved.FittedAt.Equal(fitted) {
		t.Errorf("saved %s (%v), want the served model", raw, err)
	}

	restarted := New(Options{Store: m.st, Tokens: &MemTokens{}, Local: m.local})
	if got, ok := restarted.EstimateModel(); !ok || !reflect.DeepEqual(got, served.Models) {
		t.Errorf("a new agent holds %+v (%v), want the saved model", got, ok)
	}
}

func TestAnUnusableEstimateModelIsIgnored(t *testing.T) {
	logs := captureLogs(t)
	w := newWorld(t)
	m := w.newMac("alice")
	m.withEstimates(history(3, 2))
	good := fittedModel(-1.5, time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC))
	w.cloud.SetEstimateModel(good)
	m.sync()

	bad := fittedModel(-0.5, time.Date(2026, 12, 24, 11, 0, 0, 0, time.UTC))
	bad.Models.Builder.Sigma = 0
	w.cloud.SetEstimateModel(bad)
	m.advance(5 * time.Minute)
	m.sync()
	if got, ok := m.EstimateModel(); !ok || !reflect.DeepEqual(got, good.Models) {
		t.Errorf("after an unusable model the Mac holds %+v (%v), want the previous one", got, ok)
	}
	raw, _, _ := m.st.KVGet(estimateModelKey)
	if !strings.Contains(raw, "2026-12-24T10:00:00Z") {
		t.Errorf("the unusable model replaced the saved one: %s", raw)
	}
	if n := logs.count("cloud cost records not sent"); n != 1 {
		t.Errorf("the unusable model was logged %d times, want once", n)
	}
}

func TestAnUnusableSavedModelIsIgnored(t *testing.T) {
	logs := captureLogs(t)
	w := newWorld(t)
	m := w.newMac("")
	bad := fittedModel(-1.5, time.Now())
	bad.Models.Reviewer.Features = "no-such-set"
	raw, err := json.Marshal(bad)
	if err != nil {
		t.Fatal(err)
	}
	for _, saved := range []string{string(raw), "{not json"} {
		if err := m.st.KVSet(estimateModelKey, saved); err != nil {
			t.Fatal(err)
		}
		a := New(Options{Store: m.st, Tokens: &MemTokens{}, Local: m.local})
		if got, ok := a.EstimateModel(); ok {
			t.Errorf("an agent loaded the unusable saved model %s as %+v", saved, got)
		}
	}
	if n := logs.count("estimating with the shipped defaults: the saved estimate model is unusable"); n != 2 {
		t.Errorf("the unusable saved models were logged %d times, want twice", n)
	}
}

func TestNoCostRecordsWhenSignedOut(t *testing.T) {
	w := newWorld(t)
	signedOut := w.newMac("")
	signedOut.withEstimates(history(3, 2))
	signedOutTap := signedOut.tapEstimates()
	signedOut.sync()
	if n := len(signedOutTap.sent()) + signedOutTap.fetches(); n != 0 {
		t.Errorf("a Mac never signed in made %d cost record calls", n)
	}

	m := w.newMac("alice")
	hist := m.withEstimates(history(3, 2))
	tap := m.tapEstimates()
	m.sync()
	if err := m.SignOut(); err != nil {
		t.Fatal(err)
	}
	hist.change(0, func(p *wire.PieceRecord) { p.BuilderMicros++ })
	m.advance(10 * time.Minute)
	m.sync()
	if n := len(tap.sent()); n != 1 {
		t.Errorf("%d PUTs in all after signing out, want only the one before", n)
	}
}

func TestTheCostHistoryPreviewCallsNothingRemote(t *testing.T) {
	w := newWorld(t)
	m := w.newMac("alice")
	hist := m.withEstimates(history(3, 2))
	tap := m.tapEstimates()

	p, err := m.Telemetry()
	if err != nil {
		t.Fatal(err)
	}
	pieces, comms, _ := hist.EstimateRecords()
	want := EstimatesPreview{Pieces: 3, Commissions: 2, ModelBasis: forecast.BasisDefaults, ExamplePiece: &pieces[0], ExampleCommission: &comms[0]}
	if !reflect.DeepEqual(p.Estimates, want) {
		t.Errorf("before a pass\n got %+v\nwant %+v", p.Estimates, want)
	}
	if n := len(tap.sent()) + tap.fetches(); n != 0 {
		t.Errorf("the preview made %d cost record calls", n)
	}

	fitted := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	w.cloud.SetEstimateModel(fittedModel(-1.5, fitted))
	m.sync()
	p, err = m.Telemetry()
	if err != nil {
		t.Fatal(err)
	}
	e := p.Estimates
	if e.LastSentAt == nil || e.ModelFittedAt == nil || !e.ModelFittedAt.Equal(fitted) || e.ModelBasis != forecast.BasisHistory {
		t.Errorf("after a pass %+v", e)
	}

	none := w.newMac("")
	if p, err := none.Telemetry(); err != nil || !reflect.DeepEqual(p.Estimates, EstimatesPreview{ModelBasis: forecast.BasisDefaults}) {
		t.Errorf("with no cost history: %+v %v", p.Estimates, err)
	}
}

func TestARefusedChunkDoesNotHoldUpTheOthers(t *testing.T) {
	logs := captureLogs(t)
	const msg = "the cloud refused cost records; they are sent again once they change"
	w := newWorld(t)
	m := w.newMac("alice")
	hist := m.withEstimates(history(250, 120))
	tap := m.tapEstimates()
	tap.refusePut(1)
	served := fittedModel(-1.5, time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC))
	w.cloud.SetEstimateModel(served)

	m.sync()
	if n := len(tap.sent()); n != 3 {
		t.Fatalf("%d PUTs, want all 3 chunks though the second was refused", n)
	}
	if pieces, comms := w.cloud.EstimateRecords(w.ids["alice"]); len(pieces) != 150 || len(comms) != 100 {
		t.Errorf("the cloud holds %d pieces and %d commissions, want the first and last chunks' 150 and 100", len(pieces), len(comms))
	}
	if got, ok := m.EstimateModel(); !ok || !reflect.DeepEqual(got, served.Models) {
		t.Errorf("after a refused chunk the model was not fetched: %+v %v", got, ok)
	}
	if p, err := m.Telemetry(); err != nil || p.Estimates.LastSentAt == nil {
		t.Errorf("the chunks that went through do not count as sent: %+v %v", p.Estimates, err)
	}

	m.advance(5 * time.Minute)
	m.sync()
	if n := len(tap.sent()); n != 3 {
		t.Errorf("%d PUTs in all after a pass with nothing changed, want 3: the refused chunk is not sent again", n)
	}
	hist.change(150, func(p *wire.PieceRecord) { p.BuilderMicros++ })
	m.advance(5 * time.Minute)
	m.sync()
	puts := tap.sent()
	if len(puts) != 4 || len(puts[3].Pieces) != 1 || puts[3].Pieces[0].PieceID != "p-150" {
		t.Errorf("after a refused record changed, PUTs %d, the last %+v; want it alone sent again", len(puts), puts[len(puts)-1])
	}
	if n := logs.count(msg); n != 1 {
		t.Errorf("the refusal was logged %d times, want once", n)
	}
	if n := logs.count("cloud cost records not sent"); n != 0 {
		t.Errorf("a refused chunk was logged as a failed pass %d times", n)
	}
}

func TestANewMachineIDSendsEveryRecordAgain(t *testing.T) {
	w := newWorld(t)
	m := w.newMac("alice")
	m.withEstimates(history(3, 2))
	tap := m.tapEstimates()
	m.sync()
	if err := m.st.KVSet(machineKey, "mnewmachine0001"); err != nil {
		t.Fatal(err)
	}

	m.advance(5 * time.Minute)
	m.sync()
	puts := tap.sent()
	if len(puts) != 2 {
		t.Fatalf("%d PUTs, want one more for the new machine id", len(puts))
	}
	if last := puts[1]; last.MachineID != "mnewmachine0001" || len(last.Pieces) != 3 || len(last.Commissions) != 2 {
		t.Errorf("the new machine id sent %q with %d pieces and %d commissions, want every record", last.MachineID, len(last.Pieces), len(last.Commissions))
	}
}

func TestANewCloudAddressSendsEveryRecordAgain(t *testing.T) {
	w := newWorld(t)
	m := w.newMac("alice")
	m.withEstimates(history(3, 2))
	m.sync()
	other := &world{t: t, cloud: cloudsynctest.NewCloud(t, 100*time.Millisecond), ids: w.ids}
	other.user(m.token(), "alice")
	m.config(func(c *config.Config) { c.CloudURL = other.cloud.URL })

	m.advance(5 * time.Minute)
	m.sync()
	if n := other.cloud.EstimatePuts(); n != 1 {
		t.Errorf("the new cloud took %d PUTs, want 1", n)
	}
	if pieces, comms := other.cloud.EstimateRecords(w.ids["alice"]); len(pieces) != 3 || len(comms) != 2 {
		t.Errorf("the new cloud holds %d pieces and %d commissions, want every record (3 and 2)", len(pieces), len(comms))
	}
}
