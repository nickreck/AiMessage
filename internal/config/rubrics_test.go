package config

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/nickreck/aimessage/internal/factory"
)

// A config written before the rubric was a setting has weights and no rubric: they become the
// category weights, nothing is lost.
func TestOldConfigWithWeightsOnlyFoldsIntoTheGradingRubric(t *testing.T) {
	var c Config
	if err := json.Unmarshal([]byte(`{"work_routing_weights":{"ambiguity":1,"blast_radius":0,"security":2,"external_impact":0,"cost":0,"latency":0,"novelty":0,"verifiability":0}}`), &c); err != nil {
		t.Fatal(err)
	}
	if c.WorkGradingRubric != nil {
		t.Fatal("no rubric was stored")
	}
	w := c.GradingRubric().Weights()
	if w["ambiguity"] != 1 || w["security"] != 2 || w["novelty"] != 0 {
		t.Fatalf("weights lost: %v", w)
	}
	if got := c.RoutingConfig().Grading.Weights(); !reflect.DeepEqual(got, w) {
		t.Fatalf("routing config: %v", got)
	}
	if c.Rubrics().Grading.Weights()["security"] != 2 {
		t.Fatal("the recorded rubrics carry the weights too")
	}
	// Everything else is the shipped rubric.
	other := c.GradingRubric()
	other, _ = other.WithWeights(factory.DefaultWeights())
	if !reflect.DeepEqual(other, factory.DefaultGrading()) {
		t.Fatal("only the weights differ from the shipped rubric")
	}
	if err := Validate(&c); err != nil {
		t.Fatal(err)
	}
	// A rubric of its own wins over the old weights.
	r := factory.DefaultGrading()
	r.Categories[0].Weight = 0.5
	c.WorkGradingRubric = &r
	if got := c.GradingRubric().Weights()["ambiguity"]; got != 0.5 {
		t.Fatalf("the rubric's weight wins: %v", got)
	}
	// A value written for the five old categories reads as the shipped weights.
	var old Config
	if err := json.Unmarshal([]byte(`{"work_routing_weights":{"breadth":1,"ambiguity":0,"risk_score":0,"novelty":0,"verifiability":0}}`), &old); err != nil || !reflect.DeepEqual(old.GradingRubric(), factory.DefaultGrading()) {
		t.Fatalf("old five weights: %v", err)
	}
}

func TestNullRubricsAreTheShippedOnes(t *testing.T) {
	var c Config
	if !reflect.DeepEqual(c.Rubrics(), factory.DefaultRubrics()) || c.Rubrics().Hash() != factory.DefaultRubrics().Hash() {
		t.Fatal("null settings must give exactly the shipped rubrics")
	}
	if err := Validate(&c); err != nil {
		t.Fatal(err)
	}
}

// Saving a rubric lists every problem at once, with the references between rubrics checked.
func TestRubricSettingsListEveryProblem(t *testing.T) {
	var c Config
	bad := factory.DefaultGrading()
	bad.Categories[0].ID = "Bad"
	bad.Categories[1].Weight = -2
	bad.Categories[2].Facts[0].Level = 9
	bad.Floors[0].Category = "ghost"
	bad.CodeFacts.SpansLayers = "ghost_fact"
	raw, _ := json.Marshal(bad)
	err := SetKey(&c, "work_grading_rubric", string(raw))
	if err == nil {
		t.Fatal("must be rejected")
	}
	for _, want := range []string{`id "Bad"`, "weight must be a number of 0 or more", "level must be 2 to 5, not 9", `"ghost" is not a category`, `names "ghost_fact"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
	if c.WorkGradingRubric != nil {
		t.Fatal("a rejected value must not be kept")
	}
	if err := SetKey(&c, "work_question_rubric", `{"facts":[{"id":"a","question":"?","forces_class":"nope","important":true},{"id":"a","question":""}],"none_rule":{"default_class":"approach"}}`); err == nil ||
		!strings.Contains(err.Error(), `forces_class "nope"`) || !strings.Contains(err.Error(), `appears twice`) || !strings.Contains(err.Error(), "needs a question") {
		t.Fatalf("question rubric: %v", err)
	}
	if err := SetKey(&c, "work_review_rubric", `[{"id":"x","question":"q","when":"ghost >= 3"},{"id":"x","question":""}]`); err == nil ||
		!strings.Contains(err.Error(), `"ghost" is not a category`) || !strings.Contains(err.Error(), "appears twice") {
		t.Fatalf("review rubric: %v", err)
	}
	if err := SetKey(&c, "work_grading_rubric", `{"categories":[]}`); err == nil || !strings.Contains(err.Error(), "at least one category") {
		t.Fatalf("empty: %v", err)
	}
}

// A grading rubric with other categories and facts: the shipped defaults for sensitive paths and
// review items that name something it lacks are dropped; explicit ones that do are errors; a review
// item may refer to a category of the new rubric.
func TestReferencesAreCheckedAgainstTheConfiguredRubric(t *testing.T) {
	var c Config
	custom := factory.GradingRubric{
		Categories: []factory.Category{{ID: "danger", Label: "Danger", Weight: 1, Facts: []factory.Fact{{ID: "bites", Question: "Bites?", Level: 3}}}},
		CodeFacts:  factory.CodeFactBindings{SeveralFiles: "bites", SharedCodeDependents: 3, LayerAreas: 3, CrossCuttingAreas: 5},
	}
	raw, _ := json.Marshal(custom)
	if err := SetKey(&c, "work_grading_rubric", string(raw)); err != nil {
		t.Fatalf("null sensitive paths and review items follow the rubric: %v", err)
	}
	r := c.Rubrics()
	if len(r.Sensitive) != 0 {
		t.Fatalf("no shipped sensitive path names a fact of this rubric: %v", r.Sensitive)
	}
	for _, it := range r.Review {
		if it.When != "" {
			t.Fatalf("a conditional shipped item stayed: %+v", it)
		}
	}
	if len(r.Review) != len(factory.ShippedReviewItems())-2 {
		t.Fatalf("the two items conditioned on security and external_impact are left out: %d", len(r.Review))
	}
	if err := SetKey(&c, "work_sensitive_paths", `{"x/**":"cross_cutting"}`); err == nil || !strings.Contains(err.Error(), `unknown fact "cross_cutting"`) {
		t.Fatalf("explicit paths must name facts of the rubric: %v", err)
	}
	if err := SetKey(&c, "work_sensitive_paths", `{"x/**":"bites"}`); err != nil {
		t.Fatal(err)
	}
	if err := SetKey(&c, "work_review_rubric", `[{"id":"care","question":"Careful?","required":true,"when":"danger >= 3"}]`); err != nil {
		t.Fatalf("a category of the configured rubric: %v", err)
	}
	if got := c.Rubrics().Review; len(got) != 1 || got[0].When != "danger >= 3" {
		t.Fatalf("%+v", got)
	}
	// Removing the category the review item names is refused with the item named.
	other := custom
	other.Categories = []factory.Category{{ID: "other", Label: "Other", Weight: 1, Facts: []factory.Fact{{ID: "bites", Question: "Bites?", Level: 3}}}}
	raw, _ = json.Marshal(other)
	if err := SetKey(&c, "work_grading_rubric", string(raw)); err == nil || !strings.Contains(err.Error(), `item "care"`) {
		t.Fatalf("%v", err)
	}
}
