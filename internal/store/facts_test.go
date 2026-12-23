//go:build integration

package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestFactsAddAndReplace(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	row := Fact{Bucket: 100, SessionID: "claude:s", Model: "opus", Repo: "r", InputTokens: 5, OutputTokens: 7, Messages: 1}
	// Two reads of one minute add up; a fresh read replaces.
	for i := 0; i < 2; i++ {
		if err := st.AddFacts("f", false, []Fact{row}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.ListFacts(time.Unix(0, 0), time.Unix(1<<31, 0))
	if err != nil || len(got) != 1 || got[0].InputTokens != 10 || got[0].Messages != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if err := st.AddFacts("f", true, []Fact{row}); err != nil {
		t.Fatal(err)
	}
	got, _ = st.ListFacts(time.Unix(0, 0), time.Unix(1<<31, 0))
	if len(got) != 1 || got[0].InputTokens != 5 {
		t.Fatalf("fresh read must replace: %+v", got)
	}
}

func TestSessionEventsAndCommitStats(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.AddSessionEvent(SessionEvent{SessionID: "s", Kind: "status", From: "working", To: "waiting"}); err != nil {
		t.Fatal(err)
	}
	evs, _ := st.ListSessionEvents(time.Unix(0, 0))
	if len(evs) != 1 || evs[0].To != "waiting" {
		t.Fatalf("%+v", evs)
	}
	if err := st.SaveCommits("s", []SessionCommit{{SHA: "a", Subject: "x", At: time.Unix(5, 0), Additions: 3, Deletions: 1, Files: 2}}); err != nil {
		t.Fatal(err)
	}
	// A later save without stats keeps the measured ones.
	if err := st.SaveCommits("s", []SessionCommit{{SHA: "a", Subject: "x", At: time.Unix(5, 0)}}); err != nil {
		t.Fatal(err)
	}
	cs, _ := st.ListCommits("s")
	if len(cs) != 1 || cs[0].Additions != 3 || cs[0].Files != 2 {
		t.Fatalf("%+v", cs)
	}
}
