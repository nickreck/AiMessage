package daemon

import (
	"testing"
)

// The reviewer settings are validated like the other work settings and read back from the settings API.
func TestReviewerSettingsAreValidatedAndStored(t *testing.T) {
	w := newWorkHarness(t)
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "work_reviewer_model", Value: "opus"}, nil)
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "work_reviewer_effort", Value: "high"}, nil)
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "work_review_rounds", Value: "5"}, nil)
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "work_review_rubric", Value: `[{"id":"only","question":"Is it right?","required":true,"when":"security >= 2"}]`}, nil)
	cfg := configOf(w.srv.store)
	if cfg.ReviewerModel() != "opus" || cfg.ReviewerEffort() != "high" || cfg.ReviewRounds() != 5 || len(cfg.ReviewItems()) != 1 {
		t.Fatalf("%+v", cfg)
	}
	w.want(400, "POST", "/v1/settings", SettingRequest{Key: "work_review_rounds", Value: "11"}, nil)
	w.want(400, "POST", "/v1/settings", SettingRequest{Key: "work_reviewer_effort", Value: "ludicrous"}, nil)
	w.want(400, "POST", "/v1/settings", SettingRequest{Key: "work_review_rubric", Value: `[{"id":"Bad Id","question":"x"}]`}, nil)
	w.want(400, "POST", "/v1/settings", SettingRequest{Key: "work_review_rubric", Value: `[{"id":"a","question":"x","when":"nonsense >= 3"}]`}, nil)
	if got := configOf(w.srv.store).ReviewRounds(); got != 5 {
		t.Fatalf("a refused value changes nothing: %d", got)
	}
	// null restores the shipped rubric.
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "work_review_rubric", Value: "null"}, nil)
	if n := len(configOf(w.srv.store).ReviewItems()); n < 5 {
		t.Fatalf("shipped items: %d", n)
	}
	if got := w.srv.workSvc().ReviewRounds(); got != 5 {
		t.Fatalf("the service reads the setting live: %d", got)
	}
}
