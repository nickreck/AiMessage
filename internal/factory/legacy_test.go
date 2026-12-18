package factory

import (
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// The grading code as it was before the rubric became a setting: hard-coded weights, floors, risk
// and context rules and code facts. The shipped rubric must reproduce it exactly, so the old
// functions are kept here as the reference the property test compares with.

var legacyWeights = []float64{0.20, 0.15, 0.15, 0.10, 0.05, 0.05, 0.15, 0.15}

const (
	legacySharedCodeDependents = 3
	legacyLayerAreas           = 3
	legacyCrossCuttingAreas    = 5
)

func legacyDeriveRisk(security, external, blast int) Risk {
	switch {
	case max(security, external) >= 4 || blast == 5:
		return RiskHigh
	case max(security, external, blast) >= 3:
		return RiskMedium
	}
	return RiskLow
}

func legacyDeriveContext(blast, scopeEntries int) Context {
	switch {
	case blast >= 4 || scopeEntries > 8:
		return ContextLarge
	case blast == 3 || scopeEntries > 3:
		return ContextMedium
	}
	return ContextSmall
}

func legacyCodeFacts(p Piece, dependents int, sensitive map[string]string) []CodeFact {
	reasons := map[string]string{}
	set := func(id, reason string) {
		if _, ok := reasons[id]; !ok {
			reasons[id] = reason
		}
	}
	areas := map[string]bool{}
	whole := false
	multi := false
	for _, e := range p.Scope {
		if isWholeRepo(e) {
			whole = true
		}
		if _, dir, wild := pathSegs(e); dir || wild {
			multi = true
		}
		areas[areaOf(e)] = true
	}
	switch {
	case len(p.Scope) > 1:
		set("several_files", fmt.Sprintf("the scope has %d entries", len(p.Scope)))
	case multi:
		set("several_files", "the scope is a folder or a glob")
	}
	if dependents >= legacySharedCodeDependents {
		set("touches_shared_code", fmt.Sprintf("%d pieces depend on it", dependents))
	}
	if len(areas) >= legacyLayerAreas {
		set("spans_layers", fmt.Sprintf("the scope covers %d areas (%s)", len(areas), joinSorted(areas)))
	}
	switch {
	case whole:
		set("cross_cutting", "the scope is the whole repository")
	case len(areas) >= legacyCrossCuttingAreas:
		set("cross_cutting", fmt.Sprintf("the scope covers %d areas (%s)", len(areas), joinSorted(areas)))
	}
	globs := make([]string, 0, len(sensitive))
	for g := range sensitive {
		globs = append(globs, g)
	}
	sort.Strings(globs)
	for _, g := range globs {
		if strings.TrimSpace(g) == "" {
			continue
		}
		for _, e := range p.Scope {
			if entryHitsGlob(e, g) {
				set(sensitive[g], fmt.Sprintf("the scope entry %q reaches the sensitive path %q", e, g))
				break
			}
		}
	}
	var out []CodeFact
	for _, c := range DefaultGrading().Categories {
		for _, f := range c.Facts {
			if r, ok := reasons[f.ID]; ok {
				out = append(out, CodeFact{ID: f.ID, Reason: r})
			}
		}
	}
	return out
}

func legacyGradePiece(p Piece, dependents int, weights []float64, sensitive map[string]string) Grade {
	rubric := DefaultGrading().Categories
	codeBy := map[string]string{}
	for _, c := range legacyCodeFacts(p, dependents, sensitive) {
		codeBy[c.ID] = c.Reason
	}
	g := Grade{Categories: make([]CategoryScore, 0, len(rubric))}
	scores := make([]float64, len(rubric))
	for i, cat := range rubric {
		cs := CategoryScore{ID: cat.ID, Score: 1, Yes: []string{}, Code: []string{}}
		for _, f := range cat.Facts {
			if a, ok := p.Facts[f.ID]; ok && a.Yes {
				cs.Yes = append(cs.Yes, f.ID)
				cs.Score = max(cs.Score, f.Level)
				g.Facts = append(g.Facts, FactResult{ID: f.ID, Category: cat.ID, Level: f.Level, SetBy: "planner", Evidence: a.Evidence})
			}
			if r, ok := codeBy[f.ID]; ok {
				cs.Code = append(cs.Code, f.ID)
				cs.Score = max(cs.Score, f.Level)
				g.Facts = append(g.Facts, FactResult{ID: f.ID, Category: cat.ID, Level: f.Level, SetBy: "code", Reason: r})
			}
		}
		g.Categories = append(g.Categories, cs)
		scores[i] = float64(cs.Score)
	}
	sum := 0.0
	for _, x := range weights {
		sum += x
	}
	mean := 0.0
	for i, x := range weights {
		mean += x * scores[i]
	}
	mean /= sum
	mean = math.Round(mean*1e6) / 1e6
	g.Mean, g.Computed = mean, clampGrade(int(math.Round(mean)))
	sec, ext, blast := g.Score("security"), g.Score("external_impact"), g.Score("blast_radius")
	switch top := max(sec, ext); {
	case top >= 5:
		g.Floor = 4
	case top == 4:
		g.Floor = 3
	}
	g.Final = clampGrade(max(g.Computed, g.Floor))
	g.Risk = legacyDeriveRisk(sec, ext, blast)
	g.Context = legacyDeriveContext(blast, len(p.Scope))
	return g
}

// Every random answer of the facts, scope, dependents and weights grades the same under the
// shipped rubric as under the code that was hard-coded before.
func TestShippedRubricGradesLikeTheOldHardCodedRules(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	def := DefaultGrading()
	ids := def.FactIDs()
	scopes := [][]string{
		nil, {"x/y.go"}, {"x/**"}, {"**"}, {"internal/auth/a.go"}, {"internal/store/schema.go", "docs/a.md"},
		{"a/x.go", "b/y.go", "c/z.go"}, {"a/x.go", "b/y.go", "c/z.go", "d/q.go", "e/r.go"},
		{"api/openapi.json"}, {".github/workflows/ci.yml"}, {"cmd/a.go", "cmd/b.go", "cmd/c.go", "cmd/d.go", "cmd/e.go", "cmd/f.go", "cmd/g.go", "cmd/h.go", "cmd/i.go"},
		{"internal/pricing/p.go", "internal/readonly/r.go", "internal/secrets/token.go"},
	}
	custom := map[string]string{"**/billing/**": "changes_billing_budget_or_pricing", "docs/**": "needs_new_tests"}
	for i := 0; i < 3000; i++ {
		p := Piece{ID: "p", Scope: scopes[rng.Intn(len(scopes))], Facts: def.NoFacts()}
		for _, id := range ids {
			if rng.Intn(4) == 0 {
				p.Facts[id] = FactAnswer{Yes: true, Evidence: "e"}
			}
		}
		weights := append([]float64(nil), legacyWeights...)
		rubric := def.Clone()
		if i%2 == 1 { // random weights too
			for k := range weights {
				weights[k] = float64(rng.Intn(9)) / 4
				if k == 0 && weights[0] == 0 {
					weights[0] = 1
				}
				rubric.Categories[k].Weight = weights[k]
			}
		}
		sens := DefaultSensitivePaths()
		if i%3 == 0 {
			sens = custom
		} else if i%7 == 0 {
			sens = nil
		}
		dep := rng.Intn(6)
		want := legacyGradePiece(p, dep, weights, sens)
		got := GradePiece(p, dep, rubric, sens)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("case %d (scope %v, dependents %d): shipped rubric graded\n%+v\nbut the old rules gave\n%+v", i, p.Scope, dep, got, want)
		}
		if !reflect.DeepEqual(CodeFacts(p, dep, def, sens), legacyCodeFacts(p, dep, sens)) {
			t.Fatalf("case %d: code facts differ", i)
		}
	}
	// Derived risk and context over every combination of scores.
	for sec := 1; sec <= 5; sec++ {
		for ext := 1; ext <= 5; ext++ {
			for blast := 1; blast <= 5; blast++ {
				g := Grade{Categories: []CategoryScore{{ID: "security", Score: sec}, {ID: "external_impact", Score: ext}, {ID: "blast_radius", Score: blast}}}
				if got, want := def.DeriveRisk(g), legacyDeriveRisk(sec, ext, blast); got != want {
					t.Fatalf("risk %d/%d/%d: %s, want %s", sec, ext, blast, got, want)
				}
				for scope := 0; scope <= 10; scope++ {
					if got, want := def.DeriveContext(g, scope), legacyDeriveContext(blast, scope); got != want {
						t.Fatalf("context blast %d scope %d: %s, want %s", blast, scope, got, want)
					}
				}
			}
		}
	}
}
