//go:build integration

package analytics

import (
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
)

func TestExploreGroupsSessionsByWorkItemAndRole(t *testing.T) {
	e := newEnv(t)
	start := day.Add(10 * time.Hour)
	if err := e.st.SaveWork(store.Work{ID: "w123456789", Title: "Speed up search", Repo: "api", Autonomy: 3, Phase: "implementing", CreatedAt: start, UpdatedAt: start}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []store.Session{
		{ID: "mgr00001", Name: "manager", Repo: "api", Tool: "claude", Status: "working", Role: "manager", WorkID: "w123456789", StartedAt: start, StateAt: start},
		{ID: "wrk00001", Name: "worker", Repo: "api", Tool: "claude", Status: "working", Role: "worker", WorkID: "w123456789", StartedAt: start, StateAt: start},
		{ID: "qck00001", Name: "quick", Repo: "api", Tool: "claude", Status: "working", Role: "quick", StartedAt: start, StateAt: start},
		{ID: "ord00001", Name: "plain", Repo: "api", Tool: "claude", Status: "working", StartedAt: start, StateAt: start},
	} {
		if err := e.st.SaveSession(s); err != nil {
			t.Fatal(err)
		}
	}
	byWork := e.explore(t, Query{Dataset: "sessions", By: []string{"work"}, Measures: []string{"sessions"}})
	got := map[string]float64{}
	for _, g := range byWork.Groups {
		got[g.Keys["work"]] = g.Values["sessions"]
	}
	if got["Speed up search (w12345)"] != 2 || got["(none)"] != 2 || len(got) != 2 {
		t.Fatalf("sessions by work: %v", got)
	}
	byRole := e.explore(t, Query{Dataset: "sessions", By: []string{"role"}, Measures: []string{"sessions"}})
	roles := map[string]float64{}
	for _, g := range byRole.Groups {
		roles[g.Keys["role"]] = g.Values["sessions"]
	}
	if roles["manager"] != 1 || roles["worker"] != 1 || roles["quick"] != 1 || roles["ordinary"] != 1 {
		t.Fatalf("sessions by role: %v", roles)
	}
	// Filtering to one work item keeps only its manager and worker.
	one := e.explore(t, Query{Dataset: "sessions", By: []string{"role"}, Measures: []string{"sessions"}, Where: []Where{{Dim: "work", Values: []string{"Speed up search (w12345)"}}}})
	if len(one.Groups) != 2 || one.Totals["sessions"] != 2 {
		t.Fatalf("%+v", one)
	}
}

func TestExploreActivityCostByWorkAndRole(t *testing.T) {
	e := exploreEnv(t)
	start := day.Add(10 * time.Hour)
	if err := e.st.SaveWork(store.Work{ID: "wabcdef123", Title: "Refactor", Repo: "api", Autonomy: 3, Phase: "planning", CreatedAt: start, UpdatedAt: start}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SaveSession(store.Session{ID: "mgr00002", Name: "manager", Repo: "api", Tool: "claude", Status: "working", Role: "manager", WorkID: "wabcdef123",
		ProviderSession: "s1", StartedAt: start, StateAt: start}); err != nil {
		t.Fatal(err)
	}
	r := e.explore(t, Query{Dataset: "activity", By: []string{"work", "role"}, Measures: []string{"cost", "tool_calls"}})
	var found bool
	for _, g := range r.Groups {
		if g.Keys["work"] == "Refactor (wabcde)" && g.Keys["role"] == "manager" {
			found = g.Values["tool_calls"] == 2 && g.Values["cost"] > 0
		}
	}
	if !found {
		t.Fatalf("the transcript's cost and calls belong to the manager of the work item: %+v", r.Groups)
	}
}
