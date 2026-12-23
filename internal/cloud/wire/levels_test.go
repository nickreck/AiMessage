package wire_test

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/work"
)

// The wire cannot import work (work imports the wire), so the autonomy range is kept twice.
func TestAutonomyLevelsMatchTheSlider(t *testing.T) {
	if wire.MinAutonomyLevel != work.MinLevel || wire.MaxAutonomyLevel != work.MaxLevel {
		t.Fatalf("wire levels %d..%d, work levels %d..%d", wire.MinAutonomyLevel, wire.MaxAutonomyLevel, work.MinLevel, work.MaxLevel)
	}
}

// The wire keeps its own copy of the dials for the same reason: the same JSON keys and range.
func TestDialsMatchTheMacs(t *testing.T) {
	if wire.MinDial != work.MinDial || wire.MaxDial != work.MaxDial {
		t.Fatalf("wire dials %d..%d, work dials %d..%d", wire.MinDial, wire.MaxDial, work.MinDial, work.MaxDial)
	}
	all := wire.Dials{Discovery: 1, Requirements: 1, PlannerFreedom: 1, PlanDetail: 1, Supervision: 1, ConsultRights: 1,
		CodeReview: 1, TestLevel: 1}
	raw, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]int
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatal(err)
	}
	got := slices.Sorted(maps.Keys(keys))
	want := slices.Sorted(slices.Values(work.DialIDs))
	if !slices.Equal(got, want) {
		t.Fatalf("wire dial keys %v, work dial ids %v", got, want)
	}
}
