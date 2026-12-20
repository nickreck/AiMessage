package github

import (
	"os"
	"strings"
	"testing"
)

func TestActiveRunsCountsRunsThatHaveNotCompleted(t *testing.T) {
	cases := []struct {
		name string
		json string
		want int
	}{
		{"all completed", `[{"status":"completed"},{"status":"completed"}]`, 0},
		{"queued and in progress", `[{"status":"queued"},{"status":"in_progress"},{"status":"completed"}]`, 2},
		{"waiting", `[{"status":"waiting"}]`, 1},
		{"empty", `[]`, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			log := listJSON(t, c.json)
			n, err := ActiveRuns(t.TempDir(), "abc123")
			if err != nil || n != c.want {
				t.Fatalf("got %d, %v; want %d", n, err, c.want)
			}
			args, _ := os.ReadFile(log)
			if !strings.Contains(string(args), "run list --commit abc123 --json status") {
				t.Fatalf("args: %s", args)
			}
		})
	}
}

func TestActiveRunsReportsGHFailureAndBadJSON(t *testing.T) {
	stubGH(t, "echo boom >&2; exit 1")
	if _, err := ActiveRuns(t.TempDir(), "abc123"); err == nil {
		t.Fatal("a failing gh must be an error")
	}
	listJSON(t, `not json`)
	if _, err := ActiveRuns(t.TempDir(), "abc123"); err == nil {
		t.Fatal("bad JSON must be an error")
	}
}
