package conformance

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/cloudapi/wire"
)

// A feed starts with the presence, replays the records after its Last-Event-ID (none without
// one), then streams every record written, each with its seq as the event id.
func testFeed(t *testing.T, start Start) {
	c := newCloud(t, start, idleFeed)
	c.bind(alice, "m1", repo)
	c.bind(bob, "m2", repo)
	c.put(alice, "m1", wire.KindWork, "w1", 1, `{"title":"one"}`)

	replay := c.openFeed(alice, "m1", "0")
	var p wire.Presence
	replay.expect(wire.EventPresence, &p)
	if p.Viewers == nil || len(p.Viewers) != 0 {
		t.Errorf("the first presence of a repo nobody looks at: %+v, want an empty list of viewers", p)
	}
	var rec wire.Record
	if ev := replay.expect(wire.EventRecord, &rec); ev.id != "1" || rec.ID != "w1" || rec.Seq != 1 || !sameJSON(rec.Body, `{"title":"one"}`) {
		t.Errorf("the replayed record: id %q %+v, want w1 with event id 1", ev.id, rec)
	}

	live := c.openFeed(carol, "", "")
	live.expect(wire.EventPresence, &p)
	c.put(bob, "m2", wire.KindTodo, "t1", 1, `{"text":"two"}`)
	for name, f := range map[string]*feed{"the replaying feed": replay, "the feed with no Last-Event-ID": live} {
		if ev := f.expect(wire.EventRecord, &rec); ev.id != "2" || rec.ID != "t1" || rec.Login != "bob" {
			t.Errorf("%s: id %q %+v, want t1 with event id 2", name, ev.id, rec)
		}
	}

	c.refused(http.StatusForbidden, wire.CodeMachine, request{token: alice, method: http.MethodGet, path: feedPath("m2")})
	c.refused(http.StatusForbidden, wire.CodeMachine, request{token: alice, method: http.MethodGet, path: feedPath("ghost")})
	for _, last := range []string{"x", "-1"} {
		c.refused(http.StatusBadRequest, wire.CodeBadRequest, request{token: alice, method: http.MethodGet, path: feedPath(""),
			header: http.Header{"Last-Event-Id": {last}}})
	}
	c.refused(http.StatusUnauthorized, wire.CodeGitHub, request{token: noToken, method: http.MethodGet, path: feedPath("")})
}

// An idle feed sends a ping comment every ping interval.
func testFeedPing(t *testing.T, start Start) {
	c := newCloud(t, start, 50*time.Millisecond)
	f := c.openFeed(carol, "", "")
	var p wire.Presence
	f.expect(wire.EventPresence, &p)
	f.ping()
}

// A presence PUT replaces what the machine shows of the repo and answers the repo's presence,
// which every feed gets whenever it changes.
func testPresence(t *testing.T, start Start) {
	c := newCloud(t, start, idleFeed)
	c.bind(alice, "m1", repo)
	c.bind(bob, "m2", repo)
	f := c.openFeed(carol, "", "")
	var p wire.Presence
	f.expect(wire.EventPresence, &p)
	put := func(token string, in wire.PresencePut) request {
		return request{token: token, method: http.MethodPut, path: repoPath("presence"), body: in}
	}
	work := []wire.PresenceItem{{Kind: wire.KindWork, ID: "w1", Active: true}}

	var first wire.Presence
	c.want(http.StatusOK, put(alice, wire.PresencePut{MachineID: "m1", Items: work}), &first)
	if len(first.Viewers) != 1 {
		t.Fatalf("presence after Alice's PUT: %+v, want one viewer", first)
	}
	if v := first.Viewers[0]; v.Login != "alice" || v.MachineID != "m1" || v.Device != wire.DeviceMac || v.Kind != wire.KindWork ||
		v.ID != "w1" || !v.Active || v.Since.IsZero() {
		t.Errorf("Alice's viewer: %+v, want alice's Mac m1 active in work w1", v)
	}
	f.expect(wire.EventPresence, &p)
	if !samePresence(p, first) {
		t.Errorf("the feed's presence %+v, want %+v", p, first)
	}

	var again wire.Presence
	c.want(http.StatusOK, put(alice, wire.PresencePut{MachineID: "m1", Device: wire.DeviceMac, Items: work}), &again)
	if !samePresence(again, first) {
		t.Errorf("a heartbeat changed the presence: %+v, want %+v (the same Since)", again, first)
	}
	f.quiet()

	var both wire.Presence
	c.want(http.StatusOK, put(carol, wire.PresencePut{MachineID: "phone-1", Device: wire.DevicePhone,
		Items: []wire.PresenceItem{{Kind: wire.KindSession, ID: "s1"}}}), &both)
	if len(both.Viewers) != 2 || both.Viewers[0].Kind != wire.KindSession || both.Viewers[0].Device != wire.DevicePhone ||
		both.Viewers[1].Login != "alice" {
		t.Errorf("presence with Carol's phone: %+v, want her session first (by kind), then Alice's work", both)
	}
	f.expect(wire.EventPresence, &p)
	if !samePresence(p, both) {
		t.Errorf("the feed's presence %+v, want %+v", p, both)
	}

	var left wire.Presence
	c.want(http.StatusOK, put(alice, wire.PresencePut{MachineID: "m1", Items: nil}), &left)
	if len(left.Viewers) != 1 || left.Viewers[0].Login != "carol" {
		t.Errorf("presence after Alice showed nothing: %+v, want Carol's phone alone", left)
	}
	f.expect(wire.EventPresence, &p)
	if !samePresence(p, left) {
		t.Errorf("the feed's presence %+v, want %+v", p, left)
	}

	c.refused(http.StatusForbidden, wire.CodeMachine, put(alice, wire.PresencePut{MachineID: "m2", Items: work}))
	c.refused(http.StatusForbidden, wire.CodeMachine, put(carol, wire.PresencePut{MachineID: "phone-1", Items: work}))
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, put(alice, wire.PresencePut{MachineID: "m1",
		Items: []wire.PresenceItem{{Kind: wire.KindTodo, ID: "t1"}}}))
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, put(alice, wire.PresencePut{MachineID: "m1", Device: "tv"}))
	c.refused(http.StatusForbidden, wire.CodeRepo, put(dave, wire.PresencePut{MachineID: "phone-2", Device: wire.DevicePhone, Items: work}))
}

func samePresence(a, b wire.Presence) bool {
	if len(a.Viewers) != len(b.Viewers) {
		return false
	}
	for i, x := range a.Viewers {
		y := b.Viewers[i]
		if x.Login != y.Login || x.MachineID != y.MachineID || x.Device != y.Device || x.Kind != y.Kind || x.ID != y.ID ||
			x.Active != y.Active || !x.Since.Equal(y.Since) {
			return false
		}
	}
	return true
}

// A command goes to the machine that owns its target: on its feed, pending ones first when the
// feed opens. The first result wins, and every feed of the repo gets it.
func testCommands(t *testing.T, start Start) {
	c := newCloud(t, start, idleFeed)
	c.bind(alice, "m1", repo)
	c.bind(bob, "m2", repo)
	c.put(alice, "m1", wire.KindWork, "w1", 1, `{}`)
	c.put(alice, "m1", wire.KindWork, "w9", 1, `{}`)
	c.want(http.StatusOK, putRecord(alice, wire.KindWork, "w9", wire.RecordPut{MachineID: "m1", Version: 2, Deleted: true}), nil)
	runner := c.openFeed(alice, "m1", "")
	reader := c.openFeed(carol, "", "")
	var p wire.Presence
	runner.expect(wire.EventPresence, &p)
	reader.expect(wire.EventPresence, &p)

	cmd := c.newCommand(bob, message("w1", "k1"))
	if cmd.Kind != wire.KindWork || cmd.TargetID != "w1" || cmd.Action != wire.ActionWorkMessage || cmd.Login != "bob" ||
		!sameJSON(cmd.Args, `{"text":"hello"}`) || cmd.Message != "" || cmd.CreatedAt.IsZero() {
		t.Errorf("the new command: %+v", cmd)
	}
	if got, same := c.sendCommand(bob, message("w1", "k1")); got != http.StatusOK || same.ID != cmd.ID {
		t.Errorf("the same idempotency key again: %d %+v, want 200 and command %s", got, same, cmd.ID)
	}
	other := c.newCommand(alice, message("w1", "k1")) // another account's key is its own

	var sent wire.Command
	for _, want := range []string{cmd.ID, other.ID} {
		if runner.expect(wire.EventCommand, &sent); sent.ID != want || sent.Status != wire.StatusPending {
			t.Errorf("the runner's command: %+v, want pending %s", sent, want)
		}
	}
	reader.quiet()
	later := c.openFeed(alice, "m1", "")
	later.expect(wire.EventPresence, &p)
	for _, want := range []string{cmd.ID, other.ID} {
		if later.expect(wire.EventCommand, &sent); sent.ID != want {
			t.Errorf("a feed opened later: command %s, want the pending %s, oldest first", sent.ID, want)
		}
	}

	var got wire.Command
	c.want(http.StatusOK, request{token: carol, method: http.MethodGet, path: repoPath("commands", cmd.ID)}, &got)
	if got.ID != cmd.ID || got.Status != wire.StatusPending {
		t.Errorf("GET the command: %+v", got)
	}
	c.refused(http.StatusNotFound, wire.CodeNotFound, request{token: alice, method: http.MethodGet, path: repoPath("commands", "nope")})

	c.refused(http.StatusNotFound, wire.CodeNotFound, request{token: bob, method: http.MethodPost, path: repoPath("commands"), body: message("w2", "k2")})
	c.refused(http.StatusNotFound, wire.CodeNotFound, request{token: bob, method: http.MethodPost, path: repoPath("commands"), body: message("w9", "k2")})
	refusedPost := func(post wire.CommandPost) {
		t.Helper()
		c.refused(http.StatusBadRequest, wire.CodeBadRequest, request{token: bob, method: http.MethodPost, path: repoPath("commands"), body: post})
	}
	refusedPost(message("w1", ""))
	refusedPost(message("w1", strings.Repeat("k", wire.MaxIdemKey+1)))
	refusedPost(wire.CommandPost{Kind: wire.KindWork, ID: "w1", Action: "work.nonsense", IdemKey: "k3"})
	refusedPost(wire.CommandPost{Kind: wire.KindTodo, ID: "w1", Action: wire.ActionWorkMessage, Args: []byte(`{"text":"x"}`), IdemKey: "k3"})
	refusedPost(wire.CommandPost{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkMessage, Args: []byte(`{"text":""}`), IdemKey: "k3"})

	skip := wire.CommandPost{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkPieceSkip, Args: []byte(`{"piece":"p1"}`), IdemKey: "skip"}
	c.refused(http.StatusForbidden, wire.CodeOwnerOnly, request{token: bob, method: http.MethodPost, path: repoPath("commands"), body: skip})
	c.newCommand(alice, skip)
	runner.expect(wire.EventCommand, &sent)

	c.refused(http.StatusForbidden, wire.CodeMachine, result(bob, cmd.ID, wire.CommandResult{Status: wire.StatusDone}))
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, result(alice, cmd.ID, wire.CommandResult{Status: wire.StatusPending}))
	c.refused(http.StatusNotFound, wire.CodeNotFound, result(alice, "nope", wire.CommandResult{Status: wire.StatusDone}))

	var done wire.Command
	c.want(http.StatusOK, result(alice, cmd.ID, wire.CommandResult{Status: wire.StatusDone, Message: "sent", WorkID: "w7"}), &done)
	if done.ID != cmd.ID || done.Status != wire.StatusDone || done.Message != "sent" || done.WorkID != "w7" {
		t.Errorf("the answered command: %+v", done)
	}
	for name, f := range map[string]*feed{"the runner": runner, "a reader": reader} {
		if f.expect(wire.EventCommandResult, &got); got.ID != cmd.ID || got.Status != wire.StatusDone || got.Message != "sent" {
			t.Errorf("%s's command result: %+v", name, got)
		}
	}

	c.refused(http.StatusConflict, wire.CodeAnswered, result(alice, cmd.ID, wire.CommandResult{Status: wire.StatusFailed, Message: "late"}))
	c.want(http.StatusOK, request{token: alice, method: http.MethodGet, path: repoPath("commands", cmd.ID)}, &got)
	if got.Status != wire.StatusDone || got.Message != "sent" {
		t.Errorf("after a second result: %+v, want the first one kept", got)
	}
	if got, same := c.sendCommand(bob, message("w1", "k1")); got != http.StatusOK || same.Status != wire.StatusDone {
		t.Errorf("the idempotency key once answered: %d %+v, want 200 and the answered command", got, same)
	}
}

// A machine command goes to one of the sender's own machines that syncs the repo.
func testMachineCommands(t *testing.T, start Start) {
	c := newCloud(t, start, idleFeed)
	c.bind(alice, "m1", repo)
	c.bind(alice, "m3")
	c.bind(bob, "m2", repo)
	runner := c.openFeed(alice, "m1", "")
	var p wire.Presence
	runner.expect(wire.EventPresence, &p)
	options := func(machineID string) wire.CommandPost {
		return wire.CommandPost{Kind: wire.KindMachine, ID: machineID, Action: wire.ActionMachineOptions, IdemKey: "o-" + machineID}
	}

	cmd := c.newCommand(alice, options("m1"))
	if cmd.Kind != wire.KindMachine || cmd.TargetID != "m1" {
		t.Errorf("the machine command: %+v, want target m1", cmd)
	}
	var sent wire.Command
	if runner.expect(wire.EventCommand, &sent); sent.ID != cmd.ID {
		t.Errorf("the machine's command %+v, want %s", sent, cmd.ID)
	}
	for _, r := range []struct {
		token, machine string
	}{{alice, "m3"}, {bob, "m1"}, {alice, "ghost"}} {
		c.refused(http.StatusForbidden, wire.CodeMachine, request{token: r.token, method: http.MethodPost, path: repoPath("commands"), body: options(r.machine)})
	}
}
