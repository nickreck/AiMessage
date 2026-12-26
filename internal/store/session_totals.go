package store

import "fmt"

// SessionTotals is what one agent session used: its tokens and requests (from the usage events),
// and its turns, tool calls and their errors, lines added and removed and context compactions
// (from the transcript facts). CacheWrite counts cache writes kept for five minutes and for an
// hour; Requests counts usage events.
type SessionTotals struct {
	Input, Output, CacheRead, CacheWrite, Requests                      int64
	Turns, ToolCalls, ToolErrors, LinesAdded, LinesRemoved, Compactions int64
}

// SessionTotals is what each of the sessions used, read in a few queries per table. A session with no
// usage events and no facts is left out.
func (s *Store) SessionTotals(ids []string) (map[string]SessionTotals, error) {
	out := map[string]SessionTotals{}
	if len(ids) == 0 {
		return out, nil
	}
	list, err := jsonList(ids)
	if err != nil {
		return nil, err
	}
	err = s.sumBySession(`SELECT session_id, COALESCE(SUM(input_tokens), 0), COALESCE(SUM(output_tokens), 0),
		COALESCE(SUM(cache_read_tokens), 0), COALESCE(SUM(cache_5m_tokens), 0) + COALESCE(SUM(cache_1h_tokens), 0), COUNT(*)
		FROM usage_events WHERE session_id IN (SELECT value FROM json_each(?)) GROUP BY session_id`, list, out,
		func(t *SessionTotals) []any {
			return []any{&t.Input, &t.Output, &t.CacheRead, &t.CacheWrite, &t.Requests}
		})
	if err != nil {
		return nil, fmt.Errorf("reading the usage of sessions: %w", err)
	}
	// The transcript facts are keyed by the agent's own id ("claude:<provider session>") when they
	// are read from its transcript, so they reach a Guild session through its provider session;
	// facts keyed by the Guild id itself count too.
	for _, q := range []string{
		`SELECT session_id, SUM(turns), SUM(tool_calls), SUM(tool_errors), SUM(lines_added),
			SUM(lines_removed), SUM(compactions)
			FROM facts WHERE session_id IN (SELECT value FROM json_each(?)) GROUP BY session_id`,
		`SELECT s.id, SUM(f.turns), SUM(f.tool_calls), SUM(f.tool_errors), SUM(f.lines_added),
			SUM(f.lines_removed), SUM(f.compactions)
			FROM sessions s JOIN facts f ON f.session_id = s.tool || ':' || s.provider_session
			WHERE s.provider_session != '' AND s.id IN (SELECT value FROM json_each(?)) GROUP BY s.id`,
	} {
		err = s.sumBySession(q, list, out, func(t *SessionTotals) []any {
			return []any{&t.Turns, &t.ToolCalls, &t.ToolErrors, &t.LinesAdded, &t.LinesRemoved, &t.Compactions}
		})
		if err != nil {
			return nil, fmt.Errorf("reading the facts of sessions: %w", err)
		}
	}
	return out, nil
}

// sumBySession runs a query whose rows are a session id and sums, scans the sums into the fields
// fields names, and adds them to that session's totals.
func (s *Store) sumBySession(q, list string, out map[string]SessionTotals, fields func(*SessionTotals) []any) error {
	rows, err := s.DB.Query(q, list)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var t SessionTotals
		if err := rows.Scan(append([]any{&id}, fields(&t)...)...); err != nil {
			return err
		}
		out[id] = out[id].Plus(t)
	}
	return rows.Err()
}

// Plus is t and u added together.
func (t SessionTotals) Plus(u SessionTotals) SessionTotals {
	return SessionTotals{Input: t.Input + u.Input, Output: t.Output + u.Output, CacheRead: t.CacheRead + u.CacheRead,
		CacheWrite: t.CacheWrite + u.CacheWrite, Requests: t.Requests + u.Requests, Turns: t.Turns + u.Turns,
		ToolCalls: t.ToolCalls + u.ToolCalls, ToolErrors: t.ToolErrors + u.ToolErrors, LinesAdded: t.LinesAdded + u.LinesAdded,
		LinesRemoved: t.LinesRemoved + u.LinesRemoved, Compactions: t.Compactions + u.Compactions}
}

// CommitTotals is the size of what a session committed: lines added and removed, and files
// changed, summed over its commits.
type CommitTotals struct {
	Additions, Deletions, Files int64
}

// CommitTotals is the size of the commits of each of the sessions. A session with no commits is
// left out.
func (s *Store) CommitTotals(ids []string) (map[string]CommitTotals, error) {
	out := map[string]CommitTotals{}
	if len(ids) == 0 {
		return out, nil
	}
	list, err := jsonList(ids)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(`SELECT session_id, SUM(additions), SUM(deletions), SUM(files) FROM session_commits
		WHERE session_id IN (SELECT value FROM json_each(?)) GROUP BY session_id`, list)
	if err != nil {
		return nil, fmt.Errorf("reading the commits of sessions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var t CommitTotals
		if err := rows.Scan(&id, &t.Additions, &t.Deletions, &t.Files); err != nil {
			return nil, fmt.Errorf("reading the commits of sessions: %w", err)
		}
		out[id] = t
	}
	return out, rows.Err()
}
