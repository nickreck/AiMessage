//go:build integration

package analytics

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/pricing"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/usage"
)

func p64(v int64) *int64 { return &v }

func TestPriceRowIsCacheAware(t *testing.T) {
	cat := pricing.MustDefault()
	row := store.Usage{Tool: "claude", Model: "claude-sonnet-4-6", InputTokens: p64(0), OutputTokens: p64(0),
		CachedTokens: p64(2_000_000), CacheReadTokens: p64(1_000_000), Cache1hTokens: p64(1_000_000)}
	micros, ok, _ := priceRow(cat, row)
	// read 0.30 + 1-hour write 6.00
	if !ok || micros != 6_300_000 {
		t.Errorf("%d %v", micros, ok)
	}
}

func TestPriceRowRefusesToSplitCacheByGuesswork(t *testing.T) {
	row := store.Usage{Tool: "claude", Model: "claude-opus-5-5", InputTokens: p64(10), CachedTokens: p64(500)}
	if _, ok, missing := priceRow(pricing.MustDefault(), row); ok || missing != "claude-opus-5-5" {
		t.Errorf("a row with unsplit cache tokens must stay unpriced: ok=%v missing=%q", ok, missing)
	}
}

func TestPriceRowOnlyClaudeAndCursor(t *testing.T) {
	cat := pricing.MustDefault()
	if _, ok, missing := priceRow(cat, store.Usage{Tool: "grok", Model: "grok-4", InputTokens: p64(10)}); ok || missing != "" {
		t.Errorf("grok must not be priced here: %v %q", ok, missing)
	}
	if _, ok, _ := priceRow(cat, store.Usage{Tool: "cursor", Model: "claude-sonnet-5-5", InputTokens: p64(10)}); !ok {
		t.Error("cursor is priced")
	}
	if _, ok, missing := priceRow(cat, store.Usage{Tool: "claude", InputTokens: p64(10)}); ok || missing != "unknown" {
		t.Errorf("no model: %v %q", ok, missing)
	}
}

func TestBuildCollectsUnpricedModels(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	now := time.Now()
	for i, e := range []store.Usage{
		{Tool: "claude", Model: "claude-opus-5-5", InputTokens: p64(1_000_000), OutputTokens: p64(0), CachedTokens: p64(0), DedupeKey: "a"},
		{Tool: "claude", Model: "mystery-model", InputTokens: p64(10), DedupeKey: "b"},
	} {
		e.At, e.SessionID, e.Classification = now.Add(time.Duration(i)*time.Second), "S", "unavailable"
		if err := st.AddUsage(e); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := Build(st, config.Default(), now.Add(-time.Hour), now.Add(time.Hour), "", usage.Table{})
	if err != nil {
		t.Fatal(err)
	}
	var ag *AgentStat
	for i := range rep.Agents {
		if rep.Agents[i].Tool == "claude" {
			ag = &rep.Agents[i]
		}
	}
	if ag == nil || ag.Spend != "$4.00" || !ag.LowerBound || len(ag.UnpricedModels) != 1 || ag.UnpricedModels[0] != "mystery-model" {
		t.Errorf("%+v", ag)
	}
}

func TestPricerPricesFactsThroughCatalogCacheAware(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	p := newPricer(st, usage.Table{})
	// sonnet 4.6: 1M cache read 0.30 + 1M 5-minute write 3.75 + 1M 1-hour write 6.00
	got, ok := p.fact(store.Fact{Tool: "claude", Model: "claude-sonnet-4-6", CacheReadTokens: 1_000_000, CacheWriteTok: 2_000_000, CacheWrite1hTok: 1_000_000})
	if !ok || got < 10.0499 || got > 10.0501 {
		t.Errorf("got %v %v", got, ok)
	}
	// a model with no price is collected, not priced at zero
	if _, ok := p.fact(store.Fact{Tool: "claude", Model: "mystery", InputTokens: 5}); ok || !p.missing["mystery"] {
		t.Errorf("unpriced model must be collected: %v", p.missing)
	}
	// grok is not priced by the catalog
	if _, ok := p.fact(store.Fact{Tool: "grok", Model: "claude-opus-5-5", InputTokens: 5}); ok {
		t.Error("only claude and cursor are priced")
	}
}
