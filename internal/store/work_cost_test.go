//go:build integration

package store

import (
	"testing"
	"time"
)

func TestSessionsCostMicrosSumsTheSessionsBeforeATime(t *testing.T) {
	s := openTest(t)
	base := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	add := func(sess, key string, micros int64, at time.Time) {
		t.Helper()
		if err := s.AddUsage(Usage{SessionID: sess, Classification: "estimated", DedupeKey: key, CostMicros: &micros, At: at}); err != nil {
			t.Fatal(err)
		}
	}
	add("a", "1", 100, base)
	add("a", "2", 200, base.Add(time.Hour))
	add("b", "3", 50, base)
	add("c", "4", 999, base)
	if n, err := s.SessionsCostMicros([]string{"a", "b"}, time.Time{}); err != nil || n != 350 {
		t.Errorf("all: %d %v", n, err)
	}
	if n, _ := s.SessionsCostMicros([]string{"a", "b"}, base.Add(time.Minute)); n != 150 {
		t.Errorf("before: %d", n)
	}
	if n, err := s.SessionsCostMicros(nil, time.Time{}); err != nil || n != 0 {
		t.Errorf("none: %d %v", n, err)
	}
}

func TestWorkSessionsOfRoleListsOneWorkItemsRole(t *testing.T) {
	s := openTest(t)
	base := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	for i, sess := range []Session{
		{ID: "m2", Name: "m2", Status: "idle", Role: "manager", WorkID: "w1", Model: "fable", StartedAt: base.Add(time.Minute)},
		{ID: "m1", Name: "m1", Status: "idle", Role: "manager", WorkID: "w1", Model: "opus", StartedAt: base},
		{ID: "r1", Name: "r1", Status: "idle", Role: "reviewer", WorkID: "w1", Model: "sonnet", StartedAt: base},
		{ID: "x", Name: "x", Status: "idle", Role: "manager", WorkID: "w2", Model: "opus", StartedAt: base},
	} {
		sess.StateAt = base.Add(time.Duration(i) * time.Second)
		if err := s.SaveSession(sess); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.WorkSessionsOfRole("w1", "manager")
	if err != nil || len(got) != 2 || got[0] != (RoleSession{ID: "m1", Model: "opus"}) || got[1].ID != "m2" {
		t.Fatalf("%+v %v", got, err)
	}
}
