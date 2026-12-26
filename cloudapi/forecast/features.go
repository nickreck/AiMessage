package forecast

import (
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
)

// Traits is what the forecast knows of a piece once it is planned: its final grade, how many of
// the rubric's facts the planner answered yes, its blast radius score (1 to 5), how specific it is
// (0 to 1), its kind, its builder's effort ("" counts as medium), every category score of its
// grade by category id and the distinct ids of the facts its grade found true.
type Traits struct {
	Grade       int            `json:"grade"`
	Yes         int            `json:"yes"`
	Blast       int            `json:"blast"`
	Specificity float64        `json:"specificity"`
	Kind        string         `json:"kind,omitempty"`
	Effort      string         `json:"effort,omitempty"`
	Categories  map[string]int `json:"categories,omitempty"`
	Facts       []string       `json:"facts,omitempty"`
}

// The feature sets a piece model can be fitted on. The named sets each add to the one before it.
const (
	// FeatureBase is [1, yes answers, grade, blast radius].
	FeatureBase = "base"
	// FeatureKindEffort adds whether the piece is backend, ui or docs work, and the log of its
	// effort's scale.
	FeatureKindEffort = "kind_effort"
	// FeatureCategories adds the scores of the categories in scoredCategories.
	FeatureCategories = "categories"
	// FeatureTerms is [1, the value of each of the model's own Terms], so a formula tuned in the
	// cloud reaches every Mac with the model.
	FeatureTerms = "terms"
)

// MaxTerms is the most terms a formula may have.
const MaxTerms = 128

// featureSet is a named list of terms, and the way it turns a piece's traits into features.
type featureSet struct {
	name   string
	terms  []string
	vector func(Traits) []float64
}

var (
	baseTerms       = []string{"yes", "grade", "blast"}
	kindEffortTerms = slices.Concat(baseTerms, []string{"kind:backend", "kind:ui", "kind:docs", "log_effort"})
	categoryTerms   = slices.Concat(kindEffortTerms, []string{"category:ambiguity", "category:security",
		"category:external_impact", "category:novelty", "category:verifiability"})
)

// featureSets are every named feature set, fewest features first.
var featureSets = []featureSet{
	builtInSet(FeatureBase, baseTerms),
	builtInSet(FeatureKindEffort, kindEffortTerms),
	builtInSet(FeatureCategories, categoryTerms),
}

func builtInSet(name string, terms []string) featureSet {
	v, err := termsVector(terms)
	if err != nil {
		panic(fmt.Sprintf("feature set %s: %v", name, err))
	}
	return featureSet{name, terms, v}
}

// featureSetOf is the feature set named name: FeatureBase for "" or a name it does not know.
func featureSetOf(name string) featureSet {
	if fs, ok := lookupFeatureSet(name); ok {
		return fs
	}
	return featureSets[0]
}

// lookupFeatureSet is the named feature set called name, with "" naming FeatureBase.
func lookupFeatureSet(name string) (featureSet, bool) {
	if name == "" {
		name = FeatureBase
	}
	for _, fs := range featureSets {
		if fs.name == name {
			return fs, true
		}
	}
	return featureSet{}, false
}

// SetTerms is the named feature set called name written as terms, a copy the caller may change;
// ok is false for a name it does not know.
func SetTerms(name string) ([]string, bool) {
	fs, ok := lookupFeatureSet(name)
	return slices.Clone(fs.terms), ok
}

// size is how many features the set gives.
func (fs featureSet) size() int { return len(fs.vector(Traits{})) }

// vectorOf is how model m reads a piece's traits: from its own Terms on FeatureTerms, else from
// the named set it names. It fails on an unknown set, on terms that do not pass CheckTerms, and on
// Terms given with a named set.
func vectorOf(m LogModel) (func(Traits) []float64, error) {
	if m.Features == FeatureTerms {
		return termsVector(m.Terms)
	}
	if len(m.Terms) > 0 {
		return nil, fmt.Errorf("terms given with feature set %q", m.Features)
	}
	fs, ok := lookupFeatureSet(m.Features)
	if !ok {
		return nil, fmt.Errorf("unknown feature set %q", m.Features)
	}
	return fs.vector, nil
}

// CheckTerms checks a formula's terms: at most MaxTerms, no term twice, and each one of yes,
// grade, blast, specificity, log_effort, category:<id>, fact:<id> or kind:<kind>, where an id is 1
// to 64 of a-z, 0-9 and _.
func CheckTerms(terms []string) error {
	_, err := termsVector(terms)
	return err
}

// termsVector checks terms and is the features they give: 1, then each term's value.
func termsVector(terms []string) (func(Traits) []float64, error) {
	if len(terms) > MaxTerms {
		return nil, fmt.Errorf("%d terms, at most %d", len(terms), MaxTerms)
	}
	values := make([]func(Traits) float64, len(terms))
	seen := make(map[string]bool, len(terms))
	for i, term := range terms {
		if seen[term] {
			return nil, fmt.Errorf("term %q given twice", term)
		}
		seen[term] = true
		v, err := termOf(term)
		if err != nil {
			return nil, err
		}
		values[i] = v
	}
	return func(t Traits) []float64 {
		out := make([]float64, 1, 1+len(values))
		out[0] = 1
		for _, v := range values {
			out = append(out, v(t))
		}
		return out
	}, nil
}

// termID is what may follow the colon of a category, fact or kind term.
var termID = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

// termOf is how term reads a piece's traits.
func termOf(term string) (func(Traits) float64, error) {
	if v, ok := plainTerms[term]; ok {
		return v, nil
	}
	prefix, id, found := strings.Cut(term, ":")
	of, ok := idTerms[prefix]
	if !found || !ok {
		return nil, fmt.Errorf("unknown term %q", term)
	}
	if !termID.MatchString(id) {
		return nil, fmt.Errorf("term %q: the id after %s: must be 1 to 64 of a-z, 0-9 and _", term, prefix)
	}
	return of(id), nil
}

// plainTerms are the terms without an id, by name.
var plainTerms = map[string]func(Traits) float64{
	"yes":         func(t Traits) float64 { return float64(t.Yes) },
	"grade":       func(t Traits) float64 { return float64(clampScore(t.Grade)) },
	"blast":       func(t Traits) float64 { return float64(clampScore(t.Blast)) },
	"specificity": func(t Traits) float64 { return t.Specificity },
	"log_effort":  func(t Traits) float64 { return math.Log(effortScale(t.Effort)) },
}

// idTerms are the terms with an id, by the prefix before the colon.
var idTerms = map[string]func(id string) func(Traits) float64{
	"category": categoryTerm,
	"fact":     factTerm,
	"kind":     kindTerm,
}

// categoryTerm is the score of the category id, 1 when the piece has none.
func categoryTerm(id string) func(Traits) float64 {
	return func(t Traits) float64 {
		score, ok := t.Categories[id]
		if !ok {
			score = 1
		}
		return float64(clampScore(score))
	}
}

// factTerm is 1 when the fact id is true of the piece, else 0.
func factTerm(id string) func(Traits) float64 {
	return func(t Traits) float64 { return indicator(slices.Contains(t.Facts, id)) }
}

// kindTerm is 1 when the piece is of kind id, else 0.
func kindTerm(id string) func(Traits) float64 {
	return func(t Traits) float64 { return indicator(t.Kind == id) }
}

// effortScales is how much more output each builder effort makes than medium.
var effortScales = map[string]float64{"low": 0.7, "medium": 1, "high": 1.4, "xhigh": 1.8, "max": 2.4}

// EffortScales is how much more output each builder effort makes than medium, a copy the caller
// may change. They are the same numbers as the routing estimate's effort scale.
func EffortScales() map[string]float64 { return maps.Clone(effortScales) }

// effortScale is the scale of effort, 1 for "" or one it does not know.
func effortScale(effort string) float64 {
	if s, ok := effortScales[effort]; ok {
		return s
	}
	return 1
}

// spread is how wide the piece's range is against the history's typical spread: 0.6 for a fully
// specific piece, 1 for a half-specific one, 1.4 for a vague one.
func (t Traits) spread() float64 {
	return 0.6 + 0.8*(1-min(1, max(0, t.Specificity)))
}

func indicator(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func clampScore(n int) int { return min(5, max(1, n)) }
