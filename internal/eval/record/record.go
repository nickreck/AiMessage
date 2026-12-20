// Package record keeps every forecast Guild makes as an immutable record in its own SQLite
// database (~/.guild/eval/eval.db), together with the backtest runs that reconstructed some of
// them. Records are only ever appended: the database itself refuses to update or delete one.
package record

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite" // the database/sql driver
)

// Targets: what a forecast predicts.
const (
	// TargetRemainingSec is the seconds from the forecast until the request is delivered.
	TargetRemainingSec = "remaining_sec"
	// TargetRequestCost is what the whole request costs, in US dollars.
	TargetRequestCost = "request_cost_usd"
	// TargetPieceCost is what one piece's builders cost, in US dollars.
	TargetPieceCost = "piece_cost_usd"
)

// Provenance says whether production made a forecast at the time or a backtest computed it later.
const (
	ProvenanceRecorded      = "recorded"
	ProvenanceReconstructed = "reconstructed"
)

// TriggerCreated is the trigger (and trigger reference) of a forecast made before any ledger
// event that triggers one.
const TriggerCreated = "created"

// Quantile is one quantile of a forecast: the value the actual is predicted to be at or below
// with probability P.
type Quantile struct {
	P     float64 `json:"p"`
	Value float64 `json:"value"`
}

// Forecast is one prediction as it was made.
type Forecast struct {
	ID int64 `json:"id"`
	// WorkID is the request; PieceID the piece for piece-level targets, else "".
	WorkID  string `json:"work_id"`
	PieceID string `json:"piece_id"`
	Target  string `json:"target"`
	// Predictor and PredictorVersion name what made it, for example "delivery.remaining" and "2".
	Predictor        string `json:"predictor"`
	PredictorVersion string `json:"predictor_version"`
	// MadeAt is the moment the forecast speaks for; CapturedAt when it was written down.
	MadeAt     time.Time `json:"made_at"`
	CapturedAt time.Time `json:"captured_at"`
	Provenance string    `json:"provenance"`
	// RunID is the backtest run of a reconstructed forecast; "" for a recorded one.
	RunID string `json:"run_id"`
	// Trigger is "created" or the ledger kind that led to the forecast; TriggerRef is "created"
	// or "ledger:<entry id>".
	Trigger    string `json:"trigger"`
	TriggerRef string `json:"trigger_ref"`
	// Point, Low and High are nil when the predictor did not give them.
	Point     *float64       `json:"point"`
	Low       *float64       `json:"low"`
	High      *float64       `json:"high"`
	Quantiles []Quantile     `json:"quantiles"`
	Inputs    map[string]any `json:"inputs"`
}

// Filter selects forecasts; an empty field matches everything.
type Filter struct {
	WorkID     string
	Target     string
	Predictor  string
	Provenance string
	RunID      string
}

// Run is one backtest (or other evaluation) run.
type Run struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind"`
	CreatedAt   time.Time `json:"created_at"`
	ParamsJSON  string    `json:"params_json"`
	InputDigest string    `json:"input_digest"`
	ResultJSON  string    `json:"result_json"`
}

// ErrNoRun is returned by Store.Run for an unknown run id.
var ErrNoRun = errors.New("no such run")

// immutableMessage is what the database answers to an UPDATE or DELETE of a forecast.
const immutableMessage = "forecasts are immutable"

// migrations are applied in order; PRAGMA user_version counts how many have run. Forecast ids
// are plain rowids, not AUTOINCREMENT: no row is ever deleted, so none is reused, and an ignored
// duplicate (every capture repeats the ledger's estimates) does not use one up.
var migrations = []string{
	`CREATE TABLE forecasts (
		id INTEGER PRIMARY KEY,
		work_id TEXT NOT NULL,
		piece_id TEXT NOT NULL,
		target TEXT NOT NULL,
		predictor TEXT NOT NULL,
		predictor_version TEXT NOT NULL,
		made_at INTEGER NOT NULL,
		captured_at INTEGER NOT NULL,
		provenance TEXT NOT NULL,
		run_id TEXT NOT NULL,
		trigger TEXT NOT NULL,
		trigger_ref TEXT NOT NULL,
		point REAL,
		low REAL,
		high REAL,
		quantiles_json TEXT NOT NULL,
		inputs_json TEXT NOT NULL,
		UNIQUE(work_id, piece_id, target, predictor, predictor_version, provenance, run_id, trigger_ref)
	);
	CREATE INDEX forecasts_work_made ON forecasts(work_id, made_at);
	CREATE TRIGGER forecasts_no_update BEFORE UPDATE ON forecasts BEGIN SELECT RAISE(ABORT, '` + immutableMessage + `'); END;
	CREATE TRIGGER forecasts_no_delete BEFORE DELETE ON forecasts BEGIN SELECT RAISE(ABORT, '` + immutableMessage + `'); END;
	CREATE TABLE runs (
		id TEXT PRIMARY KEY,
		kind TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		params_json TEXT NOT NULL,
		input_digest TEXT NOT NULL,
		result_json TEXT NOT NULL
	);`,
}

// Store is the forecast database.
type Store struct {
	db *sql.DB
}

// Open opens (creating it and its directory when needed) the forecast database at path.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("creating the forecast database folder: %w", err)
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, fmt.Errorf("opening the forecast database: %w", err)
	}
	db.SetMaxOpenConns(1)
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("preparing the forecast database %s: %w", path, err)
	}
	return &Store{db: db}, nil
}

func migrate(db *sql.DB) error {
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v > len(migrations) {
		return fmt.Errorf("the database is from a newer Guild (schema %d, this one knows %d)", v, len(migrations))
	}
	for i := v; i < len(migrations); i++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return err
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// validate checks a forecast is complete before it is written.
func validate(f Forecast) error {
	switch {
	case f.WorkID == "" || f.Target == "" || f.Predictor == "" || f.PredictorVersion == "":
		return errors.New("a forecast needs a work id, a target, a predictor and its version")
	case f.MadeAt.IsZero() || f.CapturedAt.IsZero():
		return errors.New("a forecast needs the time it was made and captured")
	case f.Trigger == "" || f.TriggerRef == "":
		return errors.New("a forecast needs its trigger")
	case f.Provenance == ProvenanceRecorded && f.RunID != "":
		return errors.New("a recorded forecast has no run")
	case f.Provenance == ProvenanceReconstructed && f.RunID == "":
		return errors.New("a reconstructed forecast needs its run")
	case f.Provenance != ProvenanceRecorded && f.Provenance != ProvenanceReconstructed:
		return fmt.Errorf("unknown provenance %q", f.Provenance)
	}
	return nil
}

// Append writes forecasts that are not there yet (the same work, piece, target, predictor,
// version, provenance, run and trigger) and reports how many it wrote. It writes all or none.
func (s *Store) Append(fs []Forecast) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT OR IGNORE INTO forecasts(work_id, piece_id, target, predictor, predictor_version, made_at,
		captured_at, provenance, run_id, trigger, trigger_ref, point, low, high, quantiles_json, inputs_json)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	inserted := 0
	for _, f := range fs {
		if err := validate(f); err != nil {
			return 0, fmt.Errorf("forecast %s/%s %s by %s@%s: %w", f.WorkID, f.PieceID, f.Target, f.Predictor, f.PredictorVersion, err)
		}
		qs := append([]Quantile(nil), f.Quantiles...)
		sort.Slice(qs, func(i, j int) bool { return qs[i].P < qs[j].P })
		if f.Quantiles != nil && qs == nil {
			qs = []Quantile{}
		}
		qj, err := json.Marshal(qs)
		if err != nil {
			return 0, err
		}
		ij, err := json.Marshal(f.Inputs)
		if err != nil {
			return 0, fmt.Errorf("forecast inputs of %s: %w", f.WorkID, err)
		}
		res, err := stmt.Exec(f.WorkID, f.PieceID, f.Target, f.Predictor, f.PredictorVersion, f.MadeAt.UnixMilli(), f.CapturedAt.UnixMilli(),
			f.Provenance, f.RunID, f.Trigger, f.TriggerRef, f.Point, f.Low, f.High, string(qj), string(ij))
		if err != nil {
			return 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		inserted += int(n)
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return inserted, nil
}

// List returns the forecasts matching f, oldest first (by made_at, then id).
func (s *Store) List(f Filter) ([]Forecast, error) {
	var where []string
	var args []any
	for _, c := range []struct{ col, val string }{
		{"work_id", f.WorkID}, {"target", f.Target}, {"predictor", f.Predictor}, {"provenance", f.Provenance}, {"run_id", f.RunID},
	} {
		if c.val != "" {
			where = append(where, c.col+" = ?")
			args = append(args, c.val)
		}
	}
	q := `SELECT id, work_id, piece_id, target, predictor, predictor_version, made_at, captured_at, provenance, run_id, trigger,
		trigger_ref, point, low, high, quantiles_json, inputs_json FROM forecasts`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	rows, err := s.db.Query(q+" ORDER BY made_at, id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Forecast{}
	for rows.Next() {
		var fc Forecast
		var made, captured int64
		var point, low, high sql.NullFloat64
		var qj, ij string
		if err := rows.Scan(&fc.ID, &fc.WorkID, &fc.PieceID, &fc.Target, &fc.Predictor, &fc.PredictorVersion, &made, &captured,
			&fc.Provenance, &fc.RunID, &fc.Trigger, &fc.TriggerRef, &point, &low, &high, &qj, &ij); err != nil {
			return nil, err
		}
		fc.MadeAt, fc.CapturedAt = time.UnixMilli(made).UTC(), time.UnixMilli(captured).UTC()
		fc.Point, fc.Low, fc.High = nullable(point), nullable(low), nullable(high)
		if err := json.Unmarshal([]byte(qj), &fc.Quantiles); err != nil {
			return nil, fmt.Errorf("forecast %d quantiles: %w", fc.ID, err)
		}
		if err := json.Unmarshal([]byte(ij), &fc.Inputs); err != nil {
			return nil, fmt.Errorf("forecast %d inputs: %w", fc.ID, err)
		}
		out = append(out, fc)
	}
	return out, rows.Err()
}

func nullable(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	x := v.Float64
	return &x
}

// SaveRun records a run. Saving the same run again is a no-op; a different run under an id that
// is taken is an error. CreatedAt is when the run was first saved and is not compared.
func (s *Store) SaveRun(r Run) error {
	// One statement inserts or leaves the stored run alone, so concurrent saves of the same run
	// cannot race between a read and an insert; the stored run is then compared.
	if _, err := s.db.Exec(`INSERT INTO runs(id, kind, created_at, params_json, input_digest, result_json) VALUES(?,?,?,?,?,?)
		ON CONFLICT(id) DO NOTHING`, r.ID, r.Kind, r.CreatedAt.UnixMilli(), r.ParamsJSON, r.InputDigest, r.ResultJSON); err != nil {
		return err
	}
	old, err := s.Run(r.ID)
	if err != nil {
		return err
	}
	if old.Kind != r.Kind || old.ParamsJSON != r.ParamsJSON || old.InputDigest != r.InputDigest || old.ResultJSON != r.ResultJSON {
		return fmt.Errorf("run %s is already saved with different content", r.ID)
	}
	return nil
}

const runCols = `id, kind, created_at, params_json, input_digest, result_json`

func scanRun(sc interface{ Scan(...any) error }) (Run, error) {
	var r Run
	var created int64
	if err := sc.Scan(&r.ID, &r.Kind, &created, &r.ParamsJSON, &r.InputDigest, &r.ResultJSON); err != nil {
		return Run{}, err
	}
	r.CreatedAt = time.UnixMilli(created).UTC()
	return r, nil
}

// Run loads one run; ErrNoRun when there is none with that id.
func (s *Store) Run(id string) (Run, error) {
	r, err := scanRun(s.db.QueryRow(`SELECT `+runCols+` FROM runs WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, fmt.Errorf("%w: %s", ErrNoRun, id)
	}
	return r, err
}

// Runs lists every run, newest first.
func (s *Store) Runs() ([]Run, error) {
	rows, err := s.db.Query(`SELECT ` + runCols + ` FROM runs ORDER BY created_at DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
