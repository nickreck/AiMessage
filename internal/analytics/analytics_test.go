//go:build integration

package analytics

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/usage"
)

func TestFormatSec(t *testing.T) {
	for in, want := range map[int]string{0: "0:00:00", 59: "0:00:59", 3723: "1:02:03", -5: "0:00:00"} {
		if got := FormatSec(in); got != want {
			t.Errorf("%d: got %q want %q", in, got, want)
		}
	}
}

func TestRange(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC) // a Wednesday
	from, to := Range("week", 0, now)
	if from.Weekday() != time.Monday || from.Day() != 7 || to.Sub(from) != 7*24*time.Hour {
		t.Fatalf("week: %v %v", from, to)
	}
	from, _ = Range("week", 1, now)
	if from.Day() != 30 || from.Month() != time.November {
		t.Fatalf("previous week: %v", from)
	}
	from, to = Range("day", 0, now)
	if from.Day() != 9 || to.Day() != 10 {
		t.Fatalf("day: %v %v", from, to)
	}
	from, to = Range("month", 0, now)
	if from.Day() != 1 || to.Month() != time.January {
		t.Fatalf("month: %v %v", from, to)
	}
	if f, _ := Range("day", -3, now); f.Day() != 9 {
		t.Fatal("negative page clamps to current")
	}
}

func TestBuildHoursCSVAndRepoFilter(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	day := time.Date(2026, 12, 9, 10, 0, 0, 0, time.Local)
	for i, repo := range []string{"api", "api", "web"} {
		err := st.AddActivity(store.Activity{
			Bucket: day.Add(time.Duration(i)*time.Minute).Unix() / 60, SessionID: "s" + repo, Repo: repo, Tool: "claude",
			TypedSec: 60, AgentSec: 30,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SaveMeeting(store.Meeting{ID: "m", Title: "sync", Start: day.Add(time.Hour), End: day.Add(2 * time.Hour), Repo: "api"}); err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 12, 7, 0, 0, 0, 0, time.Local)
	to := from.AddDate(0, 0, 7)
	rep, err := Build(st, config.Default(), from, to, "", usage.Table{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Overview.TypedSec != 180 || rep.Overview.AgentSec != 90 || rep.Overview.MeetSec != 3600 {
		t.Fatalf("overview %+v", rep.Overview)
	}
	lines := strings.Split(strings.TrimSpace(rep.HoursCSV), "\n")
	if lines[0] != "repo,2026-12-09" || len(lines) != 3 {
		t.Fatalf("csv %q", rep.HoursCSV)
	}
	if !strings.Contains(rep.HoursCSV, "api,1:02:00") || strings.Contains(rep.HoursCSV, `\n`) {
		t.Fatalf("csv rows %q", rep.HoursCSV)
	}
	only, err := Build(st, config.Default(), from, to, "web", usage.Table{})
	if err != nil {
		t.Fatal(err)
	}
	if only.Overview.TypedSec != 60 || only.Overview.MeetSec != 0 || len(only.Repos) != 1 {
		t.Fatalf("filtered %+v", only)
	}
}
