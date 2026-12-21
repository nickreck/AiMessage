package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

// RemoteDevice is a phone paired for remote access. Only the SHA-256 of its device token is
// stored, and it is never sent out.
type RemoteDevice struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	GitHubLogin string     `json:"github_login"`
	TokenHash   string     `json:"-"`
	CreatedAt   time.Time  `json:"created_at"`
	LastSeenAt  *time.Time `json:"last_seen_at"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
}

// ErrNoDevice is returned for a device that is not paired, or whose pairing was revoked.
var ErrNoDevice = errors.New("no such paired device")

const remoteDeviceColumns = `id, name, github_login, token_hash, created_at, last_seen_at, revoked_at`

// AddRemoteDevice records a newly paired phone, with a fresh id, and returns it.
func (s *Store) AddRemoteDevice(name, githubLogin, tokenHash string, at time.Time) (RemoteDevice, error) {
	buf := make([]byte, 8)
	_, _ = rand.Read(buf) // crypto/rand.Read never fails
	d := RemoteDevice{ID: hex.EncodeToString(buf), Name: name, GitHubLogin: githubLogin, TokenHash: tokenHash, CreatedAt: at}
	_, err := s.DB.Exec(`INSERT INTO remote_devices(id, name, github_login, token_hash, created_at) VALUES (?, ?, ?, ?, ?)`,
		d.ID, d.Name, d.GitHubLogin, d.TokenHash, at.UnixMilli())
	if err != nil {
		return RemoteDevice{}, err
	}
	return s.remoteDevice(`id = ?`, d.ID)
}

// RemoteDeviceByToken returns the device that is not revoked whose token hashes to tokenHash,
// or ErrNoDevice.
func (s *Store) RemoteDeviceByToken(tokenHash string) (RemoteDevice, error) {
	return s.remoteDevice(`token_hash = ? AND revoked_at IS NULL`, tokenHash)
}

// RemoteDevices lists the devices that are not revoked, newest first.
func (s *Store) RemoteDevices() ([]RemoteDevice, error) {
	rows, err := s.DB.Query(`SELECT ` + remoteDeviceColumns + ` FROM remote_devices WHERE revoked_at IS NULL ORDER BY created_at DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RemoteDevice{}
	for rows.Next() {
		d, err := scanRemoteDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// RevokeRemoteDevice revokes a device that is not revoked yet, or returns ErrNoDevice.
func (s *Store) RevokeRemoteDevice(id string, at time.Time) error {
	res, err := s.DB.Exec(`UPDATE remote_devices SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, at.UnixMilli(), id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNoDevice
	}
	return nil
}

// TouchRemoteDevice records when a device was last seen.
func (s *Store) TouchRemoteDevice(id string, at time.Time) error {
	_, err := s.DB.Exec(`UPDATE remote_devices SET last_seen_at = ? WHERE id = ?`, at.UnixMilli(), id)
	return err
}

func (s *Store) remoteDevice(where string, arg any) (RemoteDevice, error) {
	d, err := scanRemoteDevice(s.DB.QueryRow(`SELECT `+remoteDeviceColumns+` FROM remote_devices WHERE `+where, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return RemoteDevice{}, ErrNoDevice
	}
	return d, err
}

func scanRemoteDevice(row interface{ Scan(...any) error }) (RemoteDevice, error) {
	var d RemoteDevice
	var created int64
	var seen, revoked sql.NullInt64
	if err := row.Scan(&d.ID, &d.Name, &d.GitHubLogin, &d.TokenHash, &created, &seen, &revoked); err != nil {
		return RemoteDevice{}, err
	}
	d.CreatedAt = time.UnixMilli(created)
	d.LastSeenAt = nullMillis(seen)
	d.RevokedAt = nullMillis(revoked)
	return d, nil
}

func nullMillis(n sql.NullInt64) *time.Time {
	if !n.Valid {
		return nil
	}
	t := time.UnixMilli(n.Int64)
	return &t
}
