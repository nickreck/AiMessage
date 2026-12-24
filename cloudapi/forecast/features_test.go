package forecast

import (
	"math"
	"slices"
	"testing"
)

func TestFeatureSetLayouts(t *testing.T) {
	base := []float64{1, 3, 5, 1} // the grade and blast radius are clamped to 1..5
	traits := Traits{Grade: 7, Yes: 3, Blast: 0, Kind: "ui", Effort: "high", Categories: map[string]int{"security": 4, "novelty": 9}}
	for _, tt := range []struct {
		name string
		set  string
		t    Traits
		want []float64
	}{
		{"base", FeatureBase, traits, base},
		{"an empty name is base", "", traits, base},
		{"kind and effort", FeatureKindEffort, traits, append(slices.Clone(base), 0, 1, 0, math.Log(1.4))},
		{"empty effort counts as medium", FeatureKindEffort, Traits{Grade: 7, Yes: 3, Kind: "backend"}, append(slices.Clone(base), 1, 0, 0, 0)},
		{"another kind is none of the three", FeatureKindEffort, Traits{Grade: 7, Yes: 3, Kind: "refactor", Effort: "max"}, append(slices.Clone(base), 0, 0, 0, math.Log(2.4))},
		{"categories, a missing one counting as 1", FeatureCategories, traits,
			append(slices.Clone(base), 0, 1, 0, math.Log(1.4), 1, 4, 1, 5, 1)},
		{"no categories at all", FeatureCategories, Traits{Grade: 7, Yes: 3, Kind: "docs", Effort: "low"},
			append(slices.Clone(base), 0, 0, 1, math.Log(0.7), 1, 1, 1, 1, 1)},
	} {
		fs, ok := lookupFeatureSet(tt.set)
		if !ok {
			t.Fatalf("%s: set %q unknown", tt.name, tt.set)
		}
		if got := fs.vector(tt.t); !slices.Equal(got, tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
		if fs.size() != len(tt.want) {
			t.Errorf("%s: size %d, want %d", tt.name, fs.size(), len(tt.want))
		}
	}
	if _, ok := lookupFeatureSet("mystery"); ok {
		t.Error("an unknown set was found")
	}
}

func TestPieceMedianBuildsTheModelsOwnFeatures(t *testing.T) {
	tr := Traits{Grade: 2, Yes: 1, Blast: 1, Kind: "backend"}
	kind := LogModel{Coef: []float64{0, 0, 0, 0, 1, 0, 0, 0}, Features: FeatureKindEffort}
	if got := kind.PieceMedian(tr); math.Abs(got-math.E) > 1e-12 {
		t.Errorf("a backend piece on a model that only counts backend: %v, want e", got)
	}
	builder := LogModel{Coef: []float64{0, 0, 0, 0, 1}}
	if got := builder.PieceMedian(tr, math.Log(3)); math.Abs(got-3) > 1e-12 {
		t.Errorf("the extra feature follows the set's: %v, want 3", got)
	}
	unknown := LogModel{Coef: []float64{0, 1}, Features: "mystery"}
	if got := unknown.PieceMedian(tr); math.Abs(got-math.E) > 1e-12 {
		t.Errorf("an unknown set reads as base: %v, want e", got)
	}
}

func TestEffortScalesIsACopy(t *testing.T) {
	EffortScales()["high"] = 9
	if effortScale("high") != 1.4 {
		t.Error("changing what EffortScales returned changed the forecast")
	}
	if effortScale("") != 1 || effortScale("mystery") != 1 {
		t.Error("an empty or unknown effort scales by 1")
	}
}
