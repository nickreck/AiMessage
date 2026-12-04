package usage

import (
	"fmt"
	"strings"
	"time"

	"github.com/nickreck/agentctl/internal/id"
	"github.com/nickreck/agentctl/internal/money"
	"github.com/nickreck/agentctl/internal/store"
)

const (
	ClassActual      = "actual"
	ClassEstimated   = "estimated"
	ClassUnavailable = "unavailable"
)

type Snapshot struct {
	Model          string
	Input          *int64
	Output         *int64
	Cached         *int64
	CacheWrite     *int64
	Cumulative     bool
	CostMicros     *int64
	CostCumulative bool
	Source         string
	Classification string
	PricingVersion string
	DedupeKey      string
	At             time.Time
}

type Totals struct {
	Input           *int64
	Output          *int64
	Cached          *int64
	CacheWrite      *int64
	ActualMicros    *int64
	EstimatedMicros *int64
	CostIncomplete  bool
	Empty           bool
}

func (t Totals) Cost() money.Cost {
	return money.Cost{ActualMicros: t.ActualMicros, EstimatedMicros: t.EstimatedMicros, Unavailable: t.CostIncomplete || (t.ActualMicros == nil && t.EstimatedMicros == nil)}
}

type Summary struct {
	From       time.Time
	Until      time.Time
	Totals     Totals
	ByProvider []Breakdown
	ByModel    []Breakdown
	BySession  []Breakdown
	Daily      []Breakdown
}

type Breakdown struct {
	Key    string
	Totals Totals
}

func Apply(st *store.Store, sessionID, providerID string, snap Snapshot, prices Table) (bool, error) {
	if snap.At.IsZero() {
		snap.At = time.Now().UTC()
	}
	if snap.Model == "" {
		snap.Model = "unknown"
	}
	if snap.Source == "" {
		snap.Source = "unspecified"
	}
	in, out, cached, write := snap.Input, snap.Output, snap.Cached, snap.CacheWrite
	cost := snap.CostMicros
	var cumIn, cumOut, cumCached, cumWrite, cumCost *int64
	if snap.Cumulative {
		cumIn, cumOut, cumCached, cumWrite = clone(in), clone(out), clone(cached), clone(write)
		prev, ok, err := st.LatestCumulative(sessionID, snap.Model, snap.Source)
		if err != nil {
			return false, err
		}
		if ok {
			in = deltaPtr(in, prev.CumulativeInput)
			out = deltaPtr(out, prev.CumulativeOutput)
			cached = deltaPtr(cached, prev.CumulativeCached)
			write = deltaPtr(write, prev.CumulativeCacheWrite)
		}
		if snap.CostCumulative {
			cumCost = clone(cost)
			if ok {
				cost = deltaPtr(cost, prev.CumulativeCostMicros)
			}
		}
	}
	if cost == nil && hasTokens(in, out, cached, write) {
		if micros, ok := prices.Cost(providerID, snap.Model, nz(in), nz(out), nz(cached), nz(write)); ok {
			cost = &micros
			if snap.Classification == "" || snap.Classification == ClassUnavailable {
				snap.Classification = ClassEstimated
			}
			if snap.PricingVersion == "" {
				snap.PricingVersion = prices.Version
			}
		}
	}
	if snap.Classification == "" {
		if cost == nil {
			snap.Classification = ClassUnavailable
		} else {
			snap.Classification = ClassEstimated
		}
	}
	if snap.Cumulative && allZero(in, out, cached, write, cost) {
		return false, nil
	}
	if !hasTokens(in, out, cached, write) && cost == nil && snap.Classification != ClassUnavailable {
		return false, nil
	}
	if snap.DedupeKey == "" {
		snap.DedupeKey = dedupeKey(sessionID, providerID, snap, cumIn, cumOut, cumCached, cumWrite, cumCost)
	}
	eventID, err := id.New()
	if err != nil {
		return false, err
	}
	return st.InsertUsage(store.UsageEvent{
		ID: eventID, SessionID: sessionID, ProviderID: providerID, ModelID: snap.Model,
		InputTokens: in, OutputTokens: out, CachedInputTokens: cached, CacheWriteTokens: write,
		CostMicros: cost, Currency: "USD", RecordedAt: snap.At.UTC(), Source: snap.Source,
		Classification: snap.Classification, PricingVersion: snap.PricingVersion,
		CumulativeInput: cumIn, CumulativeOutput: cumOut, CumulativeCached: cumCached,
		CumulativeCacheWrite: cumWrite, CumulativeCostMicros: cumCost, DedupeKey: snap.DedupeKey,
	})
}

func Summarize(events []store.UsageEvent, from, until time.Time, loc *time.Location) Summary {
	if loc == nil {
		loc = time.UTC
	}
	summary := Summary{From: from, Until: until, Totals: totalsOf(events)}
	summary.ByProvider = group(events, func(ev store.UsageEvent) string { return ev.ProviderID })
	summary.ByModel = group(events, func(ev store.UsageEvent) string { return ev.ProviderID + "/" + ev.ModelID })
	summary.BySession = group(events, func(ev store.UsageEvent) string { return ev.SessionID })
	summary.Daily = group(events, func(ev store.UsageEvent) string {
		return ev.RecordedAt.In(loc).Format("2006-01-02")
	})
	return summary
}

func SessionTotals(events []store.UsageEvent) Totals {
	return totalsOf(events)
}

func totalsOf(events []store.UsageEvent) Totals {
	var t Totals
	if len(events) == 0 {
		t.Empty = true
		t.CostIncomplete = true
		return t
	}
	for _, ev := range events {
		money.Add(&t.Input, ev.InputTokens)
		money.Add(&t.Output, ev.OutputTokens)
		money.Add(&t.Cached, ev.CachedInputTokens)
		money.Add(&t.CacheWrite, ev.CacheWriteTokens)
		if ev.CostMicros == nil {
			t.CostIncomplete = true
			continue
		}
		switch ev.Classification {
		case ClassActual:
			money.Add(&t.ActualMicros, ev.CostMicros)
		case ClassEstimated:
			money.Add(&t.EstimatedMicros, ev.CostMicros)
		default:
			t.CostIncomplete = true
		}
	}
	return t
}

func group(events []store.UsageEvent, key func(store.UsageEvent) string) []Breakdown {
	order := []string{}
	buckets := map[string][]store.UsageEvent{}
	for _, ev := range events {
		k := key(ev)
		if _, ok := buckets[k]; !ok {
			order = append(order, k)
		}
		buckets[k] = append(buckets[k], ev)
	}
	out := make([]Breakdown, 0, len(order))
	for _, k := range order {
		out = append(out, Breakdown{Key: k, Totals: totalsOf(buckets[k])})
	}
	return out
}

func deltaPtr(cur, prev *int64) *int64 {
	if cur == nil {
		return nil
	}
	v := *cur
	if prev != nil {
		v = *cur - *prev
		if v < 0 {
			v = *cur
		}
	}
	return &v
}

func clone(v *int64) *int64 {
	if v == nil {
		return nil
	}
	n := *v
	return &n
}

func nz(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}

func hasTokens(vals ...*int64) bool {
	for _, v := range vals {
		if v != nil {
			return true
		}
	}
	return false
}

func allZero(in, out, cached, write, cost *int64) bool {
	for _, v := range []*int64{in, out, cached, write, cost} {
		if v != nil && *v != 0 {
			return false
		}
	}
	return true
}

func dedupeKey(sessionID, providerID string, snap Snapshot, cum ...*int64) string {
	parts := []string{sessionID, providerID, snap.Model, snap.Source}
	if snap.Cumulative {
		parts = append(parts, "cumulative")
		for _, v := range cum {
			parts = append(parts, num(v))
		}
	} else {
		parts = append(parts, "delta", snap.At.UTC().Format(time.RFC3339Nano), num(snap.Input), num(snap.Output), num(snap.Cached), num(snap.CacheWrite), num(snap.CostMicros))
	}
	return strings.Join(parts, "|")
}

func num(v *int64) string {
	if v == nil {
		return ""
	}
	return fmt.Sprintf("%d", *v)
}
