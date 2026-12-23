package cloud

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/id"
	_ "modernc.org/sqlite"
)

// schema is the list of migrations, applied in order; PRAGMA user_version counts those done.
// Append only: never change or remove an entry that has shipped.
var schema = []string{
	`CREATE TABLE machines (
		machine_id   TEXT PRIMARY KEY,
		owner_id     INTEGER NOT NULL, -- GitHub account id
		login        TEXT NOT NULL,
		name         TEXT NOT NULL,
		repos        TEXT NOT NULL,    -- JSON array of slugs
		last_seen_at INTEGER NOT NULL  -- unix nanoseconds
	);
	CREATE INDEX machines_owner ON machines(owner_id);
	CREATE TABLE repos (
		slug    TEXT PRIMARY KEY,
		seq     INTEGER NOT NULL DEFAULT 0, -- last record seq
		changes INTEGER NOT NULL DEFAULT 0  -- last command change
	);
	CREATE TABLE records (
		repo       TEXT NOT NULL,
		kind       TEXT NOT NULL,
		id         TEXT NOT NULL,
		machine_id TEXT NOT NULL,
		login      TEXT NOT NULL,
		version    INTEGER NOT NULL,
		deleted    INTEGER NOT NULL,
		seq        INTEGER NOT NULL,
		updated_at INTEGER NOT NULL,
		body       TEXT NOT NULL,
		PRIMARY KEY (repo, kind, id)
	);
	CREATE UNIQUE INDEX records_seq ON records(repo, seq);
	CREATE TABLE commands (
		id             TEXT PRIMARY KEY,
		repo           TEXT NOT NULL,
		kind           TEXT NOT NULL,
		target_id      TEXT NOT NULL,
		target_machine TEXT NOT NULL,
		action         TEXT NOT NULL,
		args           TEXT NOT NULL,
		login          TEXT NOT NULL,
		sender_id      INTEGER NOT NULL,
		idem_key       TEXT NOT NULL,
		status         TEXT NOT NULL,
		message        TEXT NOT NULL,
		work_id        TEXT NOT NULL,
		change         INTEGER NOT NULL, -- the repo's command change of its last write
		created_at     INTEGER NOT NULL,
		updated_at     INTEGER NOT NULL
	);
	CREATE UNIQUE INDEX commands_idem ON commands(repo, sender_id, idem_key);
	CREATE INDEX commands_change ON commands(repo, change);
	CREATE INDEX commands_pending ON commands(repo, target_machine, status);`,
	// Each machine's latest usage report, and the days each machine reported on.
	`CREATE TABLE telemetry (
		machine_id       TEXT PRIMARY KEY,
		owner_id         INTEGER NOT NULL, -- GitHub account id
		login            TEXT NOT NULL,
		received_at      INTEGER NOT NULL, -- unix nanoseconds
		app_version      TEXT NOT NULL,
		os_version       TEXT NOT NULL,
		arch             TEXT NOT NULL,
		audience         TEXT NOT NULL,
		agents           TEXT NOT NULL,    -- JSON array of names
		projects         INTEGER NOT NULL,
		synced_projects  INTEGER NOT NULL,
		open_commissions INTEGER NOT NULL,
		open_sessions    INTEGER NOT NULL,
		month            TEXT NOT NULL,    -- YYYY-MM the costs cover
		cost_micros      INTEGER NOT NULL,
		cost_by_tool     TEXT NOT NULL     -- JSON object of tool to micro-dollars
	);
	CREATE INDEX telemetry_received ON telemetry(received_at);
	CREATE INDEX telemetry_owner ON telemetry(owner_id);
	CREATE TABLE telemetry_days (
		day         TEXT NOT NULL, -- YYYY-MM-DD, UTC
		machine_id  TEXT NOT NULL,
		owner_id    INTEGER NOT NULL,
		app_version TEXT NOT NULL,
		PRIMARY KEY (day, machine_id)
	);`,
	`CREATE TABLE push_devices (
		owner_id    INTEGER NOT NULL, -- GitHub account id
		repo        TEXT NOT NULL,
		device_id   TEXT NOT NULL,
		token       TEXT NOT NULL,    -- APNs device token, hex
		environment TEXT NOT NULL,    -- sandbox or production
		teammates   INTEGER NOT NULL, -- also told about other accounts' items
		updated_at  INTEGER NOT NULL,
		PRIMARY KEY (owner_id, repo, device_id)
	);
	CREATE INDEX push_devices_repo ON push_devices(repo);
	CREATE INDEX push_devices_token ON push_devices(token);
	CREATE TABLE push_sent (
		repo      TEXT NOT NULL,
		kind      TEXT NOT NULL,
		record_id TEXT NOT NULL,
		event     TEXT NOT NULL,
		ref       TEXT NOT NULL,   -- plan version or ledger entry, '' for a once-only event
		sent_at   INTEGER NOT NULL,
		PRIMARY KEY (repo, kind, record_id, event, ref)
	);
	CREATE INDEX push_sent_at ON push_sent(sent_at);
	CREATE INDEX commands_target ON commands(repo, kind, target_id, updated_at);`,
	`CREATE TABLE personal_records (
		owner_id   INTEGER NOT NULL, -- GitHub account id of the only account that may read it
		kind       TEXT NOT NULL,
		id         TEXT NOT NULL,
		machine_id TEXT NOT NULL,    -- the machine that wrote it
		updated_at INTEGER NOT NULL,
		body       TEXT NOT NULL,
		PRIMARY KEY (owner_id, kind, id)
	);
	CREATE INDEX personal_records_owner ON personal_records(owner_id, updated_at);
	CREATE INDEX personal_records_updated ON personal_records(updated_at);`,
}

var (
	errMachineTaken = errors.New("this machine is signed in to another GitHub account")
	errNotOwner     = errors.New("another machine owns this record")
	errAnswered     = errors.New("this command already has its result")
	errNotFound     = errors.New("not found")
)

// store is the service's SQLite database.
type store struct {
	db *sql.DB
}

// openStore opens or creates the database at path and brings its schema up to date.
func openStore(path string) (*store, error) {
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One connection serializes every write, which keeps the seq counters gap-free and ordered.
	db.SetMaxOpenConns(1)
	s := &store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *store) close() error { return s.db.Close() }

func (s *store) migrate() error {
	var done int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&done); err != nil {
		return err
	}
	for i := done; i < len(schema); i++ {
		err := s.tx(context.Background(), func(tx *sql.Tx) error {
			if _, err := tx.Exec(schema[i]); err != nil {
				return err
			}
			_, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1))
			return err
		})
		if err != nil {
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
	}
	return nil
}

// tx runs fn in a transaction, committing when it returns nil.
func (s *store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func nanos(t time.Time) int64 { return t.UnixNano() }

func fromNanos(n int64) time.Time { return time.Unix(0, n).UTC() }

// stamp is t as the store gives it back: UTC, with no monotonic reading.
func stamp(t time.Time) time.Time { return fromNanos(nanos(t)) }

// machine is a stored machine and the account it is bound to.
type machine struct {
	wire.Machine
	OwnerID int64
	Login   string
}

// syncs reports whether the machine syncs the repo slug.
func (m machine) syncs(slug string) bool {
	for _, r := range m.Repos {
		if r == slug {
			return true
		}
	}
	return false
}

// bindMachine stores m, or updates its name, repos and login when it is already bound to the
// same account. It returns errMachineTaken when it is bound to another account.
func (s *store) bindMachine(ctx context.Context, m machine, now time.Time) error {
	repos, err := json.Marshal(m.Repos)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		var owner int64
		switch err := tx.QueryRow(`SELECT owner_id FROM machines WHERE machine_id = ?`, m.MachineID).Scan(&owner); {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		case owner != m.OwnerID:
			return errMachineTaken
		}
		_, err := tx.Exec(`INSERT INTO machines (machine_id, owner_id, login, name, repos, last_seen_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (machine_id) DO UPDATE SET login = excluded.login, name = excluded.name,
				repos = excluded.repos, last_seen_at = excluded.last_seen_at`,
			m.MachineID, m.OwnerID, m.Login, m.Name, string(repos), nanos(now))
		return err
	})
}

// machine returns the stored machine id, or errNotFound.
func (s *store) machine(ctx context.Context, machineID string) (machine, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT machine_id, owner_id, login, name, repos, last_seen_at
		FROM machines WHERE machine_id = ?`, machineID)
	if err != nil {
		return machine{}, err
	}
	ms, err := scanMachines(rows)
	if err != nil {
		return machine{}, err
	}
	if len(ms) == 0 {
		return machine{}, errNotFound
	}
	return ms[0], nil
}

// machinesOf returns the machines bound to the account ownerID, by name.
func (s *store) machinesOf(ctx context.Context, ownerID int64) ([]machine, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT machine_id, owner_id, login, name, repos, last_seen_at
		FROM machines WHERE owner_id = ? ORDER BY name, machine_id`, ownerID)
	if err != nil {
		return nil, err
	}
	return scanMachines(rows)
}

func scanMachines(rows *sql.Rows) ([]machine, error) {
	defer rows.Close()
	var ms []machine
	for rows.Next() {
		var m machine
		var repos string
		var seen int64
		if err := rows.Scan(&m.MachineID, &m.OwnerID, &m.Login, &m.Name, &repos, &seen); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(repos), &m.Repos); err != nil {
			return nil, fmt.Errorf("machine %s repos: %w", m.MachineID, err)
		}
		m.LastSeenAt = fromNanos(seen)
		ms = append(ms, m)
	}
	return ms, rows.Err()
}

// touchMachine records that the machine was heard from now.
func (s *store) touchMachine(ctx context.Context, machineID string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE machines SET last_seen_at = ? WHERE machine_id = ?`, nanos(now), machineID)
	return err
}

// counter is a per-repo counter: a column of the repos table.
type counter string

const (
	// recordSeq numbers the repo's record writes; it is the feed's event id.
	recordSeq counter = "seq"
	// commandChange numbers the repo's command writes, so a feed can read those it has not seen.
	commandChange counter = "changes"
)

// next bumps the repo's counter and returns its new value.
func (c counter) next(tx *sql.Tx, repo string) (int64, error) {
	var n int64
	col := string(c)
	err := tx.QueryRow(`INSERT INTO repos (slug, `+col+`) VALUES (?, 1)
		ON CONFLICT (slug) DO UPDATE SET `+col+` = `+col+` + 1
		RETURNING `+col, repo).Scan(&n)
	return n, err
}

// counter returns the repo's counter c, 0 for a repo never written.
func (s *store) counter(ctx context.Context, repo string, c counter) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT `+string(c)+` FROM repos WHERE slug = ?`, repo).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

const recordColumns = `kind, id, machine_id, login, version, deleted, seq, updated_at, body`

func scanRecord(row interface{ Scan(...any) error }) (wire.Record, error) {
	var r wire.Record
	var updated int64
	var body string
	if err := row.Scan(&r.Kind, &r.ID, &r.MachineID, &r.Login, &r.Version, &r.Deleted, &r.Seq, &updated, &body); err != nil {
		return wire.Record{}, err
	}
	r.UpdatedAt = fromNanos(updated)
	r.Body = json.RawMessage(body)
	return r, nil
}

// putRecord writes a record from machineID on behalf of login. A write at or below the stored
// version changes nothing and returns the stored record with written false. A record of an
// owned kind that another machine wrote first gives errNotOwner. prev is the body the write
// replaced, nil when there was none or it was deleted.
func (s *store) putRecord(ctx context.Context, repo string, in wire.Record, now time.Time) (rec wire.Record, prev json.RawMessage, written bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		old, err := scanRecord(tx.QueryRow(`SELECT `+recordColumns+` FROM records WHERE repo = ? AND kind = ? AND id = ?`,
			repo, in.Kind, in.ID))
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		case wire.IsOwnedKind(in.Kind) && old.MachineID != in.MachineID:
			return errNotOwner
		case in.Version <= old.Version:
			rec = old
			return nil
		case !old.Deleted:
			prev = old.Body
		}
		seq, err := recordSeq.next(tx, repo)
		if err != nil {
			return err
		}
		in.Seq, in.UpdatedAt = seq, stamp(now)
		_, err = tx.Exec(`INSERT INTO records (repo, `+recordColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (repo, kind, id) DO UPDATE SET machine_id = excluded.machine_id, login = excluded.login,
				version = excluded.version, deleted = excluded.deleted, seq = excluded.seq,
				updated_at = excluded.updated_at, body = excluded.body`,
			repo, in.Kind, in.ID, in.MachineID, in.Login, in.Version, in.Deleted, in.Seq, nanos(now), string(in.Body))
		rec, written = in, err == nil
		return err
	})
	return rec, prev, written, err
}

// record returns the stored record, or errNotFound.
func (s *store) record(ctx context.Context, repo, kind, recordID string) (wire.Record, error) {
	r, err := scanRecord(s.db.QueryRowContext(ctx, `SELECT `+recordColumns+` FROM records WHERE repo = ? AND kind = ? AND id = ?`,
		repo, kind, recordID))
	if errors.Is(err, sql.ErrNoRows) {
		return wire.Record{}, errNotFound
	}
	return r, err
}

// recordsAfter returns up to limit of the repo's records with a seq above after, in seq order.
func (s *store) recordsAfter(ctx context.Context, repo string, after int64, limit int) ([]wire.Record, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+recordColumns+` FROM records WHERE repo = ? AND seq > ? ORDER BY seq LIMIT ?`,
		repo, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	recs := []wire.Record{}
	for rows.Next() {
		r, err := scanRecord(rows)
		if err != nil {
			return nil, err
		}
		recs = append(recs, r)
	}
	return recs, rows.Err()
}

// command is a stored command with what the service keeps about it beyond the wire.
type command struct {
	wire.Command
	Repo          string
	TargetMachine string // the machine that runs it
	SenderID      int64  // GitHub account id of the sender
	IdemKey       string
	Change        int64
}

const commandColumns = `id, repo, kind, target_id, target_machine, action, args, login, sender_id, idem_key,
	status, message, work_id, change, created_at, updated_at`

func scanCommands(rows *sql.Rows) ([]command, error) {
	defer rows.Close()
	var cs []command
	for rows.Next() {
		var c command
		var args string
		var created, updated int64
		if err := rows.Scan(&c.ID, &c.Repo, &c.Kind, &c.TargetID, &c.TargetMachine, &c.Action, &args, &c.Login,
			&c.SenderID, &c.IdemKey, &c.Status, &c.Message, &c.WorkID, &c.Change, &created, &updated); err != nil {
			return nil, err
		}
		c.Args = json.RawMessage(args)
		c.CreatedAt, c.UpdatedAt = fromNanos(created), fromNanos(updated)
		cs = append(cs, c)
	}
	return cs, rows.Err()
}

// queryCommands returns the commands that match the where clause, read through q.
func queryCommands(ctx context.Context, q querier, where string, args ...any) ([]command, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+commandColumns+` FROM commands WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	return scanCommands(rows)
}

// oneCommand returns the command that matches the where clause, or errNotFound.
func oneCommand(ctx context.Context, q querier, where string, args ...any) (command, error) {
	cs, err := queryCommands(ctx, q, where, args...)
	if err != nil {
		return command{}, err
	}
	if len(cs) == 0 {
		return command{}, errNotFound
	}
	return cs[0], nil
}

// querier is a database or a transaction.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// addCommand stores c as a new pending command, unless the sender already sent one with its
// idempotency key in the repo: then it returns that one with created false.
func (s *store) addCommand(ctx context.Context, c command, now time.Time) (out command, created bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		same, err := oneCommand(ctx, tx, `repo = ? AND sender_id = ? AND idem_key = ?`, c.Repo, c.SenderID, c.IdemKey)
		switch {
		case err == nil:
			out = same
			return nil
		case !errors.Is(err, errNotFound):
			return err
		}
		if c.Change, err = commandChange.next(tx, c.Repo); err != nil {
			return err
		}
		c.ID, c.Status, c.Message = id.New(), wire.StatusPending, ""
		c.CreatedAt, c.UpdatedAt = stamp(now), stamp(now)
		_, err = tx.Exec(`INSERT INTO commands (`+commandColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			c.ID, c.Repo, c.Kind, c.TargetID, c.TargetMachine, c.Action, string(c.Args), c.Login, c.SenderID, c.IdemKey,
			c.Status, c.Message, c.WorkID, c.Change, nanos(now), nanos(now))
		out, created = c, err == nil
		return err
	})
	return out, created, err
}

// commandByID returns the command cid of whichever repo, or errNotFound. Command ids are unique
// across repos.
func (s *store) commandByID(ctx context.Context, cid string) (command, error) {
	return oneCommand(ctx, s.db, `id = ?`, cid)
}

// command returns the repo's command cid, or errNotFound.
func (s *store) command(ctx context.Context, repo, cid string) (command, error) {
	return oneCommand(ctx, s.db, `repo = ? AND id = ?`, repo, cid)
}

// sentCommand returns the command the sender already sent in the repo with idemKey, or
// errNotFound.
func (s *store) sentCommand(ctx context.Context, repo string, senderID int64, idemKey string) (command, error) {
	return oneCommand(ctx, s.db, `repo = ? AND sender_id = ? AND idem_key = ?`, repo, senderID, idemKey)
}

// finishCommand stores the result of a pending command; a command that already has its result
// gives errAnswered.
func (s *store) finishCommand(ctx context.Context, repo, cid string, res wire.CommandResult, now time.Time) (out command, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if out, err = oneCommand(ctx, tx, `repo = ? AND id = ?`, repo, cid); err != nil {
			return err
		}
		if out.Status != wire.StatusPending {
			return errAnswered
		}
		if out.Change, err = commandChange.next(tx, repo); err != nil {
			return err
		}
		out.Status, out.Message, out.WorkID, out.UpdatedAt = res.Status, res.Message, res.WorkID, stamp(now)
		_, err = tx.Exec(`UPDATE commands SET status = ?, message = ?, work_id = ?, change = ?, updated_at = ? WHERE id = ?`,
			out.Status, out.Message, out.WorkID, out.Change, nanos(now), cid)
		return err
	})
	return out, err
}

// pendingCommands returns the repo's pending commands for the machine, oldest first.
func (s *store) pendingCommands(ctx context.Context, repo, machineID string) ([]command, error) {
	return queryCommands(ctx, s.db, `repo = ? AND target_machine = ? AND status = ? ORDER BY change`,
		repo, machineID, wire.StatusPending)
}

// commandsChangedAfter returns the repo's commands last written after the change counter
// reached after, in the order of those writes.
func (s *store) commandsChangedAfter(ctx context.Context, repo string, after int64) ([]command, error) {
	return queryCommands(ctx, s.db, `repo = ? AND change > ? ORDER BY change`, repo, after)
}
