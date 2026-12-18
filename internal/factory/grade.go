package factory

import (
	"encoding/json"
	"fmt"
	"math"
)

// Weights are how much each category counts in the weighted mean. They need not sum to one.
type Weights struct {
	Ambiguity      float64 `json:"ambiguity"`
	BlastRadius    float64 `json:"blast_radius"`
	Security       float64 `json:"security"`
	ExternalImpact float64 `json:"external_impact"`
	Cost           float64 `json:"cost"`
	Latency        float64 `json:"latency"`
	Novelty        float64 `json:"novelty"`
	Verifiability  float64 `json:"verifiability"`
}

// DefaultWeights are the shipped weights.
func DefaultWeights() Weights {
	return Weights{Ambiguity: 0.20, BlastRadius: 0.15, Security: 0.15, ExternalImpact: 0.10, Cost: 0.05, Latency: 0.05, Novelty: 0.15, Verifiability: 0.15}
}

// UnmarshalJSON reads weights. A value written for the old five categories (it has keys that are
// not categories now, such as breadth or risk_score) cannot mean anything today, so it reads as
// the shipped defaults. Categories left out are zero.
func (w *Weights) UnmarshalJSON(raw []byte) error {
	var m map[string]float64
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	known := map[string]bool{}
	for _, c := range rubric {
		known[c.ID] = true
	}
	for k := range m {
		if !known[k] {
			*w = DefaultWeights()
			return nil
		}
	}
	*w = Weights{Ambiguity: m["ambiguity"], BlastRadius: m["blast_radius"], Security: m["security"], ExternalImpact: m["external_impact"],
		Cost: m["cost"], Latency: m["latency"], Novelty: m["novelty"], Verifiability: m["verifiability"]}
	return nil
}

// byCategory lists the weights in rubric order.
func (w Weights) byCategory() []float64 {
	return []float64{w.Ambiguity, w.BlastRadius, w.Security, w.ExternalImpact, w.Cost, w.Latency, w.Novelty, w.Verifiability}
}

// Validate checks the weights are usable: none negative or not a number, and not all zero.
func (w Weights) Validate() []string {
	var errs []string
	sum := 0.0
	for i, v := range w.byCategory() {
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			errs = append(errs, fmt.Sprintf("weight %s must be a number of 0 or more", rubric[i].ID))
			continue
		}
		sum += v
	}
	if len(errs) == 0 && sum <= 0 {
		errs = append(errs, "the weights must not all be zero")
	}
	return errs
}

// CategoryScore is how one category scored.
type CategoryScore struct {
	ID    string `json:"id"`
	Score int    `json:"score"`
	// Yes are the facts the planner answered yes; Code the facts code set.
	Yes  []string `json:"yes"`
	Code []string `json:"code"`
}

// FactResult is one true fact of a grade: who set it, with the planner's evidence or code's reason.
type FactResult struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Level    int    `json:"level"`
	SetBy    string `json:"set_by"`
	Evidence string `json:"evidence,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// Grade is how a piece's grade was reached.
type Grade struct {
	// Mean is the weighted mean of the category scores.
	Mean float64 `json:"mean"`
	// Computed is Mean rounded to 1..5 (halves round up).
	Computed int `json:"computed"`
	// Floor is the lowest the grade may be: 4 when security or external impact scores 5, 3 when
	// either scores 4, else 0.
	Floor int `json:"floor"`
	// Final is the larger of Computed and Floor.
	Final      int             `json:"final"`
	Categories []CategoryScore `json:"categories"`
	// Facts are the true facts, from the planner and from code.
	Facts []FactResult `json:"facts,omitempty"`
	// Risk and Context are derived from the category scores.
	Risk    Risk    `json:"risk,omitempty"`
	Context Context `json:"context,omitempty"`
}

func clampGrade(n int) int { return min(5, max(1, n)) }

// Score returns the score of a category, 1 when it is absent.
func (g Grade) Score(category string) int {
	for _, c := range g.Categories {
		if c.ID == category {
			return c.Score
		}
	}
	return 1
}

// DeriveRisk is the risk of a piece from its category scores: high when security or external
// impact scores 4 or more, or the blast radius is 5; medium when any of the three scores 3 or
// more.
func DeriveRisk(security, external, blast int) Risk {
	switch {
	case max(security, external) >= 4 || blast == 5:
		return RiskHigh
	case max(security, external, blast) >= 3:
		return RiskMedium
	}
	return RiskLow
}

// DeriveContext is how much a builder must read: large when the blast radius is 4 or more or the
// scope has more than 8 entries, medium when the radius is 3 or the scope has more than 3.
func DeriveContext(blast, scopeEntries int) Context {
	switch {
	case blast >= 4 || scopeEntries > 8:
		return ContextLarge
	case blast == 3 || scopeEntries > 3:
		return ContextMedium
	}
	return ContextSmall
}

// GradePiece grades a piece deterministically from its fact answers and the facts code sets.
// dependents is how many pieces depend on it and sensitive the sensitive paths in force (nil for
// none). Unknown fact ids are ignored; Validate rejects them before a graph is graded.
func GradePiece(p Piece, dependents int, w Weights, sensitive map[string]string) Grade {
	codeBy := map[string]string{}
	for _, c := range CodeFacts(p, dependents, sensitive) {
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
	weights := w.byCategory()
	sum := 0.0
	for _, x := range weights {
		sum += x
	}
	if sum <= 0 {
		weights, sum = DefaultWeights().byCategory(), 1
	}
	mean := 0.0
	for i, x := range weights {
		mean += x * scores[i]
	}
	mean /= sum
	// Round off float noise first so 2.4999999999 does not fall under the .5 boundary.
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
	g.Risk = DeriveRisk(sec, ext, blast)
	g.Context = DeriveContext(blast, len(p.Scope))
	return g
}

// PlanGradeResult is a graded plan.
type PlanGradeResult struct {
	// Max is the highest piece grade.
	Max int `json:"max_piece_grade"`
	// Grade is Max, plus one (capped at 5) for a big or tangled plan.
	Grade   int      `json:"grade"`
	Reasons []string `json:"reasons,omitempty"`
}

// BigPlanPieces is the piece count above which a plan counts as big.
const BigPlanPieces = 6

// TangledDeps is the number of dependencies at which a piece counts as tangled.
const TangledDeps = 3

// GradePlan grades a plan from its pieces' final grades (in graph order).
func GradePlan(g Graph, final []int) PlanGradeResult {
	res := PlanGradeResult{}
	for _, f := range final {
		res.Max = max(res.Max, f)
	}
	res.Max = max(res.Max, 1)
	res.Grade = res.Max
	bump := false
	if len(g.Pieces) > BigPlanPieces {
		bump = true
		res.Reasons = append(res.Reasons, fmt.Sprintf("more than %d pieces (%d)", BigPlanPieces, len(g.Pieces)))
	}
	for _, p := range g.Pieces {
		if len(p.DependsOn) >= TangledDeps {
			bump = true
			res.Reasons = append(res.Reasons, fmt.Sprintf("piece %s depends on %d others", p.ID, len(p.DependsOn)))
			break
		}
	}
	if bump {
		res.Grade = min(5, res.Max+1)
	}
	return res
}

// Dependents counts, for each piece id, the pieces that list it in depends_on.
func Dependents(g Graph) map[string]int {
	out := map[string]int{}
	for _, p := range g.Pieces {
		seen := map[string]bool{}
		for _, d := range p.DependsOn {
			if !seen[d] {
				seen[d] = true
				out[d]++
			}
		}
	}
	return out
}

// GradeGraph grades every piece and the plan.
func GradeGraph(g Graph, w Weights, sensitive map[string]string) ([]Grade, PlanGradeResult) {
	dep := Dependents(g)
	grades := make([]Grade, len(g.Pieces))
	final := make([]int, len(g.Pieces))
	for i, p := range g.Pieces {
		grades[i] = GradePiece(p, dep[p.ID], w, sensitive)
		final[i] = grades[i].Final
	}
	return grades, GradePlan(g, final)
}
