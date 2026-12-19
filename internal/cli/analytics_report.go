package cli

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/nickreck/aimessage/internal/analytics"
	"github.com/nickreck/aimessage/internal/client"
)

const reportUsage = "analytics report [--day|--week|--month|--quarter|--year] [-p|--previous N] [--csv|--json]"

// reportCmd prints the business report: requests, dollars and hours.
func reportCmd(args []string) error {
	q, asCSV, asJSON, err := reportFlags(args, reportUsage)
	if err != nil {
		return err
	}
	if asCSV {
		q.Set("format", "csv")
		var raw client.Raw
		if err := client.Do(http.MethodGet, "/v1/analytics/business?"+q.Encode(), nil, &raw); err != nil {
			return err
		}
		_, err := os.Stdout.Write(raw)
		return err
	}
	var rep analytics.BusinessReport
	if err := client.Do(http.MethodGet, "/v1/analytics/business?"+q.Encode(), nil, &rep); err != nil {
		return err
	}
	if asJSON {
		return dumpJSON(rep)
	}
	printBusiness(os.Stdout, rep)
	return nil
}

// reportFlags reads the flags the report commands share: the period, the page and the output form.
func reportFlags(args []string, usage string) (q url.Values, asCSV, asJSON bool, err error) {
	q = url.Values{}
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "--day", "--week", "--month", "--quarter", "--year":
			q.Set("period", strings.TrimPrefix(a, "--"))
		case "-p", "--previous", "--page":
			if i+1 >= len(args) {
				return nil, false, false, usageErr(usage)
			}
			i++
			if n, err := strconv.Atoi(args[i]); err != nil || n < 0 {
				return nil, false, false, usageErr(usage)
			}
			q.Set("page", args[i])
		case "--csv":
			asCSV = true
		case "--json":
			asJSON = true
		default:
			return nil, false, false, usageErr(usage)
		}
	}
	if asCSV && asJSON {
		return nil, false, false, usageErr(usage + ": choose --csv or --json, not both")
	}
	return q, asCSV, asJSON, nil
}

func usd(v float64) string { return fmt.Sprintf("$%.2f", v) }

func hours(sec float64) string { return fmt.Sprintf("%.1fh", sec/3600) }

func days(sec float64) string {
	if sec >= 86400 {
		return fmt.Sprintf("%.1f days", sec/86400)
	}
	return hours(sec)
}

// vs shows a number and, when the window before had one, what it was then.
func vs(m analytics.Metric, f func(float64) string) string {
	s := f(m.Value)
	if m.Previous != 0 {
		s += " (was " + f(m.Previous) + ")"
	}
	return s
}

func count(v float64) string { return strconv.Itoa(int(v)) }

func printBusiness(out io.Writer, r analytics.BusinessReport) {
	h := r.Headline
	fmt.Fprintf(out, "Business report, %s to %s (%s)\n\n", r.From, r.To, r.Period)
	fmt.Fprintf(out, "Delivered      %s\n", vs(h.Delivered, count))
	fmt.Fprintf(out, "Cancelled      %s\n", vs(h.Cancelled, count))
	fmt.Fprintf(out, "In progress    %s\n", vs(h.InProgress, count))
	fmt.Fprintf(out, "Spend          %s\n", vs(h.SpendUSD, usd))
	fmt.Fprintf(out, "Per delivered  %s\n", vs(h.CostPerDeliveredUSD, usd))
	fmt.Fprintf(out, "Lead time      %s\n", vs(h.AvgLeadTimeSec, days))
	fmt.Fprintf(out, "Your time      %s\n", vs(h.OwnerSec, hours))
	fmt.Fprintf(out, "Agent time     %s (%.1f agent hours per hour of yours)\n", vs(h.AgentSec, hours), h.AgentHoursPerOwnerHr.Value)
	fmt.Fprintf(out, "Waiting on you %s\n", vs(h.WaitingOnYouSec, hours))
	if r.Rework.SpendUSD > 0 {
		fmt.Fprintf(out, "Redoing work   %s (%.1f%% of spend)\n", usd(r.Rework.SpendUSD), r.Rework.SharePct)
	}
	b := r.Budget
	fmt.Fprintf(out, "This month     %s so far, on course for %s", usd(b.MonthSpendUSD), usd(b.MonthProjectionUSD))
	if b.MonthBudgetUSD != nil {
		fmt.Fprintf(out, " of a %s budget", usd(*b.MonthBudgetUSD))
	}
	fmt.Fprintln(out)
	if len(r.ByProject) > 0 {
		fmt.Fprintln(out, "\nSpend by project")
		for _, g := range r.ByProject {
			fmt.Fprintf(out, "  %-24s %9s  %d request(s)\n", g.Label, usd(g.SpendUSD), g.Requests)
		}
	}
	if len(r.ByType) > 0 {
		fmt.Fprintln(out, "\nSpend by type")
		for _, g := range r.ByType {
			fmt.Fprintf(out, "  %-24s %9s  %d request(s)\n", g.Label, usd(g.SpendUSD), g.Requests)
		}
	}
	if p := r.Predict; p.Estimated > 0 {
		fmt.Fprintf(out, "\nEstimates: %d of %d delivered requests came in within range (%d over, %d under). First try: %.0f%%. Merged: %.0f%%.\n",
			p.Within, p.Estimated, p.Over, p.Under, p.FirstTry, p.MergedPct)
	}
	for _, n := range r.Notes {
		fmt.Fprintln(out, "\nNote: "+n)
	}
}
