package pricing

// UsageBreakdown is the real token counts of one request, split by the kinds
// that are priced differently. It never holds estimates: callers fill it from
// provider-reported usage only.
type UsageBreakdown struct {
	Input           int64 `json:"input"`
	Output          int64 `json:"output"`
	CacheReadInput  int64 `json:"cache_read_input"`
	CacheCreation5m int64 `json:"cache_creation_5m"`
	CacheCreation1h int64 `json:"cache_creation_1h"`
}

// Add returns the sum of two breakdowns.
func (u UsageBreakdown) Add(o UsageBreakdown) UsageBreakdown {
	return UsageBreakdown{
		Input:           u.Input + o.Input,
		Output:          u.Output + o.Output,
		CacheReadInput:  u.CacheReadInput + o.CacheReadInput,
		CacheCreation5m: u.CacheCreation5m + o.CacheCreation5m,
		CacheCreation1h: u.CacheCreation1h + o.CacheCreation1h,
	}
}

// CacheWrite is all cache-creation tokens.
func (u UsageBreakdown) CacheWrite() int64 { return u.CacheCreation5m + u.CacheCreation1h }

// Cached is every cache token (reads and writes), the "cached" figure that
// token budgets count.
func (u UsageBreakdown) Cached() int64 { return u.CacheReadInput + u.CacheWrite() }

// Total is every token of every kind. Token budgets count this.
func (u UsageBreakdown) Total() int64 { return u.Input + u.Output + u.Cached() }

// Prompt is the tokens the model read: input, cache reads and cache writes.
// Long-context price tiers are chosen by this figure.
func (u UsageBreakdown) Prompt() int64 { return u.Input + u.CacheReadInput + u.CacheWrite() }

// Empty reports whether there is no usage at all.
func (u UsageBreakdown) Empty() bool { return u.Total() == 0 }
