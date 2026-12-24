package work

import (
	"slices"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// workInTwo is a work item in the primary project app with mobile as an extra one, each with a
// written rubric and a review script of its own.
func workInTwo() store.Work {
	app, mobile := factory.DefaultRubrics(), factory.DefaultRubrics()
	app.Library = []factory.RubricDoc{{ID: "house", Name: "House style", Markdown: "Small functions."}}
	app.ReviewScripts = []factory.RubricCheck{{Name: "gofmt", Script: "print(1)"}}
	mobile.Library = []factory.RubricDoc{{ID: "mobile", Name: "Mobile style", Markdown: "Small views."}}
	mobile.ReviewScripts = []factory.RubricCheck{{Name: "swiftlint", Script: "print(2)"}}
	w := store.Work{ID: "w", Title: "T", Repo: "app", ExtraRepos: []store.WorkRepo{{Repo: "mobile"}}, IntegrationBranch: "agent/t"}
	RecordRubrics(&w, app)
	RecordRepoRubrics(&w.ExtraRepos[0], mobile)
	return w
}

// A builder and a reviewer of a piece in an extra project get that project's rubrics and are told
// the project; a piece of the primary project reads as before.
func TestPiecePromptsUseThePiecesProject(t *testing.T) {
	w := workInTwo()
	plan := store.WorkPlan{Version: 1, Body: "Plan."}
	inMobile := BuilderPiece{ID: "m", Title: "M", Repo: "mobile", Base: "agent/t"}
	inApp := BuilderPiece{ID: "a", Title: "A", Base: "agent/t"}

	if got := BuilderPrompt(w, plan, inMobile); !strings.Contains(got, "Small views.") || strings.Contains(got, "Small functions.") || !strings.Contains(got, "Project: mobile.") {
		t.Fatalf("the mobile builder's prompt:\n%s", got)
	}
	if got := BuilderPrompt(w, plan, inApp); !strings.Contains(got, "Small functions.") || strings.Contains(got, "Small views.") || strings.Contains(got, "Project:") {
		t.Fatalf("the primary builder's prompt:\n%s", got)
	}
	if got := ReviewerPrompt(w, plan, &inMobile); !strings.Contains(got, "swiftlint") || strings.Contains(got, "gofmt") {
		t.Fatalf("the mobile reviewer's prompt names the wrong checks:\n%s", got)
	}
	if got := ReviewerPrompt(w, plan, &inApp); !strings.Contains(got, "gofmt") || strings.Contains(got, "swiftlint") {
		t.Fatalf("the primary reviewer's prompt names the wrong checks:\n%s", got)
	}
}

// A dependency in another project is not in the builder's branch, and the prompt says so; one in
// the same project reads as before.
func TestDependencyInAnotherProjectIsNotInTheBranch(t *testing.T) {
	p := BuilderPiece{ID: "m", Title: "M", Repo: "mobile", Base: "agent/t", Deps: []DepSummary{{ID: "a", Title: "A", Summary: "added the API"}, {ID: "v", Title: "V", Repo: "mobile", Summary: "a view"}}}
	got := p.block()
	if !strings.Contains(got, "- a (A, in the primary project: merged into that project's agent/t, not into your branch): added the API\n") {
		t.Fatalf("the dependency in the primary project:\n%s", got)
	}
	if !strings.Contains(got, "- v (V): a view\n") {
		t.Fatalf("the dependency in the same project:\n%s", got)
	}
}

// With one project the whole-change target is that project's bare tip, as it always was; with
// several it combines every project's, and the request lists them.
func TestIntegrationTargetAndRequestText(t *testing.T) {
	w := workInTwo()
	one := []RepoTip{{Tip: "s1"}}
	two := []RepoTip{{Tip: "s1"}, {Repo: "mobile", Tip: "m1"}}
	if got := integrationTarget(w, one); got != "s1" {
		t.Fatalf("one project: %q", got)
	}
	if got := integrationTarget(w, two); got != "app@s1 mobile@m1" {
		t.Fatalf("two projects: %q", got)
	}
	if got := tipRepos(two); !slices.Equal(got, []string{"", "mobile"}) {
		t.Fatalf("tip repos %q", got)
	}
	single := ReviewRequestText(ReviewRequest{Round: 1, Integration: true, Piece: BuilderPiece{Title: "T"}, Branch: "agent/t", Tip: "s1", Tips: tipLines(w, one)})
	if !strings.Contains(single, "on branch agent/t at commit s1.\n\nAcceptance criteria") {
		t.Fatalf("one project's request:\n%s", single)
	}
	multi := ReviewRequestText(ReviewRequest{Round: 1, Integration: true, Piece: BuilderPiece{Title: "T"}, Branch: "agent/t", Tip: integrationTarget(w, two), Tips: tipLines(w, two)})
	if !strings.Contains(multi, "in every project, at these commits (your checkout of each project's folder is at its commit):\n- app: s1\n- mobile: m1\n\nAcceptance criteria") {
		t.Fatalf("two projects' request:\n%s", multi)
	}
}

// A request's recorded tips are read back from decoded JSON; a request from before projects had
// tips of their own is of the primary project's tip.
func TestTipsOfARequest(t *testing.T) {
	decoded := []any{map[string]any{"tip": "s1"}, map[string]any{"repo": "mobile", "tip": "m1"}}
	if got := tipsOf(decoded, "app@s1 mobile@m1"); !slices.Equal(got, []RepoTip{{Tip: "s1"}, {Repo: "mobile", Tip: "m1"}}) {
		t.Fatalf("decoded tips %+v", got)
	}
	if got := tipsOf(nil, "s1"); !slices.Equal(got, []RepoTip{{Tip: "s1"}}) {
		t.Fatalf("an old request's tips %+v", got)
	}
	if got := tipsOf(nil, ""); len(got) != 0 {
		t.Fatalf("no target, tips %+v", got)
	}
}

// A project's checks keep the key they had before projects for the primary one, and get keys of
// their own for the others.
func TestIntegrationChecksKeys(t *testing.T) {
	s := &Service{}
	if got := s.integrationChecksKey("w", RepoTip{Tip: "s1"}); got != "checks:w:~integration:s1" {
		t.Fatalf("primary key %q", got)
	}
	if got := s.integrationChecksKey("w", RepoTip{Repo: "mobile", Tip: "s1"}); got != "checks:w:~integration:mobile:s1" {
		t.Fatalf("mobile key %q", got)
	}
}
