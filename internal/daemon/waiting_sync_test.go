//go:build integration

package daemon

import (
	"testing"
	"time"

	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
)

func sessionEvent(id, status string, closed bool) events.Event {
	return events.Event{Type: "session", Data: sessions.Row{Session: store.Session{ID: id, Status: status, Closed: closed}}}
}

func TestWaitingTrackerFiresOnlyOnTheMoveIntoWaiting(t *testing.T) {
	tr := newWaitingTracker()
	steps := []struct {
		ev   events.Event
		want bool
	}{
		{sessionEvent("a", sessions.StatusWorking, false), false},
		{sessionEvent("a", sessions.StatusWaiting, false), true},
		{sessionEvent("a", sessions.StatusWaiting, false), false}, // a rename or git update while waiting
		{sessionEvent("a", sessions.StatusWorking, false), false},
		{sessionEvent("a", sessions.StatusWaiting, false), true}, // waiting again
		{sessionEvent("b", sessions.StatusWaiting, false), true}, // another session has its own history
		{sessionEvent("a", sessions.StatusApproval, false), false},
		{sessionEvent("a", sessions.StatusWaiting, true), false}, // closed sessions are not synced
		{events.Event{Type: "git", Data: map[string]any{"id": "a"}}, false},
	}
	for i, s := range steps {
		if _, got := tr.entered(s.ev); got != s.want {
			t.Fatalf("step %d: got %v, want %v", i, got, s.want)
		}
	}
}

func TestWaitingTrackerRunsOneSyncPerSessionAtATime(t *testing.T) {
	tr := newWaitingTracker()
	if !tr.begin("a") || tr.begin("a") || !tr.begin("b") {
		t.Fatal("begin should allow one running sync per session")
	}
	tr.end("a")
	if !tr.begin("a") {
		t.Fatal("a finished sync should free the session")
	}
}

func TestSessionMovingToWaitingSyncsWithGitHub(t *testing.T) {
	h := newHarness(t)
	synced := make(chan string, 4)
	h.srv.watchWaiting(func(s store.Session) { synced <- s.ID })
	t.Cleanup(func() { close(h.srv.quit) })

	h.srv.bus.Publish(sessionEvent("s1", sessions.StatusWorking, false))
	select {
	case id := <-synced:
		t.Fatalf("synced %q while working", id)
	case <-time.After(150 * time.Millisecond): // asserting that nothing happens
	}
	h.srv.bus.Publish(sessionEvent("s1", sessions.StatusWaiting, false))
	select {
	case id := <-synced:
		if id != "s1" {
			t.Fatalf("synced %q", id)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("no sync after the session moved to waiting")
	}
}
