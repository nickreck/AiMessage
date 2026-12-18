package store

import (
	"database/sql"
	"errors"
	"fmt"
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
	_, err = tx.Exec(`UPDATE work_pieces SET tier=?, model=?, effort=?, est_low_micros=?, est_high_micros=?, status=?, blocked_reason=?, overridden=?,
		assignment_json=?, session_id=?, branch=?, worktree=?, attempts=?, escalations=?, rejections=?, merge_attempts=?, accepted=?, merged_sha=?,
		started_at=?, finished_at=?, fail_reason=?, review_round=?, reviewer_session=? WHERE work_id=? AND version=? AND id=?`,
		p.Tier, p.Model, p.Effort, p.EstLowMicros, p.EstHighMicros, p.Status, p.BlockedReason, b2i(p.Overridden),
		p.AssignmentJSON, p.SessionID, p.Branch, p.Worktree, p.Attempts, p.Escalations, p.Rejections, p.MergeAttempts, b2i(p.Accepted), p.MergedSHA,
		unixMilli(p.StartedAt), unixMilli(p.FinishedAt), p.FailReason, p.ReviewRound, p.ReviewerSession, workID, version, id)
	if err != nil {
		return p, false, err
	}
	return p, true, tx.Commit()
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
	p, err := scanPiece(s.DB.QueryRow(`SELECT `+pieceCols+` FROM work_pieces WHERE session_id = ? LIMIT 1`, session))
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
