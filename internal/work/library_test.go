package work

import (
	"strings"
	"testing"

	"github.com/nickreck/aimessage/internal/factory"
	"github.com/nickreck/aimessage/internal/store"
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
	if libraryPlannerText(RubricsOf(w)) != "" || libraryBuilderText(RubricsOf(w)) != "" || libraryReviewerText(RubricsOf(w).Library) != "" {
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
