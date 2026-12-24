package usage

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/store"
)

func n64(v int64) *int64 { return &v }

func TestBudgetLevelsAndTokenKinds(t *testing.T) {
	cfg := config.Default()
	cfg.MonthlyBudget["claude"] = 10
	cfg.MonthlyTokenBudget["claude"] = 1000
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	ev := func(cost int64) store.Usage {
		return store.Usage{Tool: "claude", Model: "claude-opus-5-5", At: now, InputTokens: n64(500), OutputTokens: n64(100), CachedTokens: n64(200),
			CacheReadTokens: n64(150), Cache5mTokens: n64(30), Cache1hTokens: n64(20), CostMicros: n64(cost)}
	}
	for _, c := range []struct {
		name  string
		costs int64
		level string
	}{
		{"under", 1_000_000, "ok"},
		{"spend at 80%", 8_000_000, "warn"},
		{"spend at 100%", 10_000_000, "over"},
	} {
		// tokens are 800 of 1000 (input + output + cached) = 80% on their own
		rep := Summarize([]store.Usage{ev(c.costs)}, cfg, now)
		tm := rep.Tools[0]
		want := c.level
		if want == "ok" {
			want = "warn" // the token ratio is 0.8, and the worst ratio decides
		}
		if tm.Level != want {
			t.Errorf("%s: level %s, want %s", c.name, tm.Level, want)
		}
		if tm.TotalTokens != 800 || tm.CacheReadTokens != 150 || tm.CacheWriteTokens != 50 {
			t.Errorf("%s: token kinds %+v", c.name, tm)
		}
	}
}

func TestTokenBudgetAloneDecides(t *testing.T) {
	cfg := config.Default()
	cfg.MonthlyTokenBudget["all"] = 100
	now := time.Now()
	row := func(n int64) []store.Usage {
		return []store.Usage{{Tool: "claude", At: now, InputTokens: n64(n)}}
	}
	for n, want := range map[int64]string{79: "ok", 80: "warn", 99: "warn", 100: "over", 500: "over"} {
		rep := Summarize(row(n), cfg, now)
		if rep.Total.Level != want {
			t.Errorf("%d tokens: %s, want %s", n, rep.Total.Level, want)
		}
	}
	if Check(Summarize(row(79), cfg, now)) != "" {
		t.Error("no warning under 80%")
	}
	if Check(Summarize(row(80), cfg, now)) == "" {
		t.Error("warning at 80%")
	}
}

func TestUnpricedModelsMakeSpendALowerBound(t *testing.T) {
	cfg := config.Default()
	now := time.Now()
	rows := []store.Usage{
		{Tool: "claude", Model: "claude-opus-5-5", At: now, InputTokens: n64(10), CostMicros: n64(500_000)},
		{Tool: "claude", Model: "mystery", At: now, InputTokens: n64(10)},
	}
	rep := Summarize(rows, cfg, now)
	tm := rep.Tools[0]
	if tm.Spend != "$0.50" || !tm.LowerBound || len(tm.UnpricedModels) != 1 || tm.UnpricedModels[0] != "mystery" {
		t.Errorf("%+v", tm)
	}
	if !rep.Total.LowerBound || rep.Total.TotalTokens != 20 {
		t.Errorf("total %+v", rep.Total)
	}
}

func TestOnlyUnpricedIsUnavailableNeverZero(t *testing.T) {
	now := time.Now()
	rep := Summarize([]store.Usage{{Tool: "claude", Model: "mystery", At: now, InputTokens: n64(10)}}, config.Default(), now)
	tm := rep.Tools[0]
	if tm.Spend != "unavailable" || tm.SpendMicros != nil || tm.TotalTokens != 10 {
		t.Errorf("%+v", tm)
	}
	if rep.Total.Spend != "unavailable" {
		t.Errorf("total %q", rep.Total.Spend)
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

func TestSessionCostTotalsAndLastRequest(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	rows := []store.Usage{
		{SessionID: "S", Tool: "claude", Model: "claude-opus-5-5", At: t0, InputTokens: n64(100), OutputTokens: n64(10), CachedTokens: n64(50),
			CacheReadTokens: n64(30), Cache5mTokens: n64(15), Cache1hTokens: n64(5), CostMicros: n64(2_000_000)},
		{SessionID: "S", Tool: "claude", Model: "mystery", At: t0.Add(time.Minute), InputTokens: n64(7), OutputTokens: n64(3)},
		{SessionID: "other", Tool: "claude", Model: "x", At: t0.Add(time.Hour), InputTokens: n64(1), CostMicros: n64(1)},
	}
	if got := LastSession(rows); got != "other" {
		t.Errorf("last session %q", got)
	}
	sc := Session("S", rows)
	if sc.Events != 2 || sc.Tokens.Input != 107 || sc.Tokens.CacheRead != 30 || sc.Tokens.CacheWrite5m != 15 || sc.Tokens.CacheWrite1h != 5 || sc.Tokens.Total != 170 {
		t.Errorf("%+v", sc)
	}
	if sc.Cost != "$2.00" || !sc.LowerBound || len(sc.UnpricedModels) != 1 || sc.UnpricedModels[0] != "mystery" {
		t.Errorf("%+v", sc)
	}
	if sc.LastRequest == nil || sc.LastRequest.Model != "mystery" || sc.LastRequest.Cost != "unavailable" || sc.LastRequest.PricingNote == "" {
		t.Errorf("last request %+v", sc.LastRequest)
	}
	if sc.Tool != "claude" || len(sc.Models) != 2 {
		t.Errorf("%+v", sc)
	}
}

func TestSessionCostNothingPricedIsUnavailable(t *testing.T) {
	sc := Session("S", []store.Usage{{SessionID: "S", Model: "mystery", At: time.Now(), InputTokens: n64(5)}})
	if sc.Cost != "unavailable" || sc.CostMicros != nil || sc.LowerBound {
		t.Errorf("%+v", sc)
	}
	if empty := Session("none", nil); empty.Events != 0 || empty.Cost != "unavailable" || empty.LastRequest != nil {
		t.Errorf("%+v", empty)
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

func TestSmallRealCostIsNeverShownAsZero(t *testing.T) {
	for micros, want := range map[int64]string{1: "<$0.01", 512: "<$0.01", 3_456: "<$0.01", 4_999: "<$0.01", 5_000: "$0.01", 8_500_000: "$8.50", 0: "$0.00"} {
		if got := Dollars(micros); got != want {
			t.Errorf("Dollars(%d) = %q, want %q", micros, got, want)
		}
	}
	now := time.Now()
	rep := Summarize([]store.Usage{{Tool: "claude", Model: "claude-haiku-5-5", At: now, InputTokens: n64(2), OutputTokens: n64(133), CostMicros: n64(512)},
		{Tool: "claude", Model: "claude-haiku-5-5", At: now, InputTokens: n64(2), OutputTokens: n64(144), CostMicros: n64(3_456)}}, config.Default(), now)
	tm := rep.Tools[0]
	if tm.Spend != "<$0.01" || tm.Windows[0].Spend != "<$0.01" || rep.Total.Spend != "<$0.01" {
		t.Errorf("tool %q window %q total %q", tm.Spend, tm.Windows[0].Spend, rep.Total.Spend)
	}
	if sc := Session("S", []store.Usage{{SessionID: "S", At: now, InputTokens: n64(2), CostMicros: n64(512)}}); sc.Cost != "<$0.01" {
		t.Errorf("session cost %q", sc.Cost)
	}
}

// Summarize over the usage from SummarizeFrom on is Summarize over all of it, early in a month
// (when the weekly window reaches into last month) and late in one, in both modes.
func TestSummarizeFromKeepsEveryFigure(t *testing.T) {
	for _, now := range []time.Time{
		time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 2, 3, 0, 0, 0, time.FixedZone("PST", -8*3600)),
	} {
		var events []store.Usage
		for h := -24 * 40; h <= 24; h += 7 {
			events = append(events, store.Usage{Tool: "claude", Model: "claude-opus-5-5", At: now.Add(time.Duration(h) * time.Hour),
				InputTokens: n64(int64(100 + h)), OutputTokens: n64(10), CachedTokens: n64(5), CostMicros: n64(int64(1000 + h))})
		}
		from := SummarizeFrom(now)
		if want := now.AddDate(0, 0, -7); now.Day() < 8 && !from.Equal(want) {
			t.Errorf("at %v SummarizeFrom is %v, want a week back %v", now, from, want)
		}
		var since []store.Usage
		for _, e := range events {
			if e.At.Unix() >= from.Unix() {
				since = append(since, e)
			}
		}
		for _, mode := range []string{"cost", "tokens"} {
			cfg := config.Default()
			cfg.UsageMode = mode
			cfg.WindowTokenBudget["claude_week"] = 100_000
			all, part := Summarize(events, cfg, now), Summarize(since, cfg, now)
			if !reflect.DeepEqual(all, part) {
				t.Errorf("at %v in %s mode:\nall usage   %+v\nfrom %v %+v", now, mode, all, from, part)
			}
			if mode == "tokens" && (len(all.Tools) != 1 || len(all.Tools[0].Windows) != 2 || all.Tools[0].Windows[1].TotalTokens == 0) {
				t.Fatalf("the fixture has no weekly window: %+v", all.Tools)
			}
		}
	}
}
