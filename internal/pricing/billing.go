package pricing

import "math"

// Plan is how a source bills.
type Plan string

const (
	// PlanAPI is Anthropic API list price, used for Claude Code.
	PlanAPI Plan = "api"
	// PlanCursorTeams is Cursor's published rate plus its Teams billing rules.
	PlanCursorTeams Plan = "cursor-teams"
)

// PlanForSource picks the plan for a usage source: "claude_code" or "cursor".
// Any other source has no plan, so its cost is left out.
func PlanForSource(source string) (Plan, bool) {
	switch source {
	case "claude_code", "claude":
		return PlanAPI, true
	case "cursor":
		return PlanCursorTeams, true
	}
	return "", false
}

// Estimate is a priced request. Basis and Tier say how the figure was reached.
type Estimate struct {
	CostUSD float64 `json:"cost_usd"`
	Model   string  `json:"model"`
	Plan    Plan    `json:"plan"`
	Basis   string  `json:"basis"`
	Tier    string  `json:"tier"`
}

// Micros is the cost in millionths of a dollar, rounded.
func (e Estimate) Micros() int64 { return int64(math.Round(e.CostUSD * 1e6)) }

// EstimateUsageCostBreakdown prices one request with that request's model.
// ok is false when the model has no price on the plan or the usage is empty:
// the caller then keeps the tokens and leaves the cost out.
func (c *Catalog) EstimateUsageCostBreakdown(model string, plan Plan, u UsageBreakdown) (Estimate, bool) {
	if u.Empty() || u.Input < 0 || u.Output < 0 || u.CacheReadInput < 0 || u.CacheCreation5m < 0 || u.CacheCreation1h < 0 {
		return Estimate{}, false
	}
	r, basis, ok := c.rate(model, plan)
	if !ok {
		return Estimate{}, false
	}
	in, out, read := r.Input, r.Output, r.CacheRead
	tier := "standard"
	if lc := r.LongContext; lc != nil && u.Prompt() > lc.AbovePromptTokens {
		in, out, read = lc.Input, lc.Output, lc.CacheRead
		tier = "long-context"
	}
	w5, w1 := r.CacheWrite5m, r.CacheWrite1h
	if w5 == 0 {
		w5 = in * 1.25
	}
	if w1 == 0 {
		w1 = in * 2
	}
	// A published write rate is for the standard tier; scale it with the tier.
	if tier == "long-context" && r.Input > 0 {
		w5, w1 = w5*in/r.Input, w1*in/r.Input
	}
	usd := (float64(u.Input)*in + float64(u.Output)*out + float64(u.CacheReadInput)*read +
		float64(u.CacheCreation5m)*w5 + float64(u.CacheCreation1h)*w1) / 1e6
	if plan == PlanCursorTeams {
		// Teams adds a per-token rate unless the model's cache read is so cheap
		// that Cursor exempts it. Max mode's surcharge is not charged on Teams.
		if c.Cursor.TokenRatePerMTok > 0 && r.CacheRead >= c.Cursor.TokenRateExemptCacheRead {
			usd += float64(u.Total()) * c.Cursor.TokenRatePerMTok / 1e6
			tier += "+token-rate"
		}
	}
	return Estimate{CostUSD: usd, Model: Normalize(model), Plan: plan, Basis: basis, Tier: tier}, true
}
