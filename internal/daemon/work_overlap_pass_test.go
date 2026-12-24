package daemon

import (
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/store/storetest"
	"github.com/nickreck/guild/internal/work"
)

// overlapPassFixture is a daemon on a store mock with three open commissions in repo app whose
// changed files meet (w1 and w2 on a.go, w2 and w3 on b.go), one in another repo that changes a.go
// too, and a cancelled one in app. Activities come from a fake that counts how often each
// commission's was gathered; appended entries are kept in order.
type overlapPassFixture struct {
	srv      *Server
	mu       sync.Mutex
	gathered map[string]int
	appended []store.WorkEntry
}

func newOverlapPassFixture(t *testing.T) *overlapPassFixture {
	t.Helper()
	t.Setenv("GUILD_HOME", t.TempDir())
	items := []store.Work{
		{ID: "w1", Title: "One", Repo: "app", Phase: work.PhaseImplementing},
		{ID: "w2", Title: "Two", Repo: "app", Phase: work.PhaseImplementing},
		{ID: "w3", Title: "Three", Repo: "app", Phase: work.PhaseImplementing},
		{ID: "w4", Title: "Elsewhere", Repo: "other", Phase: work.PhaseImplementing},
		{ID: "w5", Title: "Cancelled", Repo: "app", Phase: work.PhaseCancelled},
	}
	f := &overlapPassFixture{gathered: map[string]int{}}
	m := storetest.New()
	m.LoadConfigFunc = func() (config.Config, error) { return config.Default(), nil }
	m.ListWorkFunc = func(bool) ([]store.Work, error) { return items, nil }
	m.GetWorkFunc = func(id string) (store.Work, error) {
		if i := slices.IndexFunc(items, func(w store.Work) bool { return w.ID == id }); i >= 0 {
			return items[i], nil
		}
		return store.Work{}, store.ErrNoWork
	}
	m.ListSessionsFunc = func(bool) ([]store.Session, error) { return []store.Session{}, nil }
	m.AppendEntryFunc = func(e store.WorkEntry) (store.WorkEntry, bool, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		e.ID = int64(len(f.appended) + 1)
		f.appended = append(f.appended, e)
		return e, true, nil
	}
	f.srv = &Server{store: m, sess: sessions.New(m, events.New(), "guild"), bus: events.New(), quit: make(chan struct{})}
	return f
}

// activityOf is the fake commission activity: the files each commission changes.
func (f *overlapPassFixture) activityOf(w store.Work, _ string) work.Activity {
	f.mu.Lock()
	f.gathered[w.ID]++
	f.mu.Unlock()
	changed := map[string][]string{"w1": {"a.go"}, "w2": {"a.go", "b.go"}, "w3": {"b.go"}, "w4": {"a.go"}, "w5": {"a.go", "b.go"}}[w.ID]
	return work.Activity{Kind: work.ActivityCommission, ID: w.ID, Title: w.Title, Phase: w.Phase, Changed: changed}
}

// One overlap pass gathers each open commission's activity once, where scanning the items one by
// one gathers every commission's again for each item in its repo, and both find the same overlaps
// and tell the masters the same.
func TestOverlapPassGathersEachActivityOnce(t *testing.T) {
	pass := newOverlapPassFixture(t)
	pass.srv.scanOverlapPass(pass.activityOf)
	if want := map[string]int{"w1": 1, "w2": 1, "w3": 1, "w4": 1}; !reflect.DeepEqual(pass.gathered, want) {
		t.Errorf("one pass gathered %v, want each open commission once: %v", pass.gathered, want)
	}

	apart := newOverlapPassFixture(t)
	svc := apart.srv.workSvc()
	svc.Activity = func(w store.Work) (work.Activity, []work.Activity, error) {
		return apart.srv.workActivityBy(w, apart.activityOf)
	}
	found := 0
	for _, id := range []string{"w1", "w2", "w3", "w4", "w5"} {
		want, err := svc.ScanOverlaps(id)
		if err != nil {
			t.Fatal(err)
		}
		found += len(want)
		if got := pass.srv.overlaps.get(id); !sameOverlaps(got, want) {
			t.Errorf("%s: the pass found %+v, scanning it alone found %+v", id, got, want)
		}
	}
	if found != 4 {
		t.Fatalf("the fixture should give 4 overlaps (w1-w2, w2-w1, w2-w3, w3-w2), found %d", found)
	}
	if apart.gathered["w2"] != 3 {
		t.Errorf("scanning apart gathered w2 %d times; the fixture expects 3, once per commission in app", apart.gathered["w2"])
	}
	if !reflect.DeepEqual(entryKeys(pass.appended), entryKeys(apart.appended)) {
		t.Errorf("the pass told the masters %v, scanning apart %v", entryKeys(pass.appended), entryKeys(apart.appended))
	}
}

// entryKeys are the work item and idempotency key of each entry, which name the overlap announced.
func entryKeys(es []store.WorkEntry) []string {
	out := []string{}
	for _, e := range es {
		out = append(out, e.WorkID+" "+e.IdemKey)
	}
	return out
}
