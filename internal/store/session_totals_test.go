//go:build integration

package store

import (
	"testing"
)

// SessionTotals sums each named session's usage events (tokens, cache writes of both kinds, one
// request per row) and transcript facts (turns, tools, lines, compactions), keeps sessions apart
// and leaves out sessions with neither.
func TestSessionTotalsSumsUsageAndFactsBySession(t *testing.T) {
	s := openTest(t)
	n := func(v int64) *int64 { return &v }
	for i, u := range []Usage{
		{SessionID: "a", InputTokens: n(10), OutputTokens: n(20), CacheReadTokens: n(30), Cache5mTokens: n(4), Cache1hTokens: n(5)},
		{SessionID: "a", InputTokens: n(1), OutputTokens: n(2), CacheReadTokens: n(3)},
		{SessionID: "b", InputTokens: n(7)},
		{SessionID: "other", InputTokens: n(1000)},
	} {
		u.Classification, u.DedupeKey, u.At = "estimated", string(rune('k'+i)), usageBase
		if err := s.AddUsage(u); err != nil {
			t.Fatal(err)
		}
	}
	facts := []Fact{
		{Bucket: 1, SessionID: "a", Turns: 3, ToolCalls: 9, ToolErrors: 1, LinesAdded: 40, LinesRemoved: 4, Compactions: 1},
		{Bucket: 2, SessionID: "a", Turns: 2, ToolCalls: 1, LinesAdded: 2},
		{Bucket: 1, SessionID: "c", Turns: 5},
		{Bucket: 1, SessionID: "other", Turns: 500},
	}
	if err := s.AddFacts("f", true, facts); err != nil {
		t.Fatal(err)
	}
	got, err := s.SessionTotals([]string{"a", "b", "c", "missing"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]SessionTotals{
		"a": {Input: 11, Output: 22, CacheRead: 33, CacheWrite: 9, Requests: 2, Turns: 5, ToolCalls: 10, ToolErrors: 1,
			LinesAdded: 42, LinesRemoved: 4, Compactions: 1},
		"b": {Input: 7, Requests: 1},
		"c": {Turns: 5},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: got %+v, want %+v", id, got[id], w)
		}
	}
}

// No ids read nothing and give an empty map.
func TestSessionTotalsOfNoIDsIsEmpty(t *testing.T) {
	s := openTest(t)
	for _, ids := range [][]string{nil, {}} {
		if got, err := s.SessionTotals(ids); err != nil || got == nil || len(got) != 0 {
			t.Errorf("ids %v: %v %v", ids, got, err)
		}
	}
}

// A session's transcript facts are keyed by its agent's own id ("claude:<provider session>"), not
// by the Guild id: they must still count for the Guild session, and only for the one that owns
// that provider session.
func TestSessionTotalsReachFactsKeyedByTheProviderSession(t *testing.T) {
	s := openTest(t)
	for _, sess := range []Session{
		{ID: "g1", Name: "builder", Tool: "claude", ProviderSession: "p1", Status: "done", StartedAt: usageBase},
		{ID: "g2", Name: "other", Tool: "claude", ProviderSession: "p2", Status: "done", StartedAt: usageBase},
		{ID: "g3", Name: "no provider", Tool: "claude", Status: "done", StartedAt: usageBase},
	} {
		if err := s.SaveSession(sess); err != nil {
			t.Fatal(err)
		}
	}
	facts := []Fact{
		{Bucket: 1, SessionID: "claude:p1", Turns: 3, ToolCalls: 9, LinesAdded: 40, LinesRemoved: 4, Compactions: 1},
		{Bucket: 2, SessionID: "claude:p1", Turns: 2, LinesAdded: 2},
		{Bucket: 1, SessionID: "claude:p2", Turns: 500},
	}
	if err := s.AddFacts("f", true, facts); err != nil {
		t.Fatal(err)
	}
	got, err := s.SessionTotals([]string{"g1", "g3"})
	if err != nil {
		t.Fatal(err)
	}
	want := SessionTotals{Turns: 5, ToolCalls: 9, LinesAdded: 42, LinesRemoved: 4, Compactions: 1}
	if len(got) != 1 || got["g1"] != want {
		t.Fatalf("got %+v, want only g1: %+v", got, want)
	}
}

// CommitTotals sums each session's commits, keeps sessions apart and leaves out those with none.
func TestCommitTotalsSumACommitsOfEachSession(t *testing.T) {
	s := openTest(t)
	rows := []struct {
		session, sha string
		add, del, f  int64
	}{{"a", "1", 10, 2, 1}, {"a", "2", 5, 1, 2}, {"b", "3", 7, 0, 1}, {"other", "4", 1000, 1000, 1000}}
	for _, r := range rows {
		if _, err := s.DB.Exec(`INSERT INTO session_commits(session_id, sha, additions, deletions, files) VALUES(?,?,?,?,?)`,
			r.session, r.sha, r.add, r.del, r.f); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.CommitTotals([]string{"a", "b", "none"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]CommitTotals{"a": {Additions: 15, Deletions: 3, Files: 3}, "b": {Additions: 7, Files: 1}}
	if len(got) != len(want) || got["a"] != want["a"] || got["b"] != want["b"] {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if got, err := s.CommitTotals(nil); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("no ids: %v %v", got, err)
	}
}
