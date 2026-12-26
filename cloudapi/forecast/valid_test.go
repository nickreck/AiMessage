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
	if err := Valid(ok(func(m *Models) {
		m.Builder.Features, m.Builder.Terms, m.Builder.Coef = FeatureTerms, []string{"fact:a", "category:b", "kind:ui"}, make([]float64, 5)
		m.Duration.Features, m.Duration.Terms, m.Duration.Coef = FeatureTerms, nil, make([]float64, 1)
	})); err != nil {
		t.Errorf("terms with their coefficients: %v", err)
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
		"terms without their coefficients": func(m *Models) {
			m.Reviewer.Features, m.Reviewer.Terms, m.Reviewer.Coef = FeatureTerms, []string{"fact:a", "kind:ui"}, make([]float64, 2)
		},
		"terms builder without the price ratio": func(m *Models) {
			m.Builder.Features, m.Builder.Terms, m.Builder.Coef = FeatureTerms, []string{"fact:a"}, make([]float64, 2)
		},
		"terms CheckTerms refuses": func(m *Models) {
			m.Duration.Features, m.Duration.Terms, m.Duration.Coef = FeatureTerms, []string{"fact:a", "fact:a"}, make([]float64, 3)
		},
		"terms on a named set":        func(m *Models) { m.Duration.Terms = []string{"yes"} },
		"terms on a commission model": func(m *Models) { m.Master.Terms = []string{"yes"} },
	} {
		if err := Valid(ok(change)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
