package tokens

import (
	"errors"
	"time"

	"github.com/nickreck/aimessage/internal/capture/spend"
	"github.com/nickreck/aimessage/internal/claudetranscript"
	"github.com/nickreck/aimessage/internal/pricing"
	"github.com/nickreck/aimessage/internal/store"
)

// cursor reads one generation's usage from the hook's own token counts. There
// is one row per generation, keyed by generation_id, so a hook that fires
// twice for the same generation is harmless.
func cursor(p Payload, cat *pricing.Catalog) (*Enrichment, error) {
	// @mitigates id-injection by allowlisting generation ids before they become row keys
	if !claudetranscript.ValidID(p.GenerationID) {
		return nil, errors.New("cursor hook without a valid generation_id")
	}
	var u pricing.UsageBreakdown
	for _, f := range []struct {
		src *int64
		dst *int64
	}{{p.InputTokens, &u.Input}, {p.OutputTokens, &u.Output}, {p.CacheReadTokens, &u.CacheReadInput}, {p.CacheWriteTokens, &u.CacheCreation5m}} {
		if f.src == nil {
			continue
		}
		if *f.src < 0 || *f.src > claudetranscript.MaxTokens {
			return nil, errors.New("cursor token count out of range")
		}
		*f.dst = *f.src
	}
	if u.Empty() {
		return nil, ErrNoUsage
	}
	plan, _ := pricing.PlanForSource("cursor")
	e := &Enrichment{
		Method: MethodCursor, Scope: ScopeTurn, Source: "cursor", GenerationID: p.GenerationID,
		InputTokens: u.Input, OutputTokens: u.Output, CacheRead: u.CacheReadInput,
		CacheCreation: u.CacheWrite(), CacheCreation5m: u.CacheCreation5m,
		Model: p.Model, Plan: string(plan), MaxMode: p.MaxMode, ContextWindow: p.ContextWindow, At: time.Now(),
	}
	if p.CostUSD != nil && spend.ValidCost(*p.CostUSD) {
		c := *p.CostUSD
		e.ReportedCostUSD = &c
	}
	if est, ok := cat.EstimateUsageCostBreakdown(p.Model, plan, u); ok && spend.ValidCost(est.CostUSD) {
		c := est.CostUSD
		e.CostUSD, e.Basis, e.Tier = &c, est.Basis, est.Tier
	} else {
		name := p.Model
		if name == "" {
			name = "unknown"
		}
		e.UnpricedModels = []string{name}
	}
	return e, nil
}

// Row is the usage row for a Cursor generation: one per generation_id.
func (e Enrichment) Row(sessionID string) store.Usage {
	in, out := e.InputTokens, e.OutputTokens
	read, c5, c1 := e.CacheRead, e.CacheCreation5m, e.CacheCreation1h
	cached := read + c5 + c1
	row := store.Usage{
		SessionID: sessionID, Tool: "cursor", Model: e.Model, At: e.At,
		InputTokens: &in, OutputTokens: &out, CachedTokens: &cached,
		CacheReadTokens: &read, Cache5mTokens: &c5, Cache1hTokens: &c1,
		Classification: spend.ClassUnavail, Source: spend.Source, Scope: e.Scope, Method: e.Method,
		Plan: e.Plan, Basis: e.Basis, Tier: e.Tier,
		DedupeKey: "cursor:" + e.GenerationID,
	}
	if e.CostUSD != nil {
		micros := Estimate(*e.CostUSD)
		row.CostMicros = &micros
		row.Classification = spend.ClassEstimated
		row.PricingVersion = pricing.MustDefault().Version
	}
	return row
}

// Estimate converts dollars to micros.
func Estimate(usd float64) int64 { return pricing.Estimate{CostUSD: usd}.Micros() }
