//go:build integration

package store

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

var usageBase = time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)

// addUsageRow stores one usage row of a session from a source, costing micros, at usageBase plus
// sec seconds.
func addUsageRow(t testing.TB, s *Store, session, source, key string, micros int64, sec int) {
	t.Helper()
	if err := s.AddUsage(Usage{SessionID: session, Source: source, Classification: "estimated", DedupeKey: key,
		CostMicros: &micros, At: usageBase.Add(time.Duration(sec) * time.Second)}); err != nil {
		t.Fatal(err)
	}
}

// usageKeys are the dedupe keys of the rows, in order.
func usageKeys(rows []Usage) []string {
	out := make([]string, len(rows))
	for i, u := range rows {
		out[i] = u.DedupeKey
	}
	return out
}

// UsageOfSessions returns the named sessions' rows only, oldest first and, within a second, in the
// order stored, exactly as ListUsage reads each session.
func TestUsageOfSessionsReadsOnlyTheNamedSessionsInOrder(t *testing.T) {
	s := openTest(t)
	addUsageRow(t, s, "a", "capture", "a2", 2, 20)
	addUsageRow(t, s, "b", "capture", "b1", 3, 10)
	addUsageRow(t, s, "c", "capture", "c1", 4, 5)
	addUsageRow(t, s, "a", "capture", "a1", 1, 10)
	addUsageRow(t, s, "", "capture", "none", 5, 1)
	got, err := s.UsageOfSessions([]string{"a", "b", "missing", "a"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"b1", "a1", "a2"}; !slices.Equal(usageKeys(got), want) {
		t.Errorf("rows %v, want %v", usageKeys(got), want)
	}
	whole, _ := s.ListUsage("a", time.Time{})
	var onlyA []Usage
	for _, u := range got {
		if u.SessionID == "a" {
			onlyA = append(onlyA, u)
		}
	}
	if !reflect.DeepEqual(onlyA, whole) {
		t.Errorf("session a: %+v, ListUsage reads %+v", onlyA, whole)
	}
	for _, ids := range [][]string{nil, {}} {
		if none, err := s.UsageOfSessions(ids); err != nil || none == nil || len(none) != 0 {
			t.Errorf("no ids %v: %v %v", ids, none, err)
		}
	}
}

// More ids than SQLite binds as parameters (32766 in the bundled version) are read in one go.
func TestUsageOfSessionsTakesMoreIdsThanSQLiteBinds(t *testing.T) {
	s := openTest(t)
	addUsageRow(t, s, "s0", "capture", "first", 1, 1)
	addUsageRow(t, s, "s40000", "capture", "last", 2, 2)
	ids := make([]string, 40_001)
	for i := range ids {
		ids[i] = fmt.Sprintf("s%d", i)
	}
	got, err := s.UsageOfSessions(ids)
	if err != nil || !slices.Equal(usageKeys(got), []string{"first", "last"}) {
		t.Fatalf("%v %v", usageKeys(got), err)
	}
	costs, err := s.CostBySession(ids)
	if err != nil || len(costs) != 2 || costs["s0"] != 1 || costs["s40000"] != 2 {
		t.Fatalf("%v %v", costs, err)
	}
}

// UsageOfSource returns one source's rows only, oldest first.
func TestUsageOfSourceReadsOneSource(t *testing.T) {
	s := openTest(t)
	addUsageRow(t, s, "g", "grok-usage", "g2", 1, 20)
	addUsageRow(t, s, "g", "capture", "c1", 1, 15)
	addUsageRow(t, s, "h", "grok-usage", "g1", 1, 10)
	got, err := s.UsageOfSource("grok-usage")
	if err != nil || !slices.Equal(usageKeys(got), []string{"g1", "g2"}) {
		t.Fatalf("%v %v", usageKeys(got), err)
	}
	if none, err := s.UsageOfSource("nope"); err != nil || none == nil || len(none) != 0 {
		t.Errorf("a source with no rows: %v %v", none, err)
	}
}

// LastUsageSession is the session of the newest row that names one; of rows stamped the same
// second, the one stored last.
func TestLastUsageSessionIsTheNewestNamedSession(t *testing.T) {
	s := openTest(t)
	if id, err := s.LastUsageSession(); err != nil || id != "" {
		t.Fatalf("no usage: %q %v", id, err)
	}
	addUsageRow(t, s, "old", "capture", "1", 1, 10)
	addUsageRow(t, s, "first", "capture", "2", 1, 30)
	addUsageRow(t, s, "second", "capture", "3", 1, 30)
	addUsageRow(t, s, "", "capture", "4", 1, 40)
	addUsageRow(t, s, "older", "capture", "5", 1, 20)
	if id, err := s.LastUsageSession(); err != nil || id != "second" {
		t.Fatalf("%q %v, want second", id, err)
	}
}

// CostBySession sums each named session's priced rows, and leaves out sessions with none.
func TestCostBySessionSumsEachNamedSession(t *testing.T) {
	s := openTest(t)
	addUsageRow(t, s, "a", "capture", "1", 100, 1)
	addUsageRow(t, s, "a", "capture", "2", 200, 2)
	addUsageRow(t, s, "b", "capture", "3", 50, 3)
	addUsageRow(t, s, "c", "capture", "4", 999, 4)
	if err := s.AddUsage(Usage{SessionID: "d", Classification: "unavailable", DedupeKey: "5", At: usageBase}); err != nil {
		t.Fatal(err)
	}
	got, err := s.CostBySession([]string{"a", "b", "d", "missing"})
	if err != nil || len(got) != 2 || got["a"] != 300 || got["b"] != 50 {
		t.Fatalf("%v %v", got, err)
	}
	if none, err := s.CostBySession(nil); err != nil || none == nil || len(none) != 0 {
		t.Errorf("no ids: %v %v", none, err)
	}
}

// newIndexes are the indexes the usage-reads migration adds.
var newIndexes = []string{"usage_events_session_at", "usage_events_at", "work_entries_reply", "work_entries_undelivered"}

// indexNames are the database's index names.
func indexNames(t *testing.T, s *Store) []string {
	t.Helper()
	rows, err := s.DB.Query(`SELECT name FROM sqlite_master WHERE type = 'index'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// The indexes exist on a fresh database and on one from before the migration, and opening again
// changes nothing.
func TestUsageReadIndexesExistAfterOpen(t *testing.T) {
	cases := map[string]func(t *testing.T) string{
		"fresh": func(t *testing.T) string { return t.TempDir() + "/fresh.db" },
		"before the migration": func(t *testing.T) string {
			return seedDB(t, migrations[:migrationIndex(t, "usage_events_session_at")])
		},
	}
	for name, path := range cases {
		t.Run(name, func(t *testing.T) {
			p := path(t)
			for range 2 {
				s, err := Open(p)
				if err != nil {
					t.Fatal(err)
				}
				have := indexNames(t, s)
				for _, want := range newIndexes {
					if !slices.Contains(have, want) {
						t.Errorf("index %s missing from %v", want, have)
					}
				}
				_ = s.Close()
			}
		})
	}
}

// queryPlan is SQLite's plan for a query, one detail line per step.
func queryPlan(t *testing.T, s *Store, q string, args ...any) string {
	t.Helper()
	rows, err := s.DB.Query(`EXPLAIN QUERY PLAN `+q, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(plan, "\n")
}

// The session-scoped usage read, a consult's answer, the open consults and a role's undelivered
// entries are read through the new indexes.
func TestUsageAndLedgerReadsUseTheNewIndexes(t *testing.T) {
	s := openTest(t)
	for name, c := range map[string]struct {
		q     string
		args  []any
		index string
	}{
		"usage of sessions": {usageOfSessionsQuery, []any{`["a","b"]`}, "usage_events_session_at"},
		"answer of":         {answerOfQuery, []any{int64(7)}, "work_entries_reply"},
		"open consults":     {openConsultsQuery, []any{"w"}, "work_entries_reply"},
		"pending delivery":  {pendingDeliveryQuery, []any{"w", "worker"}, "work_entries_undelivered"},
	} {
		if plan := queryPlan(t, s, c.q, c.args...); !strings.Contains(plan, "INDEX "+c.index) {
			t.Errorf("%s: the plan %q does not use %s", name, plan, c.index)
		}
	}
}

// BenchmarkUsageReads compares reading every usage row with reading one session's, at 100,000
// rows over 1,000 sessions.
func BenchmarkUsageReads(b *testing.B) {
	s, err := Open(b.TempDir() + "/bench.db")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = s.Close() })
	tx, err := s.DB.Begin()
	if err != nil {
		b.Fatal(err)
	}
	for i := range 100_000 {
		if _, err := tx.Exec(`INSERT INTO usage_events(session_id, classification, dedupe_key, cost_micros, at) VALUES (?, 'estimated', ?, 1, ?)`,
			fmt.Sprintf("s%d", i%1000), fmt.Sprint(i), usageBase.Unix()+int64(i)); err != nil {
			b.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	b.Run("whole table", func(b *testing.B) {
		for b.Loop() {
			if rows, err := s.ListUsage("", time.Time{}); err != nil || len(rows) != 100_000 {
				b.Fatal(len(rows), err)
			}
		}
	})
	b.Run("one session", func(b *testing.B) {
		for b.Loop() {
			if rows, err := s.UsageOfSessions([]string{"s7"}); err != nil || len(rows) != 100 {
				b.Fatal(len(rows), err)
			}
		}
	})
}
