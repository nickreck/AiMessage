package forecast

import (
	"fmt"
	"math"
	"slices"
	"strings"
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

func TestCheckTerms(t *testing.T) {
	good := []string{"yes", "grade", "blast", "specificity", "log_effort", "category:blast_radius", "fact:adds_route_2", "kind:ui", "fact:" + strings.Repeat("a", 64)}
	if err := CheckTerms(good); err != nil {
		t.Errorf("every kind of term: %v", err)
	}
	if err := CheckTerms(nil); err != nil {
		t.Errorf("no terms is the intercept alone: %v", err)
	}
	full := make([]string, MaxTerms)
	for i := range full {
		full[i] = fmt.Sprintf("fact:f%d", i)
	}
	if err := CheckTerms(full); err != nil {
		t.Errorf("MaxTerms terms: %v", err)
	}
	for name, terms := range map[string][]string{
		"an unknown term":         {"yes", "mystery"},
		"an unknown prefix":       {"colour:red"},
		"a plain term with an id": {"grade:3"},
		"an empty id":             {"fact:"},
		"an upper case id":        {"category:Security"},
		"a dash in the id":        {"kind:back-end"},
		"a second colon":          {"fact:a:b"},
		"an id of 65":             {"fact:" + strings.Repeat("a", 65)},
		"a term twice":            {"kind:ui", "grade", "kind:ui"},
		"one over MaxTerms":       append(slices.Clone(full), "yes"),
	} {
		if err := CheckTerms(terms); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestTermValues(t *testing.T) {
	tr := Traits{Grade: 9, Yes: 4, Blast: 0, Specificity: 0.25, Kind: "docs", Effort: "xhigh",
		Categories: map[string]int{"security": 4, "novelty": 7}, Facts: []string{"adds_route", "touches_db"}}
	for term, want := range map[string]float64{
		"yes":               4,
		"grade":             5,
		"blast":             1,
		"specificity":       0.25,
		"log_effort":        math.Log(1.8),
		"category:security": 4,
		"category:novelty":  5,
		"category:missing":  1,
		"fact:touches_db":   1,
		"fact:absent":       0,
		"kind:docs":         1,
		"kind:ui":           0,
	} {
		v, err := termOf(term)
		if err != nil {
			t.Fatalf("%s: %v", term, err)
		}
		if got := v(tr); got != want {
			t.Errorf("%s: %v, want %v", term, got, want)
		}
	}
	v, _ := termsVector([]string{"fact:adds_route", "grade"})
	if got := v(tr); !slices.Equal(got, []float64{1, 1, 5}) {
		t.Errorf("a formula's features are 1 then each term: %v", got)
	}
}

// The named sets read a piece exactly as their terms do.
func TestSetTerms(t *testing.T) {
	terms, ok := SetTerms(FeatureKindEffort)
	if !ok || !slices.Equal(terms, []string{"yes", "grade", "blast", "kind:backend", "kind:ui", "kind:docs", "log_effort"}) {
		t.Errorf("kind_effort: %v %v", terms, ok)
	}
	terms[0] = "changed"
	if again, _ := SetTerms(FeatureKindEffort); again[0] != "yes" {
		t.Error("changing what SetTerms returned changed the set")
	}
	if _, ok := SetTerms("mystery"); ok {
		t.Error("an unknown set has terms")
	}
	if base, _ := SetTerms(""); !slices.Equal(base, []string{"yes", "grade", "blast"}) {
		t.Errorf("an empty name is base: %v", base)
	}
}

func TestPieceMedianOnATermsModel(t *testing.T) {
	m := LogModel{Coef: []float64{0, 1, 0.5}, Features: FeatureTerms, Terms: []string{"fact:adds_route", "category:novelty"}}
	tr := Traits{Facts: []string{"adds_route"}, Categories: map[string]int{"novelty": 2}}
	if got := m.PieceMedian(tr); math.Abs(got-math.Exp(2)) > 1e-12 {
		t.Errorf("fact 1 and novelty 2 at half: %v, want e^2", got)
	}
	bad := LogModel{Coef: []float64{0, 1}, Features: FeatureTerms, Terms: []string{"mystery"}}
	if got := bad.PieceMedian(Traits{Yes: 1}); math.Abs(got-math.E) > 1e-12 {
		t.Errorf("a terms model Valid refuses reads as base: %v, want e", got)
	}
}
