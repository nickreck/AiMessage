package conformance

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/nickreck/guild/cloudapi/wire"
)

// A phone registers for a repo's push notifications with read access, at most wire.MaxPhones
// phones per account and repo.
func testPush(t *testing.T, start Start) {
	c := newCloud(t, start, idleFeed)
	token := strings.Repeat("ab", 32)
	device := func(id string) wire.PushDevice {
		return wire.PushDevice{DeviceID: id, Token: token + id[len(id)-1:] + "0", Environment: wire.PushSandbox}
	}
	put := func(who, path string, d wire.PushDevice) request {
		return request{token: who, method: http.MethodPut, path: repoPath("push", path), body: d}
	}
	remove := func(who, path string) request {
		return request{token: who, method: http.MethodDelete, path: repoPath("push", path)}
	}

	for i := 1; i <= wire.MaxPhones; i++ {
		id := fmt.Sprintf("p%d", i)
		c.want(http.StatusNoContent, put(carol, id, device(id)), nil)
	}
	c.want(http.StatusNoContent, put(carol, "p1", wire.PushDevice{DeviceID: "p1", Token: token, Environment: wire.PushProduction, Teammates: true}), nil)
	c.refused(http.StatusTooManyRequests, wire.CodeTooManyDevices, put(carol, "p9", device("p9")))
	c.want(http.StatusNoContent, remove(carol, "p8"), nil)
	c.want(http.StatusNoContent, put(carol, "p9", device("p9")), nil)
	c.want(http.StatusNoContent, remove(carol, "never"), nil)

	c.refused(http.StatusBadRequest, wire.CodeBadRequest, put(carol, "p2", device("p3")))
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, put(carol, "p2", wire.PushDevice{DeviceID: "p2", Token: "zz", Environment: wire.PushSandbox}))
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, put(carol, "p2", wire.PushDevice{DeviceID: "p2", Token: token, Environment: "staging"}))
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, remove(carol, "bad%20id"))
	c.refused(http.StatusForbidden, wire.CodeRepo, put(dave, "d1", device("d1")))
	c.refused(http.StatusForbidden, wire.CodeRepo, remove(dave, "d1"))
	c.refused(http.StatusUnauthorized, wire.CodeGitHub, put(noToken, "d1", device("d1")))
}

// The machine that runs a command which asks for a reply writes it while the command is pending,
// and only the account that sent the command may read it.
func testReplies(t *testing.T, start Start) {
	c := newCloud(t, start, idleFeed)
	c.bind(alice, "m1", repo)
	c.bind(bob, "m2", repo)
	c.put(alice, "m1", wire.KindSession, "s1", 1, `{}`)
	cmd := c.newCommand(bob, wire.CommandPost{Kind: wire.KindSession, ID: "s1", Action: wire.ActionSessionShipText, IdemKey: "r1"})
	path := "/v1/me/records/reply/" + cmd.ID
	reply := func(body string) wire.Reply {
		return wire.Reply{CommandID: cmd.ID, Kind: wire.ReplyShipText, Status: wire.ReplyOK, Body: []byte(body)}
	}
	put := func(who, machineID string, r wire.Reply) request {
		return request{token: who, method: http.MethodPut, path: "/v1/me/records/reply/" + r.CommandID, body: wire.ReplyPut{MachineID: machineID, Body: r}}
	}

	var stored wire.StoredReply
	c.want(http.StatusOK, put(alice, "m1", reply(`{"text":"first"}`)), &stored)
	c.want(http.StatusOK, put(alice, "m1", reply(`{"text":"second"}`)), &stored)
	if stored.MachineID != "m1" || stored.CommandID != cmd.ID || !sameJSON(stored.Body, `{"text":"second"}`) || stored.UpdatedAt.IsZero() {
		t.Errorf("the stored reply: %+v", stored)
	}
	var got wire.StoredReply
	c.want(http.StatusOK, request{token: bob, method: http.MethodGet, path: path}, &got)
	if got.MachineID != "m1" || got.Kind != wire.ReplyShipText || got.Status != wire.ReplyOK || !sameJSON(got.Body, `{"text":"second"}`) ||
		!got.UpdatedAt.Equal(stored.UpdatedAt) {
		t.Errorf("the sender's reply: %+v, want %+v", got, stored)
	}
	c.refused(http.StatusNotFound, wire.CodeNotFound, request{token: alice, method: http.MethodGet, path: path})
	c.refused(http.StatusNotFound, wire.CodeNotFound, request{token: bob, method: http.MethodGet, path: "/v1/me/records/reply/nope"})
	c.refused(http.StatusUnauthorized, wire.CodeGitHub, request{token: noToken, method: http.MethodGet, path: path})

	c.refused(http.StatusForbidden, wire.CodeMachine, put(bob, "m2", reply(`{}`)))
	c.refused(http.StatusForbidden, wire.CodeMachine, put(alice, "m2", reply(`{}`)))
	options := reply(`{}`)
	options.Kind = wire.ReplyMachineOptions
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, put(alice, "m1", options))
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, request{token: alice, method: http.MethodPut, path: "/v1/me/records/reply/other",
		body: wire.ReplyPut{MachineID: "m1", Body: reply(`{}`)}})
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, put(alice, "m1", wire.Reply{CommandID: cmd.ID, Kind: wire.ReplyShipText, Status: wire.ReplyOK}))
	unknown := reply(`{}`)
	unknown.CommandID = "nope"
	c.refused(http.StatusNotFound, wire.CodeNotFound, put(alice, "m1", unknown))

	c.want(http.StatusOK, result(alice, cmd.ID, wire.CommandResult{Status: wire.StatusDone}), nil)
	c.refused(http.StatusConflict, wire.CodeAnswered, put(alice, "m1", reply(`{"text":"late"}`)))
}

// A signed-in Mac reports its usage counts, and nothing beyond the fields the report defines.
func testTelemetry(t *testing.T, start Start) {
	c := newCloud(t, start, idleFeed)
	c.bind(alice, "m1")
	report := func(machineID string) wire.Telemetry {
		return wire.Telemetry{MachineID: machineID, AppVersion: "3.0.0", OSVersion: "15.2", Arch: "arm64", Audience: "engineer",
			Agents: []string{"claude"}, Projects: 2, SyncedProjects: 1, Month: "2026-12", CostMicros: 5, CostByTool: map[string]int64{"claude": 5}}
	}
	put := func(who string, body any) request {
		return request{token: who, method: http.MethodPut, path: "/v1/telemetry", body: body}
	}

	c.want(http.StatusNoContent, put(alice, report("m1")), nil)
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, put(alice, `{"machine_id":"m1","month":"2026-12","path":"/Users/alice"}`))
	bad := report("m1")
	bad.Month = "December"
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, put(alice, bad))
	c.refused(http.StatusForbidden, wire.CodeMachine, put(bob, report("m1")))
	c.refused(http.StatusUnauthorized, wire.CodeGitHub, put(noToken, report("m1")))
}
