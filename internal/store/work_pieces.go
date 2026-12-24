package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

func unixMilli(t *time.Time) int64 {
	if t == nil || t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// ChangePiece reads a piece, lets fn change it and writes it back in one transaction. from limits
// the statuses it applies to (empty: any); changed is false, and nothing is written, when the
// piece is in another status or fn returns false. Every column that moves during the lifecycle
// is written, the routing ones included (a piece is re-routed when it starts and when it is
// escalated). Of any number of concurrent callers exactly one sees a status it may change.
func (s *Store) ChangePiece(workID string, version int, id string, from []string, fn func(*WorkPiece) bool) (p WorkPiece, changed bool, err error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return p, false, err
	}
	defer tx.Rollback()
	p, err = scanPiece(tx.QueryRow(`SELECT `+pieceCols+` FROM work_pieces WHERE work_id = ? AND version = ? AND id = ?`, workID, version, id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, fmt.Errorf("no piece %q in version %d", id, version)
	}
	if err != nil {
		return p, false, err
	}
	if len(from) > 0 {
		ok := false
		for _, f := range from {
			ok = ok || f == p.Status
		}
		if !ok {
			return p, false, nil
		}
	}
	if !fn(&p) {
		return p, false, nil
	}
	if err = txWritePiece(tx, p); err != nil {
		return p, false, err
	}
	return p, true, tx.Commit()
}

// txWritePiece writes every column of a piece that moves during the lifecycle, routing included.
func txWritePiece(tx *sql.Tx, p WorkPiece) error {
	_, err := tx.Exec(`UPDATE work_pieces SET tier=?, model=?, effort=?, est_low_micros=?, est_high_micros=?, status=?, blocked_reason=?, overridden=?,
		assignment_json=?, session_id=?, branch=?, worktree=?, attempts=?, escalations=?, rejections=?, merge_attempts=?, accepted=?, merged_sha=?,
		started_at=?, finished_at=?, fail_reason=?, review_round=?, reviewer_session=? WHERE work_id=? AND version=? AND id=?`,
		p.Tier, p.Model, p.Effort, p.EstLowMicros, p.EstHighMicros, p.Status, p.BlockedReason, b2i(p.Overridden),
		p.AssignmentJSON, p.SessionID, p.Branch, p.Worktree, p.Attempts, p.Escalations, p.Rejections, p.MergeAttempts, b2i(p.Accepted), p.MergedSHA,
		unixMilli(p.StartedAt), unixMilli(p.FinishedAt), p.FailReason, p.ReviewRound, p.ReviewerSession, p.WorkID, p.Version, p.ID)
	return err
}

// PieceBySession finds the piece a builder session works on (its current session).
func (s *Store) PieceBySession(workID, session string) (WorkPiece, bool, error) {
	if session == "" {
		return WorkPiece{}, false, nil
	}
	p, err := scanPiece(s.DB.QueryRow(`SELECT `+pieceCols+` FROM work_pieces WHERE work_id = ? AND session_id = ? ORDER BY version DESC LIMIT 1`, workID, session))
	if errors.Is(err, sql.ErrNoRows) {
		return WorkPiece{}, false, nil
	}
	return p, err == nil, err
}

// PieceByReviewer finds the piece a reviewer session reviews.
func (s *Store) PieceByReviewer(workID, session string) (WorkPiece, bool, error) {
	if session == "" {
		return WorkPiece{}, false, nil
	}
	p, err := scanPiece(s.DB.QueryRow(`SELECT `+pieceCols+` FROM work_pieces WHERE work_id = ? AND reviewer_session = ? ORDER BY version DESC LIMIT 1`, workID, session))
	if errors.Is(err, sql.ErrNoRows) {
		return WorkPiece{}, false, nil
	}
	return p, err == nil, err
}

// PieceBySessionAnywhere finds the piece whose current builder is the session, whatever the work
// item.
func (s *Store) PieceBySessionAnywhere(session string) (WorkPiece, bool, error) {
	if session == "" {
		return WorkPiece{}, false, nil
	}
	p, err := scanPiece(s.DB.QueryRow(`SELECT `+pieceCols+` FROM work_pieces WHERE session_id = ? ORDER BY version DESC LIMIT 1`, session))
	if errors.Is(err, sql.ErrNoRows) {
		return WorkPiece{}, false, nil
	}
	return p, err == nil, err
}

// SetIntegration records the work's integration branch and worktree. The branch is only set while
// it is empty (it reports whether this call set it); the worktree is rewritten whenever it differs.
func (s *Store) SetIntegration(workID, branch, worktree string) (Work, bool, error) {
	var set bool
	w, err := s.UpdateWork(workID, func(x *Work) error {
		if x.IntegrationBranch == "" && branch != "" {
			x.IntegrationBranch, set = branch, true
		}
		if worktree != "" {
			x.IntegrationWorktree = worktree
		}
		return nil
	})
	return w, set, err
}

// PieceSessions lists every builder session a piece has had (the current one last), from the
// piece_started entries of the ledger. Their costs together are the piece's cost.
func (s *Store) PieceSessions(workID, pieceID string) ([]string, error) {
	es, err := s.EntriesOfKind(workID, "piece_started")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range es {
		if p, _ := e.Data["piece"].(string); p == pieceID {
			if sess, _ := e.Data["session"].(string); sess != "" {
				out = append(out, sess)
			}
		}
	}
	return out, nil
}

// PieceSessionMap maps every piece id of a work item to the builder sessions it has had.
func (s *Store) PieceSessionMap(workID string) (map[string][]string, error) {
	es, err := s.EntriesOfKind(workID, "piece_started")
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, e := range es {
		p, _ := e.Data["piece"].(string)
		sess, _ := e.Data["session"].(string)
		if p != "" && sess != "" {
			out[p] = append(out[p], sess)
		}
	}
	return out, nil
}

// ReviewSessionMap maps every piece id of a work item to the reviewer sessions it has had, from
// the review_started entries of the ledger. The whole-change review is under the empty id.
func (s *Store) ReviewSessionMap(workID string) (map[string][]string, error) {
	es, err := s.EntriesOfKind(workID, "review_started")
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, e := range es {
		p, _ := e.Data["piece"].(string)
		sess, _ := e.Data["session"].(string)
		if sess != "" {
			out[p] = append(out[p], sess)
		}
	}
	return out, nil
}

// HasLifecycle says a piece has done something that a revision of the plan must not undo: a builder
// worked on it, or it was merged, skipped or failed.
func HasLifecycle(p WorkPiece) bool {
	switch p.Status {
	case PieceStatusBuilding, PieceStatusReviewing, PieceStatusVerifying, PieceStatusMerged, PieceStatusSkipped, PieceStatusFailed:
		return true
	}
	return p.SessionID != "" || p.Attempts > 0 || p.ReviewerSession != "" || p.MergedSHA != ""
}

func txPieces(tx *sql.Tx, workID string, version int) ([]WorkPiece, error) {
	rows, err := tx.Query(`SELECT `+pieceCols+` FROM work_pieces WHERE work_id = ? AND version = ? ORDER BY rowid`, workID, version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkPiece
	for rows.Next() {
		p, err := scanPiece(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// CarryPieces gives the pieces of graph version toVersion the lifecycle of the same pieces in the
// newest earlier version: a piece that was merged stays merged, a piece with a builder keeps its
// session, branch and counters (and the route it was started with). It runs when a new graph
// becomes the one that executes, in one transaction. It is idempotent: a piece of the new version
// that is no longer untouched is left alone. A started piece the new version does not have is
// copied over, so a revision cannot make started work disappear. It returns the rows it wrote.
func (s *Store) CarryPieces(workID string, toVersion int) ([]WorkPiece, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var from int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM work_pieces WHERE work_id = ? AND version < ?`, workID, toVersion).Scan(&from); err != nil {
		return nil, err
	}
	if from == 0 {
		return nil, nil
	}
	old, err := txPieces(tx, workID, from)
	if err != nil {
		return nil, err
	}
	cur, err := txPieces(tx, workID, toVersion)
	if err != nil {
		return nil, err
	}
	curBy := map[string]WorkPiece{}
	for _, p := range cur {
		curBy[p.ID] = p
	}
	var carried []WorkPiece
	for _, o := range old {
		if !HasLifecycle(o) {
			continue
		}
		n, exists := curBy[o.ID]
		if exists && (HasLifecycle(n) || (n.Status != PieceStatusPlanned && n.Status != PieceStatusBlocked)) {
			continue // carried already, or running in the new version
		}
		row := o
		if exists {
			row = n
			row.Tier, row.Model, row.Effort, row.EstLowMicros, row.EstHighMicros, row.AssignmentJSON, row.Overridden = o.Tier, o.Model, o.Effort, o.EstLowMicros, o.EstHighMicros, o.AssignmentJSON, o.Overridden
			row.Status, row.BlockedReason, row.SessionID, row.Branch, row.Worktree = o.Status, o.BlockedReason, o.SessionID, o.Branch, o.Worktree
			row.Attempts, row.Escalations, row.Rejections, row.MergeAttempts, row.Accepted, row.MergedSHA = o.Attempts, o.Escalations, o.Rejections, o.MergeAttempts, o.Accepted, o.MergedSHA
			row.StartedAt, row.FinishedAt, row.FailReason, row.ReviewRound, row.ReviewerSession = o.StartedAt, o.FinishedAt, o.FailReason, o.ReviewRound, o.ReviewerSession
			if err := txWritePiece(tx, row); err != nil {
				return nil, err
			}
		} else {
			row.Version = toVersion
			if _, err := tx.Exec(`INSERT INTO work_pieces(`+pieceCols+`) VALUES(`+strings.TrimSuffix(strings.Repeat("?,", 30), ",")+`)`,
				row.WorkID, row.ID, row.Version, row.Kind, row.Grade, row.Tier, row.Model, row.Effort, row.EstLowMicros, row.EstHighMicros, row.Status, row.BlockedReason,
				b2i(row.Overridden), row.AssignmentJSON, row.GradeJSON, row.Repo, row.SessionID, row.Branch, row.Worktree, row.Attempts, row.Escalations, row.Rejections,
				row.MergeAttempts, b2i(row.Accepted), row.MergedSHA, unixMilli(row.StartedAt), unixMilli(row.FinishedAt), row.FailReason, row.ReviewRound, row.ReviewerSession); err != nil {
				return nil, err
			}
		}
		carried = append(carried, row)
	}
	return carried, tx.Commit()
}

// SetGraphJSON replaces the stored graph of a version (the pieces' rows are not touched).
func (s *Store) SetGraphJSON(workID string, version int, graphJSON string) error {
	_, err := s.DB.Exec(`UPDATE work_graphs SET graph_json = ? WHERE work_id = ? AND version = ?`, graphJSON, workID, version)
	return err
}

// SessionsCostMicros is what the sessions cost together at list price, in micro-dollars. A
// non-zero before counts only the usage stamped before it.
func (s *Store) SessionsCostMicros(ids []string, before time.Time) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	q := `SELECT COALESCE(SUM(cost_micros), 0) FROM usage_events WHERE session_id IN (?` + strings.Repeat(",?", len(ids)-1) + `)`
	args := make([]any, 0, len(ids)+1)
	for _, id := range ids {
		args = append(args, id)
	}
	if !before.IsZero() {
		q += ` AND at < ?`
		args = append(args, before.Unix())
	}
	var n int64
	err := s.DB.QueryRow(q, args...).Scan(&n)
	return n, err
}

// CostBySession is what each of the sessions cost at list price, in micro-dollars, read in one
// query. A session with no priced usage is left out.
func (s *Store) CostBySession(ids []string) (map[string]int64, error) {
	out := map[string]int64{}
	if len(ids) == 0 {
		return out, nil
	}
	list, err := jsonList(ids)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(`SELECT session_id, SUM(cost_micros) FROM usage_events
		WHERE session_id IN (SELECT value FROM json_each(?)) AND cost_micros IS NOT NULL GROUP BY session_id`, list)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int64
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// RoleSession is one of a work item's sessions: its id and the model it runs on.
type RoleSession struct {
	ID    string
	Model string
}

// WorkSessionsOfRole lists a work item's sessions of a role ("manager", "worker", "reviewer"),
// oldest first.
func (s *Store) WorkSessionsOfRole(workID, role string) ([]RoleSession, error) {
	rows, err := s.DB.Query(`SELECT id, model FROM sessions WHERE work_id = ? AND role = ? ORDER BY started_at, id`, workID, role)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RoleSession
	for rows.Next() {
		var r RoleSession
		if err := rows.Scan(&r.ID, &r.Model); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
