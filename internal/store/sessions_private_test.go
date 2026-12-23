//go:build integration

package store

import (
	"database/sql"
	"testing"
	"time"
)

// A session's private flag round trips through every way sessions are read, and a save that
// changes it is kept.
func TestSessionPrivateRoundTrips(t *testing.T) {
	s := openTest(t)
	at := time.Unix(1000, 0)
	if err := s.SaveSession(Session{ID: "p", Name: "p", Status: "working", StartedAt: at, StateAt: at, Private: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSession(Session{ID: "o", Name: "o", Status: "working", StartedAt: at, StateAt: at}); err != nil {
		t.Fatal(err)
	}
	if p, err := s.GetSession("p"); err != nil || !p.Private {
		t.Fatalf("%+v %v", p, err)
	}
	open, err := s.ListSessions(false)
	if err != nil || len(open) != 2 {
		t.Fatalf("%+v %v", open, err)
	}
	for _, sess := range open {
		if sess.Private != (sess.ID == "p") {
			t.Fatalf("listed %+v", sess)
		}
	}
	p, _ := s.GetSession("p")
	p.Private = false
	if err := s.SaveSession(p); err != nil {
		t.Fatal(err)
	}
	if p, err := s.GetSession("p"); err != nil || p.Private {
		t.Fatalf("turning it off did not stick: %+v %v", p, err)
	}
}

// A database from before the private column opens, and its sessions read back as not private.
func TestSessionPrivateColumnMigrates(t *testing.T) {
	before := migrationIndex(t, "ADD COLUMN private")
	path := seedDB(t, migrations[:before])
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sessions(id, name, status, started_at, state_at) VALUES ('old', 'old', 'idle', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	old, err := s.GetSession("old")
	if err != nil || old.Private || old.Name != "old" {
		t.Fatalf("%+v %v", old, err)
	}
	old.Private = true
	if err := s.SaveSession(old); err != nil {
		t.Fatal(err)
	}
	if old, err := s.GetSession("old"); err != nil || !old.Private {
		t.Fatalf("%+v %v", old, err)
	}
}
