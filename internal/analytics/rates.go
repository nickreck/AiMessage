package analytics

import (
	"sort"

	"github.com/nickreck/agentctl/internal/pricing"
	"github.com/nickreck/agentctl/internal/store"
)

// breakdown reads a usage row's tokens by kind. ok is false when the row has
// cached tokens but no record of which kind they are: cache reads and writes
// are priced differently, so splitting them by guesswork is not allowed.
func breakdown(e store.Usage) (pricing.UsageBreakdown, bool) {
	var u pricing.UsageBreakdown
	if e.InputTokens != nil {
		u.Input = *e.InputTokens
	}
	if e.OutputTokens != nil {
		u.Output = *e.OutputTokens
	}
	var kinds int64
	if e.CacheReadTokens != nil {
		u.CacheReadInput = *e.CacheReadTokens
		kinds += *e.CacheReadTokens
	}
	if e.Cache5mTokens != nil {
		u.CacheCreation5m = *e.Cache5mTokens
		kinds += *e.Cache5mTokens
	}
	if e.Cache1hTokens != nil {
		u.CacheCreation1h = *e.Cache1hTokens
		kinds += *e.Cache1hTokens
	}
	if e.CachedTokens != nil && *e.CachedTokens > kinds {
		return u, false
	}
	return u, true
}

// priceRow prices a row that has no stored cost, through the same catalog the
// readers use and with the cache kinds priced apart. Only Claude and Cursor are
// priced here (Grok reports its own cost or uses pricing.json). When a row
// cannot be priced, missing is the model to list as unpriced.
func priceRow(cat *pricing.Catalog, e store.Usage) (micros int64, ok bool, missing string) {
	source := e.Tool
	if source == "claude" {
		source = "claude_code"
	}
	plan, has := pricing.PlanForSource(source)
	if !has {
		return 0, false, ""
	}
	u, split := breakdown(e)
	if !split {
		return 0, false, modelName(e.Model)
	}
	est, found := cat.EstimateUsageCostBreakdown(e.Model, plan, u)
	if !found {
		return 0, false, modelName(e.Model)
	}
	return est.Micros(), true, ""
}

func modelName(m string) string {
	if m == "" {
		return "unknown"
	}
	return m
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
