package eval_test

import (
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/eval"
	"github.com/nickreck/guild/internal/eval/asof"
	"github.com/nickreck/guild/internal/eval/asof/asoftest"
	"github.com/nickreck/guild/internal/eval/record"
)

func load(t *testing.T, e *asoftest.Env) *asof.Source {
	t.Helper()
	src, err := asof.Load(e.Store)
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func openRecords(t *testing.T) *record.Store {
	t.Helper()
	es, err := record.Open(filepath.Join(t.TempDir(), "eval.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { es.Close() })
	return es
}

// moments are every creation and entry time up to until, in order.
func moments(src *asof.Source, until time.Time) []time.Time {
	v := src.At(until)
	seen := map[time.Time]bool{}
	for _, id := range src.RequestIDs() {
		if r, ok := v.Request(id); ok {
			seen[r.CreatedAt] = true
		}
		for _, e := range v.Entries(id) {
			seen[e.At] = true
		}
	}
	out := make([]time.Time, 0, len(seen))
	for t := range seen {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	return out
}

// captureEverything captures every request that exists at every moment anything happened, as the
// daemon does after each change, with the clock at that moment.
func captureEverything(t *testing.T, src *asof.Source, es *record.Store, until time.Time) {
	t.Helper()
	for _, at := range moments(src, until) {
		for _, id := range src.RequestIDs() {
			if _, ok := src.At(at).Request(id); !ok {
				continue
			}
			if _, err := eval.Capture(src, es, id, at); err != nil {
				t.Fatal(err)
			}
		}
	}
}
