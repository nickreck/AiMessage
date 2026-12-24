package factory

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// ParseGraph decodes a graph from JSON. Unknown fields are an error so a misspelled field name is
// reported instead of silently dropped. The error list is empty on success.
func ParseGraph(raw []byte) (Graph, []string) {
	var g Graph
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&g); err != nil {
		return Graph{}, []string{"the graph is not valid: " + err.Error() + " (expected {\"pieces\": [...]} with the fields of the tool description)"}
	}
	return g, nil
}

// Validate checks a graph and returns every problem it finds as readable sentences, so the planner
// can fix them all at once. An empty list means the graph is valid.
func Validate(g Graph, r GradingRubric) []string {
	var errs []string
	add := func(format string, a ...any) { errs = append(errs, fmt.Sprintf(format, a...)) }

	n := len(g.Pieces)
	if n == 0 {
		return []string{"the graph has no pieces: a plan needs at least one"}
	}
	if n > MaxPieces {
		add("the graph has %d pieces; the most is %d, so merge small pieces together", n, MaxPieces)
	}

	ids := map[string]int{}
	for i, p := range g.Pieces {
		label := pieceLabel(i, p)
		if strings.TrimSpace(p.ID) == "" {
			add("%s: id is empty", label)
		} else {
			if strings.ContainsAny(p.ID, " \t\n,") || len(p.ID) > 60 {
				add("%s: id must be a short token without spaces or commas", label)
			}
			if j, dup := ids[p.ID]; dup {
				add("%s: duplicate id %q (also piece %d)", label, p.ID, j+1)
			} else {
				ids[p.ID] = i
			}
		}
		if strings.TrimSpace(p.Title) == "" {
			add("%s: title is empty", label)
		}
		if !ValidKind(p.Kind) {
			add("%s: kind %q is not one of %s", label, p.Kind, joinKinds())
		}
		if p.Risk != "" || p.EstContext != "" || p.LegacyScores != (LegacyScores{}) || p.Grade != 0 {
			add("%s: risk, est_context, breadth, ambiguity, risk_score, novelty, verifiability and grade are gone: answer the rubric facts instead (code derives the grade, risk and context)", label)
		}
		if p.Model != "" && !ValidPlannerModel(p.Model) {
			add("%s: model %q is not one of %s (or leave it out and the owner's routing scripts choose)", label, p.Model, strings.Join(PlannerModels, ", "))
		}
		if p.ReviewerModel != "" && !ValidPlannerModel(p.ReviewerModel) {
			add("%s: reviewer_model %q is not one of %s (or leave it out and the built-in reviewer is used)", label, p.ReviewerModel, strings.Join(PlannerModels, ", "))
		}
		errs = append(errs, validateFacts(label, p, r)...)
		if blank(p.Acceptance) {
			add("%s: acceptance is empty: list at least one criterion a builder can verify", label)
		}
		for _, a := range p.Acceptance {
			if strings.TrimSpace(a) == "" {
				add("%s: acceptance has an empty criterion", label)
				break
			}
		}
		if len(p.Scope) == 0 && p.Kind != KindInvestigation {
			add("%s: scope is empty: list the paths the piece may touch (only an investigation may touch none)", label)
		}
		for _, s := range p.Scope {
			if strings.TrimSpace(s) == "" {
				add("%s: scope has an empty entry", label)
				break
			}
		}
	}

	// Dependencies.
	for i, p := range g.Pieces {
		label := pieceLabel(i, p)
		seen := map[string]bool{}
		for _, d := range p.DependsOn {
			switch {
			case d == p.ID:
				add("%s: depends on itself", label)
			case seen[d]:
				add("%s: lists dependency %q twice", label, d)
			default:
				if _, ok := ids[d]; !ok {
					add("%s: depends on unknown piece %q", label, d)
				}
			}
			seen[d] = true
		}
	}
	if cyc := findCycle(g, ids); len(cyc) > 0 {
		add("the dependencies form a cycle: %s", strings.Join(cyc, " -> "))
	}

	// Independent pieces in the same project must not touch the same paths.
	reach := reachability(g, ids)
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			a, b := g.Pieces[i], g.Pieces[j]
			if a.ID == "" || b.ID == "" || a.ID == b.ID || a.Repo != b.Repo {
				continue
			}
			if reach[a.ID][b.ID] || reach[b.ID][a.ID] {
				continue
			}
			if x, y, ok := ScopeSetsOverlap(a.Scope, b.Scope); ok {
				add("pieces %q and %q are independent but their scopes overlap (%q and %q): add a dependency between them or merge them", a.ID, b.ID, x, y)
			}
		}
	}
	return errs
}

// ValidateRepos checks the project each piece names, by its name: "" or main for the main
// project, or one of extras, the work's other projects. It lists every problem, each naming the
// valid projects.
func ValidateRepos(g Graph, main string, extras []string) []string {
	ok := map[string]bool{"": true, main: true}
	for _, r := range extras {
		ok[r] = true
	}
	valid := main + " (the main one, also when repo is left out)"
	if len(extras) > 0 {
		valid += ", " + strings.Join(extras, ", ")
	}
	var errs []string
	for i, p := range g.Pieces {
		if !ok[p.Repo] {
			errs = append(errs, fmt.Sprintf("%s: repo %q is not a project of this work: name a project by its name as get_work_state lists it, one of %s", pieceLabel(i, p), p.Repo, valid))
		}
	}
	return errs
}

// ValidateSkills checks the skills the pieces list: each must be one of allowed (the skill ids the
// work item's project may use), none twice in a piece. It lists every problem.
func ValidateSkills(g Graph, allowed []string) []string {
	ok := map[string]bool{}
	for _, id := range allowed {
		ok[id] = true
	}
	var errs []string
	for i, p := range g.Pieces {
		label := pieceLabel(i, p)
		seen := map[string]bool{}
		for _, id := range p.Skills {
			switch {
			case seen[id]:
				errs = append(errs, fmt.Sprintf("%s: lists skill %q twice", label, id))
			case !ok[id]:
				if len(allowed) == 0 {
					errs = append(errs, fmt.Sprintf("%s: skill %q is not allowed: no skills are allowed for this project, so leave skills out", label, id))
				} else {
					errs = append(errs, fmt.Sprintf("%s: skill %q does not exist or is not allowed for this project (allowed: %s)", label, id, strings.Join(allowed, ", ")))
				}
			}
			seen[id] = true
		}
	}
	return errs
}

// validateFacts checks a piece answers every fact of the rubric, only those, and gives evidence for
// every yes. It lists every problem.
func validateFacts(label string, p Piece, r GradingRubric) []string {
	var errs []string
	var missing []string
	for _, id := range r.FactIDs() {
		if _, ok := p.Facts[id]; !ok {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		errs = append(errs, fmt.Sprintf("%s: %d fact(s) are not answered: %s (answer every fact of the rubric, yes or no)", label, len(missing), strings.Join(missing, ", ")))
	}
	ids := make([]string, 0, len(p.Facts))
	for id := range p.Facts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		a := p.Facts[id]
		if _, _, ok := r.Fact(id); !ok {
			errs = append(errs, fmt.Sprintf("%s: %q is not a fact of the rubric", label, id))
			continue
		}
		if a.Yes && strings.TrimSpace(a.Evidence) == "" {
			errs = append(errs, fmt.Sprintf("%s: fact %s is yes but has no evidence: say what in the repository or the plan shows it", label, id))
		}
	}
	return errs
}

func pieceLabel(i int, p Piece) string {
	if p.ID != "" {
		return fmt.Sprintf("piece %d (%s)", i+1, p.ID)
	}
	return fmt.Sprintf("piece %d", i+1)
}

func joinKinds() string {
	s := make([]string, len(Kinds))
	for i, k := range Kinds {
		s[i] = string(k)
	}
	return strings.Join(s, ", ")
}

func blank(list []string) bool {
	for _, s := range list {
		if strings.TrimSpace(s) != "" {
			return false
		}
	}
	return true
}

// findCycle returns one dependency cycle as a list of ids (first repeated at the end), or nil.
func findCycle(g Graph, ids map[string]int) []string {
	const (
		white = iota
		grey
		black
	)
	color := map[string]int{}
	var stack []string
	var found []string
	var visit func(id string) bool
	visit = func(id string) bool {
		color[id] = grey
		stack = append(stack, id)
		p := g.Pieces[ids[id]]
		for _, d := range p.DependsOn {
			if _, ok := ids[d]; !ok || d == id {
				continue
			}
			switch color[d] {
			case grey:
				start := 0
				for k, s := range stack {
					if s == d {
						start = k
					}
				}
				found = append(append([]string{}, stack[start:]...), d)
				return true
			case white:
				if visit(d) {
					return true
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[id] = black
		return false
	}
	for _, p := range g.Pieces { // slice order keeps the result deterministic
		if _, ok := ids[p.ID]; ok && color[p.ID] == white {
			if visit(p.ID) {
				return found
			}
		}
	}
	return nil
}

// reachability maps each piece id to the set of ids it depends on, directly or not. It tolerates
// cycles and unknown ids.
func reachability(g Graph, ids map[string]int) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, p := range g.Pieces {
		set := map[string]bool{}
		var walk func(id string)
		walk = func(id string) {
			i, ok := ids[id]
			if !ok {
				return
			}
			for _, d := range g.Pieces[i].DependsOn {
				if !set[d] {
					set[d] = true
					walk(d)
				}
			}
		}
		walk(p.ID)
		out[p.ID] = set
	}
	return out
}

// Order returns the piece ids in an order where every piece follows its dependencies, ties kept
// in graph order. It returns nil for a graph with a cycle.
func Order(g Graph) []string {
	ids := map[string]int{}
	for i, p := range g.Pieces {
		ids[p.ID] = i
	}
	done := map[string]bool{}
	var out []string
	for len(out) < len(g.Pieces) {
		progressed := false
		for _, p := range g.Pieces {
			if done[p.ID] {
				continue
			}
			ready := true
			for _, d := range p.DependsOn {
				if _, ok := ids[d]; ok && !done[d] {
					ready = false
					break
				}
			}
			if ready {
				done[p.ID] = true
				out = append(out, p.ID)
				progressed = true
			}
		}
		if !progressed {
			return nil
		}
	}
	return out
}
