//go:build integration

package work

import (
	"errors"
	"testing"

	"github.com/nickreck/guild/internal/store"
)

// A work item that was saved but whose manager was never created (the daemon died in between) gets
// its manager from the next reconcile, and the kickoff reaches it once.
func TestAManagerThatWasNeverCreatedIsStarted(t *testing.T) {
	f := newOrch(t)
	f.agents.set("m1", SessionInfo{}) // no session record at all
	k := f.kickoff(t)
	for i := 0; i < 3; i++ {
		f.orch.Reconcile("w1")
	}
	if got := f.agents.mgrStarted; len(got) != 1 || got[0] != "m1" {
		t.Fatalf("managers started: %v", got)
	}
	if sends := f.agents.sendsTo("m1"); len(sends) != 1 {
		t.Fatalf("the kickoff is sent once: %+v", sends)
	}
	f.agents.ack(f.agents.sendsTo("m1")[0].id)
	f.orch.Reconcile("w1")
	if f.entry(t, k.ID).DeliveredAt == nil {
		t.Fatal("the kickoff is delivered")
	}
}

// A manager that ran (the kickoff reached it) and is gone was removed on purpose: the work pauses and
// asks the owner, as for a worker.
func TestAManagerThatRanAndVanishedPausesTheWork(t *testing.T) {
	f := newOrch(t)
	k := f.kickoff(t)
	if won, _ := f.st.ClaimDelivery(k.ID, f.now); !won {
		t.Fatal("setup")
	}
	f.agents.set("m1", SessionInfo{})
	f.orch.Reconcile("w1")
	if len(f.agents.mgrStarted) != 0 {
		t.Fatalf("a removed manager was recreated: %v", f.agents.mgrStarted)
	}
	w, _ := f.st.GetWork("w1")
	items, _ := f.st.OwnerItems("w1")
	if !w.Paused || len(items) != 1 || items[0].Data["kind"] != "session_closed" {
		t.Fatalf("paused %v, items %+v", w.Paused, items)
	}
}

func TestStartingTheManagerIsRetriedThenReported(t *testing.T) {
	f := newOrch(t)
	f.agents.set("m1", SessionInfo{})
	f.kickoff(t)
	f.agents.mgrStartErr = errors.New("no worktree")
	for i := 0; i < maxFailures+2; i++ {
		f.orch.Reconcile("w1")
	}
	stalled := f.entriesOfKind(KindStalled)
	if len(stalled) != 1 {
		t.Fatalf("the owner is told once: %+v", stalled)
	}
	f.agents.mgrStartErr = nil
	var _ store.Work
}
