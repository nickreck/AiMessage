//go:build integration

package sessions

import (
	"testing"

	"github.com/nickreck/guild/internal/status"
	"github.com/nickreck/guild/internal/store"
)

// A status change is committed from a copy of the live record taken under the manager's lock and
// saved after it. When Close slipped in between, that stale copy (Closed false) used to be saved
// over the closed row and the session came back open.
func TestAStatusCommitFromBeforeCloseDoesNotReopenTheSession(t *testing.T) {
	m, clk := newTestManager(t)
	addLive(t, m, clk, "s", StatusWorking, StatusWorking)

	m.mu.Lock()
	stale := m.live["s"].rec // what a status watcher holds when Close runs next
	m.mu.Unlock()

	if err := m.Close("s"); err != nil {
		t.Fatal(err)
	}
	stale.Status = StatusFinished
	m.commit(stale, status.Transition{Changed: true}, false)

	got, err := m.store.GetSession("s")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Closed {
		t.Fatalf("a late status commit reopened the closed session: %+v", got)
	}
}

// The same lost update through update(): a rename that copied the record before Close must not
// reopen it either.
func TestAnUpdateFromBeforeCloseDoesNotReopenTheSession(t *testing.T) {
	m, clk := newTestManager(t)
	addLive(t, m, clk, "s", StatusWorking, StatusWorking)

	m.mu.Lock()
	stale := m.live["s"].rec
	m.mu.Unlock()

	if err := m.Close("s"); err != nil {
		t.Fatal(err)
	}
	stale.Name = "late"
	if err := m.saveCurrent(stale); err != nil {
		t.Fatal(err)
	}

	got, err := m.store.GetSession("s")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Closed {
		t.Fatalf("a late save reopened the closed session: %+v", got)
	}
}

// A session that is not live and not closed is still saved as given.
func TestSaveCurrentSavesAStoredSession(t *testing.T) {
	m, _ := newTestManager(t)
	if err := m.store.SaveSession(store.Session{ID: "s"}); err != nil {
		t.Fatal(err)
	}
	if err := m.saveCurrent(store.Session{ID: "s", Name: "renamed"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.store.GetSession("s"); got.Name != "renamed" {
		t.Fatalf("not saved: %+v", got)
	}
}
