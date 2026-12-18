package factory

// RubricVersion is the version of the fact rubric. A stored graph that carries no version was
// graded with the older five sub-scores and is shown with its stored grades, never regraded.
const RubricVersion = 2

// Fact is one yes or no question about a piece. When the answer is yes, the fact raises its
// category to Level (2 to 5).
type Fact struct {
	ID       string `json:"id"`
	Question string `json:"question"`
	Level    int    `json:"level"`
}

// Category is one dimension a piece is graded on: its score is the highest level among its facts
// that are true, 1 when none is.
type Category struct {
	ID      string `json:"id"`
	Summary string `json:"summary"`
	Facts   []Fact `json:"facts"`
}

var rubric = []Category{
	{ID: "ambiguity", Summary: "how much is still undecided", Facts: []Fact{
		{"small_choices_only", "Goal and approach are set; only minor choices are left to the builder", 2},
		{"details_need_judgement", "The approach is set but names, structure or edge cases need judgement", 3},
		{"design_choices_remain", "More than one reasonable design remains and the plan does not pick one", 4},
		{"goal_has_open_questions", "The goal or outcome itself is not settled", 5},
	}},
	{ID: "blast_radius", Summary: "how much of the system a mistake could reach", Facts: []Fact{
		{"several_files", "Touches more than one file", 2},
		{"touches_shared_code", "Changes code that other packages or many callers use", 3},
		{"spans_layers", "Touches more than one layer (store, API, UI, CLI)", 4},
		{"cross_cutting", "Changes behaviour most of the system depends on", 5},
	}},
	{ID: "security", Summary: "exposure to attack, leaks or lost limits", Facts: []Fact{
		{"handles_untrusted_input", "Parses or acts on input from users, files, the network or agents", 3},
		{"touches_auth_or_permissions", "Changes authentication, tokens, permissions or access checks", 4},
		{"handles_secrets_or_credentials", "Reads, stores or passes secrets or credentials", 5},
		{"changes_sandbox_or_readonly_limits", "Changes sandboxing, read-only enforcement or what an agent may do", 5},
	}},
	{ID: "external_impact", Summary: "effects outside the code of this change", Facts: []Fact{
		{"changes_public_api_or_cli", "Changes the HTTP API, CLI, MCP tools or another public contract", 3},
		{"calls_network_or_third_party", "Adds or changes calls to the network or a third-party service", 3},
		{"changes_stored_data_or_schema", "Changes a database schema, stored file format or settings format", 4},
		{"irreversible_or_publishes_outside", "Sends, publishes, deletes or migrates something that cannot be rolled back", 5},
	}},
	{ID: "cost", Summary: "money the product itself may spend", Facts: []Fact{
		{"uses_paid_api_or_tokens", "Makes the product spend money (model calls, paid APIs)", 3},
		{"changes_billing_budget_or_pricing", "Changes budgets, cost caps, pricing or billing", 4},
		{"unbounded_spend_possible", "A bug here could spend without limit", 5},
	}},
	{ID: "latency", Summary: "effect on speed and ordering", Facts: []Fact{
		{"on_hot_path", "Runs on every request, render, keystroke or message", 3},
		{"adds_blocking_io_or_wait", "Adds blocking I/O, polling or waiting", 3},
		{"changes_concurrency_or_locking", "Changes goroutines, locks, queues or ordering", 4},
		{"timing_sensitive", "Depends on deadlines, timeouts or races", 4},
	}},
	{ID: "novelty", Summary: "how much precedent the repository has", Facts: []Fact{
		{"variation_of_existing_pattern", "A variation of a pattern the repository already has", 2},
		{"combines_patterns_newly", "Combines existing patterns in a way the repository does not yet", 3},
		{"new_mechanism", "A new mechanism the repository does not have", 4},
		{"no_precedent", "A new design with no precedent in the repository or its dependencies", 5},
	}},
	{ID: "verifiability", Summary: "how hard it is to prove the piece is right", Facts: []Fact{
		{"needs_new_tests", "Needs new automated tests that are straightforward", 2},
		{"needs_harness_or_fixtures", "Needs a test harness, fixtures or several scenarios", 3},
		{"needs_real_processes_timing_or_network", "Needs real processes, timing or the network to check", 4},
		{"only_manual_or_judgement", "Only judgement or manual checking can tell it is right", 5},
	}},
}

// Rubric returns the rubric: every category in grading order with its facts, lowest level first.
// It is a copy; callers may change it.
func Rubric() []Category {
	out := make([]Category, len(rubric))
	for i, c := range rubric {
		c.Facts = append([]Fact(nil), c.Facts...)
		out[i] = c
	}
	return out
}

// FactLookup finds a fact by id and the id of the category it belongs to.
func FactLookup(id string) (Fact, string, bool) {
	for _, c := range rubric {
		for _, f := range c.Facts {
			if f.ID == id {
				return f, c.ID, true
			}
		}
	}
	return Fact{}, "", false
}

// FactAnswer is the planner's answer to one fact: yes or no, with the evidence a yes rests on.
type FactAnswer struct {
	Yes      bool   `json:"yes"`
	Evidence string `json:"evidence,omitempty"`
}

// NoFacts answers every fact of the rubric no: the answers of a piece that raises nothing.
func NoFacts() map[string]FactAnswer {
	out := map[string]FactAnswer{}
	for _, c := range rubric {
		for _, f := range c.Facts {
			out[f.ID] = FactAnswer{}
		}
	}
	return out
}
