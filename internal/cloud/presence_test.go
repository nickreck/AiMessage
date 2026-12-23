//go:build integration

package cloud

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
)

// putPresence says what the machine shows of slug.
func (e *testEnv) putPresence(token, slug, machineID string, items ...wire.PresenceItem) response {
	e.t.Helper()
	return e.do(http.MethodPut, "/v1/repos/"+slug+"/presence", token, wire.PresencePut{MachineID: machineID, Items: items})
}

// putPhonePresence says what the phone shows of the repo.
func (e *testEnv) putPhonePresence(token, phoneID string, items ...wire.PresenceItem) response {
	e.t.Helper()
	return e.do(http.MethodPut, "/v1/repos/"+repo+"/presence", token,
		wire.PresencePut{MachineID: phoneID, Device: wire.DevicePhone, Items: items})
}

// mustPutPresence says what the machine shows of repo and returns the repo's presence.
func (e *testEnv) mustPutPresence(token, machineID string, items ...wire.PresenceItem) wire.Presence {
	e.t.Helper()
	var p wire.Presence
	e.putPresence(token, repo, machineID, items...).ok(e.t, http.StatusOK, &p)
	return p
}

// bookRepos is how many repos the presence book holds.
func (e *testEnv) bookRepos() int {
	b := e.srv.presence
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.repos)
}

func session(id string) wire.PresenceItem { return wire.PresenceItem{Kind: wire.KindSession, ID: id} }

// viewer is the Viewer the service makes of a Mac's item, seen since at.
func viewer(login, machineID string, it wire.PresenceItem, at time.Time) wire.Viewer {
	return wire.Viewer{Login: login, MachineID: machineID, Device: wire.DeviceMac, Kind: it.Kind, ID: it.ID, Active: it.Active, Since: at}
}

// phoneViewer is the Viewer the service makes of a phone's item, seen since at.
func phoneViewer(login, phoneID string, it wire.PresenceItem, at time.Time) wire.Viewer {
	v := viewer(login, phoneID, it, at)
	v.Device = wire.DevicePhone
	return v
}

func wantViewers(t *testing.T, what string, got wire.Presence, want ...wire.Viewer) {
	t.Helper()
	if !samePresence(got, wire.Presence{Viewers: want}) {
		t.Fatalf("%s: viewers %+v, want %+v", what, got.Viewers, want)
	}
}

func TestPresenceShowsOnAnOpenFeed(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	f := e.openFeed(carol, "", "")
	wantViewers(t, "at start", f.start)

	at := stamp(e.clock.Now())
	work := wire.PresenceItem{Kind: wire.KindWork, ID: "w1", Active: true}
	answer := e.mustPutPresence(alice, "m1", session("s1"), work)
	want := []wire.Viewer{viewer("Alice", "m1", session("s1"), at), viewer("Alice", "m1", work, at)}
	wantViewers(t, "the PUT's answer", answer, want...)
	wantViewers(t, "the feed", f.nextPresence(), want...)
}

func TestFeedStartsWithTheCurrentPresence(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	e.bind(bob, "m2", repo)
	at := stamp(e.clock.Now())
	e.mustPutPresence(bob, "m2", session("s1"))
	e.mustPutPresence(alice, "m1", session("s1"), session("s0"))
	f := e.openFeed(carol, "", "")
	// Sorted by kind, id, then login: "Alice" sorts before "bob".
	wantViewers(t, "at start", f.start,
		viewer("Alice", "m1", session("s0"), at), viewer("Alice", "m1", session("s1"), at), viewer("bob", "m2", session("s1"), at))
}

func TestEmptyPresenceRemovesTheViewer(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	f := e.openFeed(carol, "", "")
	e.mustPutPresence(alice, "m1", session("s1"))
	if p := f.nextPresence(); len(p.Viewers) != 1 {
		t.Fatalf("after the PUT: %+v", p)
	}
	wantViewers(t, "the empty PUT's answer", e.mustPutPresence(alice, "m1"))
	wantViewers(t, "the feed", f.nextPresence())
	if n := e.bookRepos(); n != 0 {
		t.Fatalf("the book holds %d repos after every viewer left", n)
	}
	// Leaving again changes nothing and sends nothing: the next event is a record.
	e.mustPutPresence(alice, "m1")
	rec := e.mustPut(alice, "m1", wire.KindTodo, "t1", 1, `{}`)
	if got := f.nextRecord(); got.Seq != rec.Seq {
		t.Fatalf("record %d, want %d", got.Seq, rec.Seq)
	}
}

func TestPresenceExpiresAndThePingSaysSo(t *testing.T) {
	e := newEnv(t, 10*time.Millisecond)
	e.bind(alice, "m1", repo)
	at := stamp(e.clock.Now())
	e.mustPutPresence(alice, "m1", session("s1"))
	f := e.openFeed(carol, "", "")
	wantViewers(t, "at start", f.start, viewer("Alice", "m1", session("s1"), at))

	e.clock.Add(PresenceTTL - time.Second)
	wantViewers(t, "just before the TTL", e.srv.presence.current(repo, stamp(e.clock.Now())), viewer("Alice", "m1", session("s1"), at))
	e.clock.Add(time.Second)
	for {
		ev := f.next()
		if ev.name == ":" {
			continue
		}
		if ev.name != wire.EventPresence || ev.data != `{"viewers":[]}` {
			t.Fatalf("after the TTL the feed sent %+v, want an empty presence", ev)
		}
		break
	}
	if n := e.bookRepos(); n != 0 {
		t.Fatalf("the book holds %d repos after the viewer expired", n)
	}
}

func TestAPutPrunesOtherReposToo(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo, "acme/other")
	e.mustPutPresence(alice, "m1", session("s1"))
	e.clock.Add(PresenceTTL)
	e.putPresence(alice, "acme/other", "m1", session("s2")).ok(t, http.StatusOK, nil)
	if n := e.bookRepos(); n != 1 {
		t.Fatalf("the book holds %d repos, want only acme/other", n)
	}
	e.putPresence(alice, "acme/other", "m1").ok(t, http.StatusOK, nil)
	if n := e.bookRepos(); n != 0 {
		t.Fatalf("the book holds %d repos after every viewer left", n)
	}
}

func TestHeartbeatsKeepSinceAndSendNothingNew(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	f := e.openFeed(carol, "", "")
	first := stamp(e.clock.Now())
	e.mustPutPresence(alice, "m1", session("s1"))
	f.nextPresence()

	e.clock.Add(15 * time.Second)
	wantViewers(t, "a heartbeat", e.mustPutPresence(alice, "m1", session("s1")), viewer("Alice", "m1", session("s1"), first))
	rec := e.mustPut(alice, "m1", wire.KindTodo, "t1", 1, `{}`)
	if got := f.nextRecord(); got.Seq != rec.Seq {
		t.Fatalf("record %d, want %d", got.Seq, rec.Seq)
	}

	// Typing changes the snapshot but not when the item was opened; a new item starts now.
	later := stamp(e.clock.Now())
	active := wire.PresenceItem{Kind: wire.KindSession, ID: "s1", Active: true}
	e.mustPutPresence(alice, "m1", active, session("s2"))
	wantViewers(t, "the feed", f.nextPresence(), viewer("Alice", "m1", active, first), viewer("Alice", "m1", session("s2"), later))

	// An item that leaves and comes back starts again.
	e.mustPutPresence(alice, "m1", session("s2"))
	f.nextPresence()
	e.clock.Add(time.Second)
	again := stamp(e.clock.Now())
	wantViewers(t, "back again", e.mustPutPresence(alice, "m1", session("s2"), session("s1")),
		viewer("Alice", "m1", session("s1"), again), viewer("Alice", "m1", session("s2"), later))
}

func TestReadOnlyAccountMayPutPresence(t *testing.T) {
	e := newEnv(t)
	e.bind(carol, "m3", repo)
	at := stamp(e.clock.Now())
	wantViewers(t, "carol's PUT", e.mustPutPresence(carol, "m3", session("s1")), viewer("carol", "m3", session("s1"), at))
}

func TestPresenceRefusals(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	e.bind(bob, "m2", repo)
	e.putPresence(alice, repo, "m2", session("s1")).refused(t, http.StatusForbidden, wire.CodeMachine)
	e.putPresence(alice, repo, "nobody", session("s1")).refused(t, http.StatusForbidden, wire.CodeMachine)
	e.putPresence(dave, repo, "m1", session("s1")).refused(t, http.StatusForbidden, wire.CodeRepo)

	tooMany := make([]wire.PresenceItem, wire.MaxPresenceItems+1)
	for i := range tooMany {
		tooMany[i] = session(fmt.Sprint("s", i))
	}
	for name, items := range map[string][]wire.PresenceItem{
		"bad kind":  {{Kind: wire.KindTodo, ID: "t1"}},
		"bad id":    {{Kind: wire.KindSession, ID: ""}},
		"too many":  tooMany,
		"duplicate": {session("s1"), session("s1")},
	} {
		t.Run(name, func(t *testing.T) {
			e.putPresence(alice, repo, "m1", items...).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
		})
	}
	for _, device := range []string{"ipad", "Phone", " mac"} {
		e.do(http.MethodPut, "/v1/repos/"+repo+"/presence", alice,
			wire.PresencePut{MachineID: "m1", Device: device, Items: []wire.PresenceItem{session("s1")}}).
			refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	}
	e.do(http.MethodPut, "/v1/repos/"+repo+"/presence", alice,
		wire.PresencePut{MachineID: "nobody", Device: wire.DeviceMac, Items: []wire.PresenceItem{session("s1")}}).
		refused(t, http.StatusForbidden, wire.CodeMachine)
	e.putPhonePresence(alice, "a b", session("s1")).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	e.putPhonePresence(dave, "p1", session("s1")).refused(t, http.StatusForbidden, wire.CodeRepo)
	e.do(http.MethodPut, "/v1/repos/"+repo+"/presence", alice, []byte(`{"machine_id":`)).
		refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	if n := e.bookRepos(); n != 0 {
		t.Fatalf("refused PUTs left %d repos in the book", n)
	}
}

func TestAPutThatCoincidesWithAnExpiryWakesTheFeed(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	e.bind(bob, "m2", repo)
	at := stamp(e.clock.Now())
	e.mustPutPresence(bob, "m2", session("s1"))
	e.mustPutPresence(alice, "m1", session("s1"))
	f := e.openFeed(carol, "", "")
	e.clock.Add(PresenceTTL - time.Second)
	e.mustPutPresence(alice, "m1", session("s1")) // a heartbeat: nothing changes
	e.clock.Add(time.Second)
	// Bob's entry expired; Alice's heartbeat says so at once, without waiting for a ping.
	e.mustPutPresence(alice, "m1", session("s1"))
	wantViewers(t, "the feed", f.nextPresence(), viewer("Alice", "m1", session("s1"), at))
}

func TestPhonePresenceNeedsNoMachine(t *testing.T) {
	e := newEnv(t)
	f := e.openFeed(carol, "", "")
	at := stamp(e.clock.Now())
	work := wire.PresenceItem{Kind: wire.KindWork, ID: "w1", Active: true}
	var p wire.Presence
	e.putPhonePresence(alice, "phone-1", work).ok(t, http.StatusOK, &p)
	want := phoneViewer("Alice", "phone-1", work, at)
	wantViewers(t, "the PUT's answer", p, want)
	wantViewers(t, "the feed", f.nextPresence(), want)
	if p.Viewers[0].Device != wire.DevicePhone {
		t.Fatalf("device %q, want %q", p.Viewers[0].Device, wire.DevicePhone)
	}

	e.putPhonePresence(alice, "phone-1").ok(t, http.StatusOK, &p)
	wantViewers(t, "after leaving", p)
	wantViewers(t, "the feed after leaving", f.nextPresence())
}

func TestAMacWithoutADeviceIsAMac(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	at := stamp(e.clock.Now())
	var p wire.Presence
	e.do(http.MethodPut, "/v1/repos/"+repo+"/presence", alice,
		[]byte(`{"machine_id":"m1","items":[{"kind":"session","id":"s1","active":false}]}`)).ok(t, http.StatusOK, &p)
	wantViewers(t, "an old Mac body", p, viewer("Alice", "m1", session("s1"), at))
	if p.Viewers[0].Device != wire.DeviceMac {
		t.Fatalf("device %q, want %q", p.Viewers[0].Device, wire.DeviceMac)
	}
	// Saying so changes nothing: the same machine, the same viewer.
	e.do(http.MethodPut, "/v1/repos/"+repo+"/presence", alice,
		wire.PresencePut{MachineID: "m1", Device: wire.DeviceMac, Items: []wire.PresenceItem{session("s1")}}).ok(t, http.StatusOK, &p)
	wantViewers(t, "the same Mac with its device", p, viewer("Alice", "m1", session("s1"), at))
}

func TestAPhoneDoesNotReplaceAMacOfTheSameID(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	at := stamp(e.clock.Now())
	e.mustPutPresence(alice, "m1", session("s1"))
	var p wire.Presence
	e.putPhonePresence(alice, "m1", session("s1")).ok(t, http.StatusOK, &p)
	wantViewers(t, "both", p, viewer("Alice", "m1", session("s1"), at), phoneViewer("Alice", "m1", session("s1"), at))
}

func TestTheNinthPhoneIsRefused(t *testing.T) {
	e := newEnv(t)
	for i := range wire.MaxPhones {
		e.putPhonePresence(alice, fmt.Sprint("p", i), session("s1")).ok(t, http.StatusOK, nil)
	}
	ninth := fmt.Sprint("p", wire.MaxPhones)
	e.putPhonePresence(alice, ninth, session("s1")).refused(t, http.StatusTooManyRequests, wire.CodeTooManyDevices)
	e.putPhonePresence(alice, "P0", session("s1")).refused(t, http.StatusTooManyRequests, wire.CodeTooManyDevices)
	e.putPhonePresence(alice, "p0 ", session("s1")).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	if p := e.srv.presence.current(repo, stamp(e.clock.Now())); len(p.Viewers) != wire.MaxPhones {
		t.Fatalf("after the refusal %d viewers, want %d", len(p.Viewers), wire.MaxPhones)
	}

	// A live phone still beats, leaving needs no room, and other accounts and Macs have their own.
	e.putPhonePresence(alice, "p0", session("s2")).ok(t, http.StatusOK, nil)
	e.putPhonePresence(alice, ninth).ok(t, http.StatusOK, nil)
	e.putPhonePresence(bob, ninth, session("s1")).ok(t, http.StatusOK, nil)
	e.bind(alice, "m1", repo)
	e.mustPutPresence(alice, "m1", session("s1"))
	e.do(http.MethodPut, "/v1/repos/acme/other/presence", alice,
		wire.PresencePut{MachineID: ninth, Device: wire.DevicePhone, Items: []wire.PresenceItem{session("s1")}}).ok(t, http.StatusOK, nil)

	// Once a phone leaves there is room again.
	e.putPhonePresence(alice, "p0").ok(t, http.StatusOK, nil)
	e.putPhonePresence(alice, ninth, session("s1")).ok(t, http.StatusOK, nil)
}

func TestAnExpiredPhoneMakesRoom(t *testing.T) {
	e := newEnv(t)
	for i := range wire.MaxPhones {
		e.putPhonePresence(alice, fmt.Sprint("p", i), session("s1")).ok(t, http.StatusOK, nil)
	}
	e.clock.Add(PresenceTTL - time.Second)
	for i := 1; i < wire.MaxPhones; i++ {
		e.putPhonePresence(alice, fmt.Sprint("p", i), session("s1")).ok(t, http.StatusOK, nil)
	}
	e.putPhonePresence(alice, "new", session("s1")).refused(t, http.StatusTooManyRequests, wire.CodeTooManyDevices)
	e.clock.Add(time.Second)
	e.putPhonePresence(alice, "new", session("s1")).ok(t, http.StatusOK, nil)
}
