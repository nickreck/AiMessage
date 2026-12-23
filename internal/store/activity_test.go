//go:build integration

package store

import (
	"testing"
	"time"
)

func TestPRsCommitsRoundTripAndDelete(t *testing.T) {
	s := openTest(t)
	at := time.Unix(1700000000, 0)
	pr := SessionPR{Number: 7, URL: "u", Title: "T", State: "OPEN", CI: "failing",
		Checks: []Check{{Name: "build", State: "failing"}}}
	cs := []PRComment{{ID: "b", Author: "x", Kind: "comment", Body: "later", At: at.Add(time.Minute)}, {ID: "a", Author: "y", Kind: "inline", Body: "first", Path: "f.go", At: at}}
	if err := s.SavePR("s1", pr, cs); err != nil {
		t.Fatal(err)
	}
	// A status-only update (nil comments) keeps the stored comments and checks' replacement applies.
	pr.State = "MERGED"
	if err := s.SavePR("s1", pr, nil); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListPRs("s1")
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %+v", err, got)
	}
	if got[0].State != "MERGED" || got[0].CI != "failing" || len(got[0].Checks) != 1 {
		t.Fatalf("%+v", got[0])
	}
	if len(got[0].Comments) != 2 || got[0].Comments[0].ID != "a" || got[0].Comments[1].Body != "later" {
		t.Fatalf("comments must be kept and ordered oldest first: %+v", got[0].Comments)
	}
	if other, _ := s.ListPRs("s2"); len(other) != 0 {
		t.Fatalf("another session must not see them: %+v", other)
	}

	if err := s.SaveCommits("s1", []SessionCommit{{SHA: "a1", Subject: "one", At: at}, {SHA: "b2", Subject: "two", At: at.Add(time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveCommits("s1", []SessionCommit{{SHA: "a1", Subject: "one", At: at}}); err != nil {
		t.Fatal(err)
	}
	commits, _ := s.ListCommits("s1")
	if len(commits) != 2 || commits[0].SHA != "b2" {
		t.Fatalf("commits are kept and listed newest first: %+v", commits)
	}

	if err := s.SaveSession(Session{ID: "s1", Name: "n", Status: "working", StartedAt: at, StateAt: at}); err != nil {
		t.Fatal(err)
	}
	_ = s.KVSet("recap:s1", "x")
	if err := s.DeleteSession("s1"); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.ListPRs("s1"); len(p) != 0 {
		t.Fatal("deleting a session must drop its PRs and comments")
	}
	if c, _ := s.ListCommits("s1"); len(c) != 0 {
		t.Fatal("deleting a session must drop its commits")
	}
	if _, ok, _ := s.KVGet("recap:s1"); ok {
		t.Fatal("deleting a session must drop its cached summary")
	}
}
