package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nickreck/agentctl/internal/id"
	_ "modernc.org/sqlite"
)

const StatusInitializing = "initializing"
const StatusRunning = "running"
const StatusWaiting = "waiting_for_input"
const StatusApproval = "approval_required"
const StatusIdle = "idle"
const StatusCompleted = "completed"
const StatusFailed = "failed"
const StatusStopped = "stopped"

func StatusLabel(status string) string {
	switch status {
	case StatusInitializing:
		return "Initializing"
	case StatusRunning:
		return "Running"
	case StatusWaiting:
		return "Waiting for input"
	case StatusApproval:
		return "Approval required"
	case StatusIdle:
		return "Idle"
	case StatusCompleted:
		return "Completed"
	case StatusFailed:
		return "Failed"
	case StatusStopped:
		return "Stopped"
	default:
		return status
	}
}

type Session struct {
	ID               string
	Name             string
	RepoPath         string
	RepoName         string
	BaseBranch       string
	Branch           string
	BranchCreated    bool
	WorktreePath     string
	Provider         string
	Model            string
	Status           string
	Activity         string
	TmuxName         string
	LogPath          string
	LogOffset        int64
	LogPartial       string
	ExitPath         string
	TranscriptPath   string
	TranscriptOffset int64
	ProviderSession  string
	CreatedAt        time.Time
	UpdatedAt        time.Time
	ArchivedAt       *time.Time
	DeletedAt        *time.Time
}

type PullRequest struct {
	SessionID  string
	Number     int
	URL        string
	Repository string
	HeadBranch string
	BaseBranch string
	State      string
	SyncedAt   time.Time
}

type Store struct {
	db *sql.DB
}

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY)`,
		`CREATE TABLE IF NOT EXISTS sessions (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			repo_path TEXT NOT NULL,
			repo_name TEXT NOT NULL,
			base_branch TEXT NOT NULL,
			branch TEXT NOT NULL,
			branch_created INTEGER NOT NULL,
			worktree_path TEXT NOT NULL,
			provider TEXT NOT NULL,
			model TEXT NOT NULL,
			status TEXT NOT NULL,
			activity TEXT NOT NULL DEFAULT '',
			tmux_name TEXT NOT NULL,
			log_path TEXT NOT NULL,
			log_offset INTEGER NOT NULL DEFAULT 0,
			log_partial TEXT NOT NULL DEFAULT '',
			exit_path TEXT NOT NULL,
			transcript_path TEXT NOT NULL DEFAULT '',
			transcript_offset INTEGER NOT NULL DEFAULT 0,
			provider_session TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			archived_at TEXT,
			deleted_at TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS pull_requests (
			session_id TEXT PRIMARY KEY,
			number INTEGER NOT NULL,
			url TEXT NOT NULL,
			repository TEXT NOT NULL,
			head_branch TEXT NOT NULL,
			base_branch TEXT NOT NULL,
			state TEXT NOT NULL,
			synced_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS usage_events (
			id TEXT PRIMARY KEY,
			session_id TEXT NOT NULL,
			provider_id TEXT NOT NULL,
			model_id TEXT NOT NULL,
			input_tokens INTEGER,
			output_tokens INTEGER,
			cached_input_tokens INTEGER,
			cache_write_tokens INTEGER,
			other_json TEXT NOT NULL DEFAULT '{}',
			cost_micros INTEGER,
			currency TEXT NOT NULL DEFAULT 'USD',
			recorded_at TEXT NOT NULL,
			source TEXT NOT NULL,
			classification TEXT NOT NULL,
			pricing_version TEXT NOT NULL DEFAULT '',
			cumulative_input INTEGER,
			cumulative_output INTEGER,
			cumulative_cached INTEGER,
			cumulative_cache_write INTEGER,
			cumulative_cost_micros INTEGER,
			dedupe_key TEXT NOT NULL UNIQUE
		)`,
		`CREATE INDEX IF NOT EXISTS usage_session ON usage_events(session_id, recorded_at)`,
		`CREATE INDEX IF NOT EXISTS usage_time ON usage_events(recorded_at)`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	_, err := s.db.Exec(`INSERT INTO schema_migrations(version) VALUES (1) ON CONFLICT(version) DO NOTHING`)
	return err
}

func (s *Store) InsertSession(sess Session) error {
	_, err := s.db.Exec(`INSERT INTO sessions (
		id, name, repo_path, repo_name, base_branch, branch, branch_created, worktree_path,
		provider, model, status, activity, tmux_name, log_path, log_offset, log_partial,
		exit_path, transcript_path, transcript_offset, provider_session, created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.ID, sess.Name, sess.RepoPath, sess.RepoName, sess.BaseBranch, sess.Branch, boolInt(sess.BranchCreated),
		sess.WorktreePath, sess.Provider, sess.Model, sess.Status, sess.Activity, sess.TmuxName, sess.LogPath,
		sess.LogOffset, sess.LogPartial, sess.ExitPath, sess.TranscriptPath, sess.TranscriptOffset,
		sess.ProviderSession, id.FormatTime(sess.CreatedAt), id.FormatTime(sess.UpdatedAt),
	)
	return err
}

func (s *Store) UpdateSession(sess Session) error {
	var archived, deleted any
	if sess.ArchivedAt != nil {
		archived = id.FormatTime(*sess.ArchivedAt)
	}
	if sess.DeletedAt != nil {
		deleted = id.FormatTime(*sess.DeletedAt)
	}
	res, err := s.db.Exec(`UPDATE sessions SET
		name=?, status=?, activity=?, log_offset=?, log_partial=?, transcript_path=?, transcript_offset=?,
		provider_session=?, updated_at=?, archived_at=?, deleted_at=? WHERE id=?`,
		sess.Name, sess.Status, sess.Activity, sess.LogOffset, sess.LogPartial, sess.TranscriptPath,
		sess.TranscriptOffset, sess.ProviderSession, id.FormatTime(sess.UpdatedAt), archived, deleted, sess.ID,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) Session(id string) (Session, error) {
	row := s.db.QueryRow(sessionSelect+` WHERE id=?`, id)
	return scanSession(row)
}

func (s *Store) ListSessions(includeArchived bool) ([]Session, error) {
	q := sessionSelect + ` WHERE deleted_at IS NULL`
	if !includeArchived {
		q += ` AND archived_at IS NULL`
	}
	q += ` ORDER BY updated_at DESC`
	rows, err := s.db.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

const sessionSelect = `SELECT id, name, repo_path, repo_name, base_branch, branch, branch_created, worktree_path,
	provider, model, status, activity, tmux_name, log_path, log_offset, log_partial, exit_path, transcript_path,
	transcript_offset, provider_session, created_at, updated_at, archived_at, deleted_at FROM sessions`

type scanner interface {
	Scan(dest ...any) error
}

func scanSession(row scanner) (Session, error) {
	var sess Session
	var created, updated string
	var archived, deleted sql.NullString
	var branchCreated int
	err := row.Scan(
		&sess.ID, &sess.Name, &sess.RepoPath, &sess.RepoName, &sess.BaseBranch, &sess.Branch, &branchCreated,
		&sess.WorktreePath, &sess.Provider, &sess.Model, &sess.Status, &sess.Activity, &sess.TmuxName,
		&sess.LogPath, &sess.LogOffset, &sess.LogPartial, &sess.ExitPath, &sess.TranscriptPath,
		&sess.TranscriptOffset, &sess.ProviderSession, &created, &updated, &archived, &deleted,
	)
	if err != nil {
		return Session{}, err
	}
	sess.BranchCreated = branchCreated == 1
	sess.CreatedAt, err = id.ParseTime(created)
	if err != nil {
		return Session{}, err
	}
	sess.UpdatedAt, err = id.ParseTime(updated)
	if err != nil {
		return Session{}, err
	}
	if archived.Valid {
		t, err := id.ParseTime(archived.String)
		if err != nil {
			return Session{}, err
		}
		sess.ArchivedAt = &t
	}
	if deleted.Valid {
		t, err := id.ParseTime(deleted.String)
		if err != nil {
			return Session{}, err
		}
		sess.DeletedAt = &t
	}
	return sess, nil
}

func (s *Store) UpsertPullRequest(pr PullRequest) error {
	_, err := s.db.Exec(`INSERT INTO pull_requests (
		session_id, number, url, repository, head_branch, base_branch, state, synced_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(session_id) DO UPDATE SET
		number=excluded.number, url=excluded.url, repository=excluded.repository,
		head_branch=excluded.head_branch, base_branch=excluded.base_branch,
		state=excluded.state, synced_at=excluded.synced_at`,
		pr.SessionID, pr.Number, pr.URL, pr.Repository, pr.HeadBranch, pr.BaseBranch, pr.State, id.FormatTime(pr.SyncedAt),
	)
	return err
}

func (s *Store) PullRequest(sessionID string) (PullRequest, bool, error) {
	var pr PullRequest
	var synced string
	err := s.db.QueryRow(`SELECT session_id, number, url, repository, head_branch, base_branch, state, synced_at
		FROM pull_requests WHERE session_id=?`, sessionID).Scan(
		&pr.SessionID, &pr.Number, &pr.URL, &pr.Repository, &pr.HeadBranch, &pr.BaseBranch, &pr.State, &synced,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return PullRequest{}, false, nil
	}
	if err != nil {
		return PullRequest{}, false, err
	}
	pr.SyncedAt, err = id.ParseTime(synced)
	return pr, true, err
}

type UsageEvent struct {
	ID                   string
	SessionID            string
	ProviderID           string
	ModelID              string
	InputTokens          *int64
	OutputTokens         *int64
	CachedInputTokens    *int64
	CacheWriteTokens     *int64
	OtherJSON            string
	CostMicros           *int64
	Currency             string
	RecordedAt           time.Time
	Source               string
	Classification       string
	PricingVersion       string
	CumulativeInput      *int64
	CumulativeOutput     *int64
	CumulativeCached     *int64
	CumulativeCacheWrite *int64
	CumulativeCostMicros *int64
	DedupeKey            string
}

func (s *Store) InsertUsage(ev UsageEvent) (bool, error) {
	if ev.OtherJSON == "" {
		ev.OtherJSON = "{}"
	}
	res, err := s.db.Exec(`INSERT INTO usage_events (
		id, session_id, provider_id, model_id, input_tokens, output_tokens, cached_input_tokens,
		cache_write_tokens, other_json, cost_micros, currency, recorded_at, source, classification,
		pricing_version, cumulative_input, cumulative_output, cumulative_cached, cumulative_cache_write,
		cumulative_cost_micros, dedupe_key
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(dedupe_key) DO NOTHING`,
		ev.ID, ev.SessionID, ev.ProviderID, ev.ModelID, ev.InputTokens, ev.OutputTokens, ev.CachedInputTokens,
		ev.CacheWriteTokens, ev.OtherJSON, ev.CostMicros, ev.Currency, id.FormatTime(ev.RecordedAt), ev.Source,
		ev.Classification, ev.PricingVersion, ev.CumulativeInput, ev.CumulativeOutput, ev.CumulativeCached,
		ev.CumulativeCacheWrite, ev.CumulativeCostMicros, ev.DedupeKey,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *Store) LatestCumulative(sessionID, modelID, source string) (UsageEvent, bool, error) {
	row := s.db.QueryRow(`SELECT id, session_id, provider_id, model_id, input_tokens, output_tokens,
		cached_input_tokens, cache_write_tokens, other_json, cost_micros, currency, recorded_at, source,
		classification, pricing_version, cumulative_input, cumulative_output, cumulative_cached,
		cumulative_cache_write, cumulative_cost_micros, dedupe_key
		FROM usage_events
		WHERE session_id=? AND model_id=? AND source=? AND cumulative_input IS NOT NULL
		ORDER BY recorded_at DESC, id DESC LIMIT 1`, sessionID, modelID, source)
	ev, err := scanUsage(row)
	if errors.Is(err, sql.ErrNoRows) {
		return UsageEvent{}, false, nil
	}
	if err != nil {
		return UsageEvent{}, false, err
	}
	return ev, true, nil
}

func (s *Store) UsageBetween(start, end time.Time) ([]UsageEvent, error) {
	rows, err := s.db.Query(`SELECT id, session_id, provider_id, model_id, input_tokens, output_tokens,
		cached_input_tokens, cache_write_tokens, other_json, cost_micros, currency, recorded_at, source,
		classification, pricing_version, cumulative_input, cumulative_output, cumulative_cached,
		cumulative_cache_write, cumulative_cost_micros, dedupe_key
		FROM usage_events WHERE recorded_at >= ? AND recorded_at < ? ORDER BY recorded_at, id`,
		id.FormatTime(start), id.FormatTime(end))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectUsage(rows)
}

func (s *Store) UsageForSession(sessionID string) ([]UsageEvent, error) {
	rows, err := s.db.Query(`SELECT id, session_id, provider_id, model_id, input_tokens, output_tokens,
		cached_input_tokens, cache_write_tokens, other_json, cost_micros, currency, recorded_at, source,
		classification, pricing_version, cumulative_input, cumulative_output, cumulative_cached,
		cumulative_cache_write, cumulative_cost_micros, dedupe_key
		FROM usage_events WHERE session_id=? ORDER BY recorded_at, id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectUsage(rows)
}

func collectUsage(rows *sql.Rows) ([]UsageEvent, error) {
	var out []UsageEvent
	for rows.Next() {
		ev, err := scanUsage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func scanUsage(row scanner) (UsageEvent, error) {
	var ev UsageEvent
	var recorded string
	var input, output, cached, cacheWrite, cost sql.NullInt64
	var cumIn, cumOut, cumCached, cumWrite, cumCost sql.NullInt64
	err := row.Scan(
		&ev.ID, &ev.SessionID, &ev.ProviderID, &ev.ModelID, &input, &output,
		&cached, &cacheWrite, &ev.OtherJSON, &cost, &ev.Currency, &recorded,
		&ev.Source, &ev.Classification, &ev.PricingVersion, &cumIn, &cumOut,
		&cumCached, &cumWrite, &cumCost, &ev.DedupeKey,
	)
	if err != nil {
		return UsageEvent{}, err
	}
	ev.InputTokens = intPtr(input)
	ev.OutputTokens = intPtr(output)
	ev.CachedInputTokens = intPtr(cached)
	ev.CacheWriteTokens = intPtr(cacheWrite)
	ev.CostMicros = intPtr(cost)
	ev.CumulativeInput = intPtr(cumIn)
	ev.CumulativeOutput = intPtr(cumOut)
	ev.CumulativeCached = intPtr(cumCached)
	ev.CumulativeCacheWrite = intPtr(cumWrite)
	ev.CumulativeCostMicros = intPtr(cumCost)
	ev.RecordedAt, err = id.ParseTime(recorded)
	return ev, err
}

func intPtr(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	v := n.Int64
	return &v
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func Truncate(s string, n int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}
