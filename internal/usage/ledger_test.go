package usage

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/nickreck/agentctl/internal/store"
)

func TestCumulativeReplayDoesNotChangeTotals(t *testing.T) {
	st := openStore(t)
	prices := Table{Version: "test-pricing"}
	at := time.Date(2026, 12, 3, 15, 0, 0, 0, time.UTC)
	snap := Snapshot{
		Model: "grok-test", Cumulative: true, CostCumulative: true,
		Input: i(100), Output: i(40), Cached: i(5),
		CostMicros: i(250000), Source: "grok_usage", Classification: ClassEstimated, At: at,
	}
	if _, err := Apply(st, "sess", "grok", snap, prices); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(st, "sess", "grok", snap, prices); err != nil {
		t.Fatal(err)
	}
	snap.Input, snap.Output, snap.At = i(125), i(48), at.Add(time.Minute)
	snap.CostMicros = i(300000)
	if _, err := Apply(st, "sess", "grok", snap, prices); err != nil {
		t.Fatal(err)
	}
	events, err := st.UsageForSession("sess")
	if err != nil {
		t.Fatal(err)
	}
	totals := SessionTotals(events)
	if *totals.Input != 125 || *totals.Output != 48 || *totals.EstimatedMicros != 300000 {
		t.Fatalf("totals = %+v", totals)
	}
	if totals.ActualMicros != nil {
		t.Fatalf("actual cost = %d", *totals.ActualMicros)
	}
}

func TestMissingUsageIsNotZero(t *testing.T) {
	st := openStore(t)
	events, err := st.UsageForSession("missing")
	if err != nil {
		t.Fatal(err)
	}
	totals := SessionTotals(events)
	if !totals.Empty || totals.Input != nil || totals.EstimatedMicros != nil || totals.ActualMicros != nil {
		t.Fatalf("empty totals = %+v", totals)
	}
	if _, err := Apply(st, "sess", "claude", Snapshot{
		Model: "opus", Input: i(10), Output: i(4), Source: "claude_transcript", At: time.Now().UTC(),
	}, Table{Version: "unpriced"}); err != nil {
		t.Fatal(err)
	}
	events, err = st.UsageForSession("sess")
	if err != nil {
		t.Fatal(err)
	}
	totals = SessionTotals(events)
	if totals.EstimatedMicros != nil || totals.ActualMicros != nil || !totals.CostIncomplete {
		t.Fatalf("unpriced cost = %+v", totals)
	}
	if *totals.Input != 10 {
		t.Fatalf("input = %v", totals.Input)
	}
}

func TestEstimateRecordsPricingVersion(t *testing.T) {
	st := openStore(t)
	prices := Table{Version: "prices-v3", Models: []Rate{{
		Provider: "claude", Model: "opus", InputPerMillion: 3, OutputPerMillion: 15, Currency: "USD",
	}}}
	if _, err := Apply(st, "sess", "claude", Snapshot{
		Model: "opus", Input: i(1000), Output: i(1000), Source: "claude_transcript", At: time.Now().UTC(),
	}, prices); err != nil {
		t.Fatal(err)
	}
	events, err := st.UsageForSession("sess")
	if err != nil {
		t.Fatal(err)
	}
	if events[0].PricingVersion != "prices-v3" || events[0].Classification != ClassEstimated {
		t.Fatalf("event = %+v", events[0])
	}
	if events[0].CostMicros == nil || *events[0].CostMicros != 18000 {
		t.Fatalf("cost = %v", events[0].CostMicros)
	}
}

func TestMonthBoundary(t *testing.T) {
	st := openStore(t)
	loc := time.UTC
	dec := time.Date(2026, 12, 31, 23, 59, 0, 0, loc)
	jan := time.Date(2027, 1, 1, 0, 0, 0, 0, loc)
	for _, item := range []struct {
		at   time.Time
		cost int64
	}{{dec, 100}, {jan, 50}} {
		if _, err := Apply(st, "sess", "grok", Snapshot{
			Model: "m", Input: i(1), CostMicros: &item.cost, Source: "grok_usage",
			Classification: ClassActual, At: item.at,
		}, Table{Version: "v"}); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, loc)
	events, err := st.UsageBetween(start, time.Date(2027, 1, 1, 0, 0, 0, 0, loc))
	if err != nil {
		t.Fatal(err)
	}
	totals := SessionTotals(events)
	if totals.ActualMicros == nil || *totals.ActualMicros != 100 {
		t.Fatalf("december = %+v", totals)
	}
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "agentctl.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func i(v int64) *int64 { return &v }
