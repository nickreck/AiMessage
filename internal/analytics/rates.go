package analytics

import (
	"math"

	"github.com/nickreck/aimessage/internal/pricing"
	"github.com/nickreck/aimessage/internal/store"
	"github.com/nickreck/aimessage/internal/usage"
)

// Rates are dollars per token for one model.
type Rates struct {
	In, Out, CacheRead, Cache5m, Cache1h float64
}

// Cost prices a fact's tokens. Cache writes not kept for an hour are the
// five-minute kind.
func (r Rates) Cost(f store.Fact) float64 {
	return float64(f.InputTokens)*r.In + float64(f.OutputTokens)*r.Out + float64(f.CacheReadTokens)*r.CacheRead +
		float64(f.CacheWriteTok-f.CacheWrite1hTok)*r.Cache5m + float64(f.CacheWrite1hTok)*r.Cache1h
}

// LearnRates works out each model's price per token from the totals and costs
// Claude Code records in its own transcripts: cost is linear in the five token
// counts, so a least-squares fit over a model's snapshots recovers the rates
// exactly when the data is clean. A model is left out when there is too little
// data or the fit is off by more than 2% on any snapshot, so a wrong rate is
// never used.
func LearnRates(snaps []store.CostSnapshot) map[string]Rates {
	byModel := map[string][]store.CostSnapshot{}
	for _, s := range snaps {
		if s.CostUSD > 0 {
			byModel[s.Model] = append(byModel[s.Model], s)
		}
	}
	out := map[string]Rates{}
	for model, list := range byModel {
		if r, ok := fitRates(list); ok {
			out[model] = r
		}
	}
	return out
}

func fitRates(list []store.CostSnapshot) (Rates, bool) {
	const k = 5
	cols := func(s store.CostSnapshot) [k]float64 {
		return [k]float64{float64(s.Input), float64(s.Output), float64(s.CacheRead), float64(s.Cache5m), float64(s.Cache1h)}
	}
	// Columns that never vary carry no information; leave them at rate zero.
	var scale [k]float64
	for _, s := range list {
		c := cols(s)
		for i := range c {
			scale[i] = math.Max(scale[i], c[i])
		}
	}
	var use []int
	for i := range scale {
		if scale[i] > 0 {
			use = append(use, i)
		}
	}
	n := len(use)
	if n == 0 || len(list) < n {
		return Rates{}, false
	}
	a := make([][]float64, n)
	for i := range a {
		a[i] = make([]float64, n+1)
	}
	for _, s := range list {
		c := cols(s)
		for i, ci := range use {
			xi := c[ci] / scale[ci]
			for j, cj := range use {
				a[i][j] += xi * c[cj] / scale[cj]
			}
			a[i][n] += xi * s.CostUSD
		}
	}
	for i := 0; i < n; i++ {
		p := i
		for r := i + 1; r < n; r++ {
			if math.Abs(a[r][i]) > math.Abs(a[p][i]) {
				p = r
			}
		}
		if math.Abs(a[p][i]) < 1e-12 {
			return Rates{}, false
		}
		a[i], a[p] = a[p], a[i]
		for r := 0; r < n; r++ {
			if r == i {
				continue
			}
			f := a[r][i] / a[i][i]
			for c := i; c <= n; c++ {
				a[r][c] -= f * a[i][c]
			}
		}
	}
	var per [k]float64
	for i, ci := range use {
		v := a[i][n] / a[i][i] / scale[ci]
		if v < -1e-12 {
			return Rates{}, false
		}
		per[ci] = math.Max(v, 0)
	}
	r := Rates{In: per[0], Out: per[1], CacheRead: per[2], Cache5m: per[3], Cache1h: per[4]}
	for _, s := range list {
		c := cols(s)
		var got float64
		for i := range c {
			got += c[i] * per[i]
		}
		if math.Abs(got-s.CostUSD) > 0.02*s.CostUSD {
			return Rates{}, false
		}
	}
	return r, true
}

// pricer prices facts through the built-in catalog first (Claude and Cursor
// only, with cache reads and the 5 minute and 1 hour cache writes at their own
// rates), then the user's price table, then rates learned from Claude Code's
// cost records, and remembers which it used. A model none of them price is
// collected in missing: its tokens count, its cost is left out.
type pricer struct {
	cat     *pricing.Catalog
	table   usage.Table
	learned map[string]Rates
	used    map[string]string // model -> "learned"
	missing map[string]bool
}

func newPricer(st *store.Store, table usage.Table) *pricer {
	snaps, _ := st.ListCostSnapshots()
	return &pricer{cat: pricing.MustDefault(), table: table, learned: LearnRates(snaps), used: map[string]string{}, missing: map[string]bool{}}
}

// fact returns a transcript row's spend in dollars.
func (p *pricer) fact(f store.Fact) (float64, bool) {
	if f.InputTokens+f.OutputTokens+f.CacheReadTokens+f.CacheWriteTok == 0 {
		return 0, true
	}
	if c, ok := p.catalog(f); ok {
		return c, true
	}
	if c, ok := costOf(p.table, f.Tool, f.Model, f.InputTokens, f.OutputTokens, f.CacheReadTokens+f.CacheWriteTok); ok {
		return c, true
	}
	if r, ok := p.learned[f.Model]; ok {
		p.used[f.Model] = "learned"
		return r.Cost(f), true
	}
	if f.Model != "" {
		p.missing[f.Model] = true
	}
	return 0, false
}

// catalog prices a fact from the built-in list. Only Claude and Cursor are
// priced here.
func (p *pricer) catalog(f store.Fact) (float64, bool) {
	source := f.Tool
	if source == "claude" {
		source = "claude_code"
	}
	plan, ok := pricing.PlanForSource(source)
	if !ok {
		return 0, false
	}
	write5m := max(f.CacheWriteTok-f.CacheWrite1hTok, 0)
	est, ok := p.cat.EstimateUsageCostBreakdown(f.Model, plan, pricing.UsageBreakdown{
		Input: f.InputTokens, Output: f.OutputTokens, CacheReadInput: f.CacheReadTokens,
		CacheCreation5m: write5m, CacheCreation1h: f.CacheWrite1hTok,
	})
	if !ok {
		return 0, false
	}
	return est.CostUSD, true
}
