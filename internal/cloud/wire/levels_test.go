package wire_test

import (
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
