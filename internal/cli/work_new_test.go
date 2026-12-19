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

func TestWorkDialFlags(t *testing.T) {
	req, _, _, err := parseWorkNew([]string{"x", "--autonomy", "7", "--dial", "test_level=5", "--dial", "code_review=1"})
	if err != nil || req.Autonomy != 7 || req.Dials == nil || req.Dials.TestLevel != 5 || req.Dials.CodeReview != 1 || req.Dials.Discovery != 0 {
		t.Fatalf("%+v %v", req.Dials, err)
	}
	if req, _, _, _ = parseWorkNew([]string{"x"}); req.Dials != nil {
		t.Fatal("no --dial, no dials: the preset applies")
	}
	for _, bad := range [][]string{{"x", "--dial", "speed=3"}, {"x", "--dial", "test_level=6"}, {"x", "--dial", "test_level"}, {"x", "--dial"}} {
		if _, _, _, err := parseWorkNew(bad); err == nil {
			t.Errorf("%v: want an error", bad)
		}
	}

	a, err := parseWorkAutonomy([]string{"9"})
	if err != nil || a.Level != 9 || a.Dials != nil {
		t.Fatalf("%+v %v", a, err)
	}
	a, err = parseWorkAutonomy([]string{"--dial", "consult_rights=5"})
	if err != nil || a.Level != 0 || a.Dials == nil || a.Dials.ConsultRights != 5 {
		t.Fatalf("dials alone keep the level: %+v %v", a, err)
	}
	a, err = parseWorkAutonomy([]string{"4", "--dial", "discovery=2"})
	if err != nil || a.Level != 4 || a.Dials.Discovery != 2 {
		t.Fatalf("%+v %v", a, err)
	}
	for _, bad := range [][]string{{}, {"x"}, {"3", "4"}, {"--dial", "nope=2"}, {"--dial", "plan_detail=0"}, {"5", "--dial"}} {
		if _, err := parseWorkAutonomy(bad); err == nil {
			t.Errorf("%v: want an error", bad)
		}
	}
}
