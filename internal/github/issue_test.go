package github

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestCreateIssueReadsTheNumberFromTheURL(t *testing.T) {
	log := stubGH(t, `echo "Creating issue in o/r"; echo; echo "https://github.com/o/r/issues/42"`)
	is, err := CreateIssue(t.TempDir(), "Fix the login", "It fails on Safari")
	if err != nil {
		t.Fatal(err)
	}
	if is.Number != 42 || is.URL != "https://github.com/o/r/issues/42" || is.State != "OPEN" || is.Title != "Fix the login" || is.Body != "It fails on Safari" {
		t.Fatalf("%+v", is)
	}
	args, _ := os.ReadFile(log)
	if got := strings.TrimSpace(string(args)); got != "issue create --title Fix the login --body It fails on Safari" {
		t.Fatalf("gh was called with %q", got)
	}
}

func TestCreateIssueReportsGhsMessage(t *testing.T) {
	stubGH(t, `echo "could not create issue: HTTP 410: Issues are disabled for this repo" >&2; exit 1`)
	_, err := CreateIssue(t.TempDir(), "T", "")
	if err == nil || !strings.Contains(err.Error(), "Issues are disabled") {
		t.Fatalf("want gh's message, got %v", err)
	}
}

func TestCreateIssueRefusesOutputWithoutAnIssueURL(t *testing.T) {
	stubGH(t, `echo "https://github.com/o/r/pull/3"`)
	is, err := CreateIssue(t.TempDir(), "T", "")
	if err == nil || !strings.Contains(err.Error(), "pull/3") {
		t.Fatalf("want an error naming the output, got %+v %v", is, err)
	}
}

func TestSetIssueStateClosesAndReopens(t *testing.T) {
	log := stubGH(t, "")
	if err := SetIssueState(t.TempDir(), 7, false); err != nil {
		t.Fatal(err)
	}
	if err := SetIssueState(t.TempDir(), 7, true); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(log)
	if got := strings.TrimSpace(string(args)); got != "issue close 7\nissue reopen 7" {
		t.Fatalf("gh was called with %q", got)
	}
}

func TestSetIssueStateReportsGhsMessage(t *testing.T) {
	stubGH(t, `echo "GraphQL: Could not resolve to an issue with the number of 7." >&2; exit 1`)
	err := SetIssueState(t.TempDir(), 7, false)
	if err == nil || !strings.Contains(err.Error(), "Could not resolve") {
		t.Fatalf("want gh's message, got %v", err)
	}
}

func TestSetIssueStateNeedsANumber(t *testing.T) {
	log := stubGH(t, "")
	for _, n := range []int{0, -1} {
		if err := SetIssueState(t.TempDir(), n, false); !errors.Is(err, errNoIssueNumber) {
			t.Errorf("number %d: got %v", n, err)
		}
	}
	if _, err := os.Stat(log); err == nil {
		t.Fatal("gh must not run without an issue number")
	}
}
