package memory

import (
	"database/sql"
	"fmt"
)

// queryAll runs query on q and scans every row with scan. A failed query, a failed scan and an
// error that cut the rows short are all returned, wrapped with what was being read, so a result is
// never silently truncated.
func queryAll[T any](q dbq, what string, scan func(*sql.Rows) (T, error), query string, args ...any) ([]T, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", what, err)
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", what, err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading %s: %w", what, err)
	}
	return out, nil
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
