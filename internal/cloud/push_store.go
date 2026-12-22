package cloud

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
)

var errTooManyDevices = errors.New("too many devices")

// putPushDevice registers the phone d of the account ownerID for the repo, replacing what that
// phone registered before. A token belongs to one phone signed in to one account, so registering
// it drops it from every other account and phone id. A phone that would be the account's
// MaxPhones+1st in the repo gives errTooManyDevices and changes nothing.
func (s *store) putPushDevice(ctx context.Context, ownerID int64, repo string, d wire.PushDevice, now time.Time) error {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM push_devices WHERE token = ? AND (owner_id != ? OR device_id != ?)`,
			d.Token, ownerID, d.DeviceID); err != nil {
			return err
		}
		var others int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM push_devices WHERE owner_id = ? AND repo = ? AND device_id != ?`,
			ownerID, repo, d.DeviceID).Scan(&others); err != nil {
			return err
		}
		if others >= wire.MaxPhones {
			return errTooManyDevices
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO push_devices (owner_id, repo, device_id, token, environment, teammates, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (owner_id, repo, device_id) DO UPDATE SET token = excluded.token,
				environment = excluded.environment, teammates = excluded.teammates, updated_at = excluded.updated_at`,
			ownerID, repo, d.DeviceID, d.Token, d.Environment, d.Teammates, nanos(now))
		return err
	})
	if err != nil {
		return fmt.Errorf("registering push device %s: %w", d.DeviceID, err)
	}
	return nil
}

// deletePushDevice unregisters the account's phone for the repo. A phone not registered is no
// error.
func (s *store) deletePushDevice(ctx context.Context, ownerID int64, repo, deviceID string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM push_devices WHERE owner_id = ? AND repo = ? AND device_id = ?`,
		ownerID, repo, deviceID); err != nil {
		return fmt.Errorf("unregistering push device %s: %w", deviceID, err)
	}
	return nil
}

// pushTarget is where one notification goes: a phone's token and its APNs environment.
type pushTarget struct {
	token, environment string
}

// pushRecipients returns the phones to tell about an item of the account ownerID in the repo:
// every phone of that account, and every other account's phone that asked to hear about
// teammates' work, leaving out the phones of the account skip (0 skips none).
func (s *store) pushRecipients(ctx context.Context, repo string, ownerID, skip int64) ([]pushTarget, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT token, environment FROM push_devices
		WHERE repo = ? AND (owner_id = ? OR teammates) AND owner_id != ? ORDER BY owner_id, device_id`, repo, ownerID, skip)
	if err != nil {
		return nil, fmt.Errorf("reading push devices of %s: %w", repo, err)
	}
	defer rows.Close()
	var out []pushTarget
	for rows.Next() {
		var t pushTarget
		if err := rows.Scan(&t.token, &t.environment); err != nil {
			return nil, fmt.Errorf("reading push devices of %s: %w", repo, err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading push devices of %s: %w", repo, err)
	}
	return out, nil
}

// forgetPushToken drops a token Apple said is no longer valid, from every repo.
func (s *store) forgetPushToken(ctx context.Context, token string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM push_devices WHERE token = ?`, token); err != nil {
		return fmt.Errorf("forgetting a push token: %w", err)
	}
	return nil
}

// pushKey names one event of one record, so it is pushed once however often the record is sent.
type pushKey struct {
	repo, kind, recordID, event, ref string
}

// pruneStale forgets what is no longer worth keeping as of now: the events pushed more than
// pushMemory before, except the lifelong ones, which go once their record is gone or deleted, and
// the phones not registered again within pushDeviceLife. A phone registers again whenever its app
// comes to the foreground, which needs read access, so a teammate who lost access stops being told
// once their registration ages out.
func (s *store) pruneStale(ctx context.Context, now time.Time) error {
	lifelong := strings.TrimSuffix(strings.Repeat("?, ", len(lifelongEvents)), ", ")
	args := []any{nanos(now.Add(-pushMemory))}
	for range 2 {
		for _, e := range lifelongEvents {
			args = append(args, e)
		}
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM push_sent
			WHERE (sent_at < ? AND event NOT IN (`+lifelong+`))
				OR (event IN (`+lifelong+`) AND NOT EXISTS (SELECT 1 FROM records r
					WHERE r.repo = push_sent.repo AND r.kind = push_sent.kind AND r.id = push_sent.record_id AND NOT r.deleted))`,
			args...); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM push_devices WHERE updated_at < ?`, nanos(now.Add(-pushDeviceLife)))
		return err
	})
	if err != nil {
		return fmt.Errorf("forgetting old pushes and phones: %w", err)
	}
	return nil
}

// firstPush records that the event is pushed at now and reports whether it is the first time.
func (s *store) firstPush(ctx context.Context, k pushKey, now time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO push_sent (repo, kind, record_id, event, ref, sent_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`, k.repo, k.kind, k.recordID, k.event, k.ref, nanos(now))
	if err != nil {
		return false, fmt.Errorf("recording the push of %s %s %s: %w", k.kind, k.recordID, k.event, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("recording the push of %s %s %s: %w", k.kind, k.recordID, k.event, err)
	}
	return n == 1, nil
}

// recentSender returns the account that sent the newest command on the record which its machine
// finished done at or after since, or 0 when there is none.
func (s *store) recentSender(ctx context.Context, repo, kind, recordID string, since time.Time) (int64, error) {
	var sender int64
	err := s.db.QueryRowContext(ctx, `SELECT sender_id FROM commands
		WHERE repo = ? AND kind = ? AND target_id = ? AND status = ? AND updated_at >= ?
		ORDER BY updated_at DESC LIMIT 1`, repo, kind, recordID, wire.StatusDone, nanos(since)).Scan(&sender)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 0, nil
	case err != nil:
		return 0, fmt.Errorf("reading the commands on %s %s: %w", kind, recordID, err)
	}
	return sender, nil
}
