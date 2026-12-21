package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
)

// CloudRecord is a record of a synced repo as the cloud holds it.
type CloudRecord struct {
	// Repo is the repo's slug, "owner/repo".
	Repo string `json:"repo"`
	wire.Record
}

// PutCloudRecord mirrors a record the cloud sent. A record already mirrored at the same or a
// later seq is kept, so a feed that replays older writes changes nothing.
func (s *Store) PutCloudRecord(r CloudRecord) error {
	body := string(r.Body)
	if len(r.Body) == 0 {
		body = "null"
	}
	_, err := s.DB.Exec(`INSERT INTO cloud_records(repo, kind, id, machine_id, login, version, deleted, seq, updated_at, body)
		VALUES(?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(repo, kind, id) DO UPDATE SET machine_id=excluded.machine_id, login=excluded.login,
		 version=excluded.version, deleted=excluded.deleted, seq=excluded.seq, updated_at=excluded.updated_at, body=excluded.body
		 WHERE excluded.seq > cloud_records.seq`,
		r.Repo, r.Kind, r.ID, r.MachineID, r.Login, r.Version, b2i(r.Deleted), r.Seq, r.UpdatedAt.UnixMilli(), body)
	return err
}

// CloudRecords lists the mirrored records that are not deleted, of the repo slug and of the kind
// when they are set, in each repo's seq order.
func (s *Store) CloudRecords(repo, kind string) ([]CloudRecord, error) {
	q := `SELECT repo, kind, id, machine_id, login, version, deleted, seq, updated_at, body FROM cloud_records
		WHERE deleted = 0 AND (? = '' OR repo = ?) AND (? = '' OR kind = ?)`
	args := []any{repo, repo, kind, kind}
	rows, err := s.DB.Query(q+` ORDER BY repo, seq`, args...)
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

// GetCloudRecord returns one mirrored record, deleted or not; false when there is none.
func (s *Store) GetCloudRecord(repo, kind, id string) (CloudRecord, bool, error) {
	r, err := scanCloudRecord(s.DB.QueryRow(`SELECT repo, kind, id, machine_id, login, version, deleted, seq, updated_at, body
		FROM cloud_records WHERE repo = ? AND kind = ? AND id = ?`, repo, kind, id))
	if errors.Is(err, sql.ErrNoRows) {
		return CloudRecord{}, false, nil
	}
	return r, err == nil, err
}

func scanCloudRecord(sc rowScanner) (CloudRecord, error) {
	var r CloudRecord
	var deleted int
	var updated int64
	var body string
	if err := sc.Scan(&r.Repo, &r.Kind, &r.ID, &r.MachineID, &r.Login, &r.Version, &deleted, &r.Seq, &updated, &body); err != nil {
		return CloudRecord{}, err
	}
	r.Deleted, r.UpdatedAt, r.Body = deleted != 0, time.UnixMilli(updated).UTC(), json.RawMessage(body)
	return r, nil
}

// CloudPushed is what this machine last pushed of one of its records.
type CloudPushed struct {
	Kind    string
	ID      string
	Version int64
	// Hash is the hash of the body pushed; empty for a deletion.
	Hash    string
	Deleted bool
}

// CloudPushedOf lists what this machine last pushed of each of its records in the repo slug.
func (s *Store) CloudPushedOf(repo string) ([]CloudPushed, error) {
	rows, err := s.DB.Query(`SELECT kind, id, version, hash, deleted FROM cloud_pushed WHERE repo = ? ORDER BY kind, id`, repo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CloudPushed{}
	for rows.Next() {
		var p CloudPushed
		var deleted int
		if err := rows.Scan(&p.Kind, &p.ID, &p.Version, &p.Hash, &deleted); err != nil {
			return nil, err
		}
		p.Deleted = deleted != 0
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetCloudPushed records a push the cloud accepted.
func (s *Store) SetCloudPushed(repo string, p CloudPushed) error {
	_, err := s.DB.Exec(`INSERT INTO cloud_pushed(repo, kind, id, version, hash, deleted) VALUES(?,?,?,?,?,?)
		ON CONFLICT(repo, kind, id) DO UPDATE SET version=excluded.version, hash=excluded.hash, deleted=excluded.deleted`,
		repo, p.Kind, p.ID, p.Version, p.Hash, b2i(p.Deleted))
	return err
}

// cloudSeqKey is the kv key of a repo's feed cursor.
func cloudSeqKey(repo string) string { return "cloud:seq:" + repo }

// CloudSeq is the seq of the last record of the repo slug mirrored, 0 before the first.
func (s *Store) CloudSeq(repo string) (int64, error) {
	var seq int64
	err := s.DB.QueryRow(`SELECT CAST(value AS INTEGER) FROM kv WHERE key = ?`, cloudSeqKey(repo)).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return seq, err
}

// SetCloudSeq moves the repo's feed cursor forward to seq; it never moves back.
func (s *Store) SetCloudSeq(repo string, seq int64) error {
	_, err := s.DB.Exec(`INSERT INTO kv(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value WHERE CAST(excluded.value AS INTEGER) > CAST(kv.value AS INTEGER)`,
		cloudSeqKey(repo), seq)
	return err
}

// ForgetCloudRepo drops what is kept of a repo slug's sync: the mirror, the pushed versions and the
// feed cursor. Turning sync back on starts afresh: everything is mirrored and pushed again.
func (s *Store) ForgetCloudRepo(repo string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM cloud_records WHERE repo = ?`, repo); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM cloud_pushed WHERE repo = ?`, repo); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM kv WHERE key = ?`, cloudSeqKey(repo)); err != nil {
		return err
	}
	return tx.Commit()
}
