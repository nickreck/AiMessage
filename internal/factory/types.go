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

// LegacyScores are the five sub-scores graphs used before the fact rubric (version 2). They are
// kept so old stored graphs decode and display; a graph a planner submits now must not carry them.
type LegacyScores struct {
	Breadth       int `json:"breadth,omitempty"`
	Ambiguity     int `json:"ambiguity,omitempty"`
	RiskScore     int `json:"risk_score,omitempty"`
	Novelty       int `json:"novelty,omitempty"`
	Verifiability int `json:"verifiability,omitempty"`
}

// Piece is one independent slice of a plan.
type Piece struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Kind  Kind   `json:"kind"`
	// Repo is the project the piece changes, for work that spans several: "" for the main one.
	// Scope is relative to it.
	Repo string `json:"repo,omitempty"`
	// Scope is the paths the piece may touch: path prefixes and globs.
	Scope      []string `json:"scope"`
	Acceptance []string `json:"acceptance"`
	DependsOn  []string `json:"depends_on,omitempty"`
	// Facts are the planner's answers to the rubric, by fact id. Every fact is answered.
	Facts map[string]FactAnswer `json:"facts,omitempty"`
	// Review are requirements for the reviewer of the piece.
	Review []string `json:"review,omitempty"`
	// Skills are ids of the skill library the piece's builder is given (and nobody else's).
	Skills []string `json:"skills,omitempty"`
	// Rationale is a note for the owner; it never changes a grade.
	Rationale string `json:"rationale,omitempty"`
	// Model is the builder model the planner chooses (one of PlannerModels), used when no routing
	// script chose one. It is used only when that model is installed, priced and within budget;
	// otherwise, and when there is none, the owner decides.
	Model string `json:"model,omitempty"`
	// ReviewerModel is the reviewer model the planner prefers (one of PlannerModels). Code uses it
	// when that model is installed and priced, else the built-in reviewer (see ChooseReviewer).
	ReviewerModel string `json:"reviewer_model,omitempty"`
	// ScriptFacts are the grading facts the owner's estimating scripts set and ScriptRoute the
	// models their routing scripts chose. The daemon runs the scripts once when the graph is
	// submitted and stores what they said here, so grading and routing the stored graph again give
	// the same result without running them; whatever a planner puts here is overwritten.
	ScriptFacts []CodeFact   `json:"script_facts,omitempty"`
	ScriptRoute *ScriptRoute `json:"script_route,omitempty"`
	// Risk and EstContext are derived from the graded facts and filled in by the daemon when the
	// graph is stored; a planner does not give them. Old graphs carry what their planner gave.
	Risk       Risk    `json:"risk,omitempty"`
	EstContext Context `json:"est_context,omitempty"`
	// Legacy fields of graphs before rubric version 2: a planner no longer gives them.
	LegacyScores
	Grade int `json:"grade,omitempty"`
}

// ScriptRoute is what the owner's routing scripts chose for a piece: per field, the choice of the
// first script by file name that named a model (with the effort it named, empty for the tool's
// default), and that script's name.
type ScriptRoute struct {
	Builder        string `json:"builder,omitempty"`
	BuilderEffort  string `json:"builder_effort,omitempty"`
	BuilderScript  string `json:"builder_script,omitempty"`
	Reviewer       string `json:"reviewer,omitempty"`
	ReviewerEffort string `json:"reviewer_effort,omitempty"`
	ReviewerScript string `json:"reviewer_script,omitempty"`
}

// Graph is a plan sliced into pieces.
type Graph struct {
	// RubricVersion is the rubric the graph was graded with (0 for graphs from before the fact
	// rubric: those keep their stored grades and are never regraded).
	RubricVersion int `json:"rubric_version,omitempty"`
	// RubricHash identifies the rubrics the graph was graded with (the hash of the work item's
	// recorded rubrics); empty on a graph from before rubrics were settings.
	RubricHash string  `json:"rubric_hash,omitempty"`
	Pieces     []Piece `json:"pieces"`
}

// PlannerModels are the model names a planner may prefer for a piece.
var PlannerModels = []string{"haiku", "sonnet", "opus", "fable"}

// ValidPlannerModel reports whether m may be given as a piece's preferred model.
func ValidPlannerModel(m string) bool {
	for _, x := range PlannerModels {
		if x == m {
			return true
		}
	}
	return false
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
