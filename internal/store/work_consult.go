package store

import (
	"database/sql"
	"errors"
	"time"
)

// ClaimInband decides that a consult's answer is delivered in-band, as the result of the worker's
// waiting tool call, and not as a message. In one transaction it ends the consult's wait (resolved_at
// of the consult, only if still unset) and marks the answer delivered. Of the in-band claim and the
// abandoning of the wait (AbandonWait, used by the timeout and by the orchestrator) exactly one wins,
// so an answer is never delivered both ways and never neither.
func (s *Store) ClaimInband(consultID, answerID int64, at time.Time) (bool, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE work_entries SET resolved_at = ? WHERE id = ? AND resolved_at IS NULL`, at.UnixMilli(), consultID)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return false, nil
	}
	res, err = tx.Exec(`UPDATE work_entries SET delivered_at = ? WHERE id = ? AND delivered_at IS NULL`, at.UnixMilli(), answerID)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return false, nil // the answer was already delivered: roll back, the wait stays as it was
	}
	return true, tx.Commit()
}

// AbandonWait ends a consult's in-band wait (resolved_at of the consult): from then on its answer
// can only be delivered as a message. It reports false when the wait had already ended.
func (s *Store) AbandonWait(consultID int64, at time.Time) (bool, error) {
	return s.ResolveEntry(consultID, at)
}

// AnswerOf is the consult_answer entry that replies to a consult.
func (s *Store) AnswerOf(consultID int64) (WorkEntry, bool, error) {
	e, err := scanEntry(s.DB.QueryRow(`SELECT `+entryCols+` FROM work_entries WHERE kind = 'consult_answer' AND reply_to = ? ORDER BY id LIMIT 1`, consultID))
	if errors.Is(err, sql.ErrNoRows) {
		return WorkEntry{}, false, nil
	}
	return e, err == nil, err
}

// EntriesOfKind lists a work item's entries of one kind, oldest first.
func (s *Store) EntriesOfKind(workID, kind string) ([]WorkEntry, error) {
	return s.queryEntries(`SELECT `+entryCols+` FROM work_entries WHERE work_id = ? AND kind = ? ORDER BY id`, workID, kind)
}

// RecentConsults lists consults across every work item, newest first, at most limit (all when
// limit is not positive).
func (s *Store) RecentConsults(limit int) ([]WorkEntry, error) {
	if limit <= 0 {
		limit = -1
	}
	return s.queryEntries(`SELECT `+entryCols+` FROM work_entries WHERE kind = 'consult' ORDER BY id DESC LIMIT ?`, limit)
}

// OpenConsults are the consults that have no answer yet, oldest first.
func (s *Store) OpenConsults(workID string) ([]WorkEntry, error) {
	return s.queryEntries(`SELECT `+entryCols+` FROM work_entries c WHERE c.work_id = ? AND c.kind = 'consult'
		AND NOT EXISTS (SELECT 1 FROM work_entries a WHERE a.kind = 'consult_answer' AND a.reply_to = c.id) ORDER BY c.id`, workID)
}
