package store

import (
	"strings"
	"time"
	"unicode/utf8"
)

// ToolCallErrorMax is how many characters of a tool call's error are kept.
const ToolCallErrorMax = 500

// WorkToolCall is one work tool call (MCP) a job's agent made, allowed or refused. The arguments
// are not kept, only the size of their JSON.
type WorkToolCall struct {
	ID        int64     `json:"id"`
	WorkID    string    `json:"work_id"`
	SessionID string    `json:"session_id,omitempty"`
	Role      string    `json:"role,omitempty"`
	PieceID   string    `json:"piece_id,omitempty"`
	Name      string    `json:"name"`
	At        time.Time `json:"at"`
	// DurationMS is how long the call took (for consult_manager, the wait for its answer).
	DurationMS int64  `json:"duration_ms"`
	OK         bool   `json:"ok"`
	Error      string `json:"error,omitempty"`
	ArgsBytes  int    `json:"args_bytes"`
	IdemKey    string `json:"idem_key,omitempty"`
}

// AddToolCall records a work tool call and returns its id. The error text is cut to
// ToolCallErrorMax characters.
func (s *Store) AddToolCall(c WorkToolCall) (int64, error) {
	if c.At.IsZero() {
		c.At = time.Now()
	}
	errText := strings.TrimSpace(c.Error)
	if utf8.RuneCountInString(errText) > ToolCallErrorMax {
		errText = string([]rune(errText)[:ToolCallErrorMax])
	}
	ok := 0
	if c.OK {
		ok = 1
	}
	res, err := s.DB.Exec(`INSERT INTO work_tool_calls(work_id, session_id, role, piece_id, name, at, duration_ms, ok, error, args_bytes, idem_key)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.WorkID, c.SessionID, c.Role, c.PieceID, c.Name, c.At.UnixMilli(), c.DurationMS, ok, errText, c.ArgsBytes, c.IdemKey)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ListToolCalls returns the tool calls of a work item (every work item when workID is empty) made
// at or after since (all when zero), oldest first.
func (s *Store) ListToolCalls(workID string, since time.Time) ([]WorkToolCall, error) {
	q := `SELECT id, work_id, session_id, role, piece_id, name, at, duration_ms, ok, error, args_bytes, idem_key FROM work_tool_calls WHERE at >= ?`
	args := []any{int64(0)}
	if !since.IsZero() {
		args[0] = since.UnixMilli()
	}
	if workID != "" {
		q += ` AND work_id = ?`
		args = append(args, workID)
	}
	q += ` ORDER BY at, id`
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkToolCall
	for rows.Next() {
		var c WorkToolCall
		var at int64
		var ok int
		if err := rows.Scan(&c.ID, &c.WorkID, &c.SessionID, &c.Role, &c.PieceID, &c.Name, &at, &c.DurationMS, &ok, &c.Error, &c.ArgsBytes, &c.IdemKey); err != nil {
			return nil, err
		}
		c.At, c.OK = time.UnixMilli(at), ok != 0
		out = append(out, c)
	}
	return out, rows.Err()
}
