//go:build integration

package daemon

import (
	"fmt"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/github"
	"github.com/nickreck/guild/internal/recap"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
)

// GET /v1/sessions?closed=1 lists closed tasks only: no work item, no work agent role, newest
// first, at most limit of them. Without the parameter the open list is unchanged.
func TestListClosedTasks(t *testing.T) {
	h := newHarness(t)
	base := time.Now().Add(-time.Hour).Truncate(time.Second)
	add := func(id string, mins int, closed bool, role, workID string) {
		t.Helper()
		sess := store.Session{ID: id, Name: id, Tool: "claude", Status: sessions.StatusFinished,
			StartedAt: base.Add(time.Duration(mins) * time.Minute), StateAt: base, Closed: closed, Role: role, WorkID: workID}
		if err := h.srv.store.SaveSession(sess); err != nil {
			t.Fatal(err)
		}
	}
	add("old", 1, true, "", "")
	add("quick", 2, true, sessions.RoleQuick, "")
	add("new", 3, true, "", "")
	add("manager", 4, true, sessions.RoleManager, "w1")
	add("worker", 5, true, sessions.RoleWorker, "w1")
	add("reviewer", 6, true, sessions.RoleReviewer, "")
	add("linked", 7, true, "", "w2")
	add("open", 8, false, "", "")

	ids := func(list SessionList) []string {
		out := []string{}
		for _, r := range list.Sessions {
			out = append(out, r.ID)
		}
		return out
	}
	var closed SessionList
	h.want(200, "GET", "/v1/sessions?closed=1", nil, &closed)
	if got := fmt.Sprint(ids(closed)); got != "[new quick old]" {
		t.Fatalf("closed tasks = %s, want [new quick old]", got)
	}
	for _, r := range closed.Sessions {
		if !r.Closed {
			t.Fatalf("%s listed as closed but is open", r.ID)
		}
	}
	var limited SessionList
	h.want(200, "GET", "/v1/sessions?closed=1&limit=2", nil, &limited)
	if got := fmt.Sprint(ids(limited)); got != "[new quick]" {
		t.Fatalf("limit=2 gave %s", got)
	}
	h.want(400, "GET", "/v1/sessions?closed=1&limit=0", nil, nil)
	h.want(400, "GET", "/v1/sessions?closed=1&limit=many", nil, nil)

	var open SessionList
	h.want(200, "GET", "/v1/sessions", nil, &open)
	if got := fmt.Sprint(ids(open)); got != "[open]" {
		t.Fatalf("open list changed: %s", got)
	}
	var zero SessionList
	h.want(200, "GET", "/v1/sessions?closed=0", nil, &zero)
	if got := fmt.Sprint(ids(zero)); got != "[open]" {
		t.Fatalf("closed=0 should list open sessions: %s", got)
	}
}

// The default limit is 200 closed tasks.
func TestListClosedTasksDefaultLimit(t *testing.T) {
	h := newHarness(t)
	base := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	for i := range closedTasksDefault + 5 {
		sess := store.Session{ID: fmt.Sprintf("s%03d", i), Name: "t", Tool: "claude", Status: sessions.StatusFinished,
			StartedAt: base.Add(time.Duration(i) * time.Minute), StateAt: base, Closed: true}
		if err := h.srv.store.SaveSession(sess); err != nil {
			t.Fatal(err)
		}
	}
	var closed SessionList
	h.want(200, "GET", "/v1/sessions?closed=1", nil, &closed)
	if len(closed.Sessions) != closedTasksDefault {
		t.Fatalf("got %d closed tasks, want %d", len(closed.Sessions), closedTasksDefault)
	}
	if closed.Sessions[0].ID != fmt.Sprintf("s%03d", closedTasksDefault+4) {
		t.Fatalf("newest first: got %s", closed.Sessions[0].ID)
	}
}

// When a task's PR merges, the daemon closes the task, records the final MERGED state on its row
// and finishes its linked to-do with a done time.
func TestPRMergedCloseRecordsFinalState(t *testing.T) {
	h := newHarness(t)
	var td store.Todo
	h.want(200, "POST", "/v1/todos", store.Todo{Title: "ship it"}, &td)
	var row sessions.Row
	h.want(200, "POST", "/v1/todos/"+td.ID+"/run", TodoRunRequest{Tool: "claude", Model: "opus"}, &row)
	const url = "https://github.com/acme/app/pull/41"
	if err := h.srv.sess.SetPR(row.ID, github.PR{Number: 41, URL: url, State: "OPEN"}); err != nil {
		t.Fatal(err)
	}
	sess, err := h.srv.store.GetSession(row.ID)
	if err != nil {
		t.Fatal(err)
	}
	h.srv.closeIfDone(sess, recap.Activity{
		PRs:         []store.SessionPR{{Number: 41, URL: url, State: "MERGED"}},
		NewlyClosed: []int{41},
	})
	got, err := h.srv.store.GetSession(row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Closed || got.PRState != "MERGED" || got.PRNumber != 41 || got.PRURL != url {
		t.Fatalf("closed row = closed %v, pr %d %q %q; want closed, 41 MERGED", got.Closed, got.PRNumber, got.PRState, got.PRURL)
	}
	var closed SessionList
	h.want(200, "GET", "/v1/sessions?closed=1", nil, &closed)
	if len(closed.Sessions) != 1 || closed.Sessions[0].ID != row.ID || closed.Sessions[0].PRState != "MERGED" {
		t.Fatalf("closed listing = %+v", closed.Sessions)
	}
	list, err := h.srv.store.ListTodos("")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || !list[0].Done || list[0].DoneAt.IsZero() {
		t.Fatalf("linked to-do should be done with a done time: %+v", list)
	}
}

// A PR found by branch (none recorded on the row) that closes unmerged is recorded as CLOSED.
func TestPRClosedUnmergedRecordsClosed(t *testing.T) {
	h := newHarness(t)
	row := h.newSession("x")
	sess, err := h.srv.store.GetSession(row.ID)
	if err != nil {
		t.Fatal(err)
	}
	h.srv.closeIfDone(sess, recap.Activity{
		PRs:         []store.SessionPR{{Number: 9, URL: "https://github.com/acme/app/pull/9", State: "CLOSED"}},
		NewlyClosed: []int{9},
	})
	got, err := h.srv.store.GetSession(row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Closed || got.PRState != "CLOSED" || got.PRNumber != 9 {
		t.Fatalf("closed row = closed %v, pr %d %q", got.Closed, got.PRNumber, got.PRState)
	}
}
