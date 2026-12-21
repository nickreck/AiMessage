package factory

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// The contract of the owner's estimating and routing scripts: what code gives them on stdin and
// what they may print on stdout. Code runs them once, when a planner submits a graph, and stores
// what they said on the graph's pieces (Piece.ScriptFacts, Piece.ScriptRoute); these functions
// build the input, check the output and apply it.

// ScriptInputFact is a fact of the grading rubric as an estimating script sees it.
type ScriptInputFact struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Question string `json:"question"`
	Level    int    `json:"level"`
}

// ScriptInputPiece is a piece as a script sees it. Grade, Tier, Risk, Context and Facts (the ids of
// its true facts) are only given to routing scripts, which run after grading.
type ScriptInputPiece struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Kind      Kind     `json:"kind"`
	Scope     []string `json:"scope"`
	DependsOn []string `json:"depends_on"`
	Grade     int      `json:"grade,omitempty"`
	Tier      int      `json:"tier,omitempty"`
	Risk      Risk     `json:"risk,omitempty"`
	Context   Context  `json:"context,omitempty"`
	Facts     []string `json:"facts,omitempty"`
}

// EstimatingInput is the stdin of an estimating script.
type EstimatingInput struct {
	Repo   string             `json:"repo"`
	Facts  []ScriptInputFact  `json:"facts"`
	Pieces []ScriptInputPiece `json:"pieces"`
}

// RoutingInput is the stdin of a routing script.
type RoutingInput struct {
	Repo   string             `json:"repo"`
	Models []string           `json:"models"`
	Pieces []ScriptInputPiece `json:"pieces"`
}

// ScriptModels is what a routing script chose for one piece; each may be empty. An effort is one
// of Efforts, and empty means the tool's own default.
type ScriptModels struct {
	Builder        string `json:"builder,omitempty"`
	Effort         string `json:"effort,omitempty"`
	Reviewer       string `json:"reviewer,omitempty"`
	ReviewerEffort string `json:"reviewer_effort,omitempty"`
}

func scriptPiece(p Piece) ScriptInputPiece {
	return ScriptInputPiece{ID: p.ID, Title: p.Title, Kind: p.Kind, Scope: orEmpty(p.Scope), DependsOn: orEmpty(p.DependsOn)}
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// NewEstimatingInput is the stdin of the estimating scripts for a graph: every fact of the rubric
// and every piece.
func NewEstimatingInput(repo string, g Graph, r GradingRubric) EstimatingInput {
	in := EstimatingInput{Repo: repo, Facts: []ScriptInputFact{}, Pieces: make([]ScriptInputPiece, 0, len(g.Pieces))}
	for _, c := range r.Categories {
		for _, f := range c.Facts {
			in.Facts = append(in.Facts, ScriptInputFact{ID: f.ID, Category: c.ID, Question: f.Question, Level: f.Level})
		}
	}
	for _, p := range g.Pieces {
		in.Pieces = append(in.Pieces, scriptPiece(p))
	}
	return in
}

// NewRoutingInput is the stdin of the routing scripts for a graded graph (grades in graph order);
// models are the model names that can run now (PlannerModels when none are given).
func NewRoutingInput(repo string, g Graph, grades []Grade, models []string) RoutingInput {
	if models == nil {
		models = PlannerModels
	}
	in := RoutingInput{Repo: repo, Models: models, Pieces: make([]ScriptInputPiece, 0, len(g.Pieces))}
	for i, p := range g.Pieces {
		gr := grades[i]
		sp := scriptPiece(p)
		sp.Grade, sp.Risk, sp.Context = gr.Final, gr.Risk, gr.Context
		sp.Tier, _ = DeriveTier(Request{Kind: p.Kind, Grade: gr.Final, Risk: gr.Risk, Context: gr.Context})
		sp.Facts = []string{}
		seen := map[string]bool{}
		for _, f := range gr.Facts {
			if !seen[f.ID] {
				seen[f.ID] = true
				sp.Facts = append(sp.Facts, f.ID)
			}
		}
		in.Pieces = append(in.Pieces, sp)
	}
	return in
}

// decodeStrict decodes a script's stdout into v, refusing unknown fields and trailing text.
func decodeStrict(out []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("it did not print valid JSON: %v", err)
	}
	if dec.More() {
		return fmt.Errorf("it printed more than one JSON value")
	}
	return nil
}

// sortedKeys is the keys of a map, sorted, so the first problem reported is always the same.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ParseEstimatingOutput checks the stdout of an estimating script: a JSON object of piece id to the
// ids of facts that are true for it. Empty output sets no facts. Any unknown piece or fact makes
// the whole output invalid, with the reason.
func ParseEstimatingOutput(out []byte, g Graph, r GradingRubric) (map[string][]string, error) {
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	var facts map[string][]string
	if err := decodeStrict(out, &facts); err != nil {
		return nil, err
	}
	for _, id := range sortedKeys(facts) {
		if _, ok := g.Piece(id); !ok {
			return nil, fmt.Errorf("it named the unknown piece %q", id)
		}
		for _, f := range facts[id] {
			if _, _, ok := r.Fact(f); !ok {
				return nil, fmt.Errorf("it named the unknown fact %q for piece %q", f, id)
			}
		}
	}
	return facts, nil
}

// ParseRoutingOutput checks the stdout of a routing script: a JSON object of piece id to
// {"builder": model, "effort": effort, "reviewer": model, "reviewer_effort": effort}, every key
// optional, each model one of PlannerModels and each effort one of Efforts. Empty output chooses
// nothing. Any unknown piece, key, model or effort makes the whole output invalid.
func ParseRoutingOutput(out []byte, g Graph) (map[string]ScriptModels, error) {
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	var routes map[string]ScriptModels
	if err := decodeStrict(out, &routes); err != nil {
		return nil, err
	}
	for _, id := range sortedKeys(routes) {
		if _, ok := g.Piece(id); !ok {
			return nil, fmt.Errorf("it named the unknown piece %q", id)
		}
		for _, m := range []string{routes[id].Builder, routes[id].Reviewer} {
			if m != "" && !ValidPlannerModel(m) {
				return nil, fmt.Errorf("it named the unknown model %q for piece %q (use one of %s)", m, id, strings.Join(PlannerModels, ", "))
			}
		}
		for _, e := range []string{routes[id].Effort, routes[id].ReviewerEffort} {
			if !ValidEffort(e) {
				return nil, fmt.Errorf("it named the unknown effort %q for piece %q (use one of %s)", e, id, strings.Join(Efforts, ", "))
			}
		}
	}
	return routes, nil
}

// ScriptFactReason is the reason a fact an estimating script set is graded with.
func ScriptFactReason(script string) string { return "script " + script }

// ClearScriptResults removes what scripts said from every piece: a planner never gives it, and a
// graph is only graded with what the owner's scripts said when it was submitted.
func ClearScriptResults(g *Graph) {
	for i := range g.Pieces {
		g.Pieces[i].ScriptFacts, g.Pieces[i].ScriptRoute = nil, nil
	}
}

// AddScriptFacts adds the facts an estimating script set to the pieces it named. A fact a piece
// already has from an earlier script keeps that script's reason.
func AddScriptFacts(g *Graph, script string, facts map[string][]string) {
	for i := range g.Pieces {
		p := &g.Pieces[i]
		for _, f := range facts[p.ID] {
			if !hasCodeFact(p.ScriptFacts, f) {
				p.ScriptFacts = append(p.ScriptFacts, CodeFact{ID: f, Reason: ScriptFactReason(script)})
			}
		}
	}
}

func hasCodeFact(list []CodeFact, id string) bool {
	for _, c := range list {
		if c.ID == id {
			return true
		}
	}
	return false
}

// AddScriptRoutes adds the models a routing script chose to the pieces it named. Per field, an
// earlier script's choice stands, so the first script by file name that names a model wins.
func AddScriptRoutes(g *Graph, script string, routes map[string]ScriptModels) {
	for i := range g.Pieces {
		p := &g.Pieces[i]
		m, ok := routes[p.ID]
		if !ok || (m.Builder == "" && m.Reviewer == "") {
			continue // an effort alone chooses nothing
		}
		if p.ScriptRoute == nil {
			p.ScriptRoute = &ScriptRoute{}
		}
		sr := p.ScriptRoute
		if sr.Builder == "" && m.Builder != "" {
			sr.Builder, sr.BuilderEffort, sr.BuilderScript = m.Builder, m.Effort, script
		}
		if sr.Reviewer == "" && m.Reviewer != "" {
			sr.Reviewer, sr.ReviewerEffort, sr.ReviewerScript = m.Reviewer, m.ReviewerEffort, script
		}
	}
}
