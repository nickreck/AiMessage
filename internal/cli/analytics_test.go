package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/nickreck/aimessage/internal/analytics"
)

func TestAnalyticsNewFlagsValidate(t *testing.T) {
	for _, args := range [][]string{{"--idle"}, {"--idle", "x"}, {"--idle", "-3"}} {
		if err := analyticsCmd("analytics", args); err == nil {
			t.Errorf("%v should be a usage error", args)
		}
	}
}

func TestPrintAnalyticsBreakdowns(t *testing.T) {
	rep := analytics.Report{
		From: time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC),
		Overview:     analytics.Overview{TypedSec: 60, HistorySec: 3600},
		Repos:        []analytics.RepoStat{{Repo: "api", TypedSec: 60}},
		Branches:     []analytics.BranchStat{{Repo: "api", Branch: "feat/x", TypedSec: 60, AgentSec: 120}},
		PullRequests: []analytics.PRStat{{Repo: "api", Number: 7, TypedSec: 60}},
	}
	for h := 0; h < 24; h++ {
		rep.Hours = append(rep.Hours, analytics.HourStat{Hour: h})
	}
	for d := 0; d < 7; d++ {
		rep.Weekdays = append(rep.Weekdays, analytics.WeekdayStat{Weekday: d, Name: time.Weekday(d).String()})
	}
	rep.Hours[10].TypedSec = 600
	rep.Weekdays[3].AgentSec = 600
	var b strings.Builder
	printAnalytics(&b, rep, "activity", false)
	for _, want := range []string{"api:feat/x", "api#7", "1:00:00 from history"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("activity view misses %q:\n%s", want, b.String())
		}
	}
	b.Reset()
	printAnalytics(&b, rep, "trends", false)
	for _, want := range []string{"10:00", "Wed", "####"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("trends view misses %q:\n%s", want, b.String())
		}
	}
	if strings.Contains(b.String(), "11:00") {
		t.Errorf("empty hours should be hidden:\n%s", b.String())
	}
}

func TestShellModelIsLocal(t *testing.T) {
	conv := newConversation()
	if err := shellModel([]string{"opus"}, conv); err != nil || conv.model != "opus" {
		t.Fatalf("set: %v %q", err, conv.model)
	}
	if err := shellModel([]string{"--clear"}, conv); err != nil || conv.model != "" {
		t.Fatalf("clear: %v %q", err, conv.model)
	}
	for _, bad := range [][]string{{"--default"}, {"--bogus"}, {"a", "b"}} {
		if err := shellModel(bad, conv); err == nil {
			t.Errorf("%v should be a usage error", bad)
		}
	}
}

func TestExploreFlagsValidateAndPrint(t *testing.T) {
	for _, args := range [][]string{{"explore", "--by"}, {"explore", "--limit", "x"}, {"explore", "a", "b"}, {"explore", "--csv", "--json"}, {"explore", "--bogus"}} {
		if err := analyticsCmd("analytics", args); err == nil {
			t.Errorf("%v should be a usage error", args)
		}
	}
	res := analytics.Result{
		Dataset: "activity", From: time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC),
		By:       []string{"model"},
		Measures: []analytics.Measure{{Key: "cost", Label: "Estimated spend", Unit: "usd"}, {Key: "total_tokens", Label: "All tokens", Unit: "tokens"}, {Key: "active_sec", Label: "Active", Unit: "sec"}},
		Groups:   []analytics.Group{{Keys: map[string]string{"model": "opus"}, Values: map[string]float64{"cost": 12.345, "total_tokens": 1234567, "active_sec": 3725}}},
		Totals:   map[string]float64{"cost": 12.345, "total_tokens": 1234567, "active_sec": 3725},
		Total:    1,
	}
	var b strings.Builder
	printExplore(&b, res)
	for _, want := range []string{"opus", "$12.35", "1,234,567", "1:02:05", "Total"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("explore output misses %q:\n%s", want, b.String())
		}
	}
	b.Reset()
	if err := writeExploreCSV(&b, res); err != nil || !strings.HasPrefix(b.String(), "model,cost,total_tokens,active_sec\nopus,12.345,1234567,3725") {
		t.Errorf("csv %q %v", b.String(), err)
	}
}
