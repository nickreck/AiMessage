package cli

import (
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/nickreck/guild/internal/analytics"
	"github.com/nickreck/guild/internal/client"
)

const analyticsUsage = "[--day|--week|--month|--quarter|--year] [--period PERIOD] [-p|--previous N] [--from DATE --to DATE] [--view time|activity|sessions|trends|all] [--repo NAME] [--idle MINUTES] [--no-history] [--refresh] [--detail] [--csv|--json]\n       analytics import   read Claude Code, grok and git history now\n       analytics explore  slice any dataset by any dimensions (see analytics schema)\n       analytics report   business report: requests, dollars and hours (" + reportUsage + ")\n       analytics delivery project manager report: what is in flight, stuck and on whom, when it lands (" + deliveryUsage + ")\n       analytics forecasts how close cost and finish-date forecasts came (" + forecastsUsage + ")\n       analytics backtest replay history with the forecasters and save the result (" + backtestUsage + ")"

// validPeriod reports whether v is a period every analytics report accepts.
func validPeriod(v string) bool { return slices.Contains(analytics.Periods, v) }

// analyticsCmd prints the analytics report. timesheet is the old name and
// defaults to the Hours view of the current week.
func analyticsCmd(cmd string, args []string) error {
	q := url.Values{}
	view := "all"
	if cmd == "timesheet" {
		view = "time"
	}
	if len(args) > 0 && args[0] == "import" {
		return analyticsImport()
	}
	if cmd == "analytics" && len(args) > 0 {
		switch args[0] {
		case "explore":
			return exploreCmd(args[1:])
		case "schema":
			return schemaCmd(args[1:])
		case "report":
			return reportCmd(args[1:])
		case "delivery":
			return deliveryCmd(args[1:])
		case "forecasts":
			return forecastsCmd(args[1:])
		case "backtest":
			return backtestCmd(args[1:])
		}
	}
	asCSV, asJSON, detail := false, false, false
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := func() (string, error) {
			if i+1 >= len(args) {
				return "", usageErr(cmd + " " + analyticsUsage)
			}
			i++
			return args[i], nil
		}
		switch a {
		case "--day", "--week", "--month", "--quarter", "--year":
			q.Set("period", strings.TrimPrefix(a, "--"))
		case "--period":
			v, err := next()
			if err != nil {
				return err
			}
			if !validPeriod(v) {
				return usageErr(cmd + " --period " + strings.Join(analytics.Periods, "|"))
			}
			q.Set("period", v)
		case "--csv":
			asCSV = true
		case "--json":
			asJSON = true
		case "--detail":
			detail = true
		case "--no-history":
			q.Set("no_history", "1")
		case "--refresh":
			q.Set("refresh", "1")
		case "--idle":
			v, err := next()
			if err != nil {
				return err
			}
			if n, perr := strconv.Atoi(v); perr != nil || n < 0 {
				return usageErr(cmd + " --idle MINUTES")
			}
			q.Set("idle", v)
		case "--view":
			v, err := next()
			if err != nil {
				return err
			}
			if !validAnalyticsView(v) {
				return usageErr(cmd + " --view time|activity|sessions|trends|all")
			}
			view = v
		case "--repo", "--from", "--to":
			v, err := next()
			if err != nil {
				return err
			}
			q.Set(strings.TrimPrefix(a, "--"), v)
		case "-p", "--previous", "--page", "--back":
			v, err := next()
			if err != nil {
				return err
			}
			if n, perr := strconv.Atoi(v); perr != nil || n < 0 {
				return usageErr(cmd + " --previous N")
			}
			q.Set("page", v)
		default:
			return usageErr(cmd + " " + analyticsUsage)
		}
	}
	if asCSV && asJSON {
		return usageErr(cmd + ": choose --csv or --json, not both")
	}
	if asCSV {
		q.Set("csv", "1")
		var raw client.Raw
		if err := client.Do(http.MethodGet, "/v1/analytics?"+q.Encode(), nil, &raw); err != nil {
			return err
		}
		_, err := os.Stdout.Write(raw)
		return err
	}
	var rep analytics.Report
	if err := client.Do(http.MethodGet, "/v1/analytics?"+q.Encode(), nil, &rep); err != nil {
		return err
	}
	if asJSON {
		return dumpJSON(rep)
	}
	printAnalytics(os.Stdout, rep, view, detail)
	return nil
}

func validAnalyticsView(v string) bool {
	switch v {
	case "time", "hours", "activity", "sessions", "trends", "all":
		return true
	}
	return false
}

func printAnalytics(out io.Writer, rep analytics.Report, view string, detail bool) {
	if view == "hours" {
		view = "time"
	}
	show := func(v string) bool { return view == "all" || view == v }
	fmt.Fprintf(out, "%s - %s", rep.From.Format("Mon Jan 2"), rep.To.AddDate(0, 0, -1).Format("Mon Jan 2"))
	if rep.Repo != "" {
		fmt.Fprintf(out, "  (%s)", rep.Repo)
	}
	fmt.Fprint(out, "\n\n")
	w := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	section := func(title string) {
		if view == "all" {
			fmt.Fprintf(w, "%s\t\n", strings.ToUpper(title))
		}
	}
	gap := func() {
		if view == "all" {
			fmt.Fprintln(w, "\t\t\t\t\t")
		}
	}
	if show("time") {
		section("Hours")
		if csv := rep.HoursCSV; csv != "" {
			for _, line := range strings.Split(strings.TrimRight(csv, "\n"), "\n") {
				row, err := csvLine(line)
				if err != nil {
					row = []string{line}
				}
				fmt.Fprintln(w, strings.Join(row, "\t")+"\t")
			}
		}
		gap()
	}
	if show("activity") {
		section("Activity")
		o := rep.Overview
		fmt.Fprintf(w, "typing %s\twatching %s\tagents %s\tmeetings %s\t\n\t\t\t\t\n",
			analytics.FormatSec(o.TypedSec), analytics.FormatSec(o.ViewedSec), analytics.FormatSec(o.AgentSec), analytics.FormatSec(o.MeetSec))
		if len(rep.Repos) > 0 {
			fmt.Fprintln(w, "repo\ttyping\twatching\tagents\tmeetings\t")
			for _, r := range rep.Repos {
				name := r.Repo
				if name == "" {
					name = "(no repo)"
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t\n", name, analytics.FormatSec(r.TypedSec), analytics.FormatSec(r.ViewedSec), analytics.FormatSec(r.AgentSec), analytics.FormatSec(r.MeetSec))
			}
			fmt.Fprintln(w, "\t\t\t\t\t")
		}
		if len(rep.Agents) > 0 {
			fmt.Fprintln(w, "agent\ttime\ttokens\tspend\t\t")
			for _, a := range rep.Agents {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t\t\n", a.Tool, analytics.FormatSec(a.AgentSec), humanTokens(a.TotalTokens), a.Spend)
			}
			fmt.Fprintln(w, "\t\t\t\t\t")
		}
		if len(rep.Branches) > 0 {
			fmt.Fprintln(w, "branch\ttyping\twatching\tagents\t\t")
			for _, b := range capRows(rep.Branches, detail, w) {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t\t\n", b.Repo+":"+b.Branch, analytics.FormatSec(b.TypedSec), analytics.FormatSec(b.ViewedSec), analytics.FormatSec(b.AgentSec))
			}
			fmt.Fprintln(w, "\t\t\t\t\t")
		}
		if len(rep.PullRequests) > 0 {
			fmt.Fprintln(w, "pull request\tstate\tchanges\ttitle\ttyping\twatching\tagents\t")
			for _, p := range capRows(rep.PullRequests, detail, w) {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t\n", p.Repo+"#"+strconv.Itoa(p.Number), prState(p),
					prChanges(p), p.Title, analytics.FormatSec(p.TypedSec), analytics.FormatSec(p.ViewedSec), analytics.FormatSec(p.AgentSec))
			}
		}
		if o.Prompts+o.ToolCalls > 0 {
			fmt.Fprintf(w, "prompts %d\ttool calls %d\t\t\t\t\n", o.Prompts, o.ToolCalls)
		}
		if o.OOOSec > 0 {
			fmt.Fprintf(w, "out of office %s\t", analytics.FormatSec(o.OOOSec))
			if o.WorkedOOOSec > 0 {
				fmt.Fprintf(w, "worked through %s (counted as work)", analytics.FormatSec(o.WorkedOOOSec))
			}
			fmt.Fprintln(w, "\t")
		}
		if len(rep.Categories) > 0 && (o.MeetSec > 0 || o.OOOSec > 0 || categoriesConfigured(rep)) {
			fmt.Fprintln(w, "\t\t\t\t\t")
			fmt.Fprintln(w, "timesheet category\twork\tmeetings\tout of office\ttotal\t")
			for _, c := range rep.Categories {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t\n", c.Category, analytics.FormatSec(c.WorkSec), analytics.FormatSec(c.MeetingSec), analytics.FormatSec(c.OOOSec), analytics.FormatSec(c.TotalSec))
			}
		}
		if o.OverlapSec > 0 {
			fmt.Fprintf(w, "%s of your work inside meetings is counted as the meeting\t\n", analytics.FormatSec(o.OverlapSec))
		}
		if rep.Overview.HistorySec > 0 {
			fmt.Fprintf(w, "\nincludes %s from history (--no-history leaves it out)\t\n", analytics.FormatSec(rep.Overview.HistorySec))
		}
		gap()
	}
	if show("sessions") {
		section("Sessions")
		list := rep.Sessions
		sort.SliceStable(list, func(i, j int) bool {
			return list[i].TypedSec+list[i].AgentSec > list[j].TypedSec+list[j].AgentSec
		})
		more := 0
		if !detail && len(list) > 15 {
			more = len(list) - 15
			list = list[:15]
		}
		if len(list) > 0 {
			fmt.Fprintln(w, "session\trepo\ttool\ttyping\twatching\tagent\t")
		}
		for _, s := range list {
			id := s.SessionID
			if len(id) > 8 {
				id = id[:8]
			}
			repo := s.Repo
			if repo == "" {
				repo = "(no repo)"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t\n", id, repo, s.Tool, analytics.FormatSec(s.TypedSec), analytics.FormatSec(s.ViewedSec), analytics.FormatSec(s.AgentSec))
		}
		if more > 0 {
			fmt.Fprintf(w, "... %d more (use --detail)\t\n", more)
		}
		gap()
	}
	if show("trends") {
		section("Trends")
		if len(rep.Time) > 0 {
			fmt.Fprintln(w, "day\ttyping\twatching\tagents\tmeetings\t")
		}
		for _, d := range rep.Time {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t\n", d.Day, analytics.FormatSec(d.TypedSec), analytics.FormatSec(d.ViewedSec), analytics.FormatSec(d.AgentSec), analytics.FormatSec(d.MeetSec))
		}
		printTrendBars(w, rep)
	}
	_ = w.Flush()
}

func csvLine(line string) ([]string, error) {
	return csv.NewReader(strings.NewReader(line)).Read()
}

// capRows trims a long list to its first 10 rows unless detail is set.
func capRows[T any](rows []T, detail bool, w io.Writer) []T {
	if detail || len(rows) <= 10 {
		return rows
	}
	fmt.Fprintf(w, "... %d more (use --detail)\t\n", len(rows)-10)
	return rows[:10]
}

// prState is the PR's GitHub state, with draft shown when it is open.
func prState(p analytics.PRStat) string {
	if p.State == "" {
		return "-"
	}
	s := strings.ToLower(p.State)
	if p.Draft && s == "open" {
		return "draft"
	}
	return s
}

// prChanges is "+adds -dels in N files", or "-" when GitHub has not said.
func prChanges(p analytics.PRStat) string {
	if p.Additions == 0 && p.Deletions == 0 && p.ChangedFiles == 0 {
		return "-"
	}
	return fmt.Sprintf("+%d -%d (%d files)", p.Additions, p.Deletions, p.ChangedFiles)
}

// printTrendBars shows when in the day and week the time was spent.
func printTrendBars(w io.Writer, rep analytics.Report) {
	var peak int
	for _, h := range rep.Hours {
		peak = max(peak, h.TypedSec+h.AgentSec)
	}
	for _, d := range rep.Weekdays {
		peak = max(peak, d.TypedSec+d.AgentSec)
	}
	if peak == 0 {
		return
	}
	bar := func(sec int) string { return strings.Repeat("#", (sec*20+peak-1)/peak) }
	fmt.Fprintln(w, "\t\t\t\t\t")
	fmt.Fprintln(w, "hour\ttyping\tagents\t\t\t")
	for _, h := range rep.Hours {
		if h.TypedSec+h.AgentSec+h.ViewedSec > 0 {
			fmt.Fprintf(w, "%02d:00\t%s\t%s\t%s\t\t\n", h.Hour, analytics.FormatSec(h.TypedSec), analytics.FormatSec(h.AgentSec), bar(h.TypedSec+h.AgentSec))
		}
	}
	fmt.Fprintln(w, "\t\t\t\t\t")
	fmt.Fprintln(w, "weekday\ttyping\tagents\t\t\t")
	for _, d := range rep.Weekdays {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t\t\n", d.Name[:3], analytics.FormatSec(d.TypedSec), analytics.FormatSec(d.AgentSec), bar(d.TypedSec+d.AgentSec))
	}
}

// analyticsImport reads history that predates guild now.
func analyticsImport() error {
	var res analytics.ImportResult
	if err := client.Do(http.MethodPost, "/v1/analytics/import", map[string]string{}, &res); err != nil {
		return err
	}
	fmt.Printf("%d files checked, %d read, %d minutes, %d commits\n", res.FilesScanned, res.FilesImported, res.Minutes, res.Commits)
	return nil
}

// categoriesConfigured reports whether any category differs from a repo name,
// which means timesheet_categories is set.
func categoriesConfigured(rep analytics.Report) bool {
	repos := map[string]bool{}
	for _, r := range rep.Repos {
		repos[r.Repo] = true
	}
	for _, c := range rep.Categories {
		if !repos[c.Category] && c.Category != analytics.OOOCategory && c.Category != analytics.NoCategory {
			return true
		}
	}
	return false
}
