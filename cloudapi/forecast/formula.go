package forecast

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
)

// Formula is a way to fit a piece model: the terms it is fitted on (see CheckTerms) and the ridge
// Lambda that pulls their coefficients towards 0. A Lambda under minRidge fits with minRidge.
type Formula struct {
	Terms  []string `json:"terms"`
	Lambda float64  `json:"lambda"`
}

// MaxLambda is the largest Lambda a formula may have.
const MaxLambda = 1000

// Check checks f: its terms pass CheckTerms and its Lambda is a number from 0 to MaxLambda.
func (f Formula) Check() error {
	_, err := f.vector()
	return err
}

// vector checks f and is the features its terms give.
func (f Formula) vector() (func(Traits) []float64, error) {
	if math.IsNaN(f.Lambda) || f.Lambda < 0 || f.Lambda > MaxLambda {
		return nil, fmt.Errorf("lambda %v is not a number from 0 to %d", f.Lambda, MaxLambda)
	}
	return termsVector(f.Terms)
}

// FitFormula fits part (PartBuilder, PartReviewer or PartDuration) on formula f over every piece
// that says something of it, as a FeatureTerms model of BasisHistory. ok is false for a part it
// does not know, a formula that does not pass Check, or pieces FitLogRidge cannot fit.
func FitFormula(pieces []PieceSample, part string, f Formula) (LogModel, bool) {
	p, okPart := lookupPart(part)
	c, err := formulaCandidate(FeatureTerms, f)
	if !okPart || err != nil {
		return LogModel{}, false
	}
	return c.fit(observe(pieces, c.vector, p))
}

// BacktestFormula scores formula f on part as Backtest scores a named set, the Score's Set being
// FeatureTerms, and is every forecast it made. A part it does not know or a formula that does not
// pass Check scores N 0.
func BacktestFormula(pieces []PieceSample, part string, f Formula) (Score, []Prediction) {
	p, okPart := lookupPart(part)
	c, err := formulaCandidate(FeatureTerms, f)
	if !okPart || err != nil {
		return Score{Set: FeatureTerms, Part: part, Lambda: f.Lambda}, nil
	}
	return backtest(observe(pieces, c.vector, p), c, part)
}

// MinFactSupport is how many pieces must have a fact true for RubricFormula to give it a term.
const MinFactSupport = 5

// RubricLambdas are the ridge strengths Select tries the rubric formula at, a copy the caller may
// change.
func RubricLambdas() []float64 { return []float64{0.3, 1, 3, 10} }

// rubricKindTerms are the terms of the rubric formula that do not come from the rubric.
var rubricKindTerms = []string{"kind:backend", "kind:ui", "kind:docs", "log_effort"}

// RubricFormula is the formula of every criterion the rubric graded the pieces on: a category term
// for every category any piece has, a fact term for every fact true in at least MinFactSupport
// pieces, and the kind and effort terms of FeatureKindEffort, sorted. It leaves out the grade, the
// yes count and the blast radius, which the categories and facts already hold. An id that is not
// a valid term id is skipped, and when there would be more than MaxTerms the criteria of the
// fewest pieces are left out.
func RubricFormula(pieces []PieceSample, lambda float64) Formula {
	support := map[string]int{}
	for _, s := range pieces {
		for id := range s.Categories {
			support["category:"+id]++
		}
		for _, id := range s.Facts {
			support["fact:"+id]++
		}
	}
	var criteria []string
	for term, n := range support {
		if _, err := termOf(term); err == nil && (n >= MinFactSupport || !strings.HasPrefix(term, "fact:")) {
			criteria = append(criteria, term)
		}
	}
	slices.SortFunc(criteria, func(a, b string) int { return cmp.Or(cmp.Compare(support[b], support[a]), cmp.Compare(a, b)) })
	terms := slices.Concat(rubricKindTerms, criteria[:min(len(criteria), MaxTerms-len(rubricKindTerms))])
	slices.Sort(terms)
	return Formula{Terms: terms, Lambda: lambda}
}
