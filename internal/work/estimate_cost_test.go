package work

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/store/storetest"
)

// costMock is a store mock holding work item w with two merged pieces: p1 built by b1 then b2
// (b1 listed twice) and reviewed by r1, p2 built by b3 with no review. costs answers
// CostBySession.
func costMock(t *testing.T, costs func(ids []string) (map[string]int64, error)) *storetest.Mock {
	t.Helper()
	at := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	entry := func(piece string, at time.Time) store.WorkEntry {
		return store.WorkEntry{WorkID: "w", At: at, Data: map[string]any{"piece": piece}}
	}
	raw, err := json.Marshal(factory.Graph{Pieces: []factory.Piece{{ID: "p1", Kind: factory.KindBackend}, {ID: "p2", Kind: factory.KindBackend}}})
	if err != nil {
		t.Fatal(err)
	}
	m := storetest.New()
	m.EntriesOfKindFunc = func(_, kind string) ([]store.WorkEntry, error) {
		switch kind {
		case KindPieceStarted:
			return []store.WorkEntry{entry("p1", at), entry("p2", at)}, nil
		case KindPieceMerged:
			return []store.WorkEntry{entry("p1", at.Add(time.Hour)), entry("p2", at.Add(2*time.Hour))}, nil
		}
		return nil, nil
	}
	m.LatestGraphFunc = func(string, int) (store.WorkGraph, bool, error) {
		return store.WorkGraph{WorkID: "w", Version: 1, GraphJSON: string(raw)}, true, nil
	}
	m.PiecesFunc = func(string, int) ([]store.WorkPiece, error) {
		return []store.WorkPiece{{ID: "p1", Grade: 3, Model: "opus"}, {ID: "p2", Grade: 2, Model: "opus"}}, nil
	}
	m.PieceSessionMapFunc = func(string) (map[string][]string, error) {
		return map[string][]string{"p1": {"b1", "b2", "b1"}, "p2": {"b3"}}, nil
	}
	m.ReviewSessionMapFunc = func(string) (map[string][]string, error) {
		return map[string][]string{"p1": {"r1"}}, nil
	}
	m.CostBySessionFunc = costs
	m.SessionsCostMicrosFunc = func([]string, time.Time) (int64, error) {
		t.Fatal("a merged piece's cost is read per piece instead of once per work item")
		return 0, nil
	}
	return m
}

// piecesCost is each sample's builder and review cost, by grade (p1 is grade 3, p2 grade 2).
func piecesCost(samples []pieceSample) map[int][2]int64 {
	out := map[int][2]int64{}
	for _, s := range samples {
		out[s.Grade] = [2]int64{s.BuilderMicros, s.ReviewMicros}
	}
	return out
}

// The merged pieces' builders and reviewers are priced from one read for the work item, and a
// session listed twice for a piece counts once.
func TestMergedPiecesArePricedFromOneReadOfTheWorkItemsSessions(t *testing.T) {
	m := costMock(t, func([]string) (map[string]int64, error) {
		return map[string]int64{"b1": 100, "b2": 20, "b3": 7, "r1": 5}, nil
	})
	got := piecesCost((&Service{Store: m}).mergedSamples(store.Work{ID: "w"}))
	want := map[int][2]int64{3: {120, 5}, 2: {7, 0}}
	if len(got) != len(want) || got[3] != want[3] || got[2] != want[2] {
		t.Errorf("costs by grade %v, want %v", got, want)
	}
	calls := m.Calls("CostBySession")
	if len(calls) != 1 || !slices.Equal(slices.Compact(slices.Sorted(slices.Values(calls[0][0].([]string)))), []string{"b1", "b2", "b3", "r1"}) {
		t.Errorf("CostBySession calls %v, want one with every builder and reviewer", calls)
	}
}

// Sessions with no usage, and usage that cannot be read, make the pieces cost nothing; the
// samples are kept.
func TestMergedPiecesCostNothingWithoutUsage(t *testing.T) {
	for name, costs := range map[string]func([]string) (map[string]int64, error){
		"no usage":   func([]string) (map[string]int64, error) { return map[string]int64{}, nil },
		"read error": func([]string) (map[string]int64, error) { return nil, errors.New("disk gone") },
	} {
		t.Run(name, func(t *testing.T) {
			m := costMock(t, costs)
			got := piecesCost((&Service{Store: m}).mergedSamples(store.Work{ID: "w"}))
			if len(got) != 2 || got[3] != [2]int64{} || got[2] != [2]int64{} {
				t.Errorf("costs by grade %v, want two samples costing nothing", got)
			}
		})
	}
}
