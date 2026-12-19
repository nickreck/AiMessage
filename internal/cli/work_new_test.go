package cli

import "testing"

func TestWorkNewReadsTheReviewLimits(t *testing.T) {
	req, attach, asJSON, err := parseWorkNew([]string{"make", "it", "faster", "-r", "repo", "--shape", "outcome", "--review-rounds", "2", "--consult-limit", "7", "--attach", "a.txt", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Objective != "make it faster" || req.Repo != "repo" || req.Shape != "outcome" || req.ReviewRounds != 2 || req.ConsultLimit != 7 || !asJSON || len(attach) != 1 {
		t.Fatalf("%+v %v %v", req, attach, asJSON)
	}
	if req, _, _, err = parseWorkNew([]string{"x"}); err != nil || req.ReviewRounds != 0 || req.ConsultLimit != 0 {
		t.Fatalf("left out, both are 0 (the settings apply): %+v %v", req, err)
	}
	for _, bad := range [][]string{{"x", "--review-rounds", "two"}, {"x", "--consult-limit"}, {"--review-rounds", "2"}} {
		if _, _, _, err := parseWorkNew(bad); err == nil {
			t.Errorf("%v: want a usage error", bad)
		}
	}
}
