package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// WorkGraph is the plan graph a planner submitted for one plan version, stored as submitted. The
// pieces' grades and assignments are in work_pieces.
type WorkGraph struct {
	WorkID    string `json:"work_id"`
	Version   int    `json:"version"`
	GraphJSON string `json:"-"`
	// PlanGrade is the graded plan, 1 to 5.
	PlanGrade int       `json:"plan_grade"`
	CreatedAt time.Time `json:"created_at"`
}

// Piece statuses. A piece is planned until its dependencies are merged, ready when they are,
// building while a builder works on it, reviewing while its independent reviewer checks it,
// verifying while the planner decides on the review (and while its merge into the integration
// branch is pending), then merged. failed and blocked wait for the owner;
// skipped is a piece the owner dropped (it counts as done for the pieces that depend on it).
const (
	PieceStatusPlanned   = "planned"
	PieceStatusReady     = "ready"
	PieceStatusBuilding  = "building"
	PieceStatusReviewing = "reviewing"
	PieceStatusVerifying = "verifying"
	PieceStatusMerged    = "merged"
	PieceStatusFailed    = "failed"
	PieceStatusBlocked   = "blocked"
	PieceStatusSkipped   = "skipped"
)

// WorkPiece is one piece of a stored graph with its grade and routing.
type WorkPiece struct {
	WorkID        string `json:"work_id"`
	ID            string `json:"id"`
	Version       int    `json:"version"`
	Kind          string `json:"kind"`
	Grade         int    `json:"grade"`
	Tier          int    `json:"tier"`
	Model         string `json:"model,omitempty"`
	Effort        string `json:"effort,omitempty"`
	EstLowMicros  int64  `json:"est_low_micros"`
	EstHighMicros int64  `json:"est_high_micros"`
	Status        string `json:"status"`
	BlockedReason string `json:"blocked_reason,omitempty"`
	// Overridden is true when the owner chose the model and effort.
	Overridden bool `json:"overridden,omitempty"`
	// AssignmentJSON and GradeJSON are the full routing result and grade breakdown.
	AssignmentJSON string `json:"-"`
	GradeJSON      string `json:"-"`

	// Lifecycle (v2 builders). SessionID is the current builder; Branch and Worktree its own.
	SessionID     string `json:"session,omitempty"`
	Branch        string `json:"branch,omitempty"`
	Worktree      string `json:"worktree,omitempty"`
	Attempts      int    `json:"attempts"`
	Escalations   int    `json:"escalations"`
	Rejections    int    `json:"rejections"`
	MergeAttempts int    `json:"merge_attempts"`
	// Accepted is set when the planner accepted the piece: its merge is pending or being retried.
	Accepted   bool       `json:"accepted,omitempty"`
	MergedSHA  string     `json:"merged_sha,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	FailReason string     `json:"fail_reason,omitempty"`
	// ReviewRound counts the reviews asked for (one per report_done that went to review);
	// ReviewerSession is the piece's reviewer, kept for every round.
	ReviewRound     int    `json:"review_round"`
	ReviewerSession string `json:"reviewer_session,omitempty"`
	// Repo is the project the piece changes: "" for the work item's primary one.
	Repo string `json:"repo,omitempty"`
}

const pieceBaseCols = `work_id, id, version, kind, grade, tier, model, effort, est_low_micros, est_high_micros, status, blocked_reason, overridden, assignment_json, grade_json, repo`
const pieceCols = pieceBaseCols + `, session_id, branch, worktree, attempts, escalations, rejections, merge_attempts, accepted, merged_sha, started_at, finished_at, fail_reason, review_round, reviewer_session`

func scanPiece(sc rowScanner) (WorkPiece, error) {
	var p WorkPiece
	var over, acc int
	var started, finished int64
	err := sc.Scan(&p.WorkID, &p.ID, &p.Version, &p.Kind, &p.Grade, &p.Tier, &p.Model, &p.Effort, &p.EstLowMicros, &p.EstHighMicros,
		&p.Status, &p.BlockedReason, &over, &p.AssignmentJSON, &p.GradeJSON, &p.Repo,
		&p.SessionID, &p.Branch, &p.Worktree, &p.Attempts, &p.Escalations, &p.Rejections, &p.MergeAttempts, &acc, &p.MergedSHA, &started, &finished, &p.FailReason, &p.ReviewRound, &p.ReviewerSession)
	p.Overridden, p.Accepted = over != 0, acc != 0
	if started > 0 {
		t := time.UnixMilli(started)
		p.StartedAt = &t
	}
	if finished > 0 {
		t := time.UnixMilli(finished)
		p.FinishedAt = &t
	}
	return p, err
}

// SaveGraph stores a graph and its pieces for a plan version, replacing what was stored for that
// version before (its created_at is kept).
func (s *Store) SaveGraph(g WorkGraph, pieces []WorkPiece) error {
	if g.CreatedAt.IsZero() {
		g.CreatedAt = time.Now()
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO work_graphs(work_id, version, graph_json, plan_grade, created_at) VALUES(?,?,?,?,?)
		ON CONFLICT(work_id, version) DO UPDATE SET graph_json=excluded.graph_json, plan_grade=excluded.plan_grade`,
		g.WorkID, g.Version, g.GraphJSON, g.PlanGrade, g.CreatedAt.UnixMilli()); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM work_pieces WHERE work_id = ? AND version = ?`, g.WorkID, g.Version); err != nil {
		return err
	}
	for _, p := range pieces {
		if _, err := tx.Exec(`INSERT INTO work_pieces(`+pieceBaseCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			g.WorkID, p.ID, g.Version, p.Kind, p.Grade, p.Tier, p.Model, p.Effort, p.EstLowMicros, p.EstHighMicros, p.Status,
			p.BlockedReason, b2i(p.Overridden), p.AssignmentJSON, p.GradeJSON, p.Repo); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func scanGraph(sc rowScanner) (WorkGraph, error) {
	var g WorkGraph
	var created int64
	if err := sc.Scan(&g.WorkID, &g.Version, &g.GraphJSON, &g.PlanGrade, &created); err != nil {
		return WorkGraph{}, err
	}
	g.CreatedAt = time.UnixMilli(created)
	return g, nil
}

// GetGraph loads the graph stored for a plan version.
func (s *Store) GetGraph(workID string, version int) (WorkGraph, bool, error) {
	g, err := scanGraph(s.DB.QueryRow(`SELECT work_id, version, graph_json, plan_grade, created_at FROM work_graphs WHERE work_id = ? AND version = ?`, workID, version))
	if errors.Is(err, sql.ErrNoRows) {
		return WorkGraph{}, false, nil
	}
	return g, err == nil, err
}

// LatestGraph loads the newest graph of a work item whose version is at most maxVersion (0 means
// any version).
func (s *Store) LatestGraph(workID string, maxVersion int) (WorkGraph, bool, error) {
	q := `SELECT work_id, version, graph_json, plan_grade, created_at FROM work_graphs WHERE work_id = ?`
	args := []any{workID}
	if maxVersion > 0 {
		q += ` AND version <= ?`
		args = append(args, maxVersion)
	}
	g, err := scanGraph(s.DB.QueryRow(q+` ORDER BY version DESC LIMIT 1`, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return WorkGraph{}, false, nil
	}
	return g, err == nil, err
}

// Pieces lists the pieces stored for a graph version in id order.
func (s *Store) Pieces(workID string, version int) ([]WorkPiece, error) {
	rows, err := s.DB.Query(`SELECT `+pieceCols+` FROM work_pieces WHERE work_id = ? AND version = ? ORDER BY rowid`, workID, version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkPiece{}
	for rows.Next() {
		p, err := scanPiece(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetPiece loads one piece of a graph version.
func (s *Store) GetPiece(workID string, version int, id string) (WorkPiece, bool, error) {
	p, err := scanPiece(s.DB.QueryRow(`SELECT `+pieceCols+` FROM work_pieces WHERE work_id = ? AND version = ? AND id = ?`, workID, version, id))
	if errors.Is(err, sql.ErrNoRows) {
		return WorkPiece{}, false, nil
	}
	return p, err == nil, err
}

// UpdatePiece rewrites a piece's routing fields.
func (s *Store) UpdatePiece(p WorkPiece) error {
	res, err := s.DB.Exec(`UPDATE work_pieces SET tier=?, model=?, effort=?, est_low_micros=?, est_high_micros=?, status=?, blocked_reason=?,
		overridden=?, assignment_json=? WHERE work_id=? AND version=? AND id=?`,
		p.Tier, p.Model, p.Effort, p.EstLowMicros, p.EstHighMicros, p.Status, p.BlockedReason, b2i(p.Overridden), p.AssignmentJSON,
		p.WorkID, p.Version, p.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("no piece %q in version %d", p.ID, p.Version)
	}
	return nil
}

// PieceOverrides are the owner's route choices by piece id: for each id the overridden piece of
// the newest graph version that has one.
func (s *Store) PieceOverrides(workID string) (map[string]WorkPiece, error) {
	rows, err := s.DB.Query(`SELECT `+pieceCols+` FROM work_pieces WHERE work_id = ? AND overridden = 1 ORDER BY version`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]WorkPiece{}
	for rows.Next() {
		p, err := scanPiece(rows)
		if err != nil {
			return nil, err
		}
		out[p.ID] = p
	}
	return out, rows.Err()
}

// MergeEntryData sets keys in a ledger entry's data, keeping the others.
func (s *Store) MergeEntryData(id int64, patch map[string]any) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw string
	if err := tx.QueryRow(`SELECT data FROM work_entries WHERE id = ?`, id).Scan(&raw); err != nil {
		return err
	}
	data := map[string]any{}
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &data)
	}
	for k, v := range patch {
		data[k] = v
	}
	out, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE work_entries SET data = ? WHERE id = ?`, string(out), id); err != nil {
		return err
	}
	return tx.Commit()
}

// FirstPieces are the pieces of a work item as the first graph version that had each of them
// stored them, by piece id: how they were graded when they were planned, before any regrade, a
// revised plan or an override.
func (s *Store) FirstPieces(workID string) (map[string]WorkPiece, error) {
	rows, err := s.DB.Query(`SELECT `+pieceCols+` FROM work_pieces w WHERE work_id = ?
		AND version = (SELECT MIN(version) FROM work_pieces WHERE work_id = w.work_id AND id = w.id)`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]WorkPiece{}
	for rows.Next() {
		p, err := scanPiece(rows)
		if err != nil {
			return nil, err
		}
		out[p.ID] = p
	}
	return out, rows.Err()
}
