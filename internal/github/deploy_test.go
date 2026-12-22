package github

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestViewDetailRefReadsTheMergeCommit(t *testing.T) {
	log := listJSON(t, pr(7, `"state":"MERGED","mergeCommit":{"oid":"m3rg3"}`))
	d, err := ViewDetailRef(t.TempDir(), "7")
	if err != nil || d.MergeSHA != "m3rg3" {
		t.Fatalf("detail = %+v, %v", d, err)
	}
	if args, _ := os.ReadFile(log); !strings.Contains(string(args), "mergeCommit") {
		t.Fatalf("gh was not asked for the merge commit: %s", args)
	}
	listJSON(t, pr(7, `"mergeCommit":null`))
	if d, err := ViewDetailRef(t.TempDir(), "7"); err != nil || d.MergeSHA != "" {
		t.Fatalf("an open pull request: %+v, %v", d, err)
	}
}

func TestWorkflowRunsListsCompletedRunsNewestFirst(t *testing.T) {
	log := listJSON(t, `[
		{"databaseId": 1, "headSha": "old", "conclusion": "failure", "createdAt": "2026-01-01T10:00:00Z", "updatedAt": "2026-01-01T10:05:00Z", "url": "https://github.com/o/r/actions/runs/1"},
		{"databaseId": 2, "attempt": 3, "headSha": "new", "conclusion": "success", "createdAt": "2026-01-01T11:00:00Z", "updatedAt": "2026-01-01T11:07:00Z", "url": "https://github.com/o/r/actions/runs/2"}]`)
	runs, err := WorkflowRuns(t.TempDir(), "Deploy to production", "main")
	if err != nil {
		t.Fatal(err)
	}
	want := Run{ID: 2, Attempt: 3, HeadSHA: "new", Conclusion: "success", URL: "https://github.com/o/r/actions/runs/2",
		CreatedAt: time.Date(2026, 1, 1, 11, 0, 0, 0, time.UTC), UpdatedAt: time.Date(2026, 1, 1, 11, 7, 0, 0, time.UTC)}
	if len(runs) != 2 || runs[0] != want || runs[1].ID != 1 {
		t.Fatalf("runs = %+v", runs)
	}
	args, _ := os.ReadFile(log)
	if !strings.Contains(string(args), "run list --workflow Deploy to production --branch main --status completed --json databaseId,attempt,headSha,conclusion,createdAt,updatedAt,url") {
		t.Fatalf("args: %s", args)
	}
}

func TestEachRunAttemptHasItsOwnURL(t *testing.T) {
	for _, tc := range []struct {
		attempt int
		want    string
	}{{0, "https://github.com/o/r/actions/runs/5"}, {1, "https://github.com/o/r/actions/runs/5"}, {2, "https://github.com/o/r/actions/runs/5/attempts/2"}} {
		if got := (Run{URL: "https://github.com/o/r/actions/runs/5", Attempt: tc.attempt}).AttemptURL(); got != tc.want {
			t.Fatalf("attempt %d: %s, want %s", tc.attempt, got, tc.want)
		}
	}
}

func TestWorkflowRunsReportsGHFailureAndBadJSON(t *testing.T) {
	stubGH(t, "echo 'could not find any workflows named deploy.yml' >&2; exit 1")
	if _, err := WorkflowRuns(t.TempDir(), "deploy.yml", "main"); err == nil || !strings.Contains(err.Error(), "could not find") {
		t.Fatalf("a failing gh: %v", err)
	}
	listJSON(t, `not json`)
	if _, err := WorkflowRuns(t.TempDir(), "deploy.yml", "main"); err == nil {
		t.Fatal("bad JSON must be an error")
	}
}

func TestContainsReadsTheComparison(t *testing.T) {
	for status, want := range map[string]bool{"identical": true, "ahead": true, "behind": false, "diverged": false} {
		log := stubGH(t, "echo "+status)
		got, err := Contains(t.TempDir(), "fix1", "run2")
		if err != nil || got != want {
			t.Fatalf("%s: %v, %v; want %v", status, got, err, want)
		}
		if args, _ := os.ReadFile(log); strings.TrimSpace(string(args)) != "api repos/{owner}/{repo}/compare/fix1...run2 --jq .status" {
			t.Fatalf("args: %s", args)
		}
	}
	stubGH(t, "echo weird")
	if _, err := Contains(t.TempDir(), "fix1", "run2"); err == nil {
		t.Fatal("an unknown status must be an error")
	}
	stubGH(t, "echo 'Not Found' >&2; exit 1")
	if _, err := Contains(t.TempDir(), "fix1", "run2"); err == nil {
		t.Fatal("a failing gh must be an error")
	}
}
