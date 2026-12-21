package store

import (
	"database/sql"
	"errors"
	"time"
)

// CloudRecordsAfter lists the mirrored records of the repo slug and kind that are not deleted and
// came after seq, in seq order.
func (s *Store) CloudRecordsAfter(repo, kind string, seq int64) ([]CloudRecord, error) {
	rows, err := s.DB.Query(`SELECT repo, kind, id, machine_id, login, version, deleted, seq, updated_at, body FROM cloud_records
		WHERE repo = ? AND kind = ? AND seq > ? AND deleted = 0 ORDER BY seq`, repo, kind, seq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CloudRecord{}
	for rows.Next() {
		r, err := scanCloudRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// cloudImportedPrefix starts the kv keys of the repos' import cursors.
const cloudImportedPrefix = "cloud:imported:"

// CloudImported is the seq of the last mirrored record of the repo slug taken into this Mac's own
// data (its memory), 0 before the first.
func (s *Store) CloudImported(repo string) (int64, error) {
	var seq int64
	err := s.DB.QueryRow(`SELECT CAST(value AS INTEGER) FROM kv WHERE key = ?`, cloudImportedPrefix+repo).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return seq, err
}

// SetCloudImported moves the repo's import cursor to seq.
func (s *Store) SetCloudImported(repo string, seq int64) error {
	_, err := s.DB.Exec(`INSERT INTO kv(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		cloudImportedPrefix+repo, seq)
	return err
}

// ApproveCloud records the owner's approval of shared content that runs code on this Mac or
// connects to a service (a Python rubric, a skill with MCP servers), by the content's sha256.
// Approving it again keeps the first approval.
func (s *Store) ApproveCloud(sha256 string, at time.Time) error {
	_, err := s.DB.Exec(`INSERT INTO cloud_approvals(sha256, approved_at) VALUES(?,?) ON CONFLICT(sha256) DO NOTHING`,
		sha256, at.UnixMilli())
	return err
}

// RevokeCloudApproval withdraws the approval of the content; there being none is not an error.
func (s *Store) RevokeCloudApproval(sha256 string) error {
	_, err := s.DB.Exec(`DELETE FROM cloud_approvals WHERE sha256 = ?`, sha256)
	return err
}

// CloudApprovedSet is the sha256 of every approved content.
func (s *Store) CloudApprovedSet() (map[string]bool, error) {
	rows, err := s.DB.Query(`SELECT sha256 FROM cloud_approvals`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var sum string
		if err := rows.Scan(&sum); err != nil {
			return nil, err
		}
		out[sum] = true
	}
	return out, rows.Err()
}
