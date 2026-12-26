// Package store persists guild state in SQLite.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/config"
	_ "modernc.org/sqlite"
)

// Store is one open database.
type Store struct {
	DB *sql.DB
}

// Session is a row in the sessions table.
type Session struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	Repo            string    `json:"repo,omitempty"`
	RepoPath        string    `json:"repo_path,omitempty"`
	Branch          string    `json:"branch,omitempty"`
	BaseBranch      string    `json:"base_branch,omitempty"`
	Tool            string    `json:"tool,omitempty"`
	Model           string    `json:"model,omitempty"`
	Effort          string    `json:"effort,omitempty"`
	ProviderSession string    `json:"provider_session,omitempty"`
	Worktree        string    `json:"worktree,omitempty"`
	Prompt          string    `json:"prompt,omitempty"`
	Status          string    `json:"status"`
	Activity        string    `json:"activity,omitempty"`
	StartedAt       time.Time `json:"started_at"`
	StateAt         time.Time `json:"state_at"`
	ExitCode        *int      `json:"exit_code,omitempty"`
	Closed          bool      `json:"closed"`
	PRNumber        int       `json:"pr_number,omitempty"`
	PRURL           string    `json:"pr_url,omitempty"`
	PRState         string    `json:"pr_state,omitempty"`
	PRBase          string    `json:"pr_base,omitempty"`
	PRHead          string    `json:"pr_head,omitempty"`
	FallbackModel   string    `json:"fallback_model,omitempty"`
	HookState       string    `json:"hook_state,omitempty"`
	StatusSource    string    `json:"status_source,omitempty"`
	// Pinned sessions list above all others.
	Pinned bool `json:"pinned,omitempty"`
	// Private sessions are never sent to the cloud, even in a repo that syncs.
	Private bool `json:"private,omitempty"`
	// Mode is how the session is shown: empty for the agent's own terminal, "chat" for a conversation.
	Mode string `json:"mode,omitempty"`
	// Chrome runs Claude with its Chrome extension, so it can use the browser.
	Chrome bool `json:"chrome,omitempty"`
	// Role is what the session is for: "" (ordinary), "quick", "manager" or "worker".
	Role string `json:"role,omitempty"`
	// WorkID links a manager or worker session to its work item.
	WorkID string `json:"work_id,omitempty"`
	// Policy restricts the session: "" or "readonly".
	Policy string `json:"policy,omitempty"`
	// Skills are the ids of the skill library entries the session was given.
	Skills []string `json:"skills,omitempty"`
	// AgentCLI is the program running a grok session: empty for Grok Build, "cursor-agent" for the fallback.
	AgentCLI string `json:"agent_cli,omitempty"`
	// LastPromptAt is when a prompt was last sent to the session (its start counts).
	LastPromptAt time.Time `json:"last_prompt_at"`
	// ExtraWorktrees are the session's folders in projects besides its primary one (Repo), in the
	// order they were picked. Empty for a session in one project.
	ExtraWorktrees []SessionWorktree `json:"extra_worktrees,omitempty"`
}

// RepoNames are the names of every project the session works in, the primary one first.
func (s Session) RepoNames() []string {
	names := make([]string, 0, 1+len(s.ExtraWorktrees))
	names = append(names, s.Repo)
	for _, t := range s.ExtraWorktrees {
		names = append(names, t.Repo)
	}
	return names
}

// SessionWorktree is a session's folder in one more project: the repository, its local checkout,
// the branch and base branch the session works on there, and the worktree (or read-only scratch)
// it works in.
type SessionWorktree struct {
	Repo       string `json:"repo"`
	RepoPath   string `json:"repo_path,omitempty"`
	Branch     string `json:"branch,omitempty"`
	BaseBranch string `json:"base_branch,omitempty"`
	Worktree   string `json:"worktree,omitempty"`
}

// Open opens or creates the database and applies migrations.
func Open(path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{DB: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.DB.Close() }

func (s *Store) migrate() error {
	if _, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY)`); err != nil {
		return err
	}
	var v int
	_ = s.DB.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&v)
	if v < len(migrations) {
		if err := s.applyMigrations(v); err != nil {
			return err
		}
	}
	return s.repairIssueSync()
}

// applyMigrations runs the migrations after version v in one transaction, so a fresh database
// pays for one synced commit instead of two per migration, and a failed migration leaves the
// database as it was.
func (s *Store) applyMigrations(v int) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for i := v; i < len(migrations); i++ {
		n := i + 1
		if _, err := tx.Exec(migrations[i]); err != nil && !isDuplicateColumn(err) {
			return fmt.Errorf("migration %d: %w", n, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version) VALUES (?)`, n); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// isDuplicateColumn reports whether err is SQLite refusing an ADD COLUMN for a
// column the table already has. A column that is already there is what the
// migration wanted, so it counts as applied.
func isDuplicateColumn(err error) bool {
	return strings.Contains(err.Error(), "duplicate column name")
}

// repairIssueSync makes sure the GitHub issue columns and dismissed_issues
// table exist. 1.6.0 numbered its migrations wrongly, so a database it
// upgraded from 1.5.x can be recorded as past them while missing some.
func (s *Store) repairIssueSync() error {
	have := map[string]bool{}
	rows, err := s.DB.Query(`SELECT name FROM pragma_table_info('todos')`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		have[name] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range []struct{ name, def string }{
		{"issue_number", "INTEGER NOT NULL DEFAULT 0"},
		{"issue_url", "TEXT NOT NULL DEFAULT ''"},
		{"issue_state", "TEXT NOT NULL DEFAULT ''"},
	} {
		if have[c.name] {
			continue
		}
		if _, err := s.DB.Exec(`ALTER TABLE todos ADD COLUMN ` + c.name + ` ` + c.def); err != nil {
			return fmt.Errorf("repair todos.%s: %w", c.name, err)
		}
	}
	_, err = s.DB.Exec(`CREATE TABLE IF NOT EXISTS dismissed_issues (
	   repo TEXT NOT NULL,
	   number INTEGER NOT NULL,
	   PRIMARY KEY (repo, number)
	 )`)
	return err
}

// LoadConfig returns the saved config, or the default when none is stored.
func (s *Store) LoadConfig() (config.Config, error) {
	var raw string
	err := s.DB.QueryRow(`SELECT value FROM settings WHERE key = 'config'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return config.Default(), nil
	}
	if err != nil {
		return config.Config{}, err
	}
	c := config.Default()
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return config.Config{}, err
	}
	// keymap holds overrides only (version 3): Upgrade drops what a config saved before stored of
	// the defaults, and a missing keymap stays empty so the preset never lands in the saved document.
	c.Upgrade()
	c.Schemes = config.MergeBuiltinSchemes(c.Schemes)
	return c, nil
}

// SaveConfig writes the settings document. Validate leaves only the real overrides in keymap, so
// the key_style preset is never written into it.
func (s *Store) SaveConfig(c config.Config) error {
	if err := config.Validate(&c); err != nil {
		return err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(`INSERT INTO settings(key, value) VALUES('config', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, string(raw))
	return err
}

// KVGet reads a miscellaneous value.
func (s *Store) KVGet(key string) (string, bool, error) {
	var v string
	err := s.DB.QueryRow(`SELECT value FROM kv WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return v, err == nil, err
}

// KVSet writes a miscellaneous value.
func (s *Store) KVSet(key, value string) error {
	_, err := s.DB.Exec(`INSERT INTO kv(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// SaveSession inserts or replaces a session row.
func (s *Store) SaveSession(sess Session) error {
	var exit any
	if sess.ExitCode != nil {
		exit = *sess.ExitCode
	}
	closed := 0
	if sess.Closed {
		closed = 1
	}
	pinned := 0
	if sess.Pinned {
		pinned = 1
	}
	chrome := 0
	if sess.Chrome {
		chrome = 1
	}
	private := 0
	if sess.Private {
		private = 1
	}
	extras, err := extraWorktreesJSON(sess.ExtraWorktrees)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(`INSERT INTO sessions(
		id, name, repo, repo_path, branch, base_branch, tool, model, provider_session, worktree, prompt,
		status, activity, started_at, state_at, exit_code, closed, pr_number, pr_url, pr_state, pr_base, pr_head,
		fallback_model, hook_state, status_source, effort, pinned, last_prompt_at, mode, chrome, role, work_id, policy, skills, private, agent_cli, extra_worktrees)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
		 name=excluded.name, repo=excluded.repo, repo_path=excluded.repo_path, branch=excluded.branch,
		 base_branch=excluded.base_branch, tool=excluded.tool, model=excluded.model,
		 provider_session=excluded.provider_session, worktree=excluded.worktree, prompt=excluded.prompt,
		 status=excluded.status, activity=excluded.activity, started_at=excluded.started_at, state_at=excluded.state_at,
		 exit_code=excluded.exit_code, closed=excluded.closed, pr_number=excluded.pr_number, pr_url=excluded.pr_url,
		 pr_state=excluded.pr_state, pr_base=excluded.pr_base, pr_head=excluded.pr_head,
		 fallback_model=excluded.fallback_model, hook_state=excluded.hook_state, status_source=excluded.status_source, effort=excluded.effort,
		 pinned=excluded.pinned, last_prompt_at=excluded.last_prompt_at, mode=excluded.mode, chrome=excluded.chrome,
		 role=excluded.role, work_id=excluded.work_id, policy=excluded.policy, skills=excluded.skills,
		 private=excluded.private, agent_cli=excluded.agent_cli, extra_worktrees=excluded.extra_worktrees`,
		sess.ID, sess.Name, sess.Repo, sess.RepoPath, sess.Branch, sess.BaseBranch, sess.Tool, sess.Model,
		sess.ProviderSession, sess.Worktree, sess.Prompt, sess.Status, sess.Activity,
		sess.StartedAt.Unix(), sess.StateAt.Unix(), exit, closed, sess.PRNumber, sess.PRURL, sess.PRState,
		sess.PRBase, sess.PRHead, sess.FallbackModel, sess.HookState, sess.StatusSource, sess.Effort,
		pinned, sess.LastPromptAt.Unix(), sess.Mode, chrome, sess.Role, sess.WorkID, sess.Policy, skillsJSON(sess.Skills), private, sess.AgentCLI, extras)
	return err
}

const sessionCols = `id, name, repo, repo_path, branch, base_branch, tool, model, provider_session, worktree, prompt,
		status, activity, started_at, state_at, exit_code, closed, pr_number, pr_url, pr_state, pr_base, pr_head,
		fallback_model, hook_state, status_source, effort, pinned, last_prompt_at, mode, chrome, role, work_id, policy, skills, private, agent_cli, extra_worktrees`

// GetSession loads one session.
func (s *Store) GetSession(id string) (Session, error) {
	row := s.DB.QueryRow(`SELECT `+sessionCols+` FROM sessions WHERE id = ?`, id)
	sess, err := scanSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, err
	}
	return sess, err
}

// ListSessions returns open sessions, or closed ones when closed is true.
func (s *Store) ListSessions(closed bool) ([]Session, error) {
	flag := 0
	if closed {
		flag = 1
	}
	return s.querySessions(`SELECT `+sessionCols+` FROM sessions WHERE closed = ? ORDER BY started_at DESC`, flag)
}

// sessionsOfWorkQuery reads a work item's sessions in the order of the sessions_work_id index.
const sessionsOfWorkQuery = `SELECT ` + sessionCols + ` FROM sessions WHERE work_id = ? ORDER BY closed, started_at DESC`

// SessionsOfWork returns a work item's sessions, the open ones first, each newest first.
func (s *Store) SessionsOfWork(workID string) ([]Session, error) {
	return s.querySessions(sessionsOfWorkQuery, workID)
}

// querySessions runs a query of sessions; no match is an empty list.
func (s *Store) querySessions(q string, args ...any) ([]Session, error) {
	rows, err := s.DB.Query(q, args...)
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
	if out == nil {
		out = []Session{}
	}
	return out, rows.Err()
}

// ListClosedTasks returns up to limit closed task sessions, newest first. A task
// is a session that belongs to no work item and is not a work agent (manager,
// worker or reviewer).
func (s *Store) ListClosedTasks(limit int) ([]Session, error) {
	rows, err := s.DB.Query(`SELECT `+sessionCols+` FROM sessions
		WHERE closed = 1 AND work_id = '' AND role NOT IN ('manager', 'worker', 'reviewer')
		ORDER BY started_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

// DeleteSession removes a session row.
func (s *Store) DeleteSession(id string) error {
	if _, err := s.DB.Exec(`DELETE FROM sessions WHERE id = ?`, id); err != nil {
		return err
	}
	if _, err := s.DB.Exec(`DELETE FROM kv WHERE key = ?`, "recap:"+id); err != nil {
		return err
	}
	return s.DeleteSessionActivity(id)
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanSession(sc rowScanner) (Session, error) {
	var sess Session
	var started, state int64
	var exit sql.NullInt64
	var closed, pinned, chrome, private int
	var prompted int64
	var skills, extras string
	err := sc.Scan(&sess.ID, &sess.Name, &sess.Repo, &sess.RepoPath, &sess.Branch, &sess.BaseBranch, &sess.Tool, &sess.Model,
		&sess.ProviderSession, &sess.Worktree, &sess.Prompt, &sess.Status, &sess.Activity, &started, &state, &exit, &closed,
		&sess.PRNumber, &sess.PRURL, &sess.PRState, &sess.PRBase, &sess.PRHead, &sess.FallbackModel, &sess.HookState, &sess.StatusSource, &sess.Effort,
		&pinned, &prompted, &sess.Mode, &chrome, &sess.Role, &sess.WorkID, &sess.Policy, &skills, &private, &sess.AgentCLI, &extras)
	if err != nil {
		return Session{}, err
	}
	if extras != "" {
		if err := json.Unmarshal([]byte(extras), &sess.ExtraWorktrees); err != nil {
			return Session{}, fmt.Errorf("reading session %s's extra worktrees: %w", sess.ID, err)
		}
	}
	if skills != "" {
		_ = json.Unmarshal([]byte(skills), &sess.Skills)
	}
	sess.Chrome = chrome != 0
	sess.StartedAt = time.Unix(started, 0)
	sess.Pinned = pinned != 0
	sess.Private = private != 0
	if prompted > 0 {
		sess.LastPromptAt = time.Unix(prompted, 0)
	} else {
		sess.LastPromptAt = sess.StartedAt
	}
	sess.StateAt = time.Unix(state, 0)
	sess.Closed = closed != 0
	if exit.Valid {
		v := int(exit.Int64)
		sess.ExitCode = &v
	}
	return sess, nil
}

// extraWorktreesJSON is the stored form of a session's extra worktrees: a JSON array, or "" for none.
func extraWorktreesJSON(trees []SessionWorktree) (string, error) {
	if len(trees) == 0 {
		return "", nil
	}
	raw, err := json.Marshal(trees)
	if err != nil {
		return "", fmt.Errorf("encoding the session's extra worktrees: %w", err)
	}
	return string(raw), nil
}

// skillsJSON is the stored form of a session's skill ids: a JSON array, or "" for none.
func skillsJSON(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	raw, _ := json.Marshal(ids)
	return string(raw)
}
