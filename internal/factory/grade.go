package factory

import (
	"fmt"
	"math"
)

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
	// Floor is the lowest the grade may be under the rubric's floors (shipped: 4 when security or
	// external impact scores 5, 3 when either scores 4), else 0.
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

// met reports whether a level rule holds for a grade.
func (g Grade) met(l LevelRule) bool { return g.Score(l.Category) >= l.AtLeast }

func (g Grade) anyMet(rules []LevelRule) bool {
	for _, l := range rules {
		if g.met(l) {
			return true
		}
	}
	return false
}

// DeriveRisk is the risk of a piece from its category scores under the rubric's rules: high when
// a high rule is met, else medium when a medium rule is met, else low. (Shipped: high when security
// or external impact scores 4 or more, or the blast radius is 5; medium when any of the three
// scores 3 or more.)
func (r GradingRubric) DeriveRisk(g Grade) Risk {
	switch {
	case g.anyMet(r.Risk.High):
		return RiskHigh
	case g.anyMet(r.Risk.Medium):
		return RiskMedium
	}
	return RiskLow
}

// DeriveContext is how much a builder must read under the rubric's rules: large when a large rule
// is met or the scope has more entries than the large limit, else medium by the medium rule, else
// small. (Shipped: large when the blast radius is 4 or more or the scope has more than 8 entries,
// medium when the radius is 3 or the scope has more than 3.)
func (r GradingRubric) DeriveContext(g Grade, scopeEntries int) Context {
	hit := func(c ContextRule) bool {
		return g.anyMet(c.Rules) || (c.ScopeEntriesOver > 0 && scopeEntries > c.ScopeEntriesOver)
	}
	switch {
	case hit(r.Context.Large):
		return ContextLarge
	case hit(r.Context.Medium):
		return ContextMedium
	}
	return ContextSmall
}

// FloorOf is the lowest grade the rubric's floors allow for the grade's category scores, 0 when
// none applies.
func (r GradingRubric) FloorOf(g Grade) int {
	floor := 0
	for _, f := range r.Floors {
		if g.met(LevelRule{Category: f.Category, AtLeast: f.AtLeast}) {
			floor = max(floor, f.Grade)
		}
	}
	return floor
}

// GradePiece grades a piece deterministically from its fact answers and the facts code sets.
// dependents is how many pieces depend on it and sensitive the sensitive paths in force (nil for
// none). Unknown fact ids are ignored; Validate rejects them before a graph is graded.
func GradePiece(p Piece, dependents int, r GradingRubric, sensitive map[string]string) Grade {
	return GradePieceWith(p, dependents, r, sensitive, nil)
}

// GradePieceWith is GradePiece with the risk facts of the piece's skills.
func GradePieceWith(p Piece, dependents int, r GradingRubric, sensitive map[string]string, skills map[string]SkillRisk) Grade {
	codeBy := map[string]string{}
	for _, c := range CodeFactsWith(p, dependents, r, sensitive, skills) {
		codeBy[c.ID] = c.Reason
	}
	g := Grade{Categories: make([]CategoryScore, 0, len(r.Categories))}
	mean, sum := 0.0, 0.0
	for _, cat := range r.Categories {
		cs := CategoryScore{ID: cat.ID, Score: 1, Yes: []string{}, Code: []string{}}
		for _, f := range cat.Facts {
			if a, ok := p.Facts[f.ID]; ok && a.Yes {
				cs.Yes = append(cs.Yes, f.ID)
				cs.Score = max(cs.Score, f.Level)
				g.Facts = append(g.Facts, FactResult{ID: f.ID, Category: cat.ID, Level: f.Level, SetBy: "planner", Evidence: a.Evidence})
			}
			if reason, ok := codeBy[f.ID]; ok {
				cs.Code = append(cs.Code, f.ID)
				cs.Score = max(cs.Score, f.Level)
				g.Facts = append(g.Facts, FactResult{ID: f.ID, Category: cat.ID, Level: f.Level, SetBy: "code", Reason: reason})
			}
		}
		g.Categories = append(g.Categories, cs)
		mean += cat.Weight * float64(cs.Score)
		sum += cat.Weight
	}
	if sum <= 0 { // a rubric that passed validation never gets here: count every category alike
		mean, sum = 0, float64(len(g.Categories))
		for _, c := range g.Categories {
			mean += float64(c.Score)
		}
	}
	mean /= max(sum, 1)
	// Round off float noise first so 2.4999999999 does not fall under the .5 boundary.
	mean = math.Round(mean*1e6) / 1e6
	g.Mean, g.Computed = mean, clampGrade(int(math.Round(mean)))
	g.Floor = r.FloorOf(g)
	g.Final = clampGrade(max(g.Computed, g.Floor))
	g.Risk = r.DeriveRisk(g)
	g.Context = r.DeriveContext(g, len(p.Scope))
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

// GradeGraph grades every piece and the plan, with the sensitive paths of the main project.
func GradeGraph(g Graph, r GradingRubric, sensitive map[string]string) ([]Grade, PlanGradeResult) {
	return GradeGraphWith(g, r, SensitiveByRepo{"": sensitive}, nil)
}

// SensitiveByRepo is the sensitive paths in force in each project of a graph, by Piece.Repo ("" for
// the main project). A project it lacks has none.
type SensitiveByRepo map[string]map[string]string

// GradeGraphWith is GradeGraph with each piece's code facts taken from the sensitive paths of its
// own project, and with the risk facts of the pieces' skills.
func GradeGraphWith(g Graph, r GradingRubric, sensitive SensitiveByRepo, skills map[string]SkillRisk) ([]Grade, PlanGradeResult) {
	dep := Dependents(g)
	grades := make([]Grade, len(g.Pieces))
	final := make([]int, len(g.Pieces))
	for i, p := range g.Pieces {
		grades[i] = GradePieceWith(p, dep[p.ID], r, sensitive[p.Repo], skills)
		final[i] = grades[i].Final
	}
	return grades, GradePlan(g, final)
}
