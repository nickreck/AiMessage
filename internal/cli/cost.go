package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/nickreck/agentctl/internal/client"
	"github.com/nickreck/agentctl/internal/sessions"
	"github.com/nickreck/agentctl/internal/usage"
)

// costCmd is `agentctl cost [--session ID] [--json]`: the last request and the
// session total. Without --session it uses the session that last had usage.
func costCmd(args []string) error {
	id, asJSON, err := parseCostArgs(args)
	if err != nil {
		return err
	}
	q := ""
	if id != "" {
		row, err := findSession(id)
		if err != nil {
			return err
		}
		q = "?session=" + url.QueryEscape(row.ID)
	}
	var sc usage.SessionCost
	if err := client.Do(http.MethodGet, "/v1/cost"+q, nil, &sc); err != nil {
		return err
	}
	return renderCost(os.Stdout, sc, asJSON)
}

func parseCostArgs(args []string) (session string, asJSON bool, err error) {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--json":
			asJSON = true
		case a == "--session" || a == "-s":
			if i+1 >= len(args) {
				return "", false, usageErr("cost [--session ID] [--json]")
			}
			i++
			session = args[i]
		case strings.HasPrefix(a, "--session="):
			session = strings.TrimPrefix(a, "--session=")
		default:
			return "", false, usageErr("cost [--session ID] [--json]")
		}
	}
	return session, asJSON, nil
}

// sessionCmd is `agentctl session ID [--json]`: one session's tool, model,
// time, events, tokens by kind and cost. ID may be a prefix.
func sessionCmd(args []string) error {
	var ref string
	asJSON := false
	for _, a := range args {
		switch {
		case a == "--json":
			asJSON = true
		case ref == "" && !strings.HasPrefix(a, "-"):
			ref = a
		default:
			return usageErr("session ID [--json]")
		}
	}
	if ref == "" {
		return usageErr("session ID [--json]")
	}
	row, err := findSession(ref)
	if err != nil {
		return err
	}
	var sc usage.SessionCost
	if err := client.Do(http.MethodGet, "/v1/cost?session="+url.QueryEscape(row.ID), nil, &sc); err != nil {
		return err
	}
	return renderSession(os.Stdout, row, sc, asJSON)
}

func renderCost(w io.Writer, sc usage.SessionCost, asJSON bool) error {
	if asJSON {
		return encodeJSON(w, sc)
	}
	if sc.Events == 0 {
		fmt.Fprintln(w, "no usage recorded yet")
		return nil
	}
	fmt.Fprintf(w, "session  %s  (%s)\n", sc.SessionID, orDash(sc.Tool))
	if r := sc.LastRequest; r != nil {
		fmt.Fprintf(w, "last request  %s  %s\n", r.At.Local().Format("15:04:05"), orDash(r.Model))
		fmt.Fprintf(w, "  %s\n", tokenLine(r.Tokens))
		fmt.Fprintf(w, "  cost  %s\n", r.Cost)
		if r.PricingNote != "" {
			fmt.Fprintf(w, "  (%s)\n", r.PricingNote)
		}
	}
	fmt.Fprintf(w, "session total  %s\n", totalCost(sc))
	fmt.Fprintf(w, "  %s\n", tokenLine(sc.Tokens))
	if len(sc.UnpricedModels) > 0 {
		fmt.Fprintf(w, "no price for: %s (tokens counted, cost left out)\n", strings.Join(sc.UnpricedModels, ", "))
	}
	fmt.Fprintln(w, sc.Note)
	return nil
}

func renderSession(w io.Writer, row sessions.Row, sc usage.SessionCost, asJSON bool) error {
	if asJSON {
		return encodeJSON(w, map[string]any{
			"id": row.ID, "name": row.Name, "tool": row.Tool, "model": row.Model,
			"started_at": row.StartedAt, "status": row.Status, "usage": sc,
		})
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	fmt.Fprintf(tw, "session\t%s\n", row.ID)
	fmt.Fprintf(tw, "name\t%s\n", orDash(row.Name))
	fmt.Fprintf(tw, "tool\t%s\n", orDash(row.Tool))
	models := strings.Join(sc.Models, ", ")
	if models == "" {
		models = row.Model
	}
	fmt.Fprintf(tw, "model\t%s\n", orDash(models))
	fmt.Fprintf(tw, "started\t%s\n", row.StartedAt.Local().Format(time.RFC822))
	if !sc.Last.IsZero() {
		fmt.Fprintf(tw, "last usage\t%s\n", sc.Last.Local().Format(time.RFC822))
	}
	fmt.Fprintf(tw, "events\t%d\n", sc.Events)
	t := sc.Tokens
	fmt.Fprintf(tw, "input tokens\t%s\n", commas(t.Input))
	fmt.Fprintf(tw, "output tokens\t%s\n", commas(t.Output))
	fmt.Fprintf(tw, "cache read tokens\t%s\n", commas(t.CacheRead))
	fmt.Fprintf(tw, "cache write 5m tokens\t%s\n", commas(t.CacheWrite5m))
	fmt.Fprintf(tw, "cache write 1h tokens\t%s\n", commas(t.CacheWrite1h))
	if t.CacheUnsplit > 0 {
		fmt.Fprintf(tw, "cached tokens (kind unknown)\t%s\n", commas(t.CacheUnsplit))
	}
	fmt.Fprintf(tw, "total tokens\t%s\n", commas(t.Total))
	fmt.Fprintf(tw, "cost\t%s\n", totalCost(sc))
	if len(sc.UnpricedModels) > 0 {
		fmt.Fprintf(tw, "no price for\t%s\n", strings.Join(sc.UnpricedModels, ", "))
	}
	return tw.Flush()
}

// totalCost is the cost as shown: "unavailable" when nothing is priced, never
// $0.00, and a "+" with the reason when models were left out.
func totalCost(sc usage.SessionCost) string {
	if sc.LowerBound {
		return sc.Cost + "+  (lower bound)"
	}
	return sc.Cost
}

func tokenLine(k usage.Kinds) string {
	s := fmt.Sprintf("in %s  out %s  cache read %s  cache write 5m %s / 1h %s", commas(k.Input), commas(k.Output), commas(k.CacheRead), commas(k.CacheWrite5m), commas(k.CacheWrite1h))
	if k.CacheUnsplit > 0 {
		s += fmt.Sprintf("  cached (kind unknown) %s", commas(k.CacheUnsplit))
	}
	return s
}

func commas(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		return "-" + s
	}
	return s
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func encodeJSON(w io.Writer, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(raw))
	return err
}

// renderUsage prints the monthly budget table, or JSON.
func renderUsage(w io.Writer, rep usage.MonthReport, asJSON bool) error {
	if asJSON {
		return encodeJSON(w, rep)
	}
	fmt.Fprintf(w, "%s\n\n", rep.From.Format("January 2006"))
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "tool\tspend\tbudget\ttokens\ttoken budget\t")
	for _, tm := range append(append([]usage.ToolMonth{}, rep.Tools...), rep.Total) {
		budget, tokBudget := "-", "-"
		if tm.SpendBudget != nil {
			budget = fmt.Sprintf("$%.0f", *tm.SpendBudget)
		}
		if tm.TokenBudget != nil {
			tokBudget = humanTokens(*tm.TokenBudget)
		}
		spend := tm.Spend
		if tm.LowerBound {
			spend += "+"
		}
		flag := ""
		switch tm.Level {
		case "warn":
			flag = "  near limit"
		case "over":
			flag = "  over"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", tm.Tool, spend, budget, humanTokens(tm.TotalTokens), tokBudget, flag)
	}
	_ = tw.Flush()
	var unpriced []string
	seen := map[string]bool{}
	for _, tm := range rep.Tools {
		for _, m := range tm.UnpricedModels {
			if !seen[m] {
				seen[m] = true
				unpriced = append(unpriced, m)
			}
		}
	}
	if len(unpriced) > 0 {
		fmt.Fprintf(w, "\nno price for: %s (tokens counted; spend is a lower bound)\n", strings.Join(unpriced, ", "))
	}
	fmt.Fprintln(w, "\n"+rep.Note)
	return nil
}
