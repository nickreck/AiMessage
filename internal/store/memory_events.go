package store

import "time"

// MemoryEvent is one time memory was consulted: the recall block a hook
// injected, or a tool call an agent made. It lets the app show whether
// memory is being checked before work starts.
type MemoryEvent struct {
	At        time.Time
	Kind      string // recall, search, context, explore, read or record
	Source    string // hook or mcp
	Event     string // hook event or tool name
	SessionID string
	Repo      string
	Query     string
	Hits      int    // memory items returned
	IDs       string // comma-separated item ids, at most a few dozen
	Chars     int    // size of the text handed to the agent
}

// AddMemoryEvent records one memory event.
func (s *Store) AddMemoryEvent(e MemoryEvent) error {
	if e.At.IsZero() {
		e.At = time.Now()
	}
	_, err := s.DB.Exec(`INSERT INTO memory_events(at, kind, source, event, session_id, repo, query, hits, ids, chars) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		e.At.Unix(), e.Kind, e.Source, e.Event, e.SessionID, e.Repo, e.Query, e.Hits, e.IDs, e.Chars)
	return err
}

// ListMemoryEvents returns the events in [from, to), oldest first.
func (s *Store) ListMemoryEvents(from, to time.Time) ([]MemoryEvent, error) {
	rows, err := s.DB.Query(`SELECT at, kind, source, event, session_id, repo, query, hits, ids, chars FROM memory_events WHERE at >= ? AND at < ? ORDER BY at, id`,
		from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MemoryEvent{}
	for rows.Next() {
		var e MemoryEvent
		var at int64
		if err := rows.Scan(&at, &e.Kind, &e.Source, &e.Event, &e.SessionID, &e.Repo, &e.Query, &e.Hits, &e.IDs, &e.Chars); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0)
		out = append(out, e)
	}
	return out, rows.Err()
}
