package conformance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/nickreck/guild/cloudapi/wire"
)

func testSignIn(t *testing.T, start Start) {
	c := newCloud(t, start, idleFeed)
	var me wire.Me
	c.want(http.StatusOK, request{token: alice, method: http.MethodGet, path: "/v1/me"}, &me)
	if me != (wire.Me{Login: "alice", ID: 1}) {
		t.Errorf("GET /v1/me: %+v, want alice 1", me)
	}
	c.refused(http.StatusUnauthorized, wire.CodeGitHub, request{token: noToken, method: http.MethodGet, path: "/v1/me"})
	c.refused(http.StatusUnauthorized, wire.CodeGitHub, request{token: " ", method: http.MethodGet, path: "/v1/me"})
	c.refused(http.StatusUnauthorized, wire.CodeGitHub, request{token: "tok-unknown", method: http.MethodGet, path: "/v1/me"})
}

func testMachines(t *testing.T, start Start) {
	c := newCloud(t, start, idleFeed)
	bind := func(token string, b wire.MachineBind) request {
		return request{token: token, method: http.MethodPost, path: "/v1/machines", body: b}
	}

	var m wire.Machine
	c.want(http.StatusOK, bind(alice, wire.MachineBind{MachineID: "m1", Name: "  Alice's Mac ", Repos: []string{"Acme/App", "acme/app", "acme/site"}}), &m)
	if m.MachineID != "m1" || m.Name != "Alice's Mac" || !slices.Equal(m.Repos, []string{"acme/app", "acme/site"}) || m.LastSeenAt.IsZero() {
		t.Errorf("bound %+v, want m1 named Alice's Mac syncing acme/app and acme/site once each, just seen", m)
	}
	c.want(http.StatusOK, bind(alice, wire.MachineBind{MachineID: "m0"}), &m)
	if m.Name != "m0" || m.Repos == nil || len(m.Repos) != 0 {
		t.Errorf("bound with no name or repos: %+v, want the id as its name and an empty list", m)
	}

	var ms []wire.Machine
	c.want(http.StatusOK, request{token: alice, method: http.MethodGet, path: "/v1/machines"}, &ms)
	if names := machineNames(ms); !slices.Equal(names, []string{"Alice's Mac", "m0"}) {
		t.Errorf("GET /v1/machines: %v, want Alice's Mac then m0 (by name)", names)
	}

	c.want(http.StatusOK, bind(alice, wire.MachineBind{MachineID: "m1", Name: "Renamed", Repos: []string{"acme/app"}}), &m)
	if m.Name != "Renamed" || !slices.Equal(m.Repos, []string{"acme/app"}) {
		t.Errorf("bound again: %+v, want the new name and repos", m)
	}

	c.refused(http.StatusConflict, wire.CodeMachine, bind(bob, wire.MachineBind{MachineID: "m1"}))
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, bind(bob, wire.MachineBind{MachineID: "bad id"}))
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, bind(bob, wire.MachineBind{MachineID: "m2", Repos: []string{"no-slash"}}))
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, request{token: bob, method: http.MethodPost, path: "/v1/machines", body: "{"})
	c.refused(http.StatusUnauthorized, wire.CodeGitHub, bind(noToken, wire.MachineBind{MachineID: "m2"}))

	got, raw := c.do(request{token: bob, method: http.MethodGet, path: "/v1/machines"})
	if got != http.StatusOK || string(bytes.TrimSpace(raw)) != "[]" {
		t.Errorf("GET /v1/machines with none bound: %d %s, want 200 []", got, raw)
	}
}

func machineNames(ms []wire.Machine) []string {
	names := make([]string, len(ms))
	for i, m := range ms {
		names[i] = m.Name
	}
	return names
}

// Reads need pull access to the repo and writes push access; the sign-in comes first.
func testRepoAccess(t *testing.T, start Start) {
	c := newCloud(t, start, idleFeed)
	c.bind(alice, "m1", repo)
	c.put(alice, "m1", wire.KindWork, "w1", 1, `{}`)
	c.bind(carol, "c1", repo)
	records := request{method: http.MethodGet, path: repoPath("records")}
	write := putRecord(carol, wire.KindWork, "w2", wire.RecordPut{MachineID: "c1", Version: 1, Body: []byte(`{}`)})

	withToken := func(r request, token string) request {
		r.token = token
		return r
	}
	c.refused(http.StatusUnauthorized, wire.CodeGitHub, withToken(records, noToken))
	c.refused(http.StatusUnauthorized, wire.CodeGitHub, withToken(records, "tok-unknown"))
	c.refused(http.StatusForbidden, wire.CodeRepo, withToken(records, dave))
	c.refused(http.StatusForbidden, wire.CodeRepo, request{token: alice, method: http.MethodGet, path: "/v1/repos/acme/unseen/records"})
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, request{token: alice, method: http.MethodGet, path: "/v1/repos/acme/bad%20name/records"})
	c.refused(http.StatusForbidden, wire.CodeRepo, request{token: dave, method: http.MethodGet, path: feedPath("")})
	c.refused(http.StatusForbidden, wire.CodeRepo, request{token: dave, method: http.MethodGet, path: repoPath("commands", "c1")})
	c.want(http.StatusOK, withToken(records, carol), nil)

	c.refused(http.StatusForbidden, wire.CodeRepo, write)
	c.refused(http.StatusForbidden, wire.CodeRepo, request{token: carol, method: http.MethodPost, path: repoPath("commands"), body: message("w1", "k1")})
	c.refused(http.StatusForbidden, wire.CodeRepo, result(carol, "c1", wire.CommandResult{Status: wire.StatusDone}))
	c.refused(http.StatusUnauthorized, wire.CodeGitHub, withToken(write, noToken))
}

func testRecords(t *testing.T, start Start) {
	c := newCloud(t, start, idleFeed)
	c.bind(alice, "m1", repo)
	c.bind(bob, "m2", repo)

	first := c.put(alice, "m1", wire.KindWork, "w1", 10, `{"title":"one"}`)
	if first.Kind != wire.KindWork || first.ID != "w1" || first.MachineID != "m1" || first.Login != "alice" ||
		first.Version != 10 || first.Deleted || first.Seq != 1 || first.UpdatedAt.IsZero() || !sameJSON(first.Body, `{"title":"one"}`) {
		t.Errorf("first write: %+v", first)
	}
	if same := c.put(alice, "m1", wire.KindWork, "w1", 10, `{"title":"ignored"}`); same.Seq != 1 || !sameJSON(same.Body, `{"title":"one"}`) {
		t.Errorf("a write at the stored version: %+v, want the stored record unchanged", same)
	}
	if older := c.put(alice, "m1", wire.KindWork, "w1", 5, `{"title":"older"}`); older.Seq != 1 || older.Version != 10 {
		t.Errorf("a write below the stored version: %+v, want the stored record unchanged", older)
	}
	if newer := c.put(alice, "m1", wire.KindWork, "w1", 11, `{"title":"two"}`); newer.Seq != 2 || !sameJSON(newer.Body, `{"title":"two"}`) {
		t.Errorf("a newer write: %+v, want seq 2 and the new body", newer)
	}
	chat := c.put(bob, "m2", wire.KindChat, "s1/0", 1, `{"text":"hi"}`)
	if chat.Seq != 3 || chat.ID != "s1/0" {
		t.Errorf("a chat record with a slash in its id: %+v", chat)
	}
	var gone wire.Record
	c.want(http.StatusOK, putRecord(alice, wire.KindSession, "s9", wire.RecordPut{MachineID: "m1", Version: 1, Deleted: true, Body: []byte(`{"secret":1}`)}), &gone)
	if !gone.Deleted || gone.Seq != 4 || string(gone.Body) != "null" {
		t.Errorf("a deleted record: %+v, want it deleted with a null body", gone)
	}

	put := func(token, machineID, kind, id, body string) request {
		return putRecord(token, kind, id, wire.RecordPut{MachineID: machineID, Version: 20, Body: []byte(body)})
	}
	c.refused(http.StatusConflict, wire.CodeNotOwner, put(bob, "m2", wire.KindWork, "w1", `{}`))
	c.refused(http.StatusForbidden, wire.CodeMachine, put(bob, "m1", wire.KindWork, "w5", `{}`))
	c.refused(http.StatusForbidden, wire.CodeMachine, put(bob, "nope", wire.KindWork, "w5", `{}`))
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, put(alice, "m1", "nonsense", "x", `{}`))
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, put(alice, "m1", wire.KindWork, "w1", `[1]`))
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, putRecord(alice, wire.KindWork, "w1", wire.RecordPut{MachineID: "m1", Body: []byte(`{}`)}))
	c.refused(http.StatusBadRequest, wire.CodeBadRequest, request{token: alice, method: http.MethodPut, path: repoPath("records", wire.KindWork, "w1"), body: "{"})
	c.refused(http.StatusRequestEntityTooLarge, wire.CodeTooLarge, request{token: alice, method: http.MethodPut, path: repoPath("records", wire.KindWork, "w1"),
		body: bytes.Repeat([]byte(" "), wire.MaxBody+1)})

	var page wire.RecordPage
	c.want(http.StatusOK, request{token: carol, method: http.MethodGet, path: repoPath("records") + "?after=0&limit=2"}, &page)
	if ids := recordIDs(page.Records); !slices.Equal(ids, []string{"w1", "s1/0"}) || page.Next != 3 {
		t.Errorf("the first page: %v next %d, want w1 and s1/0 (w1's first write was replaced) and next 3", ids, page.Next)
	}
	c.want(http.StatusOK, request{token: alice, method: http.MethodGet, path: repoPath("records") + "?after=3"}, &page)
	if ids := recordIDs(page.Records); !slices.Equal(ids, []string{"s9"}) || page.Next != 4 {
		t.Errorf("after 3: %v next %d, want s9 and next 4", ids, page.Next)
	}
	page = wire.RecordPage{}
	c.want(http.StatusOK, request{token: alice, method: http.MethodGet, path: repoPath("records") + "?after=4"}, &page)
	if page.Records == nil || len(page.Records) != 0 || page.Next != 4 {
		t.Errorf("past the end: %+v, want an empty list of records and next 4", page)
	}
	for _, q := range []string{"?after=-1", "?after=x", "?limit=0", fmt.Sprintf("?limit=%d", wire.MaxRecordPage+1), "?limit=x"} {
		c.refused(http.StatusBadRequest, wire.CodeBadRequest, request{token: alice, method: http.MethodGet, path: repoPath("records") + q})
	}
}

// sameJSON reports whether raw is the JSON value want, whatever its spacing.
func sameJSON(raw json.RawMessage, want string) bool {
	var a, b any
	return json.Unmarshal(raw, &a) == nil && json.Unmarshal([]byte(want), &b) == nil && reflect.DeepEqual(a, b)
}

func recordIDs(recs []wire.Record) []string {
	ids := make([]string, len(recs))
	for i, r := range recs {
		ids[i] = r.ID
	}
	return ids
}
