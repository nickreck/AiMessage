// Package usage reads Claude and Grok usage and compares it with the
// monthly spend budget and the monthly token budget.
// Costs that are not reported stay unset. They are never stored as zero.
// A price-table cost is marked estimated.
package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/store"
)

// Class values stored on usage events.
const (
	ClassEstimated   = "estimated"
	ClassUnavailable = "unavailable"
)

// Rate is the price of one model, in dollars per million tokens.
type Rate struct {
	Tool                  string  `json:"tool"`
	Model                 string  `json:"model"`
	InputPerMillion       float64 `json:"input_per_million"`
	OutputPerMillion      float64 `json:"output_per_million"`
	CachedInputPerMillion float64 `json:"cached_input_per_million"`
}

// Table is an optional price list. Version is stored on every estimate.
type Table struct {
	Version string `json:"version"`
	Models  []Rate `json:"models"`
}

// LoadTable reads a pricing file. A missing file is an empty table.
func LoadTable(path string) (Table, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Table{}, nil
		}
		return Table{}, err
	}
	var t Table
	if err := json.Unmarshal(b, &t); err != nil {
		return Table{}, err
	}
	return t, nil
}

// Price returns estimated micros, the table version, and whether a rate matched.
func (t Table) Price(tool, model string, in, out, cached int64) (micros int64, version string, ok bool) {
	for _, r := range t.Models {
		if r.Tool == tool && (r.Model == model || r.Model == "*") {
			dollars := float64(in)/1e6*r.InputPerMillion + float64(out)/1e6*r.OutputPerMillion + float64(cached)/1e6*r.CachedInputPerMillion
			return int64(dollars * 1_000_000), t.Version, true
		}
	}
	return 0, t.Version, false
}

// ToolMonth is one tool's calendar-month totals against its budgets.
type ToolMonth struct {
	Tool         string `json:"tool"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	CachedTokens int64  `json:"cached_tokens"`
	// CacheReadTokens and CacheWriteTokens split CachedTokens where the
	// source reported the kinds (Claude and Cursor do).
	CacheReadTokens  int64  `json:"cache_read_tokens"`
	CacheWriteTokens int64  `json:"cache_write_tokens"`
	TotalTokens      int64  `json:"total_tokens"`
	SpendMicros      *int64 `json:"spend_micros,omitempty"`
	Spend            string `json:"spend"`
	// UnpricedModels are models whose tokens are counted but have no price.
	// Spend then leaves them out and is a lower bound (LowerBound).
	UnpricedModels []string `json:"unpriced_models,omitempty"`
	LowerBound     bool     `json:"lower_bound,omitempty"`
	SpendBudget    *float64 `json:"spend_budget,omitempty"`
	TokenBudget    *int64   `json:"token_budget,omitempty"`
	SpendRatio     *float64 `json:"spend_ratio,omitempty"`
	TokenRatio     *float64 `json:"token_ratio,omitempty"`
	Level          string   `json:"level"`
	// Windows are the periods this tool's limit is counted over: a rolling
	// 5-hour and weekly window for Claude, the calendar month for the others.
	Windows []Window `json:"windows"`

	unpriced map[string]bool
}

func hasTokens(e store.Usage) bool {
	for _, n := range []*int64{e.InputTokens, e.OutputTokens, e.CachedTokens} {
		if n != nil && *n > 0 {
			return true
		}
	}
	return false
}

// Window is usage inside one limit period, with that period's budgets.
type Window struct {
	ID          string     `json:"id"`
	Label       string     `json:"label"`
	SpendMicros *int64     `json:"spend_micros,omitempty"`
	Spend       string     `json:"spend"`
	TotalTokens int64      `json:"total_tokens"`
	SpendBudget *float64   `json:"spend_budget,omitempty"`
	TokenBudget *int64     `json:"token_budget,omitempty"`
	SpendRatio  *float64   `json:"spend_ratio,omitempty"`
	TokenRatio  *float64   `json:"token_ratio,omitempty"`
	ResetsAt    *time.Time `json:"resets_at,omitempty"`
	// UsedPercent is the share of the provider's own limit used (0-100), as
	// the provider itself reports it. It is set only when a report is known.
	UsedPercent *float64 `json:"used_percent,omitempty"`
}

// MonthReport is the budget bar and the usage screen.
type MonthReport struct {
	From  time.Time   `json:"from"`
	To    time.Time   `json:"to"`
	Tools []ToolMonth `json:"tools"`
	Total ToolMonth   `json:"total"`
	Note  string      `json:"note"`
	// Mode is how the budget bar measures usage: "cost" or "tokens".
	Mode string `json:"mode"`
}

// Summarize folds usage events into the current month and applies budgets.
// Keys in the budget maps are tool names. The key "all" caps the combined total.
func Summarize(events []store.Usage, cfg config.Config, now time.Time) MonthReport {
	from := monthStart(now)
	to := from.AddDate(0, 1, 0)
	by := map[string]*ToolMonth{}
	for _, e := range events {
		if e.At.Before(from) || !e.At.Before(to) {
			continue
		}
		tm := by[e.Tool]
		if tm == nil {
			tm = &ToolMonth{Tool: e.Tool, Spend: "unavailable"}
			by[e.Tool] = tm
		}
		if e.InputTokens != nil {
			tm.InputTokens += *e.InputTokens
		}
		if e.OutputTokens != nil {
			tm.OutputTokens += *e.OutputTokens
		}
		if e.CachedTokens != nil {
			tm.CachedTokens += *e.CachedTokens
		}
		if e.CacheReadTokens != nil {
			tm.CacheReadTokens += *e.CacheReadTokens
		}
		if e.Cache5mTokens != nil {
			tm.CacheWriteTokens += *e.Cache5mTokens
		}
		if e.Cache1hTokens != nil {
			tm.CacheWriteTokens += *e.Cache1hTokens
		}
		if e.CostMicros == nil && hasTokens(e) {
			if tm.unpriced == nil {
				tm.unpriced = map[string]bool{}
			}
			name := e.Model
			if name == "" {
				name = "unknown"
			}
			tm.unpriced[name] = true
		}
		if e.CostMicros != nil {
			if tm.SpendMicros == nil {
				z := int64(0)
				tm.SpendMicros = &z
			}
			*tm.SpendMicros += *e.CostMicros
		}
	}
	rep := MonthReport{From: from, To: to, Mode: cfg.UsageMode, Note: "Spend is an estimate at list price from real token usage. A model with no price is counted in tokens only, and a total that leaves one out is a lower bound (+). Unpriced usage stays unavailable."}
	var names []string
	for name := range by {
		names = append(names, name)
	}
	if len(names) == 0 {
		for _, tool := range []string{"claude", "grok"} {
			if cfg.ToolEnabled(tool) || cfg.MonthlyBudget[tool] > 0 || cfg.MonthlyTokenBudget[tool] > 0 {
				names = append(names, tool)
				by[tool] = &ToolMonth{Tool: tool, Spend: "unavailable"}
			}
		}
	}
	sortStrings(names)
	for _, name := range names {
		tm := finish(*by[name], cfg)
		tm.Windows = windows(name, tm, events, cfg, now, to)
		rep.Tools = append(rep.Tools, tm)
		rep.Total.InputTokens += tm.InputTokens
		rep.Total.OutputTokens += tm.OutputTokens
		rep.Total.CachedTokens += tm.CachedTokens
		rep.Total.CacheReadTokens += tm.CacheReadTokens
		rep.Total.CacheWriteTokens += tm.CacheWriteTokens
		for _, m := range tm.UnpricedModels {
			if rep.Total.unpriced == nil {
				rep.Total.unpriced = map[string]bool{}
			}
			rep.Total.unpriced[m] = true
		}
		if tm.SpendMicros != nil {
			if rep.Total.SpendMicros == nil {
				z := int64(0)
				rep.Total.SpendMicros = &z
			}
			*rep.Total.SpendMicros += *tm.SpendMicros
		}
	}
	if rep.Tools == nil {
		rep.Tools = []ToolMonth{}
	}
	rep.Total.Tool = "all"
	rep.Total = finish(rep.Total, cfg)
	rep.Total.Windows = windows("all", rep.Total, nil, cfg, now, to)
	if rep.Mode != "tokens" {
		rep.Mode = "cost"
	}
	return rep
}

// SummarizeFrom is the oldest instant Summarize reads at now: the start of the month, or the
// start of the longest rolling window when that is earlier.
func SummarizeFrom(now time.Time) time.Time {
	from := monthStart(now)
	for _, def := range claudeWindows {
		if w := now.Add(-def.span); w.Before(from) {
			from = w
		}
	}
	return from
}

func monthStart(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
}

// Rolling windows Claude's limits are counted over.
var claudeWindows = []struct {
	id, label string
	span      time.Duration
}{
	{"5h", "5 hour", 5 * time.Hour},
	{"week", "Weekly", 7 * 24 * time.Hour},
}

// windows builds a tool's limit windows. Claude's token limits count over a
// rolling 5 hours and a rolling week, so those show in tokens mode. Money is
// billed monthly for every tool, so in cost mode (and for other tools) the
// month totals are the one window.
func windows(tool string, month ToolMonth, events []store.Usage, cfg config.Config, now, monthEnd time.Time) []Window {
	if tool != "claude" || cfg.UsageMode != "tokens" {
		return []Window{{
			ID: "month", Label: "Monthly",
			SpendMicros: month.SpendMicros, Spend: month.Spend, TotalTokens: month.TotalTokens,
			SpendBudget: month.SpendBudget, TokenBudget: month.TokenBudget,
			SpendRatio: month.SpendRatio, TokenRatio: month.TokenRatio,
			ResetsAt: &monthEnd,
		}}
	}
	var out []Window
	for _, def := range claudeWindows {
		w := Window{ID: def.id, Label: def.label, Spend: "unavailable"}
		var first time.Time
		for _, e := range events {
			if e.Tool != tool || e.At.After(now) || !e.At.After(now.Add(-def.span)) {
				continue
			}
			if first.IsZero() || e.At.Before(first) {
				first = e.At
			}
			for _, n := range []*int64{e.InputTokens, e.OutputTokens, e.CachedTokens} {
				if n != nil {
					w.TotalTokens += *n
				}
			}
			if e.CostMicros != nil {
				if w.SpendMicros == nil {
					z := int64(0)
					w.SpendMicros = &z
				}
				*w.SpendMicros += *e.CostMicros
			}
		}
		if w.SpendMicros != nil {
			w.Spend = Dollars(*w.SpendMicros)
		}
		if !first.IsZero() {
			r := first.Add(def.span)
			w.ResetsAt = &r
		}
		key := tool + "_" + def.id
		if dollars := cfg.WindowBudget[key]; dollars > 0 {
			w.SpendBudget = &dollars
			if w.SpendMicros != nil {
				ratio := float64(*w.SpendMicros) / 1_000_000 / dollars
				w.SpendRatio = &ratio
			}
		}
		if tokens := cfg.WindowTokenBudget[key]; tokens > 0 {
			w.TokenBudget = &tokens
			ratio := float64(w.TotalTokens) / float64(tokens)
			w.TokenRatio = &ratio
		}
		out = append(out, w)
	}
	return out
}

func finish(tm ToolMonth, cfg config.Config) ToolMonth {
	tm.TotalTokens = tm.InputTokens + tm.OutputTokens + tm.CachedTokens
	for m := range tm.unpriced {
		tm.UnpricedModels = append(tm.UnpricedModels, m)
	}
	sortStrings(tm.UnpricedModels)
	tm.LowerBound = tm.SpendMicros != nil && len(tm.UnpricedModels) > 0
	if tm.SpendMicros != nil {
		tm.Spend = Dollars(*tm.SpendMicros)
	} else if tm.Spend == "" {
		tm.Spend = "unavailable"
	}
	key := tm.Tool
	if dollars, ok := cfg.MonthlyBudget[key]; ok && dollars > 0 {
		tm.SpendBudget = &dollars
		if tm.SpendMicros != nil {
			ratio := (float64(*tm.SpendMicros) / 1_000_000) / dollars
			tm.SpendRatio = &ratio
		}
	}
	if tokens, ok := cfg.MonthlyTokenBudget[key]; ok && tokens > 0 {
		tm.TokenBudget = &tokens
		ratio := float64(tm.TotalTokens) / float64(tokens)
		tm.TokenRatio = &ratio
	}
	tm.Level = level(tm.SpendRatio, tm.TokenRatio)
	return tm
}

func level(spend, tokens *float64) string {
	worst := 0.0
	if spend != nil && *spend > worst {
		worst = *spend
	}
	if tokens != nil && *tokens > worst {
		worst = *tokens
	}
	switch {
	case worst >= 1:
		return "over"
	case worst >= 0.8:
		return "warn"
	default:
		return "ok"
	}
}

// Check is the preflight budget warning, or empty when under 80%.
func Check(rep MonthReport) string {
	var parts []string
	for _, tm := range append(rep.Tools, rep.Total) {
		if tm.Level == "ok" {
			continue
		}
		if tm.SpendRatio != nil && *tm.SpendRatio >= 0.8 && tm.SpendBudget != nil {
			parts = append(parts, fmt.Sprintf("%s spend is %.0f%% of the $%.0f monthly budget", tm.Tool, *tm.SpendRatio*100, *tm.SpendBudget))
		}
		if tm.TokenRatio != nil && *tm.TokenRatio >= 0.8 && tm.TokenBudget != nil {
			parts = append(parts, fmt.Sprintf("%s tokens are %.0f%% of the %d monthly token budget", tm.Tool, *tm.TokenRatio*100, *tm.TokenBudget))
		}
	}
	return strings.Join(parts, "; ")
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		j := i
		for j > 0 && s[j] < s[j-1] {
			s[j], s[j-1] = s[j-1], s[j]
			j--
		}
	}
}

var (
	numField = regexp.MustCompile(`(?i)(input|output|cached|cache|cost|usd)[^0-9$\-]{0,20}([0-9][0-9,]*(?:\.[0-9]+)?)`)
)

// ParseGrokUsage reads `grok usage` text. Totals are cumulative: the dedupe key
// includes the totals so a poll replaces the snapshot instead of adding to it.
// The caller passes the previous cumulative key's replacement by using a stable
// key of tool+session+source and storing the latest snapshot only.
func ParseGrokUsage(sessionID, text string, prices Table) (store.Usage, bool) {
	text = strings.TrimSpace(text)
	if text == "" || strings.Contains(strings.ToLower(text), "not found") {
		return store.Usage{}, false
	}
	var body struct {
		InputTokens  *int64   `json:"inputTokens"`
		OutputTokens *int64   `json:"outputTokens"`
		CachedTokens *int64   `json:"cachedTokens"`
		CostUSD      *float64 `json:"costUsd"`
		Model        string   `json:"model"`
	}
	if json.Unmarshal([]byte(text), &body) == nil && (body.InputTokens != nil || body.OutputTokens != nil) {
		ev := store.Usage{
			SessionID: sessionID, Tool: "grok", Model: body.Model,
			InputTokens: body.InputTokens, OutputTokens: body.OutputTokens, CachedTokens: body.CachedTokens,
			Classification: ClassUnavailable, Source: "grok-usage",
			DedupeKey: fmt.Sprintf("grok:%s", sessionID),
		}
		if body.CostUSD != nil {
			micros := int64(*body.CostUSD * 1_000_000)
			ev.CostMicros = &micros
			ev.Classification = ClassEstimated
		}
		applyPrice(&ev, prices)
		return ev, true
	}
	var in, out, cached int64
	var have bool
	var cost *int64
	model := ""
	for _, m := range numField.FindAllStringSubmatch(text, -1) {
		n, err := strconv.ParseFloat(strings.ReplaceAll(m[2], ",", ""), 64)
		if err != nil {
			continue
		}
		switch strings.ToLower(m[1]) {
		case "input":
			in = int64(n)
			have = true
		case "output":
			out = int64(n)
			have = true
		case "cached", "cache":
			cached = int64(n)
			have = true
		case "cost", "usd":
			micros := int64(n * 1_000_000)
			cost = &micros
		}
	}
	if !have && cost == nil {
		return store.Usage{}, false
	}
	ev := store.Usage{
		SessionID: sessionID, Tool: "grok", Model: model,
		Classification: ClassUnavailable, Source: "grok-usage",
		DedupeKey: fmt.Sprintf("grok:%s", sessionID),
	}
	if have {
		ev.InputTokens, ev.OutputTokens, ev.CachedTokens = &in, &out, &cached
	}
	if cost != nil {
		ev.CostMicros = cost
		ev.Classification = ClassEstimated
	}
	applyPrice(&ev, prices)
	return ev, true
}

func applyPrice(ev *store.Usage, prices Table) {
	if ev.CostMicros != nil || ev.InputTokens == nil {
		return
	}
	in, out, cached := int64(0), int64(0), int64(0)
	if ev.InputTokens != nil {
		in = *ev.InputTokens
	}
	if ev.OutputTokens != nil {
		out = *ev.OutputTokens
	}
	if ev.CachedTokens != nil {
		cached = *ev.CachedTokens
	}
	if micros, ver, ok := prices.Price(ev.Tool, ev.Model, in, out, cached); ok {
		ev.CostMicros = &micros
		ev.PricingVersion = ver
		ev.Classification = ClassEstimated
	}
}

// grokUsageTimeout bounds `grok usage`, so a stuck grok can't stall the
// daemon's tick loop or its shutdown.
var grokUsageTimeout = 10 * time.Second

// GrokUsage runs `grok usage <session>` and parses it.
func GrokUsage(bin, sessionID string, prices Table) (store.Usage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), grokUsageTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "usage", sessionID)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	ev, ok := ParseGrokUsage(sessionID, string(out), prices)
	if !ok {
		if err != nil {
			return store.Usage{}, err
		}
		return store.Usage{}, fmt.Errorf("usage output was not recognized")
	}
	return ev, nil
}

// IngestGrokSnapshot replaces the cumulative grok row for a session.
func IngestGrokSnapshot(st store.API, ev store.Usage) error {
	return st.PutUsage(ev) // replaces the row with this dedupe key
}
