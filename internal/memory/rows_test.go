//go:build integration

package memory

import (
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func rowsTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "rows.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT); INSERT INTO t(id, name) VALUES (1, 'a'), (2, 'b'), (3, NULL)`); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestQueryAllReturnsEveryRow(t *testing.T) {
	db := rowsTestDB(t)
	got, err := queryAll(db, "ids", scanID, `SELECT id FROM t ORDER BY id`)
	if err != nil || !slices.Equal(got, []int64{1, 2, 3}) {
		t.Fatalf("got %v, %v; want [1 2 3]", got, err)
	}
	none, err := queryAll(db, "ids", scanID, `SELECT id FROM t WHERE id > 9`)
	if err != nil || len(none) != 0 {
		t.Fatalf("no rows: got %v, %v", none, err)
	}
}

// A row that cannot be scanned fails the read instead of being dropped from the result.
func TestQueryAllReturnsTheScanError(t *testing.T) {
	db := rowsTestDB(t)
	got, err := queryAll(db, "names", scanString, `SELECT name FROM t ORDER BY id`)
	if err == nil || !strings.HasPrefix(err.Error(), "reading names: ") || got != nil {
		t.Fatalf("got %v, %v; want the NULL name's scan error", got, err)
	}
}

func TestQueryAllReturnsTheQueryError(t *testing.T) {
	db := rowsTestDB(t)
	got, err := queryAll(db, "ids", scanID, `SELECT id FROM no_such_table`)
	if err == nil || !strings.Contains(err.Error(), "reading ids: ") || !strings.Contains(err.Error(), "no_such_table") || got != nil {
		t.Fatalf("got %v, %v; want the query error", got, err)
	}
}

// A reader that degrades quietly leaves out a row that fails to scan and keeps the others.
func TestQueryKeptSkipsABadRow(t *testing.T) {
	db := rowsTestDB(t)
	got, err := queryKept(db, "names", scanString, `SELECT name FROM t ORDER BY id`)
	if err != nil || !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("got %v, %v; want [a b] without the NULL name", got, err)
	}
	if _, err := queryKept(db, "ids", scanID, `SELECT id FROM no_such_table`); err == nil || !strings.Contains(err.Error(), "reading ids: ") {
		t.Fatalf("a query error must still end the read: %v", err)
	}
}
