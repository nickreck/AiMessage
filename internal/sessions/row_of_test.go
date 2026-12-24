package sessions

import (
	"reflect"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/store/storetest"
)

// exitedRunner is a fake process that has exited with code 3.
type exitedRunner struct{}

func (exitedRunner) Kill() error           { return nil }
func (exitedRunner) Done() <-chan struct{} { return nil }
func (exitedRunner) Exited() (bool, int)   { return true, 3 }
func (exitedRunner) LastData() time.Time   { return time.Time{} }
func (exitedRunner) Tail(int) string       { return "" }

// RowOf answers what Get answers, from the record it is given: a session that does not run is that
// record, never read again.
func TestRowOfAStoppedSessionIsItsRecordUnread(t *testing.T) {
	st := storetest.New()
	rec := store.Session{ID: "s", Status: StatusFinished, Closed: true, Branch: "b"}
	st.GetSessionFunc = func(string) (store.Session, error) { return rec, nil }
	m := New(st, events.New(), "")

	got := m.RowOf(rec)
	if n := len(st.Calls("GetSession")); n != 0 {
		t.Fatalf("RowOf read the session again (%d reads)", n)
	}
	want, err := m.Get("s")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("RowOf = %+v, Get = %+v", got, want)
	}
}

// A running session's row is the live one, with its git summary and whether its process exited,
// not the record the caller read.
func TestRowOfARunningSessionIsTheLiveRow(t *testing.T) {
	st := storetest.New()
	m := New(st, events.New(), "")
	liveRec := store.Session{ID: "s", Status: StatusWorking, Name: "now"}
	m.mu.Lock()
	m.live["s"] = &live{rec: liveRec, proc: exitedRunner{}, git: gitx.Summary{Branch: "b", Ahead: 2}}
	m.mu.Unlock()

	got := m.RowOf(store.Session{ID: "s", Status: StatusFinished, Name: "stale"})
	want, err := m.Get("s")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) || got.Name != "now" || !got.Exited || got.Git.Ahead != 2 {
		t.Fatalf("RowOf = %+v, Get = %+v", got, want)
	}
	if n := len(st.Calls("GetSession")); n != 0 {
		t.Fatalf("a running session was read from the store (%d reads)", n)
	}
}
