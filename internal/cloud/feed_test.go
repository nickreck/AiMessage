//go:build integration

package cloud

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/nickreck/guild/cloudapi/cloudtest"
	"github.com/nickreck/guild/cloudapi/ghauth"
	"github.com/nickreck/guild/cloudapi/wire"
)

func TestFeedReplaysOnlyLaterRecords(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	for i := 1; i <= 3; i++ {
		e.mustPut(alice, "m1", wire.KindTodo, fmt.Sprint("t", i), 1, `{}`)
	}
	f := e.openFeed(carol, "", "1")
	for _, want := range []int64{2, 3} {
		ev := f.next()
		if ev.name != wire.EventRecord || ev.id != fmt.Sprint(want) {
			t.Fatalf("replayed %+v, want record %d", ev, want)
		}
	}
	if rec := e.mustPut(alice, "m1", wire.KindTodo, "t4", 1, `{"title":"new"}`); f.nextRecord().Seq != rec.Seq {
		t.Fatal("the new record did not follow the replay")
	}
}

func TestFeedWithoutLastEventIDStartsNow(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	e.mustPut(alice, "m1", wire.KindTodo, "old", 1, `{}`)
	f := e.openFeed(carol, "", "")
	e.mustPut(alice, "m1", wire.KindTodo, "new", 1, `{}`)
	if rec := f.nextRecord(); rec.ID != "new" {
		t.Fatalf("first event is %q, want only records written after the feed opened", rec.ID)
	}
	// A no-op write wakes the feed but sends nothing; the next real write follows.
	e.mustPut(alice, "m1", wire.KindTodo, "new", 1, `{}`)
	e.mustPut(alice, "m1", wire.KindTodo, "newer", 1, `{}`)
	if rec := f.nextRecord(); rec.ID != "newer" {
		t.Fatalf("after a no-op: %q", rec.ID)
	}
}

func TestFeedReplaysMoreThanAPage(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	for i := range wire.MaxRecordPage + 2 {
		e.mustPut(alice, "m1", wire.KindTodo, fmt.Sprint("t", i), 1, `{}`)
	}
	f := e.openFeed(alice, "", "0")
	for want := int64(1); want <= wire.MaxRecordPage+2; want++ {
		if rec := f.nextRecord(); rec.Seq != want {
			t.Fatalf("record %d, want %d", rec.Seq, want)
		}
	}
}

func TestFeedRefusals(t *testing.T) {
	e := newEnv(t)
	e.bind(bob, "m2", repo)
	if f := e.openFeed(alice, "", "x"); f.status != http.StatusBadRequest {
		t.Fatalf("bad Last-Event-ID: %d", f.status)
	}
	if f := e.openFeed(alice, "", "-1"); f.status != http.StatusBadRequest {
		t.Fatalf("negative Last-Event-ID: %d", f.status)
	}
	// Commands are only read by their machine's own account.
	if f := e.openFeed(alice, "machine_id=m2", ""); f.status != http.StatusForbidden {
		t.Fatalf("another account's machine: %d", f.status)
	}
	if f := e.openFeed(alice, "machine_id=nobody", ""); f.status != http.StatusForbidden {
		t.Fatalf("unknown machine: %d", f.status)
	}
}

func TestCommandsReachOnlyTheOwningMachine(t *testing.T) {
	e := commandEnv(t)
	owner := e.openFeed(alice, "machine_id=m1", "")
	bobs := e.openFeed(bob, "machine_id=m2", "")
	reader := e.openFeed(carol, "", "")

	cmd := e.mustSend(bob, message("w1", "k1"))
	if got := owner.nextCommand(wire.EventCommand); got.ID != cmd.ID || got.Status != wire.StatusPending {
		t.Fatalf("owner got %+v", got)
	}
	// The others' next event is the record written after the command: they never got it.
	rec := e.mustPut(alice, "m1", wire.KindTodo, "t9", 1, `{}`)
	for name, f := range map[string]*feed{"owner": owner, "bob": bobs, "reader": reader} {
		if got := f.nextRecord(); got.Seq != rec.Seq {
			t.Fatalf("%s: record %d, want %d", name, got.Seq, rec.Seq)
		}
	}

	// A result reaches every reader.
	e.result(alice, cmd.ID, wire.CommandResult{Status: wire.StatusDone, Message: "sent"}).ok(t, http.StatusOK, nil)
	for name, f := range map[string]*feed{"owner": owner, "bob": bobs, "reader": reader} {
		if got := f.nextCommand(wire.EventCommandResult); got.ID != cmd.ID || got.Status != wire.StatusDone || got.Message != "sent" {
			t.Fatalf("%s: result %+v", name, got)
		}
	}
}

func TestPendingCommandsReplayOnConnect(t *testing.T) {
	e := commandEnv(t)
	done := e.mustSend(bob, message("w1", "k1"))
	e.result(alice, done.ID, wire.CommandResult{Status: wire.StatusDone}).ok(t, http.StatusOK, nil)
	first := e.mustSend(bob, message("w1", "k2"))
	second := e.mustSend(carolWrites(e), message("w1", "k3"))
	e.mustSend(alice, message("w2", "k4")) // for Bob's machine

	owner := e.openFeed(alice, "machine_id=m1", "")
	for _, want := range []wire.Command{first, second} {
		if got := owner.nextCommand(wire.EventCommand); got.ID != want.ID {
			t.Fatalf("replayed %s, want %s", got.ID, want.ID)
		}
	}
	// Nothing else was replayed: the next event is a new record.
	rec := e.mustPut(alice, "m1", wire.KindTodo, "t9", 1, `{}`)
	if got := owner.nextRecord(); got.Seq != rec.Seq {
		t.Fatalf("after the pending commands: record %d, want %d", got.Seq, rec.Seq)
	}
	// A replayed command is not sent again when it changes, only its result.
	e.result(alice, first.ID, wire.CommandResult{Status: wire.StatusFailed, Message: "no"}).ok(t, http.StatusOK, nil)
	if got := owner.nextCommand(wire.EventCommandResult); got.ID != first.ID || got.Status != wire.StatusFailed {
		t.Fatalf("result %+v", got)
	}
}

// carolWrites gives Carol push access to the repo and returns her token.
func carolWrites(e *testEnv) string {
	e.gh.SetRepo(carol, repo, cloudtest.Write)
	e.clock.Add(ghauth.CheckTTL) // forget her read-only answer
	return carol
}

func TestFeedPings(t *testing.T) {
	e := newEnv(t, 10*time.Millisecond)
	f := e.openFeed(carol, "", "")
	if ev := f.next(); ev.name != ":" || ev.data != "ping" {
		t.Fatalf("idle feed sent %+v, want a ping", ev)
	}
}

func TestPingIntervalDefaultsTo15s(t *testing.T) {
	srv, err := New(Options{DB: filepath.Join(t.TempDir(), "cloud.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	if srv.ping != 15*time.Second || DefaultPingInterval != 15*time.Second {
		t.Fatalf("ping interval %v", srv.ping)
	}
}

func TestFeedOutlivesServerTimeouts(t *testing.T) {
	e := newEnv(t, 10*time.Millisecond)
	hs := httptest.NewUnstartedServer(e.srv)
	hs.Config.ReadTimeout = 50 * time.Millisecond
	hs.Config.WriteTimeout = 50 * time.Millisecond
	hs.Start()
	t.Cleanup(func() {
		hs.CloseClientConnections()
		hs.Close()
	})
	e.url = hs.URL
	f := e.openFeed(carol, "", "")
	// Pings keep coming well past both timeouts.
	for start := time.Now(); time.Since(start) < 500*time.Millisecond; {
		if ev := f.next(); ev.name != ":" {
			t.Fatalf("idle feed sent %+v", ev)
		}
	}
}

func TestEndFeeds(t *testing.T) {
	e := newEnv(t)
	f := e.openFeed(carol, "", "")
	e.srv.EndFeeds()
	select {
	case <-f.closed:
	case <-time.After(15 * time.Second):
		t.Fatal("the feed stayed open after EndFeeds")
	}
	e.srv.EndFeeds() // a second call is harmless
	late := e.openFeed(carol, "", "")
	select {
	case <-late.closed:
	case <-time.After(15 * time.Second):
		t.Fatal("a feed opened after EndFeeds stayed open")
	}
}

func TestFeedEndsWhenAccessIsLost(t *testing.T) {
	e := newEnv(t, 10*time.Millisecond)
	f := e.openFeed(carol, "", "")
	if ev := f.next(); ev.name != ":" {
		t.Fatalf("first event %+v, want a ping", ev)
	}
	e.gh.SetRepo(carol, repo, cloudtest.None)
	e.clock.Add(ghauth.CheckTTL)
	deadline := time.After(15 * time.Second)
	for {
		select {
		case <-f.events: // pings sent before the re-check
		case <-f.closed:
			return
		case <-deadline:
			t.Fatal("the feed stayed open after read access was taken away")
		}
	}
}
