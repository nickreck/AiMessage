package cloud

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
)

// personalRecord is a record of one account's personal space: never part of a repo, read only by
// the account OwnerID.
type personalRecord struct {
	OwnerID   int64
	Kind      string
	ID        string
	MachineID string
	UpdatedAt time.Time
	Body      json.RawMessage
}

// putPersonal writes rec as of now, replacing the owner's record of the same kind and id. It then
// forgets every record not written within wire.ReplyLife, and the owner's records beyond
// wire.MaxReplies, oldest first.
func (s *store) putPersonal(ctx context.Context, rec personalRecord, now time.Time) error {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO personal_records (owner_id, kind, id, machine_id, updated_at, body)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (owner_id, kind, id) DO UPDATE SET machine_id = excluded.machine_id,
				updated_at = excluded.updated_at, body = excluded.body`,
			rec.OwnerID, rec.Kind, rec.ID, rec.MachineID, nanos(now), string(rec.Body)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM personal_records WHERE updated_at < ?`,
			nanos(now.Add(-wire.ReplyLife))); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM personal_records WHERE rowid IN (SELECT rowid FROM personal_records
			WHERE owner_id = ? ORDER BY updated_at DESC, rowid DESC LIMIT -1 OFFSET ?)`, rec.OwnerID, wire.MaxReplies)
		return err
	})
	if err != nil {
		return fmt.Errorf("saving %s %s: %w", rec.Kind, rec.ID, err)
	}
	return nil
}

// personal returns the owner's record of kind and id when it was written at or after since, and
// errNotFound otherwise.
func (s *store) personal(ctx context.Context, ownerID int64, kind, id string, since time.Time) (personalRecord, error) {
	rec := personalRecord{OwnerID: ownerID, Kind: kind, ID: id}
	var updated int64
	var body string
	err := s.db.QueryRowContext(ctx, `SELECT machine_id, updated_at, body FROM personal_records
		WHERE owner_id = ? AND kind = ? AND id = ? AND updated_at >= ?`, ownerID, kind, id, nanos(since)).
		Scan(&rec.MachineID, &updated, &body)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return personalRecord{}, errNotFound
	case err != nil:
		return personalRecord{}, fmt.Errorf("reading %s %s: %w", kind, id, err)
	}
	rec.UpdatedAt, rec.Body = fromNanos(updated), json.RawMessage(body)
	return rec, nil
}
