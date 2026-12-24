//go:build integration

package daemon

import (
	"encoding/json"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nickreck/guild/cloudapi/forecast"
	"github.com/nickreck/guild/cloudapi/wire"
	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// seedForecastGraph gives h a commission building two backend pieces, one merged and one still
// to build, so its graph has a forecast.
func seedForecastGraph(t *testing.T, h *harness) {
	t.Helper()
	saveWork(t, h, store.Work{ID: "w1", Title: "Forecast", Repo: "app", Objective: "Estimate it", Phase: work.PhaseImplementing,
		PlanVersion: 1, ApprovedVersion: 1, UpdatedAt: time.Now()})
	graph := `{"pieces":[{"id":"p1","title":"p1","kind":"backend","scope":["a.go"]},` +
		`{"id":"p2","title":"p2","kind":"backend","scope":["b.go"],"depends_on":["p1"]}]}`
	rows := []store.WorkPiece{{ID: "p1", Kind: "backend", Status: store.PieceStatusMerged, Model: "opus"},
		{ID: "p2", Kind: "backend", Status: store.PieceStatusPlanned, Model: "opus"}}
	if err := h.srv.store.SaveGraph(store.WorkGraph{WorkID: "w1", Version: 1, GraphJSON: graph}, rows); err != nil {
		t.Fatal(err)
	}
}

// graphForecast is the forecast of w1's graph.
func graphForecast(t *testing.T, d *cloudDaemon) forecast.CostForecast {
	t.Helper()
	var g WorkGraphReply
	d.want(http.StatusOK, http.MethodGet, "/v1/work/w1/graph", nil, &g)
	if g.Graph == nil || g.Graph.Forecast == nil {
		t.Fatalf("w1's graph has no forecast: %+v", g.Graph)
	}
	return *g.Graph.Forecast
}

func TestTheGraphForecastUsesTheModelTheCloudServed(t *testing.T) {
	w := newCloudWorld(t)
	served := forecast.DefaultModels()
	served.Builder.Coef = slices.Clone(served.Builder.Coef)
	served.Builder.Coef[0] += 2 // every builder costs e² times the shipped estimate
	served.Builder.Basis = forecast.BasisHistory
	w.cloud.SetEstimateModel(wire.EstimateModel{Models: served, FittedAt: time.Now().UTC(), Pieces: 300, Commissions: 60})

	signedOut := w.newCloudDaemon("")
	seedForecastGraph(t, signedOut.harness)
	shipped := graphForecast(t, signedOut)
	if shipped.Basis != forecast.BasisDefaults {
		t.Fatalf("a Mac that never got a model forecasts on %q, want the shipped defaults", shipped.Basis)
	}

	d := w.newCloudDaemon("alice")
	seedForecastGraph(t, d.harness)
	waitFor(t, "the agent holds the served model", func() bool {
		m, ok := d.srv.cloud.EstimateModel()
		return ok && reflect.DeepEqual(m, served)
	})
	got := graphForecast(t, d)
	if got.Basis != forecast.BasisHistory || got.BuildersMicros <= shipped.BuildersMicros || got.P50Micros <= shipped.P50Micros {
		t.Errorf("with the served model the forecast is %+v, want history and dearer builders than the shipped %+v", got, shipped)
	}
	waitFor(t, "the cloud holds the cost record of w1's merged piece", func() bool {
		pieces, _ := w.cloud.EstimateRecords(cloudLogins["alice"])
		return slices.ContainsFunc(pieces, func(p wire.PieceRecord) bool { return p.WorkID == "w1" && p.PieceID == "p1" })
	})
}

func TestTheCloudTelemetryPreviewShowsTheCostHistory(t *testing.T) {
	w := newCloudWorld(t)
	fitted := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	served := forecast.DefaultModels()
	served.Builder.Basis = forecast.BasisHistory
	w.cloud.SetEstimateModel(wire.EstimateModel{Models: served, FittedAt: fitted, Pieces: 300, Commissions: 60})

	signedOut := w.newCloudDaemon("")
	seedForecastGraph(t, signedOut.harness)
	var raw struct {
		Estimates map[string]json.RawMessage `json:"estimates"`
	}
	signedOut.want(http.StatusOK, http.MethodGet, "/v1/cloud/telemetry", nil, &raw)
	if keys := slices.Sorted(maps.Keys(raw.Estimates)); !slices.Equal(keys, []string{"commissions", "example_piece", "model_basis", "pieces"}) {
		t.Errorf("signed out, estimates has keys %v: last_sent_at and model_fitted_at must be absent before a send", keys)
	}
	var p cloudsync.TelemetryPreview
	if err := json.Unmarshal([]byte(signedOut.lastBody), &p); err != nil {
		t.Fatal(err)
	}
	if e := p.Estimates; e.Pieces != 1 || e.Commissions != 0 || e.ExamplePiece == nil || e.ExamplePiece.PieceID != "p1" || e.ModelBasis != forecast.BasisDefaults {
		t.Errorf("signed out, estimates %+v", e)
	}
	if n := w.cloud.EstimatePuts(); n != 0 {
		t.Errorf("a signed-out daemon sent %d PUTs of cost records", n)
	}

	d := w.newCloudDaemon("alice", func(o *cloudsync.Options) { o.TelemetryEvery = 50 * time.Millisecond })
	seedForecastGraph(t, d.harness)
	var signedIn cloudsync.TelemetryPreview
	waitFor(t, "a pass sends the cost history and fetches the model", func() bool {
		signedIn = cloudsync.TelemetryPreview{}
		d.want(http.StatusOK, http.MethodGet, "/v1/cloud/telemetry", nil, &signedIn)
		return signedIn.Estimates.LastSentAt != nil && signedIn.Estimates.ModelFittedAt != nil
	})
	if e := signedIn.Estimates; e.LastSentAt == nil || e.ModelFittedAt == nil || !e.ModelFittedAt.Equal(fitted) || e.ModelBasis != forecast.BasisHistory {
		t.Errorf("signed in after a pass, estimates %+v", e)
	}
}

func TestTheForecastUsesTheShippedDefaultsWithoutACloudAgent(t *testing.T) {
	s := &Server{}
	if m, ok := s.cloudForecast(); ok || !reflect.DeepEqual(m, forecast.DefaultModels()) {
		t.Errorf("without an agent: %+v %v, want the shipped defaults and false", m, ok)
	}
}
