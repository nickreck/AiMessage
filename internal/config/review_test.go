package config

import (
	"strings"
	"testing"
)

func TestReviewSettings(t *testing.T) {
	c := Default()
	if c.ReviewerModel() != "sonnet" || c.ReviewerEffort() != "medium" || c.ReviewRounds() != 3 || len(c.ReviewItems()) == 0 {
		t.Fatalf("defaults: %+v", c)
	}
	var old Config // a config stored before the settings existed
	if old.ReviewerModel() != "sonnet" || old.ReviewRounds() != 3 {
		t.Fatalf("an old config gets the defaults: %q %d", old.ReviewerModel(), old.ReviewRounds())
	}
	for key, value := range map[string]string{
		"work_reviewer_model": "opus", "work_reviewer_effort": "high", "work_review_rounds": "5",
		"work_review_rubric": `[{"id":"only","question":"Is it right?","required":true,"when":"security >= 2"}]`,
	} {
		if err := SetKey(&c, key, value); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
	}
	if c.ReviewerModel() != "opus" || c.ReviewRounds() != 5 || len(c.ReviewItems()) != 1 || c.ReviewItems()[0].ID != "only" {
		t.Fatalf("%+v", c)
	}
	for _, kv := range [][2]string{{"work_review_rounds", "-1"}, {"work_review_rounds", "11"}, {"work_reviewer_effort", "ludicrous"},
		{"work_review_rubric", `[]`}, {"work_review_rubric", `[{"id":"A","question":"x"}]`}, {"work_review_rubric", `[{"id":"a","question":"x","when":"bogus >= 3"}]`}} {
		c := Default()
		if err := SetKey(&c, kv[0], kv[1]); err == nil {
			t.Errorf("%s=%s should be refused", kv[0], kv[1])
		}
	}
	c = Default()
	if err := SetKey(&c, "work_review_rubric", "null"); err != nil || c.WorkReviewRubric != nil {
		t.Fatalf("null restores the shipped rubric: %v %v", err, c.WorkReviewRubric)
	}
}

// The routing guide setting is only migrated into a rubric file: the rubrics in force never carry
// it, and it is still validated.
func TestRoutingGuideSetting(t *testing.T) {
	c := Default()
	if err := SetKey(&c, "work_routing_guide", `"  Docs go to haiku.  "`); err != nil {
		t.Fatal(err)
	}
	if got := c.Rubrics(); got.Routing != "" || got.Hash() != Default().Rubrics().Hash() {
		t.Fatalf("the rubrics in force carry the old guide: %q", got.Routing)
	}
	big := Default()
	if err := SetKey(&big, "work_routing_guide", `"`+strings.Repeat("x", 70<<10)+`"`); err == nil {
		t.Fatal("a guide over 64 KB must be refused")
	}
}
