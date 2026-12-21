package factory

import (
	"strings"
	"testing"
)

func TestValidateReviewerModel(t *testing.T) {
	ok := piece("a")
	ok.ReviewerModel = "haiku"
	bad := piece("b")
	bad.ReviewerModel = "gpt-9"
	errs := Validate(Graph{Pieces: []Piece{ok, bad}}, DefaultGrading())
	if len(errs) != 1 || !strings.Contains(errs[0], `piece 2 (b): reviewer_model "gpt-9" is not one of haiku, sonnet, opus, fable`) {
		t.Fatalf("%v", errs)
	}
}

// What a planner puts in the fields the daemon fills from scripts does not fail validation: the
// daemon overwrites it before grading.
func TestValidateIgnoresScriptFieldsThePlannerGave(t *testing.T) {
	p := piece("a")
	p.ScriptFacts = []CodeFact{{ID: "no_precedent", Reason: "me"}}
	p.ScriptRoute = &ScriptRoute{Builder: "fable"}
	if errs := Validate(Graph{Pieces: []Piece{p}}, DefaultGrading()); len(errs) != 0 {
		t.Fatalf("%v", errs)
	}
}
