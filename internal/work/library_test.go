//go:build integration

package work

import (
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

func libraryRubrics() factory.Rubrics {
	r := factory.DefaultRubrics()
	r.Library = []factory.RubricDoc{
		{ID: "house-style", Name: "House style", Markdown: "Prefer small functions.", Checks: []factory.RubricCheck{{Name: "lint", Script: "print(1)"}}},
		{ID: "scripts-only", Name: "Scripts only", Checks: []factory.RubricCheck{{Name: "vet", Script: "print(2)"}}},
	}
	return r
}

// A work item with no library has the prompts and review items it always had.
func TestNoLibraryChangesNothing(t *testing.T) {
	f := newSvc(t, 5)
	w, _ := f.st.GetWork("w1")
	rub := RubricsOf(w)
	if libraryPlannerText(rub) != "" || libraryBuilderText(rub) != "" || libraryReviewerText(rub.Library) != "" ||
		estimatingText(rub) != "" || routingGuideText(rub) != "" || reviewScriptsReviewerText(rub) != "" {
		t.Fatal("empty library must add no text")
	}
	if len(RubricsOf(w).LibraryItems()) != 0 || len(RubricsOf(w).Checks()) != 0 {
		t.Fatal("empty library must add no items or checks")
	}
}

func TestLibraryReachesPromptsAndReviewItems(t *testing.T) {
	f := newSvc(t, 5)
	r := libraryRubrics()
	f.addWork(t, "w2", &r)
	w, _ := f.st.GetWork("w2")
	rub := RubricsOf(w)

	if got := libraryPlannerText(rub); !strings.Contains(got, "Prefer small functions.") || !strings.Contains(got, "lint") || !strings.Contains(got, "House style") {
		t.Fatalf("planner text: %s", got)
	}
	if got := strings.Join(managerSections(w, Resolve(5)), "\n"); !strings.Contains(got, "Prefer small functions.") {
		t.Fatal("the planner's system prompt must carry the rubric")
	}
	if got := BuilderPrompt(w, store.WorkPlan{Version: 1, Body: "plan"}, BuilderPiece{ID: "a"}); !strings.Contains(got, "Prefer small functions.") || !strings.Contains(got, "vet") {
		t.Fatalf("builder prompt lacks the rubric")
	}

	// Only the rubric with markdown becomes a review item; both are required.
	gx := &ExecGraph{Graph: factory.Graph{Pieces: []factory.Piece{{ID: "a"}}}}
	var ids []string
	for _, it := range f.pieceReviewItems(w, gx, store.WorkPiece{ID: "a"}) {
		ids = append(ids, it.ID)
		if it.ID == "rubric_house_style" && !it.Required {
			t.Fatal("a rubric item must be required")
		}
	}
	if got := strings.Join(ids, ","); !strings.Contains(got, "rubric_house_style") || strings.Contains(got, "scripts_only") {
		t.Fatalf("piece items: %s", got)
	}
	var in []string
	for _, it := range integrationItems(w) {
		in = append(in, it.ID)
	}
	if got := strings.Join(in, ","); !strings.Contains(got, "rubric_house_style") {
		t.Fatalf("integration items: %s", got)
	}

	req := ReviewRequestText(ReviewRequest{Round: 1, Piece: BuilderPiece{ID: "a"}, Branch: "b", Items: f.pieceReviewItems(w, gx, store.WorkPiece{ID: "a"}), Library: rub.Library})
	if !strings.Contains(req, "Prefer small functions.") || !strings.Contains(req, "rubric_house_style") {
		t.Fatalf("review request lacks the rubric:\n%s", req)
	}
}

// The routing guide reaches the planner's prompt only, and a work item without one is unchanged.
func TestRoutingGuideReachesThePlannerOnly(t *testing.T) {
	f := newSvc(t, 5)
	w, _ := f.st.GetWork("w1")
	plain := ManagerPromptFor(w, Resolve(5), nil, "")
	if routingGuideText(RubricsOf(w)) != "" || strings.Contains(plain, "routing guide") {
		t.Fatal("no guide must add no text")
	}
	r := factory.DefaultRubrics()
	r.Routing = "  Docs go to haiku; billing goes to opus.  "
	f.addWork(t, "w2", &r)
	w2, _ := f.st.GetWork("w2")
	if got := ManagerPromptFor(w2, Resolve(5), nil, ""); !strings.Contains(got, "Docs go to haiku; billing goes to opus.") || !strings.Contains(got, "routing guide") {
		t.Fatalf("prompt lacks the guide")
	}
	if RubricsOf(w2).Hash() == RubricsOf(w).Hash() {
		t.Fatal("the guide must be part of the recorded rubrics")
	}
	if factory.DefaultRubrics().Hash() != RubricsOf(w).Hash() {
		t.Fatal("an empty guide must not change the hash of old rubrics")
	}
}

// The rubrics of a work item recorded before rubrics were files per use (library documents with
// checks, a routing guide string) render exactly the text they always did.
func TestOldSnapshotRendersTheOldText(t *testing.T) {
	r := libraryRubrics()
	r.Routing = "  Docs go to haiku.  "
	block := "## House style\nPrefer small functions.\nChecks the daemon runs (Python, exit code 0 passes): lint\n\n## Scripts only\nChecks the daemon runs (Python, exit code 0 passes): vet\n\n"
	if got, want := libraryPlannerText(r), "# The owner's rubrics\n\nThe owner wrote these rubrics for this project. Every piece is held to them: builders are told them, a reviewer must judge each written rubric, and the daemon runs each check on the branch when a builder reports done (a failed check always asks for changes). Plan so the pieces can meet them, and add their requirements to a piece's acceptance criteria where they matter.\n\n"+block+"\n"; got != want {
		t.Fatalf("planner:\n%q\n%q", got, want)
	}
	if got, want := libraryBuilderText(r), "# The owner's rubrics\n\nYour piece is held to these. A reviewer judges each written rubric. Each check listed runs by itself on your branch after you call report_done; if one fails you are sent back with its output, so run what you can yourself first.\n\n"+block+"\n"; got != want {
		t.Fatalf("builder:\n%q\n%q", got, want)
	}
	if got, want := routingGuideText(r), "\n# The owner's routing guide\n\nThe owner wrote this guide for choosing the builder model of a piece. Follow it when you set each piece's \"model\" field; it does not change grades. Your choice stands: a model that is unavailable or over budget leaves the piece waiting for the owner, so choose one that can run.\n\nDocs go to haiku.\n\n"; got != want {
		t.Fatalf("routing:\n%q\n%q", got, want)
	}
	if got, want := libraryReviewerText(r.Library), "\nThe owner's written rubrics. Judge the change against each one and answer its item (pass only when the whole rubric is met; say in the evidence what you checked):\n\n## House style (item rubric_house_style)\nPrefer small functions.\n\n"; got != want {
		t.Fatalf("reviewer:\n%q\n%q", got, want)
	}
	if estimatingText(r) != "" || reviewScriptsReviewerText(r) != "" {
		t.Fatal("an old snapshot has no estimating guidance or review scripts")
	}
}

// fileRubrics are rubrics recorded from files of all three uses.
func fileRubrics() factory.Rubrics {
	r := factory.DefaultRubrics()
	r.Library = []factory.RubricDoc{{ID: "house-style", Name: "House style", Markdown: "Prefer small functions."}}
	r.ReviewScripts = []factory.RubricCheck{{Name: "lint", Script: "print(1)"}, {Name: "vet", Script: "print(2)"}}
	r.Estimating = []factory.RubricDoc{{ID: "sizes", Name: "Sizes", Markdown: "Anything touching billing is high risk."}}
	r.EstimatingScripts = []factory.RubricCheck{{Name: "facts", Script: "print('{}')"}}
	r.Guides = []factory.RubricDoc{{ID: "models", Name: "Models", Markdown: "Docs go to haiku."}, {ID: "reviewers", Name: "Reviewers", Markdown: "Billing is reviewed by opus."}}
	r.RoutingScripts = []factory.RubricCheck{{Name: "pick", Script: "print('{}')"}}
	return r
}

func TestRubricFilesReachThePrompts(t *testing.T) {
	f := newSvc(t, 5)
	r := fileRubrics()
	f.addWork(t, "w2", &r)
	w, _ := f.st.GetWork("w2")

	planner := ManagerPromptFor(w, Resolve(5), nil, "")
	for _, want := range []string{
		"# The owner's estimating guidance", "## Sizes\nAnything touching billing is high risk.",
		"# The owner's routing guides", "\"reviewer_model\"", "## Models\nDocs go to haiku.", "## Reviewers\nBilling is reviewed by opus.",
		"# The owner's rubrics", "Prefer small functions.", "review/lint, review/vet",
	} {
		if !strings.Contains(planner, want) {
			t.Errorf("planner prompt lacks %q", want)
		}
	}
	if strings.Index(planner, "estimating guidance") < strings.Index(planner, "Code grades each piece from your facts") {
		t.Error("the estimating guidance follows the grading rules")
	}
	if strings.Contains(planner, "print(") {
		t.Error("the planner does not get the scripts' code")
	}

	builder := BuilderPrompt(w, store.WorkPlan{Version: 1, Body: "plan"}, BuilderPiece{ID: "a"})
	for _, want := range []string{"Prefer small functions.", "review/lint, review/vet"} {
		if !strings.Contains(builder, want) {
			t.Errorf("builder prompt lacks %q", want)
		}
	}
	for _, not := range []string{"Docs go to haiku.", "billing is high risk"} {
		if strings.Contains(builder, not) {
			t.Errorf("builder prompt has the planner's guidance %q", not)
		}
	}

	reviewer := ReviewerPrompt(w, store.WorkPlan{Version: 1, Body: "plan"}, &BuilderPiece{ID: "a"})
	if !strings.Contains(reviewer, "review/lint, review/vet") {
		t.Error("reviewer prompt lacks the review scripts")
	}
	gx := &ExecGraph{Graph: factory.Graph{Pieces: []factory.Piece{{ID: "a"}}}}
	rub := RubricsOf(w)
	req := ReviewRequestText(ReviewRequest{Round: 1, Piece: BuilderPiece{ID: "a"}, Branch: "b", Items: f.pieceReviewItems(w, gx, store.WorkPiece{ID: "a"}), Library: rub.Library})
	if !strings.Contains(req, "Prefer small functions.") || !strings.Contains(req, "rubric_house_style") {
		t.Fatalf("review request lacks the code-review markdown:\n%s", req)
	}

	// Without files, the same work item's prompts have none of it.
	f.addWork(t, "w3", nil)
	w3, _ := f.st.GetWork("w3")
	if p := ManagerPromptFor(w3, Resolve(5), nil, ""); strings.Contains(p, "estimating guidance") || strings.Contains(p, "routing guide") || strings.Contains(p, "# The owner's rubrics") {
		t.Error("no files must add no planner text")
	}
	if p := ReviewerPrompt(w3, store.WorkPlan{Version: 1, Body: "plan"}, nil); strings.Contains(p, "owner's checks") {
		t.Error("no files must add no reviewer text")
	}
}

// Review scripts alone (no markdown) still give the builder and planner their names.
func TestReviewScriptsWithoutMarkdown(t *testing.T) {
	r := factory.DefaultRubrics()
	r.ReviewScripts = []factory.RubricCheck{{Name: "lint", Script: "print(1)"}}
	for name, got := range map[string]string{"planner": libraryPlannerText(r), "builder": libraryBuilderText(r)} {
		if !strings.Contains(got, "Checks the daemon runs on every branch (Python, exit code 0 passes): review/lint\n") || strings.Contains(got, "## ") {
			t.Errorf("%s: %q", name, got)
		}
	}
	if len(r.LibraryItems()) != 0 {
		t.Error("a script is not a review item")
	}
}

// An old routing string next to new guides is one more guide.
func TestOldRoutingStringIsOneMoreGuide(t *testing.T) {
	r := fileRubrics()
	r.Routing = "Old guide."
	got := routingGuideText(r)
	if !strings.Contains(got, "## Models\n") || !strings.HasSuffix(got, "## Routing guide\nOld guide.\n\n") {
		t.Fatalf("%q", got)
	}
	if len(fileRubrics().Guides) != 2 {
		t.Fatal("the guides of the rubrics changed")
	}
}
