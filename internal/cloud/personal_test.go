//go:build integration

package cloud

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
)

func replyPath(cid string) string { return "/v1/me/records/reply/" + cid }

// putReply writes machineID's reply to the command cid as token.
func (e *testEnv) putReply(token, machineID, cid string, r wire.Reply) response {
	e.t.Helper()
	return e.do(http.MethodPut, replyPath(cid), token, wire.ReplyPut{MachineID: machineID, Body: r})
}

// analyticsReport sends an analytics.report to Alice's m1 as Alice, with its own idempotency key.
func (e *testEnv) analyticsReport(idem string) wire.Command {
	e.t.Helper()
	return e.mustSend(alice, wire.CommandPost{Kind: wire.KindMachine, ID: "m1", Action: wire.ActionAnalyticsReport,
		Args: json.RawMessage(`{"view":"overview","period":"week"}`), IdemKey: idem})
}

// okReply is a good analytics reply to the command cid.
func okReply(cid, body string) wire.Reply {
	return wire.Reply{CommandID: cid, Kind: wire.ReplyAnalytics, Status: wire.ReplyOK, Body: json.RawMessage(body)}
}

// personalCount is how many personal records the account ownerID has stored, expired or not.
func (e *testEnv) personalCount(ownerID int64) int {
	e.t.Helper()
	var n int
	if err := e.srv.store.db.QueryRow(`SELECT COUNT(*) FROM personal_records WHERE owner_id = ?`, ownerID).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// The machine that runs an analytics.report writes its reply, and only the account that sent the
// command reads it: every other account, with or without access to the repo, gets 404.
func TestReplyIsReadOnlyByItsOwner(t *testing.T) {
	e := commandEnv(t)
	cmd := e.analyticsReport("a1")
	e.clock.Add(time.Second)
	var put wire.StoredReply
	e.putReply(alice, "m1", cmd.ID, okReply(cmd.ID, `{"hours":3}`)).ok(t, http.StatusOK, &put)

	var got wire.StoredReply
	e.do(http.MethodGet, replyPath(cmd.ID), alice, nil).ok(t, http.StatusOK, &got)
	if got.CommandID != cmd.ID || got.Kind != wire.ReplyAnalytics || got.Status != wire.ReplyOK || got.Error != "" ||
		string(got.Body) != `{"hours":3}` || got.MachineID != "m1" || !got.UpdatedAt.Equal(e.clock.Now()) {
		t.Fatalf("reply %+v", got)
	}
	if put.CommandID != got.CommandID || string(put.Body) != string(got.Body) || !put.UpdatedAt.Equal(got.UpdatedAt) {
		t.Fatalf("PUT answered %+v, GET %+v", put, got)
	}
	for _, token := range []string{bob, carol, dave} {
		e.do(http.MethodGet, replyPath(cmd.ID), token, nil).refused(t, http.StatusNotFound, wire.CodeNotFound)
	}
	e.do(http.MethodGet, replyPath("never-sent"), alice, nil).refused(t, http.StatusNotFound, wire.CodeNotFound)
}

// A teammate's session.ship_text runs on the session owner's Mac, but the reply is the
// teammate's: Bob reads it and Alice, whose Mac wrote it, does not.
func TestReplyBelongsToTheCommandsSender(t *testing.T) {
	e := commandEnv(t)
	cmd := e.mustSend(bob, wire.CommandPost{Kind: wire.KindSession, ID: "s1", Action: wire.ActionSessionShipText, IdemKey: "t1"})
	text := wire.Reply{CommandID: cmd.ID, Kind: wire.ReplyShipText, Status: wire.ReplyOK, Body: json.RawMessage(`{"title":"Fix","body":"Why"}`)}
	e.putReply(alice, "m1", cmd.ID, text).ok(t, http.StatusOK, nil)
	var got wire.StoredReply
	e.do(http.MethodGet, replyPath(cmd.ID), bob, nil).ok(t, http.StatusOK, &got)
	if got.Kind != wire.ReplyShipText || string(got.Body) != `{"title":"Fix","body":"Why"}` || got.MachineID != "m1" {
		t.Fatalf("Bob's reply %+v", got)
	}
	e.do(http.MethodGet, replyPath(cmd.ID), alice, nil).refused(t, http.StatusNotFound, wire.CodeNotFound)
}

// A machine.options reply is the sender's, like every reply, and only a machine.options command
// takes one.
func TestMachineOptionsReply(t *testing.T) {
	e := commandEnv(t)
	cmd := e.mustSend(alice, wire.CommandPost{Kind: wire.KindMachine, ID: "m1", Action: wire.ActionMachineOptions,
		Args: json.RawMessage(`{"repo":"acme/app"}`), IdemKey: "o1"})
	body := `{"tools":["claude","grok"],"models":["opus"],"efforts":{"claude":["high"]},"branches":["main"]}`
	options := wire.Reply{CommandID: cmd.ID, Kind: wire.ReplyMachineOptions, Status: wire.ReplyOK, Body: json.RawMessage(body)}
	e.putReply(alice, "m1", cmd.ID, okReply(cmd.ID, `{}`)).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	e.putReply(alice, "m1", cmd.ID, options).ok(t, http.StatusOK, nil)
	var got wire.StoredReply
	e.do(http.MethodGet, replyPath(cmd.ID), alice, nil).ok(t, http.StatusOK, &got)
	if got.Kind != wire.ReplyMachineOptions || string(got.Body) != body {
		t.Fatalf("reply %+v", got)
	}
	report := e.analyticsReport("a1")
	e.putReply(alice, "m1", report.ID, wire.Reply{CommandID: report.ID, Kind: wire.ReplyMachineOptions, Status: wire.ReplyOK,
		Body: json.RawMessage(body)}).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
}

// Only the machine that runs the command writes its reply, and only as that machine's account.
func TestReplyFromAnyOtherMachineIs403(t *testing.T) {
	e := commandEnv(t)
	e.bind(alice, "m1b", repo)
	cmd := e.analyticsReport("a1")
	for name, w := range map[string]struct{ token, machine string }{
		"the account's other machine": {alice, "m1b"},
		"a teammate's machine":        {bob, "m2"},
		"a machine not the caller's":  {bob, "m1"},
		"no such machine":             {alice, "ghost"},
	} {
		t.Run(name, func(t *testing.T) {
			e.putReply(w.token, w.machine, cmd.ID, okReply(cmd.ID, `{}`)).refused(t, http.StatusForbidden, wire.CodeMachine)
		})
	}
	e.do(http.MethodGet, replyPath(cmd.ID), alice, nil).refused(t, http.StatusNotFound, wire.CodeNotFound)
}

func TestReplyRefusals(t *testing.T) {
	e := commandEnv(t)
	report := e.analyticsReport("a1")
	shipText := e.mustSend(alice, wire.CommandPost{Kind: wire.KindSession, ID: "s1", Action: wire.ActionSessionShipText, IdemKey: "t1"})
	plain := e.mustSend(alice, message("w1", "m1"))

	e.putReply(alice, "m1", "no-such-command", okReply("no-such-command", `{}`)).refused(t, http.StatusNotFound, wire.CodeNotFound)

	asShipText := okReply(shipText.ID, `{}`)
	e.putReply(alice, "m1", shipText.ID, asShipText).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	e.putReply(alice, "m1", plain.ID, okReply(plain.ID, `{}`)).refused(t, http.StatusBadRequest, wire.CodeBadRequest)

	for name, r := range map[string]wire.Reply{
		"another command's id": okReply(shipText.ID, `{}`),
		"no command id":        okReply("", `{}`),
		"unknown kind":         {CommandID: report.ID, Kind: "diff", Status: wire.ReplyOK, Body: json.RawMessage(`{}`)},
		"unknown status":       {CommandID: report.ID, Kind: wire.ReplyAnalytics, Status: "done", Body: json.RawMessage(`{}`)},
		"ok without a body":    {CommandID: report.ID, Kind: wire.ReplyAnalytics, Status: wire.ReplyOK},
		"ok with an error":     {CommandID: report.ID, Kind: wire.ReplyAnalytics, Status: wire.ReplyOK, Error: "x", Body: json.RawMessage(`{}`)},
		"error with a body":    {CommandID: report.ID, Kind: wire.ReplyAnalytics, Status: wire.ReplyError, Error: "x", Body: json.RawMessage(`{}`)},
		"error without why":    {CommandID: report.ID, Kind: wire.ReplyAnalytics, Status: wire.ReplyError},
	} {
		t.Run(name, func(t *testing.T) {
			e.putReply(alice, "m1", report.ID, r).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
		})
	}
	e.do(http.MethodPut, replyPath(report.ID), alice, []byte(`{"machine_id":"m1","body":{}} {}`)).
		refused(t, http.StatusBadRequest, wire.CodeBadRequest)

	// Once the command has its result, its reply can no longer change.
	e.result(alice, report.ID, wire.CommandResult{Status: wire.StatusFailed, Message: "no"}).ok(t, http.StatusOK, nil)
	e.putReply(alice, "m1", report.ID, okReply(report.ID, `{}`)).refused(t, http.StatusConflict, wire.CodeAnswered)
	if n := e.personalCount(1); n != 0 {
		t.Fatalf("refused replies stored %d records", n)
	}
}

// An error reply carries its reason and no body; writing the reply again while the command is
// pending replaces it.
func TestErrorReplyAndRewrite(t *testing.T) {
	e := commandEnv(t)
	cmd := e.analyticsReport("a1")
	failed := wire.Reply{CommandID: cmd.ID, Kind: wire.ReplyAnalytics, Status: wire.ReplyError, Error: "Analytics could not be read."}
	e.putReply(alice, "m1", cmd.ID, failed).ok(t, http.StatusOK, nil)
	var got wire.StoredReply
	e.do(http.MethodGet, replyPath(cmd.ID), alice, nil).ok(t, http.StatusOK, &got)
	if got.Status != wire.ReplyError || got.Error != failed.Error || len(got.Body) != 0 {
		t.Fatalf("error reply %+v", got)
	}
	e.clock.Add(time.Minute)
	e.putReply(alice, "m1", cmd.ID, okReply(cmd.ID, `{"v":2}`)).ok(t, http.StatusOK, nil)
	e.do(http.MethodGet, replyPath(cmd.ID), alice, nil).ok(t, http.StatusOK, &got)
	if got.Status != wire.ReplyOK || string(got.Body) != `{"v":2}` || !got.UpdatedAt.Equal(e.clock.Now()) {
		t.Fatalf("rewritten reply %+v", got)
	}
	if n := e.personalCount(1); n != 1 {
		t.Fatalf("%d records after a rewrite, want 1", n)
	}
}

// A reply is at most wire.MaxBody, the same as any request.
func TestReplyOver1MiBIsRefused(t *testing.T) {
	e := commandEnv(t)
	cmd := e.analyticsReport("a1")
	body := func(n int) string { return `{"x":"` + strings.Repeat("a", n) + `"}` }
	e.putReply(alice, "m1", cmd.ID, okReply(cmd.ID, body(wire.MaxBody))).refused(t, http.StatusRequestEntityTooLarge, wire.CodeTooLarge)
	if n := e.personalCount(1); n != 0 {
		t.Fatalf("an oversized reply stored %d records", n)
	}
	e.putReply(alice, "m1", cmd.ID, okReply(cmd.ID, body(wire.MaxBody-1024))).ok(t, http.StatusOK, nil)
}

// A reply is read for wire.ReplyLife after its last write, then is gone; the next write of any
// reply forgets it.
func TestRepliesExpire(t *testing.T) {
	e := commandEnv(t)
	old := e.analyticsReport("a1")
	e.putReply(alice, "m1", old.ID, okReply(old.ID, `{}`)).ok(t, http.StatusOK, nil)
	e.clock.Add(wire.ReplyLife)
	e.do(http.MethodGet, replyPath(old.ID), alice, nil).ok(t, http.StatusOK, nil)
	e.clock.Add(time.Nanosecond)
	e.do(http.MethodGet, replyPath(old.ID), alice, nil).refused(t, http.StatusNotFound, wire.CodeNotFound)
	if n := e.personalCount(1); n != 1 {
		t.Fatalf("%d records before the next write, want the expired one still stored", n)
	}
	// Bob's write prunes Alice's expired reply too.
	cmd := e.mustSend(bob, wire.CommandPost{Kind: wire.KindSession, ID: "s1", Action: wire.ActionSessionShipText, IdemKey: "t1"})
	e.putReply(alice, "m1", cmd.ID, wire.Reply{CommandID: cmd.ID, Kind: wire.ReplyShipText, Status: wire.ReplyOK,
		Body: json.RawMessage(`{}`)}).ok(t, http.StatusOK, nil)
	if n := e.personalCount(1); n != 0 {
		t.Fatalf("%d of Alice's records after a write, want the expired one forgotten", n)
	}
	if n := e.personalCount(2); n != 1 {
		t.Fatalf("Bob has %d records, want 1", n)
	}
}

// An account keeps its newest wire.MaxReplies replies: one more drops its oldest, and never
// another account's.
func TestRepliesKeepTheNewestPerAccount(t *testing.T) {
	e := commandEnv(t)
	bobs := e.mustSend(bob, wire.CommandPost{Kind: wire.KindSession, ID: "s1", Action: wire.ActionSessionShipText, IdemKey: "t1"})
	e.putReply(alice, "m1", bobs.ID, wire.Reply{CommandID: bobs.ID, Kind: wire.ReplyShipText, Status: wire.ReplyOK,
		Body: json.RawMessage(`{}`)}).ok(t, http.StatusOK, nil)
	var ids []string
	for i := range wire.MaxReplies + 1 {
		e.clock.Add(time.Second)
		cmd := e.analyticsReport(fmt.Sprint("a", i))
		e.putReply(alice, "m1", cmd.ID, okReply(cmd.ID, `{}`)).ok(t, http.StatusOK, nil)
		ids = append(ids, cmd.ID)
	}
	if n := e.personalCount(1); n != wire.MaxReplies {
		t.Fatalf("Alice has %d records, want %d", n, wire.MaxReplies)
	}
	e.do(http.MethodGet, replyPath(ids[0]), alice, nil).refused(t, http.StatusNotFound, wire.CodeNotFound)
	for _, cid := range []string{ids[1], ids[len(ids)-1]} {
		e.do(http.MethodGet, replyPath(cid), alice, nil).ok(t, http.StatusOK, nil)
	}
	e.do(http.MethodGet, replyPath(bobs.ID), bob, nil).ok(t, http.StatusOK, nil)
}

// A reply is never part of a repo: it is not in the repo's records, takes no seq, and no feed
// streams it.
func TestRepliesAreNotInAnyRepoFeed(t *testing.T) {
	e := commandEnv(t)
	before, err := e.srv.store.counter(t.Context(), repo, recordSeq)
	if err != nil {
		t.Fatal(err)
	}
	machine := e.openFeed(alice, "machine_id=m1", "")
	reader := e.openFeed(carol, "", "")
	cmd := e.analyticsReport("a1")
	if got := machine.nextCommand(wire.EventCommand); got.ID != cmd.ID {
		t.Fatalf("machine feed got command %+v", got)
	}
	e.putReply(alice, "m1", cmd.ID, okReply(cmd.ID, `{"secret":"figures"}`)).ok(t, http.StatusOK, nil)
	after, err := e.srv.store.counter(t.Context(), repo, recordSeq)
	if err != nil || after != before {
		t.Fatalf("repo seq %d after the reply, want %d (%v)", after, before, err)
	}
	// The next event either feed sees is the record written after the reply.
	rec := e.mustPut(alice, "m1", wire.KindTodo, "t9", 1, `{}`)
	for name, f := range map[string]*feed{"machine": machine, "reader": reader} {
		if got := f.nextRecord(); got.Seq != rec.Seq {
			t.Fatalf("%s feed: record %+v, want seq %d", name, got, rec.Seq)
		}
	}
	var page wire.RecordPage
	e.do(http.MethodGet, "/v1/repos/"+repo+"/records", alice, nil).ok(t, http.StatusOK, &page)
	for _, r := range page.Records {
		if strings.Contains(string(r.Body), "secret") || r.ID == cmd.ID {
			t.Fatalf("the repo's records hold the reply: %+v", r)
		}
	}
}
