package cli

import (
	"strings"
	"testing"

	"github.com/nickreck/aimessage/internal/analytics"
)

func TestDeliveryFlagsValidate(t *testing.T) {
	for _, args := range [][]string{{"--fortnight"}, {"-p"}, {"-p", "x"}, {"--csv", "--json"}} {
		if err := deliveryCmd(args); err == nil {
			t.Errorf("%v should be a usage error", args)
		}
	}
}

func TestPrintDeliverySummary(t *testing.T) {
	p50, p85 := "2026-12-22", "2026-12-27"
	rep := analytics.DeliveryReport{Period: "month", From: "2026-12-01", To: "2026-12-31",
		Now: analytics.DeliveryNow{
			InFlight: []analytics.DeliveryInFlight{
				{Title: "Add invoice export", Project: "Billing API", StageLabel: "Building", TasksTotal: 5, TasksDone: 3, ExpectedFinishP50: &p50, ExpectedFinishP85: &p85, Health: "on_track"},
				{Title: "Fix login", Project: "Web", StageLabel: "Waiting on your answer", Health: "blocked", HealthReasons: []string{"1 task is blocked"}},
			},
			WaitingOnYou: analytics.WaitingOnYou{Count: 1, OldestSec: 90000}},
		Headline: analytics.DeliveryHeadline{Finished: analytics.Metric{Value: 4, Previous: 2}},
		Notes:    []string{"A note."}}
	var b strings.Builder
	printDelivery(&b, rep)
	out := b.String()
	for _, want := range []string{"2 in flight (1 on track, 0 at risk, 1 blocked), 1 waiting on you", "likely 2026-12-22, by 2026-12-27 at the latest",
		"3 of 5 tasks", "not enough history", "- 1 task is blocked", "Finished         4 (was 2)", "Note: A note."} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}
