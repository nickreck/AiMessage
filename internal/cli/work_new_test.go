package cli

import (
	"errors"
	"strings"
	"testing"
)

func TestWorkNewReadsTheReviewLimits(t *testing.T) {
	req, attach, asJSON, err := parseWorkNew([]string{"make", "it", "faster", "-r", "repo", "--review-rounds", "2", "--consult-limit", "7", "--attach", "a.txt", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Objective != "make it faster" || req.Repo != "repo" || req.ReviewRounds != 2 || req.ConsultLimit != 7 || !asJSON || len(attach) != 1 {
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

// The kind of commission is the master's to decide: --shape is no longer a flag, and an unknown
// flag is refused rather than read as part of the objective.
func TestWorkNewRefusesShapeAndUnknownFlags(t *testing.T) {
	for _, args := range [][]string{{"x", "--shape", "outcome"}, {"x", "--wobbly"}} {
		_, _, _, err := parseWorkNew(args)
		if err == nil || !strings.Contains(err.Error(), "unknown flag "+args[1]) {
			t.Errorf("%v: want an unknown flag error, got %v", args, err)
		}
	}
	req, _, _, err := parseWorkNew([]string{"fix", "the", "-1", "offset"})
	if err != nil || req.Objective != "fix the -1 offset" {
		t.Fatalf("a word with one dash is part of the objective: %+v %v", req, err)
	}
}

func TestWorkDialFlags(t *testing.T) {
	req, _, _, err := parseWorkNew([]string{"x", "--autonomy", "7", "--dial", "discovery=5", "--dial", "consult_rights=1"})
	if err != nil || req.Autonomy != 7 || req.Dials == nil || req.Dials.Discovery != 5 || req.Dials.ConsultRights != 1 || req.Dials.PlanDetail != 0 {
		t.Fatalf("%+v %v", req.Dials, err)
	}
	// Code review and testing are always at the strictest: asking for them fails, in plain words.
	for _, args := range [][]string{{"x", "--dial", "code_review=4"}, {"x", "--dial", "test_level=5"}} {
		if _, _, _, err := parseWorkNew(args); !errors.Is(err, errQualityBarFixed) {
			t.Errorf("%v: %v", args, err)
		}
	}
	if _, err := parseWorkAutonomy([]string{"--dial", "code_review=4"}); err == nil || err.Error() != "code review and testing are always at the strictest and can't be changed" {
		t.Errorf("work autonomy --dial code_review: %v", err)
	}
	if strings.Contains(workAutonomyUsage, "code_review") || strings.Contains(workAutonomyUsage, "test_level") || strings.Contains(workUsage, "--shape") {
		t.Errorf("the usage lists only what can be changed: %s / %s", workAutonomyUsage, workUsage)
	}
	if req, _, _, _ = parseWorkNew([]string{"x"}); req.Dials != nil {
		t.Fatal("no --dial, no dials: the preset applies")
	}
	for _, bad := range [][]string{{"x", "--dial", "speed=3"}, {"x", "--dial", "discovery=6"}, {"x", "--dial", "discovery"}, {"x", "--dial"}} {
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
