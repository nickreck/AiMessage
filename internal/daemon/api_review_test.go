//go:build integration

package daemon

import (
	"testing"
)

// The review rubric is validated like the other work settings and read back from the settings API;
// the reviewer's model, effort and rounds are not settings: routing rubrics choose them.
func TestReviewRubricSettingIsValidatedAndStored(t *testing.T) {
	w := newWorkHarness(t)
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "work_review_rubric", Value: `[{"id":"only","question":"Is it right?","required":true,"when":"security >= 2"}]`}, nil)
	if len(configOf(w.srv.store).ReviewItems()) != 1 {
		t.Fatalf("%+v", configOf(w.srv.store))
	}
	w.want(400, "POST", "/v1/settings", SettingRequest{Key: "work_review_rubric", Value: `[{"id":"Bad Id","question":"x"}]`}, nil)
	w.want(400, "POST", "/v1/settings", SettingRequest{Key: "work_review_rubric", Value: `[{"id":"a","question":"x","when":"nonsense >= 3"}]`}, nil)
	if n := len(configOf(w.srv.store).ReviewItems()); n != 1 {
		t.Fatalf("a refused value changes nothing: %d", n)
	}
	// null restores the shipped rubric.
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "work_review_rubric", Value: "null"}, nil)
	if n := len(configOf(w.srv.store).ReviewItems()); n < 5 {
		t.Fatalf("shipped items: %d", n)
	}
	for _, key := range []string{"work_reviewer_model", "work_reviewer_effort", "work_review_rounds", "work_routing", "work_token_estimates"} {
		w.want(400, "POST", "/v1/settings", SettingRequest{Key: key, Value: `"x"`}, nil)
	}
}
