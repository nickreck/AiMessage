package factory

import (
	"fmt"
	"sort"
	"strings"
)

// CodeFact is a fact code set from the piece and the graph, with the reason. Code facts only
// raise a grade: they are added to the planner's answers, never subtracted.
type CodeFact struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// DefaultSensitivePaths are the shipped sensitive paths: a glob, and the fact a scope entry that
// overlaps it sets.
func DefaultSensitivePaths() map[string]string {
	return map[string]string{
		"**/auth/**":               "touches_auth_or_permissions",
		"**/*token*":               "touches_auth_or_permissions",
		"**/*secret*":              "handles_secrets_or_credentials",
		"**/*credential*":          "handles_secrets_or_credentials",
		"internal/readonly/**":     "changes_sandbox_or_readonly_limits",
		"internal/store/schema.go": "changes_stored_data_or_schema",
		"api/openapi.json":         "changes_public_api_or_cli",
		".github/workflows/**":     "irreversible_or_publishes_outside",
		"internal/pricing/**":      "changes_billing_budget_or_pricing",
	}
}

// ValidateSensitivePaths checks the glob to fact map of the work_sensitive_paths setting against
// the facts of a grading rubric.
func ValidateSensitivePaths(m map[string]string, r GradingRubric) []string {
	var errs []string
	if len(m) > maxSensitive {
		errs = append(errs, fmt.Sprintf("there are %d sensitive paths; the most is %d", len(m), maxSensitive))
	}
	globs := make([]string, 0, len(m))
	for g := range m {
		globs = append(globs, g)
	}
	sort.Strings(globs)
	for _, g := range globs {
		if strings.TrimSpace(g) == "" {
			errs = append(errs, "a sensitive path has an empty glob")
		}
		if _, _, ok := r.Fact(m[g]); !ok {
			errs = append(errs, fmt.Sprintf("sensitive path %q names the unknown fact %q", g, m[g]))
		}
	}
	return errs
}

// SensitiveFor is the shipped sensitive paths that name a fact of the rubric: the paths in force
// when the setting is null and the rubric is changed.
func SensitiveFor(r GradingRubric) map[string]string {
	out := map[string]string{}
	for g, f := range DefaultSensitivePaths() {
		if _, _, ok := r.Fact(f); ok {
			out[g] = f
		}
	}
	return out
}

// pathSegs is a scope entry as path segments, with whether it names a subtree (a directory, or a
// trailing "**") and whether it has wildcards beside that.
func pathSegs(entry string) (segs []string, dir, wild bool) {
	n := normalizeScope(entry)
	if n[len(n)-1] == "**" {
		dir = true
		n = n[:len(n)-1]
	}
	for _, s := range n {
		if hasWildcard(s) {
			wild = true
		}
	}
	return n, dir, wild
}

// isWholeRepo reports whether a scope entry names the whole repository.
func isWholeRepo(entry string) bool {
	n := normalizeScope(entry)
	return len(n) == 1 && n[0] == "**"
}

// entryHitsGlob reports whether a scope entry reaches a sensitive glob. An entry with wildcards
// uses the conservative overlap check. A plain path or folder reaches the glob when the glob
// matches the path itself, or when the folder holds the glob's fixed leading path (internal
// holds internal/readonly/**). A folder is not taken to hold a file that merely might match a
// pattern such as **/*token*, or every folder would be sensitive.
func entryHitsGlob(entry, glob string) bool {
	segs, dir, wild := pathSegs(entry)
	if wild {
		return ScopesOverlap(entry, glob)
	}
	if meet(segs, normalizeScope(glob)) {
		return true
	}
	if !dir {
		return false
	}
	// The folder holds the glob's fixed leading path.
	g := normalizeScope(glob)
	var fixed []string
	for _, s := range g {
		if hasWildcard(s) {
			break
		}
		fixed = append(fixed, s)
	}
	if len(segs) > len(fixed) {
		return false
	}
	for i, s := range segs {
		if fixed[i] != s {
			return false
		}
	}
	return true
}

// areaOf is the area a scope entry sits in: its first two path segments, without a trailing file
// name ("internal/store/schema.go" is "internal/store", "docs/a.md" is "docs"). Wildcards end
// the area; an entry with no fixed leading folder is in the root area ".".
func areaOf(entry string) string {
	n := normalizeScope(entry)
	var fixed []string
	for _, s := range n {
		if hasWildcard(s) {
			break
		}
		fixed = append(fixed, s)
	}
	if len(fixed) == len(n) && len(fixed) > 0 && looksLikeFile(fixed[len(fixed)-1]) {
		fixed = fixed[:len(fixed)-1]
	}
	if len(fixed) > 2 {
		fixed = fixed[:2]
	}
	if len(fixed) == 0 {
		return "."
	}
	return strings.Join(fixed, "/")
}

// CodeFacts computes the facts code sets for a piece. dependents is how many pieces of the graph
// list it in depends_on; sensitive maps path globs to the fact a scope entry overlapping one
// sets. The result is in rubric order.
func CodeFacts(p Piece, dependents int, r GradingRubric, sensitive map[string]string) []CodeFact {
	return CodeFactsWith(p, dependents, r, sensitive, nil)
}

// SkillRisk is what grading needs to know of a skill: its name and the fact ids it sets to yes.
type SkillRisk struct {
	Name string
	Risk []string
}

// CodeFactsWith is CodeFacts plus the facts the piece's skills set (each reads "uses skill <name>")
// and the facts the owner's estimating scripts set (Piece.ScriptFacts, with their reasons). A fact
// the rubric lacks is ignored. skills is by skill id; an id it lacks sets nothing.
func CodeFactsWith(p Piece, dependents int, r GradingRubric, sensitive map[string]string, skills map[string]SkillRisk) []CodeFact {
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
	b := r.CodeFacts
	bind := func(id, reason string) {
		if id != "" {
			set(id, reason)
		}
	}
	switch {
	case len(p.Scope) > 1:
		bind(b.SeveralFiles, fmt.Sprintf("the scope has %d entries", len(p.Scope)))
	case multi:
		bind(b.SeveralFiles, "the scope is a folder or a glob")
	}
	if dependents >= b.SharedCodeDependents && b.SharedCodeDependents > 0 {
		bind(b.TouchesSharedCode, fmt.Sprintf("%d pieces depend on it", dependents))
	}
	if len(areas) >= b.LayerAreas && b.LayerAreas > 0 {
		bind(b.SpansLayers, fmt.Sprintf("the scope covers %d areas (%s)", len(areas), joinSorted(areas)))
	}
	switch {
	case whole:
		bind(b.CrossCutting, "the scope is the whole repository")
	case len(areas) >= b.CrossCuttingAreas && b.CrossCuttingAreas > 0:
		bind(b.CrossCutting, fmt.Sprintf("the scope covers %d areas (%s)", len(areas), joinSorted(areas)))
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
	for _, id := range p.Skills {
		if sk, ok := skills[id]; ok {
			for _, f := range sk.Risk {
				if _, _, known := r.Fact(f); known {
					set(f, "uses skill "+sk.Name)
				}
			}
		}
	}
	for _, f := range p.ScriptFacts {
		set(f.ID, f.Reason)
	}
	var out []CodeFact
	for _, c := range r.Categories {
		for _, f := range c.Facts {
			if r, ok := reasons[f.ID]; ok {
				out = append(out, CodeFact{ID: f.ID, Reason: r})
			}
		}
	}
	return out
}

func joinSorted(set map[string]bool) string {
	s := make([]string, 0, len(set))
	for k := range set {
		s = append(s, k)
	}
	sort.Strings(s)
	return strings.Join(s, ", ")
}
