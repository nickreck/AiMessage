//go:build integration

package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestMeetingKindCategoryAndLegacyTable(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// A database from before kind and category existed.
	if _, err := st.DB.Exec(`DROP TABLE meetings; CREATE TABLE meetings (id TEXT PRIMARY KEY, title TEXT NOT NULL DEFAULT '',
		start_at INTEGER NOT NULL, end_at INTEGER NOT NULL, repo TEXT NOT NULL DEFAULT '');
		INSERT INTO meetings VALUES('old','standup',100,200,'')`); err != nil {
		t.Fatal(err)
	}
	start := time.Unix(1000, 0)
	if err := st.SaveMeeting(Meeting{ID: "o", Title: "pto", Start: start, End: start.Add(time.Hour), Kind: "ooo"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMeeting(Meeting{ID: "c", Title: "plan", Start: start, End: start.Add(time.Hour), Category: "Pricing (1006802)"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMeeting(Meeting{ID: "x", Title: "bad", Start: start, End: start.Add(time.Hour), Kind: "party"}); err == nil {
		t.Fatal("unknown kind must be rejected")
	}
	list, err := st.ListMeetings()
	if err != nil || len(list) != 3 {
		t.Fatalf("%v %+v", err, list)
	}
	got := map[string]Meeting{}
	for _, m := range list {
		got[m.ID] = m
	}
	if got["old"].Kind != "meeting" || got["o"].Kind != "ooo" || got["c"].Kind != "meeting" || got["c"].Category != "Pricing (1006802)" {
		t.Fatalf("%+v", got)
	}
}
