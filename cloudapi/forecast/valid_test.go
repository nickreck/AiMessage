package forecast

import (
	"math"
	"slices"
	"testing"
)

func TestValid(t *testing.T) {
	if err := Valid(DefaultModels()); err != nil {
		t.Fatalf("the defaults: %v", err)
	}
	ok := func(change func(*Models)) Models {
		m := DefaultModels()
		change(&m)
		return m
	}
	if err := Valid(ok(func(m *Models) {
		m.Builder.Features, m.Builder.Coef, m.Builder.Basis = FeatureKindEffort, make([]float64, 9), BasisHistory
		m.Duration.Features, m.Duration.Coef = FeatureCategories, make([]float64, 13)
		m.Reviewer.Features = FeatureBase
	})); err != nil {
		t.Errorf("richer sets with their coefficients: %v", err)
	}
	for name, change := range map[string]func(*Models){
		"unknown set":                     func(m *Models) { m.Builder.Features = "mystery" },
		"a set without its coefficients":  func(m *Models) { m.Reviewer.Features = FeatureKindEffort },
		"builder without the price ratio": func(m *Models) { m.Builder.Coef = m.Builder.Coef[:4] },
		"duration with one too many":      func(m *Models) { m.Duration.Coef = append(slices.Clone(m.Duration.Coef), 0) },
		"a commission model with a set":   func(m *Models) { m.Master.Features = FeatureBase },
		"a commission model of 3":         func(m *Models) { m.PlanCost.Coef = []float64{1, 2, 3} },
		"NaN coefficient":                 func(m *Models) { m.Builder.Coef = []float64{0, 0, math.NaN(), 0, 0} },
		"infinite coefficient":            func(m *Models) { m.PlanTime.Coef = []float64{math.Inf(1), 0} },
		"NaN sigma":                       func(m *Models) { m.Reviewer.Sigma = math.NaN() },
		"infinite sigma":                  func(m *Models) { m.Master.Sigma = math.Inf(1) },
		"zero sigma":                      func(m *Models) { m.Duration.Sigma = 0 },
		"negative sigma":                  func(m *Models) { m.PlanCost.Sigma = -1 },
		"negative n":                      func(m *Models) { m.Builder.N = -1 },
		"unknown basis":                   func(m *Models) { m.PlanTime.Basis = "guess" },
		"no models at all":                func(m *Models) { *m = Models{} },
	} {
		if err := Valid(ok(change)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
