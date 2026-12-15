package pricing

import (
	"math"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestEmbeddedCatalogParses(t *testing.T) {
	c := MustDefault()
	if c.Version == "" || len(c.claude) == 0 || len(c.cursor) == 0 {
		t.Fatalf("catalog not loaded: %+v", c.Version)
	}
	for _, r := range c.Claude {
		if r.Input <= 0 || r.Output <= 0 || r.CacheRead <= 0 {
			t.Errorf("%s has a missing rate", r.ID)
		}
		if r.CacheRead >= r.Input {
			t.Errorf("%s cache read %v is not cheaper than input %v", r.ID, r.CacheRead, r.Input)
		}
	}
}

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{
		"claude-opus-5-5":             "claude-opus-5-5",
		"Claude Opus 5.5":             "claude-opus-5-5",
		"claude-opus-5-5[1m]":         "claude-opus-5-5",
		"claude-haiku-4-5-20251001":   "claude-haiku-4-5",
		"anthropic.claude-sonnet-5-5": "claude-sonnet-5-5",
		"anthropic/claude-sonnet-5-5": "claude-sonnet-5-5",
	} {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPlanForSource(t *testing.T) {
	if p, ok := PlanForSource("claude_code"); !ok || p != PlanAPI {
		t.Errorf("claude_code: %v %v", p, ok)
	}
	if p, ok := PlanForSource("cursor"); !ok || p != PlanCursorTeams {
		t.Errorf("cursor: %v %v", p, ok)
	}
	if _, ok := PlanForSource("grok"); ok {
		t.Error("grok must have no plan: its cost comes from grok itself")
	}
}

func TestEstimateAllKinds(t *testing.T) {
	// opus 5.5: in 4, out 20, read 0.2, 5m write 5, 1h write 8 per million.
	u := UsageBreakdown{Input: 1_000_000, Output: 1_000_000, CacheReadInput: 1_000_000, CacheCreation5m: 1_000_000, CacheCreation1h: 1_000_000}
	e, ok := MustDefault().EstimateUsageCostBreakdown("claude-opus-5-5", PlanAPI, u)
	if !ok || !near(e.CostUSD, 4+20+0.2+5+8) {
		t.Fatalf("got %+v ok=%v", e, ok)
	}
	if e.Micros() != 37_200_000 {
		t.Errorf("micros %d", e.Micros())
	}
}

func TestCacheWrite5mVersus1h(t *testing.T) {
	c := MustDefault()
	five, _ := c.EstimateUsageCostBreakdown("claude-sonnet-4-6", PlanAPI, UsageBreakdown{CacheCreation5m: 1_000_000})
	hour, _ := c.EstimateUsageCostBreakdown("claude-sonnet-4-6", PlanAPI, UsageBreakdown{CacheCreation1h: 1_000_000})
	if !near(five.CostUSD, 3.75) || !near(hour.CostUSD, 6) {
		t.Errorf("5m %v 1h %v", five.CostUSD, hour.CostUSD)
	}
	read, _ := c.EstimateUsageCostBreakdown("claude-sonnet-4-6", PlanAPI, UsageBreakdown{CacheReadInput: 1_000_000})
	if !near(read.CostUSD, 0.3) {
		t.Errorf("read %v", read.CostUSD)
	}
}

func TestLongContextTier(t *testing.T) {
	c := MustDefault()
	short, _ := c.EstimateUsageCostBreakdown("claude-haiku-5-5", PlanAPI, UsageBreakdown{Input: 100_000})
	long, _ := c.EstimateUsageCostBreakdown("claude-haiku-5-5", PlanAPI, UsageBreakdown{Input: 100_001})
	if short.Tier != "standard" || !near(short.CostUSD, 0.01) {
		t.Errorf("short %+v", short)
	}
	if long.Tier != "long-context" || !near(long.CostUSD, 0.0500005) {
		t.Errorf("long %+v", long)
	}
}

func TestUnpricedModelHasNoCost(t *testing.T) {
	c := MustDefault()
	if _, ok := c.EstimateUsageCostBreakdown("mystery-model", PlanAPI, UsageBreakdown{Input: 10}); ok {
		t.Error("unknown model must not be priced")
	}
	if _, ok := c.EstimateUsageCostBreakdown("claude-opus-5-5", PlanAPI, UsageBreakdown{}); ok {
		t.Error("no usage must not be priced")
	}
	if _, ok := c.EstimateUsageCostBreakdown("claude-opus-5-5", PlanAPI, UsageBreakdown{Input: -1, Output: 5}); ok {
		t.Error("negative usage must not be priced")
	}
	if c.Has("claude-opus-4-1", PlanCursorTeams) {
		t.Error("cursor only prices the models it publishes")
	}
}

func TestCursorTeamsTokenRate(t *testing.T) {
	c := MustDefault()
	u := UsageBreakdown{Input: 1_000_000, Output: 1_000_000}
	e, ok := c.EstimateUsageCostBreakdown("claude-sonnet-5-5", PlanCursorTeams, u)
	// list 2+10, plus 0.25 per million tokens on 2M tokens.
	if !ok || !near(e.CostUSD, 12.5) || e.Plan != PlanCursorTeams {
		t.Fatalf("%+v ok=%v", e, ok)
	}
	// Haiku 5.5 has a cache read under $0.10 so the token rate is waived.
	h, _ := c.EstimateUsageCostBreakdown("claude-haiku-5-5", PlanCursorTeams, u)
	if !near(h.CostUSD, 0.6) {
		t.Errorf("haiku %+v", h)
	}
}

func TestParseRejectsNegativeRates(t *testing.T) {
	c, err := Parse([]byte(`{"claude":[{"id":"bad","input":-1,"output":1,"cache_read":0}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Has("bad", PlanAPI) {
		t.Error("a negative rate must be dropped")
	}
	if _, err := Parse([]byte(`{`)); err == nil {
		t.Error("bad json must error")
	}
}

func TestUsageBreakdownTotals(t *testing.T) {
	u := UsageBreakdown{Input: 1, Output: 2, CacheReadInput: 3, CacheCreation5m: 4, CacheCreation1h: 5}
	if u.Total() != 15 || u.Cached() != 12 || u.Prompt() != 13 || u.CacheWrite() != 9 {
		t.Errorf("%+v", u)
	}
	if got := u.Add(u); got.Total() != 30 {
		t.Errorf("add %v", got)
	}
}
