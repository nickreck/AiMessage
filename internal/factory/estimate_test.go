package factory

import (
	"math"
	"strings"
	"testing"

	"github.com/nickreck/guild/cloudapi/forecast"
)

// termsModels are forecast models whose builder part prices a piece from its effort and one fact,
// then the log price ratio.
func termsModels() forecast.Models {
	m := forecast.DefaultModels()
	m.Builder = forecast.LogModel{Features: forecast.FeatureTerms, Terms: []string{"log_effort", "fact:adds_route"},
		Coef: []float64{math.Log(2), 1, 0.7, 1}, Sigma: 0.4, N: 50, Basis: "history"}
	return m
}

func termsEstimator(pr Prices) ForecastEstimator {
	r := req(KindBackend, 3, RiskLow, ContextMedium)
	return ForecastEstimator{Models: termsModels(), Traits: forecast.Traits{Grade: 3, Kind: "backend", Facts: []string{"adds_route"}, Specificity: 0.5},
		Ratio: RatioFrom(pr), Fallback: table(r, pr)}
}

func TestForecastEstimatorPricesFromTheBuilderModel(t *testing.T) {
	est := termsEstimator(testPrices)
	got, ok := est.Estimate("opus", "high")
	traits := est.Traits
	traits.Effort = "high"
	p50, low, high, priced := forecast.BuilderRange(est.Models, traits, "opus", est.Ratio)
	if !ok || !priced || got != (Range{BaseMicros: p50, LowMicros: low, HighMicros: high}) {
		t.Fatalf("estimate %+v (ok %v), want the builder range %d %d %d", got, ok, p50, low, high)
	}
	if !(got.LowMicros < got.BaseMicros && got.BaseMicros < got.HighMicros) {
		t.Fatalf("range out of order: %+v", got)
	}
	if lowEffort, _ := est.Estimate("opus", "low"); lowEffort.BaseMicros >= got.BaseMicros {
		t.Fatalf("the effort asked for must reach the model: low %+v, high %+v", lowEffort, got)
	}
	if tbl, _ := est.Fallback.Estimate("opus", "high"); tbl == got {
		t.Fatalf("the forecast estimate must not be the table's: %+v", got)
	}
}

func TestForecastEstimatorFallsBackToTheTableWithoutAPrice(t *testing.T) {
	r := req(KindBackend, 3, RiskLow, ContextMedium)
	est := termsEstimator(testPrices)
	est.Ratio = RatioFrom(fakePrices{})
	got, ok := est.Estimate("opus", "high")
	want, wantOK := table(r, testPrices).Estimate("opus", "high")
	if !ok || !wantOK || got != want {
		t.Fatalf("estimate %+v (ok %v), want the table's %+v", got, ok, want)
	}
	if _, ok := termsEstimator(fakePrices{}).Estimate("opus", "high"); ok {
		t.Fatal("with no price anywhere there is no estimate")
	}
}

func TestTableEstimatorIsTheTokenTable(t *testing.T) {
	r := req(KindDocs, 4, RiskLow, ContextLarge)
	got, ok := table(r, testPrices).Estimate("sonnet", "max")
	want, wantOK := EstimateCost(r, "sonnet", "max", DefaultEstimates(), testPrices)
	if ok != wantOK || got != want || !ok {
		t.Fatalf("table %+v, want %+v", got, want)
	}
}

func TestRouteChosenChecksTheBudgetAgainstTheForecastLowEnd(t *testing.T) {
	r := req(KindBackend, 3, RiskLow, ContextMedium)
	est := termsEstimator(testPrices)
	rng, _ := est.Estimate("opus", "high")
	fits := RouteChosen(r, chosen("opus", "high"), est, allAvail(), Budget{Limited: true, RemainingMicros: rng.LowMicros})
	if fits.Blocked() || fits.EstLowMicros != rng.LowMicros || fits.EstHighMicros != rng.HighMicros {
		t.Fatalf("a budget equal to the forecast low end must pass with the forecast range %+v: %+v", rng, fits)
	}
	over := RouteChosen(r, chosen("opus", "high"), est, allAvail(), Budget{Limited: true, RemainingMicros: rng.LowMicros - 1})
	if !over.Blocked() || !strings.Contains(over.Reason, "the low estimate "+usd(rng.LowMicros)) {
		t.Fatalf("a budget below the forecast low end must block: %+v", over)
	}
}

func TestOverrideEstimatesWithTheEstimator(t *testing.T) {
	r := req(KindBackend, 3, RiskLow, ContextMedium)
	est := termsEstimator(testPrices)
	rng, _ := est.Estimate("sonnet", "")
	a := Override(r, "sonnet", "", est, allAvail())
	if a.EstLowMicros != rng.LowMicros || a.EstHighMicros != rng.HighMicros {
		t.Fatalf("override %+v, want the estimator's range %+v", a, rng)
	}
	if a := Override(r, "sonnet", "", termsEstimator(fakePrices{}), allAvail()); a.EstLowMicros != 0 || a.EstHighMicros != 0 || a.Blocked() {
		t.Fatalf("an unpriced override stands with no estimate: %+v", a)
	}
}
