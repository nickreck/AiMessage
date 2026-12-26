package work

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/nickreck/guild/cloudapi/forecast"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/pricing"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/store/storetest"
)

// installedEverywhere is an Availability where every model is installed and none is rate limited.
type installedEverywhere struct{}

func (installedEverywhere) Tool(string) string      { return "claude" }
func (installedEverywhere) Installed(string) bool   { return true }
func (installedEverywhere) RateLimited(string) bool { return false }

// localPrices prices the catalog's models as the catalog does, and the model local, which the
// catalog does not know, at a flat rate.
type localPrices struct{}

func (localPrices) Cost(model string, u pricing.UsageBreakdown, requests int64) (int64, bool) {
	if model == "local" {
		return 2 * u.Total(), true
	}
	return factory.CatalogPrices{}.Cost(model, u, requests)
}

// servedFactModels are cloud models whose builder part prices a piece from one fact and its
// effort, unlike the shipped first cut.
func servedFactModels() forecast.Models {
	m := forecast.DefaultModels()
	m.Builder = forecast.LogModel{Features: forecast.FeatureTerms, Terms: []string{"fact:handles_untrusted_input", "log_effort"},
		Coef: []float64{math.Log(3), 0.9, 1, 1}, Sigma: 0.5, N: 120, Basis: forecast.BasisHistory}
	return m
}

func estimatedGraph() factory.Graph {
	piece := func(id, builder string) factory.Piece {
		return factory.Piece{ID: id, Title: "Piece " + id, Kind: factory.KindBackend, Scope: []string{"pkg/" + id + "/x.go"},
			Acceptance: []string{"go test ./pkg/" + id + " passes"}, Facts: map[string]factory.FactAnswer{"handles_untrusted_input": {Yes: true, Evidence: "many"}},
			ScriptRoute: &factory.ScriptRoute{Builder: builder, BuilderEffort: "high", BuilderScript: "pick"}}
	}
	return factory.Graph{Pieces: []factory.Piece{piece("priced", "opus"), piece("unpriced", "local")}}
}

func TestRoutePiecesEstimatesFromTheServedForecast(t *testing.T) {
	served := servedFactModels()
	svc := &Service{Store: storetest.New(), Forecast: func() (forecast.Models, bool) { return served, true }}
	env := RoutingEnv{Config: factory.DefaultConfig(), Avail: installedEverywhere{}, Prices: localPrices{}}
	g := estimatedGraph()
	grades, _, out, err := svc.routePieces(store.Work{ID: "w1"}, &g, env)
	if err != nil {
		t.Fatal(err)
	}

	traits := factory.TraitsOf(g.Pieces[0], grades[0], "high")
	if len(traits.Facts) == 0 {
		t.Fatalf("the piece's facts must reach the forecast: %+v", traits)
	}
	_, low, high, ok := forecast.BuilderRange(served, traits, "opus", catalogRatio())
	if !ok || out[0].Blocked() || out[0].EstLowMicros != low || out[0].EstHighMicros != high {
		t.Fatalf("a priced builder gets the served forecast's range %d..%d: %+v", low, high, out[0])
	}
	_, shippedLow, _, _ := forecast.BuilderRange(forecast.DefaultModels(), traits, "opus", catalogRatio())
	if shippedLow == low {
		t.Fatal("the served and shipped models must differ for this test to prove anything")
	}
	row, err := pieceRow("w1", 1, g.Pieces[0], grades[0], out[0])
	if err != nil || row.EstLowMicros != low || row.EstHighMicros != high {
		t.Fatalf("the stored row carries the forecast range: %+v %v", row, err)
	}

	want, ok := factory.EstimateCost(factory.RequestOf(g.Pieces[1], grades[1].Final), "local", "high", env.Config.Estimates, env.Prices)
	if !ok || out[1].Blocked() || out[1].EstLowMicros != want.LowMicros || out[1].EstHighMicros != want.HighMicros {
		t.Fatalf("a builder the forecast cannot price gets the token table's range %+v: %+v", want, out[1])
	}
}

func TestRoutePiecesUsesTheForecastForAnOverride(t *testing.T) {
	served := servedFactModels()
	st := storetest.New()
	st.PieceOverridesFunc = func(string) (map[string]store.WorkPiece, error) {
		return map[string]store.WorkPiece{"priced": {ID: "priced", Model: "sonnet", Effort: "low", Overridden: true}}, nil
	}
	svc := &Service{Store: st, Forecast: func() (forecast.Models, bool) { return served, true }}
	env := RoutingEnv{Config: factory.DefaultConfig(), Avail: installedEverywhere{}, Prices: localPrices{}}
	g := estimatedGraph()
	grades, _, out, err := svc.routePieces(store.Work{ID: "w1"}, &g, env)
	if err != nil {
		t.Fatal(err)
	}
	_, low, high, _ := forecast.BuilderRange(served, factory.TraitsOf(g.Pieces[0], grades[0], "low"), "sonnet", catalogRatio())
	if !out[0].Overridden || out[0].EstLowMicros != low || out[0].EstHighMicros != high {
		t.Fatalf("the owner's choice is priced by the forecast %d..%d: %+v", low, high, out[0])
	}
}

func TestRouteForStartEstimatesFromTheStoredGrade(t *testing.T) {
	served := servedFactModels()
	env := RoutingEnv{Config: factory.DefaultConfig(), Avail: installedEverywhere{}, Prices: localPrices{}}
	svc := &Service{Store: storetest.New(), Forecast: func() (forecast.Models, bool) { return served, true },
		Routing: func(store.Work) RoutingEnv { return env }}
	g := estimatedGraph()
	grade := factory.Grade{Final: 3, Facts: []factory.FactResult{{ID: "handles_untrusted_input", SetBy: "planner"}}}
	raw, err := json.Marshal(grade)
	if err != nil {
		t.Fatal(err)
	}
	row := store.WorkPiece{ID: "priced", Grade: 3, GradeJSON: string(raw), Status: store.PieceStatusReady}
	a, err := svc.RouteForStart(store.Work{ID: "w1"}, &ExecGraph{Version: 1, Graph: g, Rows: []store.WorkPiece{row}}, row)
	if err != nil {
		t.Fatal(err)
	}
	_, low, high, _ := forecast.BuilderRange(served, factory.TraitsOf(g.Pieces[0], grade, "high"), "opus", catalogRatio())
	if a.Blocked() || a.EstLowMicros != low || a.EstHighMicros != high {
		t.Fatalf("a piece starts with the forecast range of its stored grade %d..%d: %+v", low, high, a)
	}
	_, noFactLow, _, _ := forecast.BuilderRange(served, factory.TraitsOf(g.Pieces[0], factory.Grade{Final: 3}, "high"), "opus", catalogRatio())
	if noFactLow == low {
		t.Fatal("the stored grade's facts must change the range for this test to prove anything")
	}
}
