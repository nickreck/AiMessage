package factory

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
)

// RubricVersion is the version of the fact rubric format. A stored graph that carries no version
// was graded with the older five sub-scores and is shown with its stored grades, never regraded.
const RubricVersion = 2

// Fact is one yes or no question about a piece. When the answer is yes, the fact raises its
// category to Level (2 to 5).
type Fact struct {
	ID       string `json:"id"`
	Question string `json:"question"`
	Level    int    `json:"level"`
}

// Category is one dimension a piece is graded on: its score is the highest level among its facts
// that are true, 1 when none is. Weight is how much it counts in the weighted mean.
type Category struct {
	ID          string  `json:"id"`
	Label       string  `json:"label"`
	Description string  `json:"description"`
	Weight      float64 `json:"weight"`
	Facts       []Fact  `json:"facts"`
}

// Floor is the lowest grade a piece may get: Grade when Category scores AtLeast or more. The
// floors that apply are combined by taking the largest grade.
type Floor struct {
	Category string `json:"category"`
	AtLeast  int    `json:"at_least"`
	Grade    int    `json:"grade"`
}

// LevelRule is met when Category scores AtLeast or more.
type LevelRule struct {
	Category string `json:"category"`
	AtLeast  int    `json:"at_least"`
}

// RiskRules derive a piece's risk from its category scores: high when any High rule is met, else
// medium when any Medium rule is met, else low.
type RiskRules struct {
	High   []LevelRule `json:"high"`
	Medium []LevelRule `json:"medium"`
}

// ContextRule is met when any of its Rules is met, or the scope has more than ScopeEntriesOver
// entries (0 turns the scope test off).
type ContextRule struct {
	Rules            []LevelRule `json:"rules"`
	ScopeEntriesOver int         `json:"scope_entries_over"`
}

// ContextRules derive how much a builder must read: large when Large is met, else medium when
// Medium is met, else small.
type ContextRules struct {
	Large  ContextRule `json:"large"`
	Medium ContextRule `json:"medium"`
}

// CodeFactBindings say which rubric fact code sets for each fact it can see itself. An empty id
// turns that code fact off. The numbers are the thresholds: how many pieces must depend on a
// piece for it to touch shared code, and how many distinct areas (first two path segments) a scope
// must cover to span layers or to cut across the system.
type CodeFactBindings struct {
	SeveralFiles         string `json:"several_files"`
	TouchesSharedCode    string `json:"touches_shared_code"`
	SpansLayers          string `json:"spans_layers"`
	CrossCutting         string `json:"cross_cutting"`
	SharedCodeDependents int    `json:"shared_code_dependents"`
	LayerAreas           int    `json:"layer_areas"`
	CrossCuttingAreas    int    `json:"cross_cutting_areas"`
}

// GradingRubric is everything a piece is graded by: its categories with their facts and weights,
// the floors, how risk and context are derived and which facts code sets itself. The zero value
// grades nothing; DefaultGrading is the shipped rubric.
type GradingRubric struct {
	Categories []Category       `json:"categories"`
	Floors     []Floor          `json:"floors"`
	Risk       RiskRules        `json:"risk"`
	Context    ContextRules     `json:"context"`
	CodeFacts  CodeFactBindings `json:"code_facts"`
}

// DefaultGrading is the shipped grading rubric. Every call returns a fresh copy.
func DefaultGrading() GradingRubric {
	cat := func(id, label, desc string, w float64, facts ...Fact) Category {
		return Category{ID: id, Label: label, Description: desc, Weight: w, Facts: facts}
	}
	return GradingRubric{
		Categories: []Category{
			cat("ambiguity", "Ambiguity", "how much is still undecided", 0.20,
				Fact{"small_choices_only", "Goal and approach are set; only minor choices are left to the builder", 2},
				Fact{"details_need_judgement", "The approach is set but names, structure or edge cases need judgement", 3},
				Fact{"design_choices_remain", "More than one reasonable design remains and the plan does not pick one", 4},
				Fact{"goal_has_open_questions", "The goal or outcome itself is not settled", 5}),
			cat("blast_radius", "Blast radius", "how much of the system a mistake could reach", 0.15,
				Fact{"several_files", "Touches more than one file", 2},
				Fact{"touches_shared_code", "Changes code that other packages or many callers use", 3},
				Fact{"spans_layers", "Touches more than one layer (store, API, UI, CLI)", 4},
				Fact{"cross_cutting", "Changes behaviour most of the system depends on", 5}),
			cat("security", "Security", "exposure to attack, leaks or lost limits", 0.15,
				Fact{"handles_untrusted_input", "Parses or acts on input from users, files, the network or agents", 3},
				Fact{"touches_auth_or_permissions", "Changes authentication, tokens, permissions or access checks", 4},
				Fact{"handles_secrets_or_credentials", "Reads, stores or passes secrets or credentials", 5},
				Fact{"changes_sandbox_or_readonly_limits", "Changes sandboxing, read-only enforcement or what an agent may do", 5}),
			cat("external_impact", "External impact", "effects outside the code of this change", 0.10,
				Fact{"changes_public_api_or_cli", "Changes the HTTP API, CLI, MCP tools or another public contract", 3},
				Fact{"calls_network_or_third_party", "Adds or changes calls to the network or a third-party service", 3},
				Fact{"changes_stored_data_or_schema", "Changes a database schema, stored file format or settings format", 4},
				Fact{"irreversible_or_publishes_outside", "Sends, publishes, deletes or migrates something that cannot be rolled back", 5}),
			cat("cost", "Cost", "money the product itself may spend", 0.05,
				Fact{"uses_paid_api_or_tokens", "Makes the product spend money (model calls, paid APIs)", 3},
				Fact{"changes_billing_budget_or_pricing", "Changes budgets, cost caps, pricing or billing", 4},
				Fact{"unbounded_spend_possible", "A bug here could spend without limit", 5}),
			cat("latency", "Latency", "effect on speed and ordering", 0.05,
				Fact{"on_hot_path", "Runs on every request, render, keystroke or message", 3},
				Fact{"adds_blocking_io_or_wait", "Adds blocking I/O, polling or waiting", 3},
				Fact{"changes_concurrency_or_locking", "Changes goroutines, locks, queues or ordering", 4},
				Fact{"timing_sensitive", "Depends on deadlines, timeouts or races", 4}),
			cat("novelty", "Novelty", "how much precedent the repository has", 0.15,
				Fact{"variation_of_existing_pattern", "A variation of a pattern the repository already has", 2},
				Fact{"combines_patterns_newly", "Combines existing patterns in a way the repository does not yet", 3},
				Fact{"new_mechanism", "A new mechanism the repository does not have", 4},
				Fact{"no_precedent", "A new design with no precedent in the repository or its dependencies", 5}),
			cat("verifiability", "Verifiability", "how hard it is to prove the piece is right", 0.15,
				Fact{"needs_new_tests", "Needs new automated tests that are straightforward", 2},
				Fact{"needs_harness_or_fixtures", "Needs a test harness, fixtures or several scenarios", 3},
				Fact{"needs_real_processes_timing_or_network", "Needs real processes, timing or the network to check", 4},
				Fact{"only_manual_or_judgement", "Only judgement or manual checking can tell it is right", 5}),
		},
		Floors: []Floor{
			{"security", 5, 4}, {"external_impact", 5, 4},
			{"security", 4, 3}, {"external_impact", 4, 3},
		},
		Risk: RiskRules{
			High:   []LevelRule{{"security", 4}, {"external_impact", 4}, {"blast_radius", 5}},
			Medium: []LevelRule{{"security", 3}, {"external_impact", 3}, {"blast_radius", 3}},
		},
		Context: ContextRules{
			Large:  ContextRule{Rules: []LevelRule{{"blast_radius", 4}}, ScopeEntriesOver: 8},
			Medium: ContextRule{Rules: []LevelRule{{"blast_radius", 3}}, ScopeEntriesOver: 3},
		},
		CodeFacts: CodeFactBindings{SeveralFiles: "several_files", TouchesSharedCode: "touches_shared_code", SpansLayers: "spans_layers", CrossCutting: "cross_cutting",
			SharedCodeDependents: 3, LayerAreas: 3, CrossCuttingAreas: 5},
	}
}

// Clone returns a deep copy.
func (r GradingRubric) Clone() GradingRubric {
	out := r
	out.Categories = make([]Category, len(r.Categories))
	for i, c := range r.Categories {
		c.Facts = append([]Fact(nil), c.Facts...)
		out.Categories[i] = c
	}
	out.Floors = append([]Floor(nil), r.Floors...)
	out.Risk.High = append([]LevelRule(nil), r.Risk.High...)
	out.Risk.Medium = append([]LevelRule(nil), r.Risk.Medium...)
	out.Context.Large.Rules = append([]LevelRule(nil), r.Context.Large.Rules...)
	out.Context.Medium.Rules = append([]LevelRule(nil), r.Context.Medium.Rules...)
	return out
}

// Rubric returns the categories of the shipped rubric, a copy callers may change.
func Rubric() []Category { return DefaultGrading().Categories }

// FactLookup finds a fact of the shipped rubric by id and the id of its category.
func FactLookup(id string) (Fact, string, bool) { return DefaultGrading().Fact(id) }

// NoFacts answers every fact of the shipped rubric no.
func NoFacts() map[string]FactAnswer { return DefaultGrading().NoFacts() }

// Fact finds a fact by id and the id of the category it belongs to.
func (r GradingRubric) Fact(id string) (Fact, string, bool) {
	for _, c := range r.Categories {
		for _, f := range c.Facts {
			if f.ID == id {
				return f, c.ID, true
			}
		}
	}
	return Fact{}, "", false
}

// HasCategory reports whether the rubric has the category.
func (r GradingRubric) HasCategory(id string) bool {
	for _, c := range r.Categories {
		if c.ID == id {
			return true
		}
	}
	return false
}

// CategoryIDs lists the category ids in grading order.
func (r GradingRubric) CategoryIDs() []string {
	out := make([]string, len(r.Categories))
	for i, c := range r.Categories {
		out[i] = c.ID
	}
	return out
}

// FactIDs lists every fact id in grading order.
func (r GradingRubric) FactIDs() []string {
	var out []string
	for _, c := range r.Categories {
		for _, f := range c.Facts {
			out = append(out, f.ID)
		}
	}
	return out
}

// NoFacts answers every fact of the rubric no: the answers of a piece that raises nothing.
func (r GradingRubric) NoFacts() map[string]FactAnswer {
	out := map[string]FactAnswer{}
	for _, id := range r.FactIDs() {
		out[id] = FactAnswer{}
	}
	return out
}

// Weights returns the category weights by id.
func (r GradingRubric) Weights() Weights {
	out := Weights{}
	for _, c := range r.Categories {
		out[c.ID] = c.Weight
	}
	return out
}

// WithWeights returns a copy with the weights set (categories the map does not name get weight 0,
// as a weights setting always meant) and the ids of w that match no category.
func (r GradingRubric) WithWeights(w Weights) (GradingRubric, []string) {
	out := r.Clone()
	known := map[string]bool{}
	for i := range out.Categories {
		known[out.Categories[i].ID] = true
		out.Categories[i].Weight = w[out.Categories[i].ID]
	}
	var unknown []string
	for id := range w {
		if !known[id] {
			unknown = append(unknown, id)
		}
	}
	sort.Strings(unknown)
	return out, unknown
}

// FactAnswer is the planner's answer to one fact: yes or no, with the evidence a yes rests on.
type FactAnswer struct {
	Yes      bool   `json:"yes"`
	Evidence string `json:"evidence,omitempty"`
}

var idRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Limits that keep a rubric a size a prompt and a settings pane can carry.
const (
	maxCategories   = 20
	maxFactsTotal   = 100
	maxRules        = 50
	maxIDLen        = 60
	maxLabelLen     = 60
	maxDescLen      = 300
	maxQuestionLen  = 400
	maxReviewItems  = 50
	maxSensitive    = 200
	maxScopeEntries = 1000
)

// Validate checks a grading rubric and returns every problem.
func (r GradingRubric) Validate() []string {
	var errs []string
	add := func(format string, a ...any) { errs = append(errs, fmt.Sprintf(format, a...)) }
	if len(r.Categories) == 0 {
		add("the grading rubric needs at least one category")
	}
	if len(r.Categories) > maxCategories {
		add("the grading rubric has %d categories; the most is %d", len(r.Categories), maxCategories)
	}
	cats := map[string]bool{}
	facts := map[string]bool{}
	nfacts := 0
	sum := 0.0
	badWeight := false
	for i, c := range r.Categories {
		where := fmt.Sprintf("category %d (%s)", i+1, c.ID)
		switch {
		case !idRe.MatchString(c.ID) || len(c.ID) > maxIDLen:
			add("category %d: id %q must be lowercase letters, digits and underscores, starting with a letter (60 characters at most)", i+1, c.ID)
		case cats[c.ID]:
			add("category %q appears twice", c.ID)
		}
		cats[c.ID] = true
		if strings.TrimSpace(c.Label) == "" || len(c.Label) > maxLabelLen {
			add("%s: the label must be 1 to %d characters", where, maxLabelLen)
		}
		if len(c.Description) > maxDescLen {
			add("%s: the description is longer than %d characters", where, maxDescLen)
		}
		if c.Weight < 0 || math.IsNaN(c.Weight) || math.IsInf(c.Weight, 0) {
			add("%s: the weight must be a number of 0 or more", where)
			badWeight = true
		} else {
			sum += c.Weight
		}
		for j, f := range c.Facts {
			nfacts++
			switch {
			case !idRe.MatchString(f.ID) || len(f.ID) > maxIDLen:
				add("%s: fact %d: id %q must be lowercase letters, digits and underscores, starting with a letter (60 characters at most)", where, j+1, f.ID)
			case facts[f.ID]:
				add("fact %q appears twice", f.ID)
			}
			facts[f.ID] = true
			if strings.TrimSpace(f.Question) == "" || len(f.Question) > maxQuestionLen {
				add("fact %q needs a question of 1 to %d characters", f.ID, maxQuestionLen)
			}
			if f.Level < 2 || f.Level > 5 {
				add("fact %q: the level must be 2 to 5, not %d", f.ID, f.Level)
			}
		}
	}
	if len(r.Categories) > 0 && nfacts == 0 {
		add("the grading rubric needs at least one fact")
	}
	if nfacts > maxFactsTotal {
		add("the grading rubric has %d facts; the most is %d", nfacts, maxFactsTotal)
	}
	if !badWeight && len(r.Categories) > 0 && sum <= 0 {
		add("the category weights must not all be zero")
	}
	checkRule := func(where string, l LevelRule) {
		if !cats[l.Category] {
			add("%s: %q is not a category of the rubric", where, l.Category)
		}
		if l.AtLeast < 1 || l.AtLeast > 5 {
			add("%s: at_least must be 1 to 5, not %d", where, l.AtLeast)
		}
	}
	if len(r.Floors) > maxRules {
		add("there are %d floors; the most is %d", len(r.Floors), maxRules)
	}
	for i, f := range r.Floors {
		where := fmt.Sprintf("floor %d", i+1)
		checkRule(where, LevelRule{f.Category, f.AtLeast})
		if f.Grade < 2 || f.Grade > 5 {
			add("%s: the grade must be 2 to 5, not %d", where, f.Grade)
		}
	}
	for _, g := range []struct {
		name  string
		rules []LevelRule
	}{{"risk.high", r.Risk.High}, {"risk.medium", r.Risk.Medium}, {"context.large", r.Context.Large.Rules}, {"context.medium", r.Context.Medium.Rules}} {
		if len(g.rules) > maxRules {
			add("%s has %d rules; the most is %d", g.name, len(g.rules), maxRules)
		}
		for i, l := range g.rules {
			checkRule(fmt.Sprintf("%s rule %d", g.name, i+1), l)
		}
	}
	for _, c := range []struct {
		name string
		n    int
	}{{"context.large.scope_entries_over", r.Context.Large.ScopeEntriesOver}, {"context.medium.scope_entries_over", r.Context.Medium.ScopeEntriesOver}} {
		if c.n < 0 || c.n > maxScopeEntries {
			add("%s must be 0 (off) to %d", c.name, maxScopeEntries)
		}
	}
	for _, b := range []struct{ name, fact string }{
		{"several_files", r.CodeFacts.SeveralFiles}, {"touches_shared_code", r.CodeFacts.TouchesSharedCode},
		{"spans_layers", r.CodeFacts.SpansLayers}, {"cross_cutting", r.CodeFacts.CrossCutting},
	} {
		if b.fact != "" && !facts[b.fact] {
			add("code_facts.%s names %q, which is not a fact of the rubric (leave it empty to turn it off)", b.name, b.fact)
		}
	}
	for _, t := range []struct {
		name string
		n    int
	}{{"shared_code_dependents", r.CodeFacts.SharedCodeDependents}, {"layer_areas", r.CodeFacts.LayerAreas}, {"cross_cutting_areas", r.CodeFacts.CrossCuttingAreas}} {
		if t.n < 1 || t.n > 100 {
			add("code_facts.%s must be 1 to 100, not %d", t.name, t.n)
		}
	}
	return errs
}

// Weights are how much each category counts in the weighted mean, by category id. They need not
// sum to one. The type stays for the older work_routing_weights setting, which a grading rubric
// of its own replaces.
type Weights map[string]float64

// DefaultWeights are the shipped weights.
func DefaultWeights() Weights { return DefaultGrading().Weights() }

// legacyWeightKeys are the keys of the weights written for the old five categories that are not
// categories of the shipped rubric.
var legacyWeightKeys = []string{"breadth", "risk_score"}

// UnmarshalJSON reads weights. A value written for the old five categories (it has breadth or
// risk_score) cannot mean anything today, so it reads as the shipped defaults. Other ids are kept
// as they are: they are categories of a configured rubric, or an error where the weights are
// checked against the rubric. A category left out has weight 0.
func (w *Weights) UnmarshalJSON(raw []byte) error {
	var m map[string]float64
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	for _, k := range legacyWeightKeys {
		if _, ok := m[k]; ok {
			*w = DefaultWeights()
			return nil
		}
	}
	*w = Weights(m)
	return nil
}

// Validate checks the weights are usable: none negative or not a number, and not all zero.
func (w Weights) Validate() []string {
	var errs []string
	sum := 0.0
	ids := make([]string, 0, len(w))
	for id := range w {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		v := w[id]
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			errs = append(errs, fmt.Sprintf("weight %s must be a number of 0 or more", id))
			continue
		}
		sum += v
	}
	if len(errs) == 0 && sum <= 0 {
		errs = append(errs, "the weights must not all be zero")
	}
	return errs
}
