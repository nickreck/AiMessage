package factory

import (
	"slices"
	"strings"
	"testing"
)

func inRepo(p Piece, repo string) Piece {
	p.Repo = repo
	return p
}

func sameScope(p Piece, scope ...string) Piece {
	p.Scope = scope
	return p
}

// Independent pieces with the same path conflict only in the same project: the same path in two
// projects is two different files.
func TestScopesOverlapOnlyWithinOneProject(t *testing.T) {
	main1 := sameScope(piece("main1"), "cloudapi/**")
	main2 := sameScope(piece("main2"), "cloudapi/wire.go")
	mobile := inRepo(sameScope(piece("mobile"), "cloudapi/**"), "guild-mobile")
	mobile2 := inRepo(sameScope(piece("mobile2"), "cloudapi/wire.go"), "guild-mobile")

	if errs := Validate(Graph{Pieces: []Piece{main1, mobile}}, DefaultGrading()); len(errs) != 0 {
		t.Fatalf("the same path in two projects was refused: %v", errs)
	}
	errs := Validate(Graph{Pieces: []Piece{main1, main2}}, DefaultGrading())
	if len(errs) != 1 || !strings.Contains(errs[0], `pieces "main1" and "main2" are independent but their scopes overlap`) {
		t.Fatalf("two pieces of the main project: %v, want their overlap", errs)
	}
	errs = Validate(Graph{Pieces: []Piece{main1, mobile, mobile2}}, DefaultGrading())
	if len(errs) != 1 || !strings.Contains(errs[0], `pieces "mobile" and "mobile2"`) {
		t.Fatalf("two pieces of the extra project: %v, want only their overlap", errs)
	}
}

// A piece names one of the work's projects by its name, or none; anything else is refused, and
// the refusal lists the valid project names.
func TestValidateReposRefusesAProjectOutsideTheWork(t *testing.T) {
	g := Graph{Pieces: []Piece{piece("a"), inRepo(piece("b"), "guild-mobile"), inRepo(piece("c"), "guild-cloud"), inRepo(piece("d"), "guild")}}
	errs := ValidateRepos(g, "guild", []string{"guild-mobile"})
	want := `piece 3 (c): repo "guild-cloud" is not a project of this work: name a project by its name as get_work_state lists it, one of guild (the main one, also when repo is left out), guild-mobile`
	if len(errs) != 1 || errs[0] != want {
		t.Fatalf("ValidateRepos = %v, want only c refused:\n%s", errs, want)
	}
	errs = ValidateRepos(Graph{Pieces: []Piece{piece("a"), inRepo(piece("b"), "guild-mobile")}}, "guild", nil)
	if len(errs) != 1 || !strings.HasSuffix(errs[0], "one of guild (the main one, also when repo is left out)") {
		t.Fatalf("one project: %v, want b refused, naming guild", errs)
	}
	if errs := ValidateRepos(Graph{Pieces: []Piece{piece("a"), inRepo(piece("b"), "/src/guild-mobile")}}, "guild", []string{"guild-mobile"}); len(errs) != 1 {
		t.Fatalf("a project named by its folder was accepted: %v", errs)
	}
}

// Each piece's code facts come from the sensitive paths of its own project.
func TestGradeGraphUsesEachPiecesProjectSensitivePaths(t *testing.T) {
	g := Graph{Pieces: []Piece{
		sameScope(piece("main"), "internal/billing/rates.go"),
		inRepo(sameScope(piece("mobile"), "internal/billing/rates.go"), "guild-mobile"),
	}}
	sensitive := SensitiveByRepo{"guild-mobile": {"internal/billing/**": "changes_billing_budget_or_pricing"}}
	grades, _ := GradeGraphWith(g, DefaultGrading(), sensitive, nil)
	codeIDs := func(gr Grade) []string {
		var ids []string
		for _, f := range gr.Facts {
			if f.SetBy != "planner" {
				ids = append(ids, f.ID)
			}
		}
		return ids
	}
	if got := codeIDs(grades[0]); slices.Contains(got, "changes_billing_budget_or_pricing") {
		t.Errorf("the main project's piece took the extra project's sensitive path: %v", got)
	}
	if got := codeIDs(grades[1]); !slices.Contains(got, "changes_billing_budget_or_pricing") {
		t.Errorf("the extra project's piece missed its own sensitive path: %v", got)
	}
}
