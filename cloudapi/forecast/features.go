package forecast

import (
	"maps"
	"math"
)

// Traits is what the forecast knows of a piece once it is planned: its final grade, how many of
// the rubric's facts the planner answered yes, its blast radius score (1 to 5), how specific it is
// (0 to 1), its kind, its builder's effort ("" counts as medium) and every category score of its
// grade by category id.
type Traits struct {
	Grade       int            `json:"grade"`
	Yes         int            `json:"yes"`
	Blast       int            `json:"blast"`
	Specificity float64        `json:"specificity"`
	Kind        string         `json:"kind,omitempty"`
	Effort      string         `json:"effort,omitempty"`
	Categories  map[string]int `json:"categories,omitempty"`
}

// The feature sets a piece model can be fitted on. Each adds to the one before it.
const (
	// FeatureBase is [1, yes answers, grade, blast radius].
	FeatureBase = "base"
	// FeatureKindEffort adds whether the piece is backend, ui or docs work, and the log of its
	// effort's scale.
	FeatureKindEffort = "kind_effort"
	// FeatureCategories adds the scores of the categories in scoredCategories.
	FeatureCategories = "categories"
)

// featureSet is a named way to turn a piece's traits into the features of a piece model.
type featureSet struct {
	name   string
	vector func(Traits) []float64
}

// featureSets are every feature set, fewest features first.
var featureSets = []featureSet{
	{FeatureBase, baseFeatures},
	{FeatureKindEffort, kindEffortFeatures},
	{FeatureCategories, categoryFeatures},
}

// featureSetOf is the feature set named name: FeatureBase for "" or a name it does not know
// (Valid refuses a model with one).
func featureSetOf(name string) featureSet {
	if fs, ok := lookupFeatureSet(name); ok {
		return fs
	}
	return featureSets[0]
}

// lookupFeatureSet is the feature set named name, with "" naming FeatureBase.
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

// size is how many features the set gives.
func (fs featureSet) size() int { return len(fs.vector(Traits{})) }

func baseFeatures(t Traits) []float64 {
	return []float64{1, float64(t.Yes), float64(clampScore(t.Grade)), float64(clampScore(t.Blast))}
}

// splitKinds are the kinds FeatureKindEffort tells apart from the rest: the most common ones.
var splitKinds = []string{"backend", "ui", "docs"}

func kindEffortFeatures(t Traits) []float64 {
	out := baseFeatures(t)
	for _, k := range splitKinds {
		out = append(out, indicator(t.Kind == k))
	}
	return append(out, math.Log(effortScale(t.Effort)))
}

// scoredCategories are the rubric categories FeatureCategories adds, by id.
var scoredCategories = []string{"ambiguity", "security", "external_impact", "novelty", "verifiability"}

func categoryFeatures(t Traits) []float64 {
	out := kindEffortFeatures(t)
	for _, c := range scoredCategories {
		score, ok := t.Categories[c]
		if !ok {
			score = 1
		}
		out = append(out, float64(clampScore(score)))
	}
	return out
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
