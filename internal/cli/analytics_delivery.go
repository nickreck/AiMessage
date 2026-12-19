package cli

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/nickreck/aimessage/internal/analytics"
	"github.com/nickreck/aimessage/internal/client"
)

const deliveryUsage = "analytics delivery [--day|--week|--month|--quarter|--year] [-p|--previous N] [--csv|--json]"

// deliveryCmd prints the delivery report for a project manager.
func deliveryCmd(args []string) error {
	q, asCSV, asJSON, err := reportFlags(args, deliveryUsage)
	if err != nil {
		return err
	}
	if asCSV {
		q.Set("format", "csv")
		var raw client.Raw
		if err := client.Do(http.MethodGet, "/v1/analytics/delivery?"+q.Encode(), nil, &raw); err != nil {
			return err
		}
		_, err := os.Stdout.Write(raw)
		return err
	}
	var rep analytics.DeliveryReport
	if err := client.Do(http.MethodGet, "/v1/analytics/delivery?"+q.Encode(), nil, &rep); err != nil {
		return err
	}
	if asJSON {
		return dumpJSON(rep)
	}
	printDelivery(os.Stdout, rep)
	return nil
}

func pctOf(v float64) string { return fmt.Sprintf("%.0f%%", v) }

func perWeek(v float64) string { return fmt.Sprintf("%.1f", v) }

func printDelivery(out io.Writer, r analytics.DeliveryReport) {
	var onTrack, atRisk, blocked int
	for _, f := range r.Now.InFlight {
		switch f.Health {
		case analytics.HealthBlocked:
			blocked++
		case analytics.HealthAtRisk:
			atRisk++
		default:
			onTrack++
		}
	}
	fmt.Fprintf(out, "Right now: %d in flight (%d on track, %d at risk, %d blocked), %d waiting on you\n",
		len(r.Now.InFlight), onTrack, atRisk, blocked, r.Now.WaitingOnYou.Count)
	if r.Now.WaitingOnYou.Count > 0 {
		fmt.Fprintf(out, "  Oldest wait: %s\n", days(float64(r.Now.WaitingOnYou.OldestSec)))
	}
	for _, f := range r.Now.InFlight {
		finish := "not enough history to say when"
		if f.ExpectedFinishP50 != nil && f.ExpectedFinishP85 != nil {
			finish = "likely " + *f.ExpectedFinishP50 + ", by " + *f.ExpectedFinishP85 + " at the latest"
		}
		fmt.Fprintf(out, "  %-9s %s (%s): %s, %d of %d tasks, %s\n", f.Health, f.Title, f.Project, strings.ToLower(f.StageLabel), f.TasksDone, f.TasksTotal, finish)
		for _, why := range f.HealthReasons {
			fmt.Fprintf(out, "            - %s\n", why)
		}
	}
	h := r.Headline
	fmt.Fprintf(out, "\nDelivery, %s to %s (%s)\n\n", r.From, r.To, r.Period)
	fmt.Fprintf(out, "Started          %s\n", vs(h.Started, count))
	fmt.Fprintf(out, "Finished         %s\n", vs(h.Finished, count))
	fmt.Fprintf(out, "Per week         %s\n", vs(h.ThroughputPerWeek, perWeek))
	fmt.Fprintf(out, "Time to finish   typically %s, most within %s\n", vs(h.CycleTimeP50Sec, days), vs(h.CycleTimeP85Sec, days))
	fmt.Fprintf(out, "You approve in   %s\n", vs(h.AvgApprovalResponseSec, hours))
	fmt.Fprintf(out, "You answer in    %s\n", vs(h.AvgAnswerResponseSec, hours))
	fmt.Fprintf(out, "Plan changes     %s after approval\n", vs(h.PlanChangesAfterApproval, count))
	fmt.Fprintf(out, "Right first time %s\n", vs(h.FirstTryPct, pctOf))
	fmt.Fprintf(out, "Not yet merged   %s\n", vs(h.DeliveredNotMerged, count))
	if len(r.Bottlenecks) > 0 {
		fmt.Fprintln(out, "\nWhere requests wait")
		for _, b := range r.Bottlenecks {
			fmt.Fprintf(out, "  %-26s %9s  %4.1f%%\n", b.Label, days(float64(b.AvgSec)), b.SharePct)
		}
	}
	s := r.Scope
	fmt.Fprintf(out, "\nScope: %.1f tasks per request, %d added after approval, %.1f review rounds per task, %d plan revisions, %d merge conflicts, %d failed and %d escalated tasks\n",
		s.AvgTasksPerRequest, s.TasksAddedAfterApproval, s.AvgReviewRoundsPerTask, s.PlanRevisions, s.MergeConflicts, s.FailedTasks, s.EscalatedTasks)
	for _, n := range r.Notes {
		fmt.Fprintln(out, "\nNote: "+n)
	}
}
