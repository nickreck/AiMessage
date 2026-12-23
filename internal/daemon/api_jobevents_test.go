//go:build integration

package daemon

import (
	"strconv"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
)

// seedJob writes a job with ledger entries (two at the same millisecond) and two tool calls.
func seedJob(t *testing.T, h *harness, id string) {
	t.Helper()
	base := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := h.srv.store.SaveWork(store.Work{ID: id, Title: "Speed up search", Repo: "api", Objective: "faster", Autonomy: 3,
		Phase: "planning", CreatedAt: base, UpdatedAt: base}); err != nil {
		t.Fatal(err)
	}
	add := func(sec int, kind, title string) {
		t.Helper()
		if _, _, err := h.srv.store.AppendEntry(store.WorkEntry{WorkID: id, At: base.Add(time.Duration(sec) * time.Second), Kind: kind, FromRole: "manager", ToRole: "owner", Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	add(10, "note", "first")
	add(20, "note", "same ms a")
	add(20, "note", "same ms b")
	add(30, "note", "last")
	for i := 0; i < 2; i++ {
		if _, err := h.srv.store.AddToolCall(store.WorkToolCall{WorkID: id, Role: "manager", Name: "consult_manager", At: base.Add(time.Duration(40+i) * time.Second), DurationMS: 1500, OK: true, ArgsBytes: 20}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestJobEventsOfOneJob(t *testing.T) {
	h := newHarness(t)
	seedJob(t, h, "job000000001")
	var r JobEventsReply
	h.want(200, "GET", "/v1/work/job000000001/events", nil, &r)
	if len(r.Events) < 6 || r.NextCursor != "" {
		t.Fatalf("events %d, cursor %q: %s", len(r.Events), r.NextCursor, h.lastBody)
	}
	tools := 0
	for _, e := range r.Events {
		if e.SchemaVersion != 1 || e.WorkID != "job000000001" {
			t.Fatalf("%+v", e)
		}
		if e.Kind == "tool_call" {
			tools++
		}
	}
	if tools != 2 {
		t.Fatalf("tool calls %d: %s", tools, h.lastBody)
	}
	h.want(404, "GET", "/v1/work/nosuchjob/events", nil, nil)
	var detail WorkDetail
	h.want(200, "GET", "/v1/work/job000000001", nil, &detail)
	if detail.Work.ID != "job000000001" {
		t.Fatalf("the job route changed: %s", h.lastBody)
	}
}

func TestJobEventsPageThroughEveryEventOnce(t *testing.T) {
	h := newHarness(t)
	seedJob(t, h, "job000000001")
	seedJob(t, h, "job000000002")
	var all JobEventsReply
	h.want(200, "GET", "/v1/work/events?limit=5000", nil, &all)
	if len(all.Events) < 12 || all.NextCursor != "" {
		t.Fatalf("whole stream: %d events, cursor %q", len(all.Events), all.NextCursor)
	}
	sameMS := false
	for i := 1; i < len(all.Events); i++ {
		if eventMS(all.Events[i]) == eventMS(all.Events[i-1]) {
			sameMS = true
		}
	}
	if !sameMS {
		t.Fatal("the fixture needs events in the same millisecond")
	}
	var got []string
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > 100 {
			t.Fatal("paging does not end")
		}
		var r JobEventsReply
		h.want(200, "GET", "/v1/work/events?limit=2&cursor="+cursor, nil, &r)
		if len(r.Events) > 2 {
			t.Fatalf("page of %d", len(r.Events))
		}
		for _, e := range r.Events {
			got = append(got, e.ID)
		}
		if r.NextCursor == "" {
			break
		}
		cursor = r.NextCursor
	}
	if len(got) != len(all.Events) {
		t.Fatalf("paged %d events, whole stream has %d", len(got), len(all.Events))
	}
	for i, e := range all.Events {
		if got[i] != e.ID {
			t.Fatalf("event %d: paged %s, whole %s", i, got[i], e.ID)
		}
	}
}

func TestJobEventsBadInput(t *testing.T) {
	h := newHarness(t)
	for _, p := range []string{"cursor=junk", "cursor=abc:x", "cursor=5:", "limit=0", "limit=5001", "limit=x", "since=yesterday"} {
		h.want(400, "GET", "/v1/work/events?"+p, nil, nil)
	}
	h.want(400, "GET", "/v1/work/summaries?since=nope", nil, nil)
	h.want(200, "GET", "/v1/work/events?since=30d", nil, nil)
	h.want(200, "GET", "/v1/work/events?since=2020-01-01T00:00:00Z", nil, nil)
}

func TestJobCursorWithAnUnknownIDSkipsThatMillisecond(t *testing.T) {
	h := newHarness(t)
	seedJob(t, h, "job000000001")
	var all JobEventsReply
	h.want(200, "GET", "/v1/work/events", nil, &all)
	ms := eventMS(all.Events[2])
	var r JobEventsReply
	h.want(200, "GET", "/v1/work/events?cursor="+strconv.FormatInt(ms, 10)+":gone", nil, &r)
	for _, e := range r.Events {
		if eventMS(e) <= ms {
			t.Fatalf("event at %d came back after a cursor at %d", eventMS(e), ms)
		}
	}
}

func TestJobSummaries(t *testing.T) {
	h := newHarness(t)
	seedJob(t, h, "job000000001")
	var r JobSummariesReply
	h.want(200, "GET", "/v1/work/summaries", nil, &r)
	if len(r.Summaries) != 1 || r.Summaries[0].WorkID != "job000000001" {
		t.Fatalf("%s", h.lastBody)
	}
	h.want(200, "GET", "/v1/work/summaries?since=1h", nil, &r)
}
