//go:build integration

package store

import (
	"database/sql"
	"testing"
	"time"
)

// A session's agent CLI round trips through GetSession and ListSessions, and a save that clears
// it is kept.
func TestSessionAgentCLIRoundTrips(t *testing.T) {
	s := openTest(t)
	at := time.Unix(1000, 0)
	if err := s.SaveSession(Session{ID: "c", Name: "c", Status: "working", StartedAt: at, StateAt: at, AgentCLI: "cursor-agent"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSession(Session{ID: "g", Name: "g", Status: "working", StartedAt: at, StateAt: at}); err != nil {
		t.Fatal(err)
	}
	if c, err := s.GetSession("c"); err != nil || c.AgentCLI != "cursor-agent" {
		t.Fatalf("%+v %v", c, err)
	}
	open, err := s.ListSessions(false)
	if err != nil || len(open) != 2 {
		t.Fatalf("%+v %v", open, err)
	}
	want := map[string]string{"c": "cursor-agent", "g": ""}
	for _, sess := range open {
		if sess.AgentCLI != want[sess.ID] {
			t.Fatalf("listed %+v", sess)
		}
	}
	c, _ := s.GetSession("c")
	c.AgentCLI = ""
	if err := s.SaveSession(c); err != nil {
		t.Fatal(err)
	}
	if c, err := s.GetSession("c"); err != nil || c.AgentCLI != "" {
		t.Fatalf("clearing it did not stick: %+v %v", c, err)
	}
}

// A database from before the agent_cli column opens, its sessions read back on Grok Build, and
// the column can then be set.
func TestSessionAgentCLIColumnMigrates(t *testing.T) {
	path := seedDB(t, migrations[:migrationIndex(t, "ADD COLUMN agent_cli")])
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
	if err != nil || old.AgentCLI != "" || old.Name != "old" {
		t.Fatalf("%+v %v", old, err)
	}
	old.AgentCLI = "cursor-agent"
	if err := s.SaveSession(old); err != nil {
		t.Fatal(err)
	}
	if old, err := s.GetSession("old"); err != nil || old.AgentCLI != "cursor-agent" {
		t.Fatalf("%+v %v", old, err)
	}
}
