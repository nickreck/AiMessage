//go:build integration

package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// released1_5 is how many migrations 1.5.x shipped. Entries after it are the
// GitHub issue sync ones that 1.6.0 inserted out of order.
const released1_5 = 10

var (
	addIssueNumber = `ALTER TABLE todos ADD COLUMN issue_number INTEGER NOT NULL DEFAULT 0`
	addIssueURL    = `ALTER TABLE todos ADD COLUMN issue_url TEXT NOT NULL DEFAULT ''`
	addIssueState  = `ALTER TABLE todos ADD COLUMN issue_state TEXT NOT NULL DEFAULT ''`
	createDismiss  = `CREATE TABLE dismissed_issues (repo TEXT NOT NULL, number INTEGER NOT NULL, PRIMARY KEY (repo, number))`
)

// seedDB builds a database the way an older release left it: stmts applied
// in order and recorded as versions 1..len(stmts).
func seedDB(t *testing.T, stmts []string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	for i, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("seed %d: %v", i+1, err)
		}
		if _, err := db.Exec(`INSERT INTO schema_migrations(version) VALUES (?)`, i+1); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO todos(id, repo, title, created_at) VALUES ('old', 'o/r', 'kept', 1)`); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestUpgradeFromEarlierReleases(t *testing.T) {
	v15 := migrations[:released1_5]
	cases := map[string][]string{
		"1.5.x": v15,
		// 1.6.0 applied its versions 11 and 12 (issue_url, issue_state) to a
		// 1.5.x database, then failed re-creating session_prs as version 13.
		"1.6.0 half-migrated": append(append([]string{}, v15...), addIssueURL, addIssueState),
		// A fresh 1.6.0 install has every table, in 1.6.0's numbering.
		"1.6.0 fresh": append(append([]string{}, v15[:9]...), addIssueNumber, addIssueURL, addIssueState, v15[9], createDismiss),
	}
	for name, stmts := range cases {
		t.Run(name, func(t *testing.T) {
			path := seedDB(t, stmts)
			for range 2 { // opening again must be a no-op
				s, err := Open(path)
				if err != nil {
					t.Fatal(err)
				}
				td := Todo{ID: "i7", Repo: "o/r", Title: "issue", IssueNumber: 7, IssueURL: "u", IssueState: "OPEN", CreatedAt: time.Unix(2, 0)}
				if err := s.SaveTodo(td); err != nil {
					t.Fatal(err)
				}
				got, err := s.ListTodos("o/r")
				if err != nil {
					t.Fatal(err)
				}
				if len(got) != 2 {
					t.Fatalf("todos = %+v, want the old one and the issue one", got)
				}
				if err := s.DeleteTodo("i7"); err != nil {
					t.Fatal(err)
				}
				dis, err := s.DismissedIssues("o/r")
				if err != nil || !dis[7] {
					t.Fatalf("dismissed = %v, %v", dis, err)
				}
				_ = s.Close()
			}
		})
	}
}

// TestMigrationsAppendOnly fails when a released migration is edited, removed
// or moved. Versions are positions, so only appending is safe. When you add a
// migration, extend released and paste the new hash.
func TestMigrationsAppendOnly(t *testing.T) {
	const released = 17
	const want = "fd5ab4f0e2a2ff46ea3c1b2304690c4fc0586abf1f7f5f0caf7f9aec45112df7"
	h := sha256.Sum256([]byte(strings.Join(migrations[:released], "\x00")))
	if got := hex.EncodeToString(h[:]); got != want {
		t.Fatalf("released migrations changed (hash %s). Append new ones instead of editing or inserting.", got)
	}
}

// TestSessionRoleColumnsMigrate opens a database from before the role, work_id and policy
// columns existed: old rows read back with them empty, and new values round trip.
func TestSessionRoleColumnsMigrate(t *testing.T) {
	path := seedDB(t, migrations[:14])
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	now := time.Unix(100, 0)
	if err := s.SaveSession(Session{ID: "plain", Name: "plain", Status: "working", StartedAt: now, StateAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSession(Session{ID: "mgr", Name: "mgr", Status: "working", StartedAt: now, StateAt: now, Role: "manager", WorkID: "w1", Policy: "readonly"}); err != nil {
		t.Fatal(err)
	}
	plain, err := s.GetSession("plain")
	if err != nil || plain.Role != "" || plain.WorkID != "" || plain.Policy != "" {
		t.Fatalf("%+v %v", plain, err)
	}
	mgr, err := s.GetSession("mgr")
	if err != nil || mgr.Role != "manager" || mgr.WorkID != "w1" || mgr.Policy != "readonly" {
		t.Fatalf("%+v %v", mgr, err)
	}
	all, err := s.ListSessions(false)
	if err != nil || len(all) != 2 {
		t.Fatalf("%+v %v", all, err)
	}
}

// A database from before the work-entry kind index and the client key opens, gains both, and keeps
// its rows.
func TestWorkClientKeyAndKindIndexMigrate(t *testing.T) {
	path := seedDB(t, migrations[:migrationIndex(t, "ADD COLUMN client_key")])
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	for _, name := range []string{"work_client_key", "work_entries_kind"} {
		var n int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, name).Scan(&n); err != nil || n != 1 {
			t.Fatalf("index %s: %d %v", name, n, err)
		}
	}
	if err := s.SaveWork(Work{ID: "w", Title: "t", Phase: "planning", ClientKey: "k"}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.WorkByClientKey("k"); err != nil || got.ID != "w" {
		t.Fatalf("%+v %v", got, err)
	}
}

// A database from before per-job review limits opens, gains both columns at 0, and keeps its rows.
func TestWorkReviewLimitsMigrate(t *testing.T) {
	path := seedDB(t, migrations[:migrationIndex(t, "review_rounds INTEGER")])
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.SaveWork(Work{ID: "w", Title: "t", Phase: "planning", ReviewRounds: 5, ConsultLimit: 7}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetWork("w"); err != nil || got.ReviewRounds != 5 || got.ConsultLimit != 7 {
		t.Fatalf("%+v %v", got, err)
	}
}

// A database that ran the remote_devices migration loses the table when it migrates further, and a
// fresh database never has it. The remote_devices entry itself stays in the list, because versions
// are positions.
func TestRemoteDevicesTableDropped(t *testing.T) {
	create := migrationIndex(t, "CREATE TABLE remote_devices")
	drop := migrationIndex(t, "DROP TABLE IF EXISTS remote_devices")
	if drop <= create {
		t.Fatalf("the drop (entry %d) must come after the create (entry %d)", drop, create)
	}
	hasTable := func(s *Store) bool {
		t.Helper()
		var n int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'remote_devices'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}

	path := seedDB(t, migrations[:create+1])
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO remote_devices(id, name, github_login, token_hash, created_at) VALUES ('d', 'phone', 'octocat', 'h', 1)`); err != nil {
		t.Fatalf("seeded database has no remote_devices table: %v", err)
	}
	_ = db.Close()

	old, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = old.Close() })
	if hasTable(old) {
		t.Fatal("remote_devices survived the migration")
	}

	fresh, err := Open(filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fresh.Close() })
	if hasTable(fresh) {
		t.Fatal("a fresh database has remote_devices")
	}
}

// A fresh database ends at the last version, and a migration that fails leaves the database as it
// was (nothing recorded, no table from an earlier pending migration) because they run in one
// transaction. migrations is package state, so the test restores it.
func TestMigrationsRunInOneTransaction(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var v int
	if err := st.DB.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&v); err != nil || v != len(migrations) {
		t.Fatalf("version = %d (%v), want %d", v, err, len(migrations))
	}
	_ = st.Close()

	orig := migrations
	t.Cleanup(func() { migrations = orig })
	migrations = append(append([]string{}, orig...),
		`CREATE TABLE half_done (id INTEGER)`, `THIS IS NOT SQL`)
	if st, err = Open(path); err == nil {
		_ = st.Close()
		t.Fatal("Open accepted a broken migration")
	}
	migrations = orig
	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var n int
	if err := st.DB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = 'half_done'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("half_done exists after a failed migration: n=%d err=%v", n, err)
	}
}
