//go:build integration

package store

import (
	"sync"
	"testing"
	"time"
)

func TestChangePieceHasOneWinnerAndWritesTheLifecycle(t *testing.T) {
	st := openTest(t)
	if err := st.SaveGraph(WorkGraph{WorkID: "w1", Version: 1, GraphJSON: `{}`}, []WorkPiece{{ID: "a", Status: PieceStatusReady}}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	won := 0
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			now := time.Now()
			_, ok, err := st.ChangePiece("w1", 1, "a", []string{PieceStatusReady}, func(p *WorkPiece) bool {
				p.Status, p.SessionID, p.Attempts, p.StartedAt = PieceStatusBuilding, "s", p.Attempts+1, &now
				return true
			})
			if err != nil {
				t.Error(err)
			}
			if ok {
				mu.Lock()
				won++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if won != 1 {
		t.Fatalf("%d claims won", won)
	}
	p, ok, _ := st.PieceBySession("w1", "s")
	if !ok || p.Attempts != 1 || p.Status != PieceStatusBuilding || p.StartedAt == nil {
		t.Fatalf("%+v", p)
	}
	if _, ok, _ := st.PieceBySession("w1", "nope"); ok {
		t.Fatal("unknown session")
	}
}

func TestSetIntegrationOnlySetsTheBranchOnce(t *testing.T) {
	st := openTest(t)
	if err := st.SaveWork(Work{ID: "w1", Title: "t", Phase: "ready"}); err != nil {
		t.Fatal(err)
	}
	w, set, err := st.SetIntegration("w1", "agent/x-1", "")
	if err != nil || !set || w.IntegrationBranch != "agent/x-1" {
		t.Fatalf("%+v %v %v", w, set, err)
	}
	w, set, _ = st.SetIntegration("w1", "agent/other", "/wt")
	if set || w.IntegrationBranch != "agent/x-1" || w.IntegrationWorktree != "/wt" {
		t.Fatalf("%+v %v", w, set)
	}
}
