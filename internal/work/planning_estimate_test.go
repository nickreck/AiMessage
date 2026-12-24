//go:build integration

package work

import (
	"testing"

	"github.com/nickreck/guild/cloudapi/forecast"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// manager saves a manager session of a work item on a model.
func (f *svcFixture) manager(t *testing.T, workID, model string) {
	t.Helper()
	if err := f.st.SaveSession(store.Session{ID: "m-" + workID, Name: "Plan", Status: "idle", Role: "manager", WorkID: workID, Model: model,
		StartedAt: historyBase, StateAt: historyBase}); err != nil {
		t.Fatal(err)
	}
}

func TestThePlanningEstimateIsWrittenOnceAndRead(t *testing.T) {
	f := newSvc(t, 5)
	f.manager(t, "w1", "opus")
	if f.PlanningEstimateOf("w1") != nil {
		t.Fatal("an estimate before any was written")
	}
	if err := f.RecordPlanningEstimate("w1", 3, "haiku"); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordPlanningEstimate("w1", 9, "haiku"); err != nil { // a second call changes nothing
		t.Fatal(err)
	}
	es, _ := f.st.EntriesOfKind("w1", KindPlanningEstimate)
	if len(es) != 1 || es[0].Body == "" {
		t.Fatalf("%+v", es)
	}
	got := f.PlanningEstimateOf("w1")
	ratio := factory.RatioFrom(factory.CatalogPrices{})
	want, _ := forecast.ForecastPlanning(forecast.DefaultModels(), 3, "opus", ratio)
	if got == nil || got.PlanningForecast != want || got.SizedBy != "haiku" || got.USD != usdOf(want.P50Micros) || got.LowUSD >= got.HighUSD {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestAPlanningEstimateWithoutAGuessSaysNoModelSizedIt(t *testing.T) {
	f := newSvc(t, 5)
	f.manager(t, "w1", "opus")
	if err := f.RecordPlanningEstimate("w1", 0, "haiku"); err != nil {
		t.Fatal(err)
	}
	got := f.PlanningEstimateOf("w1")
	if got == nil || got.Guess != 0 || got.SizedBy != "" || got.P50Micros <= 0 {
		t.Fatalf("%+v", got)
	}
}

// The graph view's cost range is the forecast: builders, reviewers and the master.
func TestTheGraphViewCarriesTheCostForecast(t *testing.T) {
	f := newSvc(t, 5)
	f.manager(t, "w1", "opus")
	f.planned(t)
	gv, err := f.Graph("w1")
	if err != nil || gv == nil || gv.Forecast == nil {
		t.Fatalf("%v %+v", err, gv)
	}
	fc := gv.Forecast
	if fc.BuildersMicros <= 0 || fc.ReviewersMicros <= 0 || fc.MasterMicros <= 0 || fc.Basis != forecast.BasisDefaults {
		t.Errorf("%+v", fc)
	}
	if gv.EstLowMicros != fc.LowMicros || gv.EstHighMicros != fc.HighMicros || gv.EstUSD != usdOf(fc.P50Micros) || !(gv.EstLowMicros < fc.P50Micros && fc.P50Micros < gv.EstHighMicros) {
		t.Errorf("view %d..%d (%v), forecast %+v", gv.EstLowMicros, gv.EstHighMicros, gv.EstUSD, fc)
	}
}
