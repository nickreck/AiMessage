package factory

import (
	"fmt"
	"math"
	"sort"

	"github.com/nickreck/guild/cloudapi/forecast"
	"github.com/nickreck/guild/internal/pricing"
)

// Tokens is the token estimate for one piece of a grade: what the builder reads fresh, what it
// writes, what it reads back from cache, and over how many model requests.
type Tokens struct {
	Input     int64 `json:"input"`
	Output    int64 `json:"output"`
	CacheRead int64 `json:"cache_read"`
	// Requests is how many model requests the work takes. The per-request prompt size decides
	// whether a model's long-context price applies.
	Requests int64 `json:"requests"`
}

// Estimates is the token table and the factors that turn it into a cost range.
type Estimates struct {
	// Grade maps "1".."5" to the tokens of a typical piece of that grade.
	Grade map[string]Tokens `json:"grade"`
	// KindScale multiplies every token count by kind (1 when absent).
	KindScale map[string]float64 `json:"kind_scale"`
	// EffortScale multiplies the output tokens by effort (1 when absent).
	EffortScale map[string]float64 `json:"effort_scale"`
	// ContextScale multiplies the input and cache-read tokens by the piece's est_context.
	ContextScale map[string]float64 `json:"context_scale"`
	// LowFactor and HighFactor turn the estimate into a range (0.6 and 2.0 when zero).
	LowFactor  float64 `json:"low_factor"`
	HighFactor float64 `json:"high_factor"`
}

// DefaultEstimates are the shipped token estimates.
func DefaultEstimates() Estimates {
	return Estimates{
		Grade: map[string]Tokens{
			"1": {Input: 20_000, Output: 5_000, CacheRead: 150_000, Requests: 5},
			"2": {Input: 40_000, Output: 12_000, CacheRead: 500_000, Requests: 10},
			"3": {Input: 80_000, Output: 25_000, CacheRead: 1_500_000, Requests: 20},
			"4": {Input: 150_000, Output: 50_000, CacheRead: 4_000_000, Requests: 35},
			"5": {Input: 300_000, Output: 100_000, CacheRead: 10_000_000, Requests: 60},
		},
		KindScale: map[string]float64{
			"ui": 1, "backend": 1, "refactor": 1.2, "test": 0.8, "docs": 0.5, "investigation": 0.8, "infra": 1.1, "other": 1,
		},
		EffortScale:  map[string]float64{"low": 0.7, "medium": 1, "high": 1.4, "xhigh": 1.8, "max": 2.4},
		ContextScale: map[string]float64{"small": 0.6, "medium": 1, "large": 2.5},
		LowFactor:    0.6,
		HighFactor:   2.0,
	}
}

// Validate checks the table is complete and sane.
func (e Estimates) Validate() []string {
	var errs []string
	for g := 1; g <= 5; g++ {
		t, ok := e.Grade[fmt.Sprint(g)]
		switch {
		case !ok:
			errs = append(errs, fmt.Sprintf("token estimates have no entry for grade %d", g))
		case t.Input < 0 || t.Output < 0 || t.CacheRead < 0 || t.Requests < 1:
			errs = append(errs, fmt.Sprintf("token estimates for grade %d need non-negative counts and at least 1 request", g))
		case t.Input+t.Output+t.CacheRead == 0:
			errs = append(errs, fmt.Sprintf("token estimates for grade %d are all zero", g))
		}
	}
	gradeKeys := make([]string, 0, len(e.Grade))
	for k := range e.Grade {
		gradeKeys = append(gradeKeys, k)
	}
	sort.Strings(gradeKeys)
	for _, k := range gradeKeys {
		if k != "1" && k != "2" && k != "3" && k != "4" && k != "5" {
			errs = append(errs, fmt.Sprintf("token estimates: %q is not a grade (use 1 to 5)", k))
		}
	}
	scales := func(name string, m map[string]float64, valid func(string) bool) {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if !valid(k) {
				errs = append(errs, fmt.Sprintf("%s: unknown key %q", name, k))
			}
			if v := m[k]; v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) || v > 100 {
				errs = append(errs, fmt.Sprintf("%s.%s must be above 0 and at most 100", name, k))
			}
		}
	}
	scales("kind_scale", e.KindScale, func(k string) bool { return ValidKind(Kind(k)) })
	scales("effort_scale", e.EffortScale, func(k string) bool { return k != "" })
	scales("context_scale", e.ContextScale, func(k string) bool { return ValidContext(Context(k)) })
	if e.LowFactor < 0 || e.HighFactor < 0 || (e.LowFactor > 0 && e.HighFactor > 0 && e.LowFactor > e.HighFactor) {
		errs = append(errs, "low_factor and high_factor must not be negative, and low must not exceed high")
	}
	return errs
}

func (e Estimates) factors() (float64, float64) {
	lo, hi := e.LowFactor, e.HighFactor
	if lo <= 0 {
		lo = 0.6
	}
	if hi <= 0 {
		hi = 2.0
	}
	return lo, hi
}

func scaleOf(m map[string]float64, key string) float64 {
	if v, ok := m[key]; ok && v > 0 {
		return v
	}
	return 1
}

// TokensFor is the estimated tokens of a request run at an effort, and the number of requests.
func (e Estimates) TokensFor(r Request, effort string) (pricing.UsageBreakdown, int64) {
	key := fmt.Sprint(clampGrade(r.Grade))
	t, ok := e.Grade[key]
	if !ok {
		t = DefaultEstimates().Grade[key]
	}
	k := scaleOf(e.KindScale, string(r.Kind))
	c := scaleOf(e.ContextScale, string(r.Context))
	f := scaleOf(e.EffortScale, effort)
	round := func(x float64) int64 { return int64(math.Round(x)) }
	u := pricing.UsageBreakdown{
		Input:          round(float64(t.Input) * k * c),
		Output:         round(float64(t.Output) * k * f),
		CacheReadInput: round(float64(t.CacheRead) * k * c),
	}
	return u, max(t.Requests, 1)
}

// Prices says what a model costs. The cost is of usage spread evenly over requests, in
// micro-dollars; ok is false when the model has no known price (a cost is never guessed).
type Prices interface {
	Cost(model string, u pricing.UsageBreakdown, requests int64) (micros int64, ok bool)
}

// CatalogPrices prices from the pricing catalog. Claude aliases (haiku, sonnet, opus, fable) price
// as the newest catalog model of that family, which is what the CLI's alias runs. A long-context
// rate applies when one request's prompt is above the model's threshold, not the whole run's.
type CatalogPrices struct{ Catalog *pricing.Catalog }

// Cost implements Prices.
func (p CatalogPrices) Cost(model string, u pricing.UsageBreakdown, requests int64) (int64, bool) {
	cat := p.Catalog
	if cat == nil {
		cat = pricing.MustDefault()
	}
	if requests < 1 {
		requests = 1
	}
	id := cat.ResolveAlias(model)
	per := pricing.UsageBreakdown{
		Input: u.Input / requests, Output: u.Output / requests, CacheReadInput: u.CacheReadInput / requests,
	}
	if per.Empty() {
		per = pricing.UsageBreakdown{Input: u.Input, Output: u.Output, CacheReadInput: u.CacheReadInput}
		requests = 1
	}
	est, ok := cat.EstimateUsageCostBreakdown(id, pricing.PlanAPI, per)
	if !ok {
		return 0, false
	}
	return int64(math.Round(est.CostUSD*1e6)) * requests, true
}

// Range is an estimated cost range in micro-dollars.
type Range struct {
	LowMicros  int64 `json:"low_micros"`
	HighMicros int64 `json:"high_micros"`
	// BaseMicros is the point estimate the range is built around.
	BaseMicros int64 `json:"base_micros"`
}

// EstimateCost prices a request on a model and effort. ok is false when the model has no price.
func EstimateCost(r Request, model, effort string, e Estimates, pr Prices) (Range, bool) {
	u, reqs := e.TokensFor(r, effort)
	base, ok := pr.Cost(model, u, reqs)
	if !ok {
		return Range{}, false
	}
	lo, hi := e.factors()
	return Range{BaseMicros: base, LowMicros: int64(math.Round(float64(base) * lo)), HighMicros: int64(math.Round(float64(base) * hi))}, true
}

// CostEstimator estimates what building a piece on a model and effort costs, in micro-dollars.
// ok is false when the model has no price (a cost is never guessed).
type CostEstimator interface {
	Estimate(model, effort string) (Range, bool)
}

// TableEstimator estimates from the token table: the request's tokens priced on the model.
type TableEstimator struct {
	Request   Request
	Estimates Estimates
	Prices    Prices
}

// Estimate implements CostEstimator.
func (e TableEstimator) Estimate(model, effort string) (Range, bool) {
	return EstimateCost(e.Request, model, effort, e.Estimates, e.Prices)
}

// ForecastEstimator estimates from the forecast builder model on the piece's traits: the likely
// cost (P50) and its P15 to P85 range. When the model has no price it asks Fallback.
type ForecastEstimator struct {
	Models   forecast.Models
	Traits   forecast.Traits
	Ratio    forecast.PriceRatio
	Fallback CostEstimator
}

// Estimate implements CostEstimator.
func (e ForecastEstimator) Estimate(model, effort string) (Range, bool) {
	t := e.Traits
	t.Effort = effort
	p50, low, high, ok := forecast.BuilderRange(e.Models, t, model, e.Ratio)
	if !ok {
		return e.Fallback.Estimate(model, effort)
	}
	return Range{BaseMicros: p50, LowMicros: low, HighMicros: high}, true
}
