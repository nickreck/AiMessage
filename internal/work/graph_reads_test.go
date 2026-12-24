package work

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/store/storetest"
)

// graphReadsMock is a store mock holding work item w and its stored graphs, each version's graph
// naming the pieces in pieces[version]. damaged versions hold JSON that does not decode.
func graphReadsMock(t *testing.T, w store.Work, pieces map[int][]string, damaged map[int]bool, latestErr error) *storetest.Mock {
	t.Helper()
	m := storetest.New()
	storetest.HoldWork(m, w)
	m.LatestGraphFunc = func(workID string, maxVersion int) (store.WorkGraph, bool, error) {
		if latestErr != nil {
			return store.WorkGraph{}, false, latestErr
		}
		best := 0
		for v := range pieces {
			if v > best && (maxVersion == 0 || v <= maxVersion) {
				best = v
			}
		}
		if best == 0 {
			return store.WorkGraph{}, false, nil
		}
		var g factory.Graph
		for _, id := range pieces[best] {
			g.Pieces = append(g.Pieces, factory.Piece{ID: id, Title: id, Kind: factory.KindBackend})
		}
		b, err := json.Marshal(g)
		if err != nil {
			t.Fatal(err)
		}
		if damaged[best] {
			b = []byte("{")
		}
		return store.WorkGraph{WorkID: workID, Version: best, GraphJSON: string(b), PlanGrade: 10 + best}, true, nil
	}
	m.PiecesFunc = func(workID string, version int) ([]store.WorkPiece, error) {
		out := []store.WorkPiece{}
		for _, id := range pieces[version] {
			out = append(out, store.WorkPiece{WorkID: workID, Version: version, ID: id, Kind: "backend", Status: store.PieceStatusMerged, Grade: version})
		}
		return out, nil
	}
	return m
}

// ReadGraphs gives what Graph, PieceRows and the newest graph's grade give when read apart, and
// reads a stored graph that is both the newest and the executed one once.
func TestReadGraphsMatchesTheReadsApart(t *testing.T) {
	two := map[int][]string{1: {"a", "b"}, 2: {"a", "b", "c"}}
	for _, c := range []struct {
		name                    string
		work                    store.Work
		pieces                  map[int][]string
		damaged                 map[int]bool
		latestErr               error
		latestReads, pieceReads int
	}{
		{"the newest is the executed one", store.Work{ID: "w", ApprovedVersion: 2, PlanVersion: 2}, two, nil, nil, 1, 1},
		{"approved beyond the newest", store.Work{ID: "w", ApprovedVersion: 5, PlanVersion: 2}, two, nil, nil, 1, 1},
		{"a newer graph waits for approval", store.Work{ID: "w", ApprovedVersion: 1, PlanVersion: 2}, two, nil, nil, 2, 2},
		{"nothing approved", store.Work{ID: "w", PlanVersion: 2}, two, nil, nil, 1, 1},
		{"run by a single worker", store.Work{ID: "w", ApprovedVersion: 2, WorkerSession: "k"}, two, nil, nil, 1, 1},
		{"no graph stored", store.Work{ID: "w", ApprovedVersion: 1}, map[int][]string{}, nil, nil, 1, 0},
		{"the shared graph is damaged", store.Work{ID: "w", ApprovedVersion: 2}, two, map[int]bool{2: true}, nil, 1, 0},
		{"only the newest is damaged", store.Work{ID: "w", ApprovedVersion: 1}, two, map[int]bool{2: true}, nil, 2, 1},
		{"the graphs cannot be read", store.Work{ID: "w", ApprovedVersion: 1}, two, nil, errors.New("disk"), 2, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			apart := &Service{Store: graphReadsMock(t, c.work, c.pieces, c.damaged, c.latestErr)}
			wantView, wantViewErr := apart.Graph(c.work.ID)
			wantRows, wantRowsErr := apart.PieceRows(c.work)
			wantGrade := 0
			if g, ok, err := apart.Store.LatestGraph(c.work.ID, 0); err == nil && ok {
				wantGrade = g.PlanGrade
			}

			m := graphReadsMock(t, c.work, c.pieces, c.damaged, c.latestErr)
			s := &Service{Store: m}
			r := s.ReadGraphs(c.work)
			view, viewErr := s.GraphOf(r)
			rows, rowsErr := r.PieceRows()
			if !reflect.DeepEqual(view, wantView) || !sameErr(viewErr, wantViewErr) {
				t.Errorf("GraphOf = %+v, %v; Graph = %+v, %v", view, viewErr, wantView, wantViewErr)
			}
			if !reflect.DeepEqual(rows, wantRows) || !sameErr(rowsErr, wantRowsErr) {
				t.Errorf("PieceRows = %+v, %v; read apart = %+v, %v", rows, rowsErr, wantRows, wantRowsErr)
			}
			if got := r.PlanGrade(); got != wantGrade {
				t.Errorf("PlanGrade = %d, want %d", got, wantGrade)
			}
			if n := len(m.Calls("LatestGraph")); n != c.latestReads {
				t.Errorf("%d stored graph reads, want %d", n, c.latestReads)
			}
			if n := len(m.Calls("Pieces")); n != c.pieceReads {
				t.Errorf("%d piece reads, want %d", n, c.pieceReads)
			}
		})
	}
}

// sameErr reports whether two errors say the same, both nil included.
func sameErr(a, b error) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Error() == b.Error()
}
