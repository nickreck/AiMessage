package cli

import (
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/nickreck/aimessage/internal/analytics"
	"github.com/nickreck/aimessage/internal/client"
	"github.com/nickreck/aimessage/internal/usage"
)

const exploreUsage = `explore [DATASET] --by DIM[,DIM] --measure M[,M] [--where DIM=A,B | --where DIM!=A] [--sort [-]KEY] [--limit N]
                          [--day|--week|--month|--quarter|--year] [-p N] [--from DATE --to DATE] [--no-history] [--refresh] [--csv|--json]
       analytics schema [DATASET]   list datasets, dimensions and measures`

// exploreCmd slices analytics any way you ask: analytics explore activity --by model,day --measure cost.
func exploreCmd(args []string) error {
	q := url.Values{}
	asCSV, asJSON := false, false
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := func() (string, error) {
			if i+1 >= len(args) {
				return "", usageErr("analytics " + exploreUsage)
			}
			i++
			return args[i], nil
		}
		switch a {
		case "--day", "--week", "--month", "--quarter", "--year":
			q.Set("period", strings.TrimPrefix(a, "--"))
		case "--csv":
			asCSV = true
		case "--json":
			asJSON = true
		case "--no-history":
			q.Set("no_history", "1")
		case "--refresh":
			q.Set("refresh", "1")
		case "--by", "--measure", "--measures", "--sort", "--limit", "--from", "--to", "--facets":
			v, err := next()
			if err != nil {
				return err
			}
			key := strings.TrimPrefix(a, "--")
			if key == "measure" {
				key = "measures"
			}
			if key == "limit" {
				if n, perr := strconv.Atoi(v); perr != nil || n < 0 {
					return usageErr("analytics explore --limit N")
				}
			}
			q.Set(key, v)
		case "--where":
			v, err := next()
			if err != nil {
				return err
			}
			q.Add("where", v)
		case "-p", "--previous", "--page", "--back":
			v, err := next()
			if err != nil {
				return err
			}
			if n, perr := strconv.Atoi(v); perr != nil || n < 0 {
				return usageErr("analytics explore --previous N")
			}
			q.Set("page", v)
		default:
			if strings.HasPrefix(a, "-") || q.Get("dataset") != "" {
				return usageErr("analytics " + exploreUsage)
			}
			q.Set("dataset", a)
		}
	}
	if asCSV && asJSON {
		return usageErr("analytics explore: choose --csv or --json, not both")
	}
	var res analytics.Result
	if err := client.Do(http.MethodGet, "/v1/analytics/explore?"+q.Encode(), nil, &res); err != nil {
		return err
	}
	switch {
	case asJSON:
		return dumpJSON(res)
	case asCSV:
		return writeExploreCSV(os.Stdout, res)
	}
	printExplore(os.Stdout, res)
	return nil
}

// formatMeasure renders a number the way its unit reads.
func formatMeasure(unit string, v float64) string {
	switch unit {
	case "sec":
		return analytics.FormatSec(int(v + 0.5))
	case "usd":
		if v != 0 && v < 0.01 {
			return fmt.Sprintf("$%.4f", v)
		}
		return usage.USD(v, 2)
	case "pct":
		return fmt.Sprintf("%.1f%%", v)
	case "tokens", "count", "chars", "lines":
		return commas(int64(v + 0.5))
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func commas(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		s = "-" + s
	}
	return s
}

func printExplore(out io.Writer, res analytics.Result) {
	fmt.Fprintf(out, "%s: %s - %s\n\n", res.Dataset, res.From.Format("Mon Jan 2"), res.To.AddDate(0, 0, -1).Format("Mon Jan 2"))
	w := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	head := append([]string{}, res.By...)
	for _, m := range res.Measures {
		head = append(head, m.Label)
	}
	fmt.Fprintln(w, strings.Join(head, "\t"))
	for _, g := range res.Groups {
		var cells []string
		for _, b := range res.By {
			cells = append(cells, g.Keys[b])
		}
		for _, m := range res.Measures {
			cells = append(cells, formatMeasure(m.Unit, g.Values[m.Key]))
		}
		fmt.Fprintln(w, strings.Join(cells, "\t"))
	}
	if len(res.By) > 0 {
		cells := make([]string, len(res.By))
		cells[0] = "Total"
		for _, m := range res.Measures {
			cells = append(cells, formatMeasure(m.Unit, res.Totals[m.Key]))
		}
		fmt.Fprintln(w, strings.Join(cells, "\t"))
	}
	_ = w.Flush()
	if res.Total > len(res.Groups) {
		fmt.Fprintf(out, "\n%d of %d groups shown; raise --limit to see more\n", len(res.Groups), res.Total)
	}
	for _, n := range res.Notes {
		fmt.Fprintf(out, "\n%s\n", n)
	}
}

func writeExploreCSV(out io.Writer, res analytics.Result) error {
	w := csv.NewWriter(out)
	head := append([]string{}, res.By...)
	for _, m := range res.Measures {
		head = append(head, m.Key)
	}
	_ = w.Write(head)
	for _, g := range res.Groups {
		var row []string
		for _, b := range res.By {
			row = append(row, g.Keys[b])
		}
		for _, m := range res.Measures {
			row = append(row, strconv.FormatFloat(g.Values[m.Key], 'f', -1, 64))
		}
		_ = w.Write(row)
	}
	w.Flush()
	return w.Error()
}

// schemaCmd lists what explore accepts.
func schemaCmd(args []string) error {
	var s analytics.Schema
	if err := client.Do(http.MethodGet, "/v1/analytics/schema", nil, &s); err != nil {
		return err
	}
	want := ""
	if len(args) > 0 {
		want = args[0]
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	for _, d := range s.Datasets {
		if want != "" && d.Key != want {
			continue
		}
		fmt.Fprintf(w, "%s\t%s\n", d.Key, d.About)
		fmt.Fprintln(w, "  group by")
		for _, x := range d.Dims {
			fmt.Fprintf(w, "    %s\t%s\n", x.Key, x.Label)
		}
		fmt.Fprintln(w, "  measures")
		for _, m := range d.Measures {
			fmt.Fprintf(w, "    %s\t%s (%s)\n", m.Key, m.Label, m.Unit)
		}
		fmt.Fprintln(w)
	}
	return w.Flush()
}
