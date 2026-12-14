package usage

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nickreck/agentctl/internal/config"
	"github.com/nickreck/agentctl/internal/store"
)

func TestClaudeAndBudget(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.jsonl")
	body := `{"uuid":"m1","type":"assistant","message":{"model":"opus","usage":{"input_tokens":1000,"output_tokens":500,"cache_read_input_tokens":200}}}
{"uuid":"m1","type":"assistant","message":{"model":"opus","usage":{"input_tokens":1000,"output_tokens":500}}}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	prices := Table{Version: "v1", Models: []Rate{{Tool: "claude", Model: "opus", InputPerMillion: 15, OutputPerMillion: 75, CachedInputPerMillion: 1.5}}}
	evs, err := ClaudeFile("s", path, prices)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 {
		t.Fatalf("dedupe by uuid in the parser keeps both lines; got %d", len(evs))
	}
	if evs[0].Classification != ClassEstimated || evs[0].CostMicros == nil {
		t.Fatalf("%+v", evs[0])
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, ev := range evs {
		ev.At = time.Now()
		if err := st.AddUsage(ev); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.AddUsage(evs[0]); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.MonthlyBudget["claude"] = 1
	cfg.MonthlyTokenBudget["claude"] = 1000
	rows, _ := st.ListUsage("", time.Time{})
	rep := Summarize(rows, cfg, time.Now())
	if rep.Tools[0].TotalTokens != 1700 {
		t.Fatalf("tokens %+v", rep.Tools[0])
	}
	if rep.Tools[0].Level != "over" {
		t.Fatalf("level %s", rep.Tools[0].Level)
	}
	if rep.Tools[0].Spend == "unavailable" {
		t.Fatal("priced spend should be present")
	}
	warn := Check(rep)
	if warn == "" {
		t.Fatal("expected budget warning")
	}
}

func TestGrokUnparsedStaysEmpty(t *testing.T) {
	if _, ok := ParseGrokUsage("s", "no numbers here", Table{}); ok {
		t.Fatal("unrecognized output must not become a zero-cost event")
	}
	ev, ok := ParseGrokUsage("s", "input tokens: 10\noutput tokens: 4\n", Table{})
	if !ok || ev.CostMicros != nil || *ev.InputTokens != 10 {
		t.Fatalf("%+v %v", ev, ok)
	}
	if ev.Classification != ClassUnavailable {
		t.Fatal(ev.Classification)
	}
}

func TestMissingPrice(t *testing.T) {
	evs, err := ClaudeFile("s", writeJSONL(t), Table{})
	if err != nil {
		t.Fatal(err)
	}
	if evs[0].CostMicros != nil || evs[0].Classification != ClassUnavailable {
		t.Fatalf("%+v", evs[0])
	}
	if *evs[0].InputTokens != 3 {
		t.Fatal(*evs[0].InputTokens)
	}
}

func writeJSONL(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a.jsonl")
	if err := os.WriteFile(path, []byte(`{"uuid":"z","message":{"model":"opus","usage":{"input_tokens":3,"output_tokens":1}}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestGrokUsageTimesOut(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "grok")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := grokUsageTimeout
	grokUsageTimeout = 200 * time.Millisecond
	defer func() { grokUsageTimeout = old }()
	start := time.Now()
	if _, err := GrokUsage(bin, "s1", Table{}); err == nil {
		t.Fatal("want an error from a stuck grok")
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("GrokUsage took %v; the timeout did not apply", d)
	}
}

func TestWindows(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	tok := func(n int64) *int64 { return &n }
	ev := func(tool string, age time.Duration, n, micros int64) store.Usage {
		return store.Usage{Tool: tool, At: now.Add(-age), InputTokens: tok(n), CostMicros: tok(micros)}
	}
	events := []store.Usage{
		ev("claude", time.Hour, 100, 1_000_000),
		ev("claude", 6*time.Hour, 200, 2_000_000),
		ev("claude", 8*24*time.Hour, 400, 4_000_000),
		ev("grok", time.Hour, 50, 500_000),
	}
	cfg := config.Default()
	cfg.WindowBudget["claude_5h"] = 4
	cfg.WindowTokenBudget["claude_week"] = 1000
	cfg.UsageMode = "tokens"
	rep := Summarize(events, cfg, now)
	if rep.Mode != "tokens" {
		t.Fatalf("mode %q", rep.Mode)
	}
	var claude, grok ToolMonth
	for _, tm := range rep.Tools {
		if tm.Tool == "claude" {
			claude = tm
		} else {
			grok = tm
		}
	}
	if len(claude.Windows) != 2 || claude.Windows[0].ID != "5h" || claude.Windows[1].ID != "week" {
		t.Fatalf("%+v", claude.Windows)
	}
	h5, wk := claude.Windows[0], claude.Windows[1]
	if h5.TotalTokens != 100 || *h5.SpendRatio != 0.25 || h5.TokenBudget != nil {
		t.Fatalf("5h %+v", h5)
	}
	if wk.TotalTokens != 300 || *wk.TokenRatio != 0.3 || wk.SpendBudget != nil {
		t.Fatalf("week %+v", wk)
	}
	if h5.ResetsAt == nil || !h5.ResetsAt.Equal(now.Add(4*time.Hour)) {
		t.Fatalf("5h resets %v", h5.ResetsAt)
	}
	if len(grok.Windows) != 1 || grok.Windows[0].ID != "month" || grok.Windows[0].TotalTokens != 50 {
		t.Fatalf("grok %+v", grok.Windows)
	}
	cfg.UsageMode = "bogus"
	if err := config.Validate(&cfg); err == nil {
		t.Fatal("bad usage_mode accepted")
	}
}

func TestClaudeCostModeIsMonthly(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	n, c := int64(100), int64(1_000_000)
	events := []store.Usage{{Tool: "claude", At: now.Add(-time.Hour), InputTokens: &n, CostMicros: &c}}
	cfg := config.Default()
	cfg.UsageMode = "cost"
	rep := Summarize(events, cfg, now)
	for _, tm := range rep.Tools {
		if tm.Tool == "claude" && (len(tm.Windows) != 1 || tm.Windows[0].ID != "month") {
			t.Fatalf("%+v", tm.Windows)
		}
	}
}

// Claude Code writes one line per content block and repeats the message's
// usage on each; the message must be counted once.
func TestClaudeCountsAMessageOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	body := `{"uuid":"a","type":"assistant","message":{"id":"msg1","model":"opus","usage":{"input_tokens":2,"output_tokens":191}}}
{"uuid":"b","type":"assistant","message":{"id":"msg1","model":"opus","usage":{"input_tokens":2,"output_tokens":191}}}
{"uuid":"c","type":"assistant","message":{"id":"msg1","model":"opus","usage":{"input_tokens":2,"output_tokens":191}}}
{"uuid":"d","type":"assistant","message":{"id":"msg2","model":"opus","usage":{"input_tokens":3,"output_tokens":10}}}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	evs, err := ClaudeFile("s", path, Table{})
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || evs[0].DedupeKey != "claude:a" {
		t.Fatalf("want 2 events keyed on each message's first line, got %+v", evs)
	}
}
