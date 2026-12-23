//go:build integration

package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestMemoryEventsRoundTripInWindow(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	now := time.Now().Truncate(time.Second)
	for i, at := range []time.Time{now.Add(-48 * time.Hour), now.Add(-time.Hour), now} {
		if err := st.AddMemoryEvent(MemoryEvent{At: at, Kind: "search", Source: "mcp", Event: "memory_search", Query: "q", Hits: i, IDs: "1,2"}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.ListMemoryEvents(now.Add(-2*time.Hour), now.Add(time.Minute))
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %+v", err, got)
	}
	if got[0].Hits != 1 || got[1].Hits != 2 || got[0].IDs != "1,2" || got[0].Source != "mcp" {
		t.Fatalf("%+v", got)
	}
}
