package memory

import (
	"database/sql"
	"fmt"
	"log/slog"
)

// The package's readers follow one of two rules for a row that fails to scan. A reader whose
// caller gets an error uses queryAll and returns the scan error. A reader that degrades quietly
// (search, lookups, status, background jobs) uses queryKept or calls warnSkippedRow: it leaves the
// row out, logs it and keeps the rows that scanned. A failed query or an error that cuts the rows
// short ends the read under both rules.

// queryAll runs query on q and scans every row with scan. A failed query, a failed scan and an
// error that cut the rows short are all returned, wrapped with what was being read, so a result is
// never silently truncated.
func queryAll[T any](q dbq, what string, scan func(*sql.Rows) (T, error), query string, args ...any) ([]T, error) {
	return queryRows(q, what, false, scan, query, args...)
}

// queryKept is queryAll for a reader that degrades quietly: a row that fails to scan is left out
// and logged, and the rows that scanned are kept.
func queryKept[T any](q dbq, what string, scan func(*sql.Rows) (T, error), query string, args ...any) ([]T, error) {
	return queryRows(q, what, true, scan, query, args...)
}

func queryRows[T any](q dbq, what string, skipBadRows bool, scan func(*sql.Rows) (T, error), query string, args ...any) ([]T, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", what, err)
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		switch {
		case err == nil:
			out = append(out, v)
		case skipBadRows:
			warnSkippedRow(what, err)
		default:
			return nil, fmt.Errorf("reading %s: %w", what, err)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading %s: %w", what, err)
	}
	return out, nil
}

// warnSkippedRow logs a row a reader that degrades quietly leaves out because it failed to scan.
func warnSkippedRow(what string, err error) {
	slog.Warn("memory: a row is left out because it cannot be read", "reading", what, "err", err)
}

// rowsDone reports the error that cut rows short, wrapped with what was being read; nil when every
// row was read.
func rowsDone(rows *sql.Rows, what string) error {
	if err := rows.Err(); err != nil {
		return fmt.Errorf("reading %s: %w", what, err)
	}
	return nil
}

// scanString scans a row of one text column.
func scanString(rows *sql.Rows) (s string, err error) {
	err = rows.Scan(&s)
	return s, err
}

// scanID scans a row of one integer column.
func scanID(rows *sql.Rows) (id int64, err error) {
	err = rows.Scan(&id)
	return id, err
}
