// Package factory is the pure core of the v2 software factory: the plan graph a planner submits,
// its validation, the deterministic grading, and the routing and estimate engines that assign each
// piece a model and effort. It has no I/O, no clock and no session or daemon imports: everything
// it needs from the world (what is installed, what is rate limited, what models cost, how much
// budget is left) is passed in, so every function is a plain function of its arguments.
package factory

// Kind is what a piece of work is.
type Kind string

// The piece kinds.
const (
	KindUI            Kind = "ui"
	KindBackend       Kind = "backend"
	KindRefactor      Kind = "refactor"
	KindTest          Kind = "test"
	KindDocs          Kind = "docs"
	KindInvestigation Kind = "investigation"
	KindInfra         Kind = "infra"
	KindOther         Kind = "other"
)

// Kinds lists every kind in a stable order.
var Kinds = []Kind{KindUI, KindBackend, KindRefactor, KindTest, KindDocs, KindInvestigation, KindInfra, KindOther}

// ValidKind reports whether k is a known kind.
func ValidKind(k Kind) bool {
	for _, x := range Kinds {
		if x == k {
			return true
		}
	}
	return false
}

// Risk is how much damage a mistake in a piece could do.
type Risk string

// The risk levels.
const (
	RiskLow    Risk = "low"
	RiskMedium Risk = "medium"
	RiskHigh   Risk = "high"
)

// Risks lists every risk level.
var Risks = []Risk{RiskLow, RiskMedium, RiskHigh}

// ValidRisk reports whether r is a known risk level.
func ValidRisk(r Risk) bool { return r == RiskLow || r == RiskMedium || r == RiskHigh }

// Context is how much the builder has to read to do a piece.
type Context string

// The context sizes.
const (
	ContextSmall  Context = "small"
	ContextMedium Context = "medium"
	ContextLarge  Context = "large"
)

// Contexts lists every context size.
var Contexts = []Context{ContextSmall, ContextMedium, ContextLarge}

// ValidContext reports whether c is a known context size.
func ValidContext(c Context) bool {
	return c == ContextSmall || c == ContextMedium || c == ContextLarge
}

// Rubric is the five sub-scores of a piece, each 1 to 5. Higher is harder, including
// Verifiability: 5 means hard to verify.
type Rubric struct {
	Breadth       int `json:"breadth"`
	Ambiguity     int `json:"ambiguity"`
	RiskScore     int `json:"risk_score"`
	Novelty       int `json:"novelty"`
	Verifiability int `json:"verifiability"`
}

// Piece is one independent slice of a plan.
type Piece struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Kind  Kind   `json:"kind"`
	// Scope is the paths the piece may touch: path prefixes and globs.
	Scope      []string `json:"scope"`
	Acceptance []string `json:"acceptance"`
	DependsOn  []string `json:"depends_on,omitempty"`
	Risk       Risk     `json:"risk"`
	EstContext Context  `json:"est_context"`
	Rubric
	// Grade is the planner's own holistic grade, 1 to 5. It can only raise the computed grade.
	// Zero means the planner gave none.
	Grade     int    `json:"grade,omitempty"`
	Rationale string `json:"rationale,omitempty"`
}

// Graph is a plan sliced into pieces.
type Graph struct {
	Pieces []Piece `json:"pieces"`
}

// MaxPieces is the most pieces a graph may have.
const MaxPieces = 40

// Piece looks a piece up by id.
func (g Graph) Piece(id string) (Piece, bool) {
	for _, p := range g.Pieces {
		if p.ID == id {
			return p, true
		}
	}
	return Piece{}, false
}
