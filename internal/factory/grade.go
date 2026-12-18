package factory

import (
	"fmt"
	"math"
)

// Weights are how much each sub-score counts in the weighted mean. They need not sum to one.
type Weights struct {
	Breadth       float64 `json:"breadth"`
	Ambiguity     float64 `json:"ambiguity"`
	RiskScore     float64 `json:"risk_score"`
	Novelty       float64 `json:"novelty"`
	Verifiability float64 `json:"verifiability"`
}

// DefaultWeights are the shipped weights.
func DefaultWeights() Weights {
	return Weights{Breadth: 0.25, Ambiguity: 0.25, RiskScore: 0.2, Novelty: 0.15, Verifiability: 0.15}
}

// Validate checks the weights are usable: none negative or not a number, and not all zero.
func (w Weights) Validate() []string {
	var errs []string
	sum := 0.0
	for _, x := range []struct {
		name string
		v    float64
	}{{"breadth", w.Breadth}, {"ambiguity", w.Ambiguity}, {"risk_score", w.RiskScore}, {"novelty", w.Novelty}, {"verifiability", w.Verifiability}} {
		if x.v < 0 || math.IsNaN(x.v) || math.IsInf(x.v, 0) {
			errs = append(errs, fmt.Sprintf("weight %s must be a number of 0 or more", x.name))
			continue
		}
		sum += x.v
	}
	if len(errs) == 0 && sum <= 0 {
		errs = append(errs, "the weights must not all be zero")
	}
	return errs
}

// Grade is how a piece's grade was reached.
type Grade struct {
	// Mean is the weighted mean of the sub-scores.
	Mean float64 `json:"mean"`
	// Computed is Mean rounded to 1..5.
	Computed int `json:"computed"`
	// Planner is the planner's own holistic grade (0 when it gave none).
	Planner int `json:"planner,omitempty"`
	// Final is the larger of Computed and Planner: the planner can raise a grade, never lower it.
	Final int `json:"final"`
}

func clampGrade(n int) int { return min(5, max(1, n)) }

// GradePiece grades a piece deterministically. Sub-scores outside 1..5 are clamped; Validate
// rejects them before a graph is graded.
func GradePiece(p Piece, w Weights) Grade {
	sum := w.Breadth + w.Ambiguity + w.RiskScore + w.Novelty + w.Verifiability
	if sum <= 0 {
		w, sum = DefaultWeights(), 1
	}
	c := func(n int) float64 { return float64(clampGrade(n)) }
	mean := (w.Breadth*c(p.Breadth) + w.Ambiguity*c(p.Ambiguity) + w.RiskScore*c(p.RiskScore) +
		w.Novelty*c(p.Novelty) + w.Verifiability*c(p.Verifiability)) / sum
	// Round off float noise first so 2.4999999999 does not fall under the .5 boundary.
	mean = math.Round(mean*1e6) / 1e6
	g := Grade{Mean: mean, Computed: clampGrade(int(math.Round(mean))), Planner: p.Grade}
	g.Final = g.Computed
	if p.Grade > g.Final {
		g.Final = clampGrade(p.Grade)
	}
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

// GradeGraph grades every piece and the plan.
func GradeGraph(g Graph, w Weights) ([]Grade, PlanGradeResult) {
	grades := make([]Grade, len(g.Pieces))
	final := make([]int, len(g.Pieces))
	for i, p := range g.Pieces {
		grades[i] = GradePiece(p, w)
		final[i] = grades[i].Final
	}
	return grades, GradePlan(g, final)
}
