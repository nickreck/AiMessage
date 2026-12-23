//go:build integration

package analytics

import (
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
)

// The pull request counts as merged from the work package's end-of-PR entries: the merged phase, the
// deliverable's final state or the note to the master, but only for the request's own pull request.
func TestReadLedgerSeesTheMergeAfterDone(t *testing.T) {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	opened := store.WorkEntry{Kind: kindDeliverable, At: at, Data: map[string]any{"kind": "pr", "url": "https://github.com/o/r/pull/7", "number": float64(7), "state": "OPEN"}}
	entry := func(kind string, data map[string]any) store.WorkEntry {
		return store.WorkEntry{Kind: kind, At: at.Add(time.Hour), Data: data}
	}
	for _, c := range []struct {
		name    string
		entries []store.WorkEntry
		merged  bool
	}{
		{"opened only", []store.WorkEntry{opened}, false},
		{"merged phase", []store.WorkEntry{opened, entry(kindPhase, map[string]any{"from": "in_review", "to": "merged"})}, true},
		{"deliverable state merged", []store.WorkEntry{opened, entry(kindDeliverableState, map[string]any{"kind": "pr", "number": float64(7), "state": "MERGED"})}, true},
		{"deliverable state closed", []store.WorkEntry{opened, entry(kindDeliverableState, map[string]any{"kind": "pr", "number": float64(7), "state": "CLOSED"})}, false},
		{"not-merged phase", []store.WorkEntry{opened, entry(kindPhase, map[string]any{"from": "pr_open", "to": "not_merged"})}, false},
		{"pr_merged note", []store.WorkEntry{opened, entry(kindPRMerged, map[string]any{"number": float64(7), "state": "MERGED"})}, true},
		{"another pull request merged", []store.WorkEntry{opened, entry(kindDeliverableState, map[string]any{"kind": "pr", "number": float64(9), "state": "MERGED"})}, false},
		{"merged with no number to compare", []store.WorkEntry{opened, entry(kindDeliverableState, map[string]any{"kind": "pr", "state": "MERGED"})}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &reqFact{w: store.Work{ID: "w1", CreatedAt: at.Add(-time.Hour)}, created: at.Add(-time.Hour), entries: c.entries}
			f.readLedger(at.Add(2 * time.Hour))
			if f.prMerged != c.merged {
				t.Fatalf("prMerged = %v, want %v", f.prMerged, c.merged)
			}
			if f.prNumber != 7 || f.state != StateDelivered {
				t.Fatalf("the opened pull request is the delivery: number %d, state %s", f.prNumber, f.state)
			}
		})
	}
}
