package cli

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/client"
	"github.com/nickreck/guild/internal/daemon"
	"github.com/nickreck/guild/internal/eval/kit"
	"github.com/nickreck/guild/internal/eval/predict"
	"github.com/nickreck/guild/internal/eval/record"
)

const forecastsUsage = "analytics forecasts [--day|--week|--month|--quarter|--year] [-p|--previous N] [--run ID] [--csv|--json]"

// forecastsCmd prints how accurate Guild's cost and finish forecasts were.
func forecastsCmd(args []string) error {
	run, args, err := takeFlagValue(args, "--run", forecastsUsage)
	if err != nil {
		return err
	}
	q, asCSV, asJSON, err := reportFlags(args, forecastsUsage)
	if err != nil {
		return err
	}
	if run != "" {
		q.Set("run", run)
	}
	if asCSV {
		q.Set("format", "csv")
		var raw client.Raw
		if err := client.Do(http.MethodGet, "/v1/analytics/forecasts?"+q.Encode(), nil, &raw); err != nil {
			return err
		}
		_, err := os.Stdout.Write(raw)
		return err
	}
	var rep kit.ForecastReport
	if err := client.Do(http.MethodGet, "/v1/analytics/forecasts?"+q.Encode(), nil, &rep); err != nil {
		return err
	}
	if asJSON {
		return dumpJSON(rep)
	}
	printForecasts(os.Stdout, rep)
	return nil
}

// takeFlagValue removes `flag VALUE` from args and returns the value ("" when the flag is not
// there). A flag with no value is a usage error.
func takeFlagValue(args []string, flag, usage string) (string, []string, error) {
	var rest []string
	value := ""
	for i := 0; i < len(args); i++ {
		if args[i] != flag {
			rest = append(rest, args[i])
			continue
		}
		if i+1 >= len(args) {
			return "", nil, usageErr(usage)
		}
		i++
		value = args[i]
	}
	return value, rest, nil
}

// printForecasts prints the forecast report as plain sentences with sample sizes.
func printForecasts(out io.Writer, r kit.ForecastReport) {
	what := "recorded forecasts"
	if r.Provenance == record.ProvenanceReconstructed {
		what = "forecasts reconstructed by a backtest"
	}
	fmt.Fprintf(out, "Forecast accuracy, %s to %s (%s), %s\n\n", r.From, r.To, r.Period, what)
	for _, t := range r.Targets {
		switch t.Target {
		case record.TargetRequestCost:
			fmt.Fprintln(out, costSentence("Cost", "requests", t, predict.RecordedRequestCost))
		case record.TargetPieceCost:
			fmt.Fprintln(out, costSentence("Cost of tasks", "tasks", t, predict.RecordedPieceCost))
		case record.TargetRemainingSec:
			printFinish(out, t)
		}
	}
	if g := r.CostGap; g != nil && g.Requests > 0 {
		fmt.Fprintf(out, "\nEstimate against actual, per request (%s): estimated %s, spent %s (building %s, redoing work %s, planning %s, checking %s).",
			countOf(g.Requests, "request"), usd(g.EstimateUSD), usd(g.ActualUSD), usd(g.BuildingUSD), usd(g.ReworkUSD), usd(g.PlanningUSD), usd(g.CheckingUSD))
		if g.AfterDeliveryUSD > 0 {
			fmt.Fprintf(out, " A further %s was spent after delivery and is not counted.", usd(g.AfterDeliveryUSD))
		}
		fmt.Fprintln(out)
	}
	c := r.Counts
	fmt.Fprintf(out, "\nRequests: %d finished, %d in progress, %d cancelled (left out).\n", c.Delivered, c.OpenPending, c.CancelledExcluded)
	for _, n := range r.Notes {
		fmt.Fprintln(out, "Note: "+n)
	}
}

func countOf(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// variantOf is a predictor's report in a target's report, nil when it has none.
func variantOf(t kit.TargetReport, p predict.Info) *kit.VariantReport {
	for i := range t.Report.Variants {
		if t.Report.Variants[i].Variant == p.Variant() {
			return &t.Report.Variants[i]
		}
	}
	return nil
}

// hits is how many requests a 0-or-1 score (an interval or quantile hit) was 1 for, and of how many
// it was known.
func hits(g kit.ScoreGroup, score string) (hit, of int, ok bool) {
	s, found := g.Scores[score]
	if !found || s.Mean == nil || s.NUnits == 0 {
		return 0, 0, false
	}
	return int(math.Round(*s.Mean * float64(s.NUnits))), s.NUnits, true
}

const fewRequests = " Too few requests to be sure."

// costSentence says how the cost came out against the estimate: the actual as a multiple of the
// estimate (the report's typical ratio is estimate over actual) and how many landed in the range.
func costSentence(label, noun string, t kit.TargetReport, p predict.Info) string {
	v := variantOf(t, p)
	// A ratio of zero or less cannot be turned around into a multiple of the estimate.
	if v == nil || v.Overall.Forecast == nil || v.Overall.Forecast.TypicalRatio == nil || !(*v.Overall.Forecast.TypicalRatio > 0) {
		return label + ": no " + noun + " with a known cost and an estimate yet."
	}
	g := v.Overall
	s := fmt.Sprintf("%s: %s came in at %.1fx the estimate (%s).", label, noun, 1/(*g.Forecast.TypicalRatio), countOf(g.Forecast.NUnitsRatio, "request"))
	if hit, of, ok := hits(g, "interval_hit"); ok {
		s += fmt.Sprintf(" %d of %d landed inside the range.", hit, of)
	}
	if g.LowSample {
		s += fewRequests
	}
	return s
}

// printFinish says how the finish forecasts held up, by stage, and how the one being tried out
// compares.
func printFinish(out io.Writer, t kit.TargetReport) {
	v := variantOf(t, predict.ExpectedFinish)
	if v == nil || v.Overall.Forecast == nil || v.Overall.Forecast.MAE == nil {
		fmt.Fprintln(out, "Finish date: no finished requests with a forecast yet.")
		return
	}
	g, f := v.Overall, v.Overall.Forecast
	line := "Finish date:"
	hit50, of50, ok50 := hits(g, "q50_hit")
	hit85, of85, ok85 := hits(g, "q85_hit")
	if ok50 && ok85 {
		line += fmt.Sprintf(" the likely finish date held for %d of %d requests; the latest date held for %d of %d.", hit50, of50, hit85, of85)
	}
	side := "neither earlier nor later"
	if f.Bias != nil && *f.Bias > 0 {
		side = "later"
	} else if f.Bias != nil && *f.Bias < 0 {
		side = "earlier"
	}
	line += fmt.Sprintf(" On average a forecast was %s off, usually %s than the real finish (%s).", days(*f.MAE), side, countOf(f.NUnits, "request"))
	if g.LowSample {
		line += fewRequests
	}
	fmt.Fprintln(out, line)
	if stages := v.By["horizon"]; len(stages) > 0 {
		fmt.Fprintln(out, "  By stage when the forecast was made:")
		for _, s := range stages {
			if s.Forecast == nil || s.Forecast.MAE == nil {
				fmt.Fprintf(out, "    %-20s no finished requests yet\n", strings.ReplaceAll(s.Key, "_", " "))
				continue
			}
			fmt.Fprintf(out, "    %-20s off by %s on average (%s)\n", strings.ReplaceAll(s.Key, "_", " "), days(*s.Forecast.MAE), countOf(s.Forecast.NUnits, "request"))
		}
	}
	for _, c := range t.Report.Comparisons {
		if c.Metric != "abs_error" || c.B != predict.RemainingByMilestone.Variant() {
			continue
		}
		fmt.Fprintf(out, "  The new stage-aware forecast, being tried out, was closer to the real finish than the current one for %d of %s (further for %d, the same for %d).",
			c.WinsB, countOf(c.NUnits, "request"), c.LossesB, c.Ties)
		if c.LowSample {
			fmt.Fprint(out, fewRequests)
		}
		fmt.Fprintln(out)
	}
}

const backtestUsage = "analytics backtest [--from DATE --to DATE] [--predictor NAME ...] [--json] | --list [--json] | --run ID [--json]"

// backtestCmd replays history with the predictors and saves the forecasts as reconstructed, lists
// the saved backtests, or shows one.
func backtestCmd(args []string) error {
	var req daemon.BacktestRequest
	var list, asJSON bool
	var run string
	for i := 0; i < len(args); i++ {
		next := func() (string, error) {
			if i+1 >= len(args) {
				return "", usageErr(backtestUsage)
			}
			i++
			return args[i], nil
		}
		var err error
		switch args[i] {
		case "--from":
			req.From, err = next()
		case "--to":
			req.To, err = next()
		case "--predictor":
			var name string
			if name, err = next(); err == nil {
				req.Predictors = append(req.Predictors, name)
			}
		case "--run":
			run, err = next()
		case "--list":
			list = true
		case "--json":
			asJSON = true
		default:
			return usageErr(backtestUsage)
		}
		if err != nil {
			return err
		}
	}
	replaying := req.From != "" || req.To != "" || len(req.Predictors) > 0
	if list && (run != "" || replaying) || run != "" && replaying {
		return usageErr(backtestUsage)
	}
	switch {
	case list:
		var runs daemon.BacktestList
		if err := client.Do(http.MethodGet, "/v1/eval/backtests", nil, &runs); err != nil {
			return err
		}
		if asJSON {
			return dumpJSON(runs)
		}
		printBacktests(os.Stdout, runs.Runs)
	case run != "":
		var b daemon.BacktestRun
		if err := client.Do(http.MethodGet, "/v1/eval/backtests/"+url.PathEscape(run), nil, &b); err != nil {
			return err
		}
		if asJSON {
			return dumpJSON(b)
		}
		printBacktest(os.Stdout, b)
	default:
		var b daemon.BacktestRun
		if err := client.Do(http.MethodPost, "/v1/eval/backtests", req, &b); err != nil {
			return err
		}
		if asJSON {
			return dumpJSON(b)
		}
		printBacktest(os.Stdout, b)
	}
	return nil
}

func printBacktests(out io.Writer, runs []daemon.BacktestRun) {
	if len(runs) == 0 {
		fmt.Fprintln(out, "No backtests yet. Run one with guild analytics backtest.")
		return
	}
	for _, b := range runs {
		fmt.Fprintf(out, "%s  %s  %s, %s, %s\n", b.ID, b.CreatedAt.Local().Format(time.DateOnly), countOf(b.Requests, "request"), countOf(b.Forecasts, "forecast"), strings.Join(b.Predictors, ", "))
	}
}

func printBacktest(out io.Writer, b daemon.BacktestRun) {
	fmt.Fprintf(out, "Backtest %s: replayed %s created %s, using only what was known at each moment, and made %s (%s).\n",
		b.ID, countOf(b.Requests, "request"), span(b.From, b.To), countOf(b.Forecasts, "forecast"), strings.Join(b.Predictors, ", "))
	if b.Inserted != nil {
		fmt.Fprintf(out, "%s written. Repeating it over the same history writes none.\n", countOf(*b.Inserted, "forecast"))
	}
	if b.NoLedger > 0 {
		fmt.Fprintf(out, "%s skipped because they have no ledger.\n", countOf(b.NoLedger, "request"))
	}
	fmt.Fprintf(out, "These forecasts are reconstructed, not what Guild said at the time. How close they came: guild analytics forecasts --run %s\n", b.ID)
}

// span says in words which days a backtest's window covers (from and to are RFC 3339; to is exclusive).
func span(from, to string) string {
	f, ferr := time.Parse(time.RFC3339Nano, from)
	t, terr := time.Parse(time.RFC3339Nano, to)
	if ferr != nil || terr != nil {
		return "from " + from + " until " + to
	}
	if f.Year() <= 1970 {
		return "before " + t.Local().Format(time.DateOnly)
	}
	return "from " + f.Local().Format(time.DateOnly) + " until " + t.Local().Format(time.DateOnly)
}
