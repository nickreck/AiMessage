package github

import (
	"testing"
	"time"
)

func TestLatestChecksKeepsNewestRun(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	in := []Check{
		{Name: "test", State: "failing", key: "CI\x00test", at: t0},
		{Name: "bundle", State: "passing", key: "CI\x00bundle", at: t0},
		{Name: "test", State: "passing", key: "CI\x00test", at: t0.Add(time.Hour)},
		{Name: "test", State: "failing", key: "Other\x00test", at: t0},
	}
	got := latestChecks(in)
	if len(got) != 3 {
		t.Fatalf("got %d checks, want 3: %+v", len(got), got)
	}
	if got[0].Name != "test" || got[0].State != "passing" {
		t.Errorf("first = %+v, want the newer passing test run", got[0])
	}
	if Rollup(got) != "failing" {
		t.Errorf("the other workflow's failing test must still count")
	}
}
