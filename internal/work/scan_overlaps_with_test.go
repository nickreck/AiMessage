package work

import (
	"testing"

	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/store/storetest"
)

// ScanOverlapsWith finds overlaps from the activities gather hands it, not from Activity, and
// gathers nothing for a closed item or with no gatherer.
func TestScanOverlapsWithUsesTheGivenActivities(t *testing.T) {
	m := storetest.New()
	storetest.HoldWork(m, store.Work{ID: "w1", Phase: PhaseImplementing})
	s := &Service{Store: m, Activity: func(store.Work) (Activity, []Activity, error) {
		t.Fatal("Activity was used instead of the given gatherer")
		return Activity{}, nil, nil
	}}
	calls := 0
	gather := func(w store.Work) (Activity, []Activity, error) {
		calls++
		return Activity{ID: w.ID, Changed: []string{"a.go"}}, []Activity{{Kind: ActivityCommission, ID: "w2", Title: "Two", Changed: []string{"a.go"}}}, nil
	}
	got, err := s.ScanOverlapsWith("w1", gather)
	if err != nil || len(got) != 1 || got[0].ID != "w2" || calls != 1 {
		t.Fatalf("ScanOverlapsWith = %+v, %v after %d gathers; want the overlap with w2 from one", got, err, calls)
	}
	if got, err := s.ScanOverlapsWith("w1", nil); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("with no gatherer = %+v, %v; want none", got, err)
	}
	if err := m.SaveWork(store.Work{ID: "w1", Phase: PhaseCancelled}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ScanOverlapsWith("w1", gather); err != nil || len(got) != 0 || calls != 1 {
		t.Fatalf("a cancelled item = %+v, %v after %d gathers; want none and no gather", got, err, calls)
	}
}
