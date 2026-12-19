package cli

import (
	"strings"
	"testing"

	"github.com/nickreck/aimessage/internal/analytics"
)

func TestReportFlagsValidate(t *testing.T) {
	for _, args := range [][]string{{"--fortnight"}, {"-p"}, {"-p", "x"}, {"-p", "-1"}, {"--csv", "--json"}} {
		if err := reportCmd(args); err == nil {
			t.Errorf("%v should be a usage error", args)
		}
	}
}

func TestPrintBusinessSummary(t *testing.T) {
	budget := 500.0
	rep := analytics.BusinessReport{Period: "quarter", From: "2026-10-01", To: "2026-12-31",
		Headline: analytics.BusinessHeadline{
			Delivered: analytics.Metric{Value: 12, Previous: 9}, SpendUSD: analytics.Metric{Value: 412.5, Previous: 300.1},
			AvgLeadTimeSec: analytics.Metric{Value: 86400}, OwnerSec: analytics.Metric{Value: 21600}, AgentSec: analytics.Metric{Value: 360000},
			AgentHoursPerOwnerHr: analytics.Metric{Value: 16.7},
		},
		Budget:    analytics.BusinessBudget{MonthSpendUSD: 140, MonthProjectionUSD: 310, MonthBudgetUSD: &budget},
		Rework:    analytics.BusinessRework{SpendUSD: 42.5, SharePct: 10.3},
		ByProject: []analytics.SpendGroup{{Key: "api", Label: "Billing API", SpendUSD: 200, Requests: 5}},
		Notes:     []string{"A caveat."},
	}
	var b strings.Builder
	printBusiness(&b, rep)
	for _, want := range []string{"2026-10-01 to 2026-12-31", "Delivered      12 (was 9)", "$412.50 (was $300.10)", "1.0 days", "6.0h", "16.7 agent hours",
		"Redoing work   $42.50 (10.3% of spend)", "on course for $310.00 of a $500.00 budget", "Billing API", "Note: A caveat."} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("summary misses %q:\n%s", want, b.String())
		}
	}
}

// The report commands take every period the daemon accepts.
func TestReportFlagsPeriods(t *testing.T) {
	for _, p := range analytics.Periods {
		q, _, _, err := reportFlags([]string{"--" + p, "-p", "1"}, reportUsage)
		if err != nil {
			t.Fatalf("--%s: %v", p, err)
		}
		if q.Get("period") != p || q.Get("page") != "1" {
			t.Fatalf("--%s gave %v", p, q)
		}
	}
	if !validPeriod("quarter") || validPeriod("fortnight") || validPeriod("") {
		t.Fatal("validPeriod should accept exactly the five periods")
	}
}
