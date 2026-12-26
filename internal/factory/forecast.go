package factory

import (
	"slices"
	"strings"

	"github.com/nickreck/guild/cloudapi/forecast"
)

// What the factory adds to the forecast (cloudapi/forecast): the traits of a planned piece, read
// from the piece and its grade, and the price ratios of the models, read from a price catalog.

// ForecastReference is the model price ratios are measured against.
const ForecastReference = "sonnet"

// TraitsOf reads the traits of a planned piece from the piece, its grade and the effort its
// builder runs at. Facts are the distinct ids of the grade's true facts, sorted.
func TraitsOf(p Piece, g Grade, effort string) forecast.Traits {
	yes := 0
	for _, a := range p.Facts {
		if a.Yes {
			yes++
		}
	}
	grade := g.Final
	if grade == 0 {
		grade = p.Grade
	}
	var cats map[string]int
	if len(g.Categories) > 0 {
		cats = make(map[string]int, len(g.Categories))
		for _, c := range g.Categories {
			cats[c.ID] = c.Score
		}
	}
	return forecast.Traits{Grade: clampGrade(grade), Yes: yes, Blast: g.Score("blast_radius"), Specificity: Specificity(p, g),
		Kind: string(p.Kind), Effort: effort, Categories: cats, Facts: factIDs(g.Facts)}
}

// factIDs are the distinct ids of facts, sorted, or nil when there are none.
func factIDs(facts []FactResult) []string {
	var ids []string
	for _, f := range facts {
		ids = append(ids, f.ID)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// Specificity says how pinned down a piece is, from 0 (vague) to 1 (exact): the mean of the share
// of its scope that names exact files rather than folders or globs, the share of its acceptance
// criteria that name something checkable (a path, a command, a test, code in backticks), and how
// settled the rubric's ambiguity category scores it (1 settled, 5 open).
func Specificity(p Piece, g Grade) float64 {
	exact := 0
	for _, s := range p.Scope {
		if exactPath(s) {
			exact++
		}
	}
	checkable := 0
	for _, a := range p.Acceptance {
		if checkableCriterion(a) {
			checkable++
		}
	}
	share := func(n, of int) float64 {
		if of == 0 {
			return 0
		}
		return float64(n) / float64(of)
	}
	settled := float64(5-min(5, max(1, g.Score("ambiguity")))) / 4
	return (share(exact, len(p.Scope)) + share(checkable, len(p.Acceptance)) + settled) / 3
}

func exactPath(s string) bool {
	s = strings.TrimPrefix(s, "./")
	if s == "" || strings.HasSuffix(s, "/") || strings.ContainsAny(s, "*?[") {
		return false
	}
	return strings.Contains(s[strings.LastIndex(s, "/")+1:], ".")
}

func checkableCriterion(a string) bool {
	if strings.Contains(a, "`") || strings.Contains(a, "/") {
		return true
	}
	l := strings.ToLower(a)
	for _, w := range []string{"go test", "swift test", "test", ".go", ".swift", ".md", "()"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

// RatioFrom measures price ratios with pr on the token mix of a typical grade 3 piece.
func RatioFrom(pr Prices) forecast.PriceRatio {
	u, reqs := DefaultEstimates().TokensFor(Request{Grade: 3, Kind: KindBackend, Context: ContextMedium}, "medium")
	ref, refOK := pr.Cost(ForecastReference, u, reqs)
	return func(model string) (float64, bool) {
		if model == "" {
			model = ForecastReference
		}
		c, ok := pr.Cost(model, u, reqs)
		if !ok || !refOK || ref <= 0 || c <= 0 {
			return 0, false
		}
		return float64(c) / float64(ref), true
	}
}
