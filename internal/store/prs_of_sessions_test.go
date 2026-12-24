//go:build integration

package store

import (
	"reflect"
	"testing"
	"time"
)

// PRsOfSessions reads the named sessions' pull requests in one query, each as ListPRs gives it but
// without comments, and leaves out every other session's.
func TestPRsOfSessionsMatchesListPRsWithoutComments(t *testing.T) {
	s := openTest(t)
	at := time.Unix(1_800_000_000, 0)
	save := func(session string, pr SessionPR, comments ...PRComment) {
		t.Helper()
		if err := s.SavePR(session, pr, comments); err != nil {
			t.Fatal(err)
		}
	}
	save("s1", SessionPR{Number: 3, URL: "u3", Title: "three", State: "MERGED", CI: "passing", Checks: []Check{{Name: "test", State: "passing"}}, UpdatedAt: at,
		MergedAt: at, Additions: 4, Labels: []string{"a", "b"}}, PRComment{ID: "c1", Author: "bot", Body: "hi", At: at})
	save("s1", SessionPR{Number: 7, URL: "u7", Title: "seven", State: "OPEN", Draft: true, UpdatedAt: at})
	save("s2", SessionPR{Number: 1, URL: "u1", Title: "one", State: "CLOSED", UpdatedAt: at})
	save("other", SessionPR{Number: 9, URL: "u9", Title: "nine", State: "OPEN", UpdatedAt: at})

	got, err := s.PRsOfSessions([]string{"s1", "s2", "none"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("sessions %v, want s1 and s2 only", reflect.ValueOf(got).MapKeys())
	}
	for _, id := range []string{"s1", "s2"} {
		want, err := s.ListPRs(id)
		if err != nil {
			t.Fatal(err)
		}
		for i := range want {
			want[i].Comments = []PRComment{}
		}
		if !reflect.DeepEqual(got[id], want) {
			t.Errorf("%s: PRsOfSessions = %+v, ListPRs without comments = %+v", id, got[id], want)
		}
	}
	if got["s1"][0].Number != 7 {
		t.Errorf("s1's newest number comes first: %+v", got["s1"])
	}
	if full, _ := s.ListPRs("s1"); len(full[1].Comments) != 1 {
		t.Errorf("ListPRs still reads comments: %+v", full[1])
	}
}

func TestPRsOfNoSessionsIsEmpty(t *testing.T) {
	s := openTest(t)
	got, err := s.PRsOfSessions(nil)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("PRsOfSessions(nil) = %v, %v; want an empty map", got, err)
	}
}
