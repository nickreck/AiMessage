//go:build integration

package sessions

import (
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
)

func TestSortRowsOrder(t *testing.T) {
	now := time.Now()
	mk := func(id, status string, ageMin int, pinned bool) Row {
		return Row{Session: store.Session{ID: id, Status: status, Pinned: pinned, LastPromptAt: now.Add(-time.Duration(ageMin) * time.Minute)}}
	}
	rows := []Row{
		mk("done-new", StatusFinished, 1, false),
		mk("working", StatusWorking, 2, false),
		mk("waiting-old", StatusWaiting, 30, false),
		mk("waiting-new", StatusWaiting, 5, false),
		mk("approval-old", StatusApproval, 60, false),
		mk("pinned-done", StatusFinished, 90, true),
	}
	SortRows(rows)
	var got []string
	for _, r := range rows {
		got = append(got, r.ID)
	}
	want := []string{"pinned-done", "approval-old", "waiting-new", "waiting-old", "working", "done-new"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestPinAndPromptPersist(t *testing.T) {
	st, err := store.Open(t.TempDir() + "/a.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := st.SaveSession(store.Session{ID: "s1", Status: StatusWaiting, StartedAt: old}); err != nil {
		t.Fatal(err)
	}
	rec, _ := st.GetSession("s1")
	if !rec.LastPromptAt.Equal(old) {
		t.Fatalf("a session never prompted counts from its start: %v", rec.LastPromptAt)
	}
}
