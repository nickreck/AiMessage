package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Usage is one deduplicated usage observation.
// Nil token or cost pointers mean the figure was not reported.
type Usage struct {
	SessionID    string
	Tool         string
	Model        string
	InputTokens  *int64
	OutputTokens *int64
	CachedTokens *int64
	CostMicros   *int64
	// CacheReadTokens, Cache5mTokens and Cache1hTokens split CachedTokens
	// (reads plus writes) by the kinds that are priced differently.
	CacheReadTokens *int64
	Cache5mTokens   *int64
	Cache1hTokens   *int64
	// Scope is what the row covers ("message", "turn", "session_total") and
	// Method how it was read ("claude-transcript-v1", "cursor-native-v2").
	Scope  string
	Method string
	// Plan, Basis and Tier say how the price was reached.
	Plan           string
	Basis          string
	Tier           string
	Classification string
	PricingVersion string
	Source         string
	DedupeKey      string
	At             time.Time
}

// Activity is one minute bucket of time spent.
type Activity struct {
	Bucket    int64
	SessionID string
	Repo      string
	Tool      string
	TypedSec  int
	ViewedSec int
	AgentSec  int
}

// Meeting is a calendar block imported for the timesheet.
type Meeting struct {
	ID    string    `json:"id"`
	Title string    `json:"title"`
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	Repo  string    `json:"repo,omitempty"`
	// Kind is "meeting" (the default) or "ooo" for out of office.
	Kind string `json:"kind,omitempty"`
	// Category is the timesheet category the time is reported under.
	Category string `json:"category,omitempty"`
}

// StableID is the identifier an imported meeting gets when its source gave
// none: a hash of start, end and title, so importing the same meeting again
// replaces it instead of adding a duplicate.
func (m Meeting) StableID() string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%d\x00%s", m.Start.Unix(), m.End.Unix(), strings.ToLower(strings.TrimSpace(m.Title)))))
	return "mtg-" + hex.EncodeToString(h[:8])
}

// Todo is a note scoped to a repository. Prompt is what gets sent to an agent
// when the todo is run (empty means the title and notes). SessionID links the
// session that is working on it.
type Todo struct {
	ID        string `json:"id"`
	Repo      string `json:"repo,omitempty"`
	Title     string `json:"title"`
	Notes     string `json:"notes,omitempty"`
	Prompt    string `json:"prompt,omitempty"`
	Priority  int    `json:"priority,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	// WorkID links the structured work item planned from this to-do ("Plan as work").
	WorkID string `json:"work_id,omitempty"`
	// Tags are user-defined categories, like PR labels.
	Tags []string `json:"tags,omitempty"`
	// IssueNumber, IssueURL and IssueState tie the to-do to a GitHub issue in
	// Repo (state is OPEN or CLOSED as of the last sync). Zero means no issue.
	IssueNumber int       `json:"issue_number,omitempty"`
	IssueURL    string    `json:"issue_url,omitempty"`
	IssueState  string    `json:"issue_state,omitempty"`
	Done        bool      `json:"done"`
	CreatedAt   time.Time `json:"created_at"`
	DoneAt      time.Time `json:"done_at,omitzero"`
}

// Prompt is a saved session prompt.
type Prompt struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

// AddUsage inserts a usage event. Duplicate dedupe keys are ignored.
func (s *Store) AddUsage(u Usage) error { return s.writeUsage(u, false) }

// PutUsage inserts a usage event or, when its dedupe key exists, replaces that
// row's figures. Readers use it so that re-reading a source, or reading a
// message whose usage grew, is harmless and never double counts.
func (s *Store) PutUsage(u Usage) error { return s.writeUsage(u, true) }

func (s *Store) writeUsage(u Usage, replace bool) error {
	if u.At.IsZero() {
		u.At = time.Now()
	}
	verb := "INSERT OR IGNORE"
	if replace {
		verb = "INSERT OR REPLACE"
	}
	_, err := s.DB.Exec(verb+` INTO usage_events(
		session_id, tool, model, input_tokens, output_tokens, cached_tokens, cost_micros,
		classification, pricing_version, source, dedupe_key, at,
		cache_read_tokens, cache_5m_tokens, cache_1h_tokens, scope, method, plan, basis, tier)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		u.SessionID, u.Tool, u.Model, nullInt(u.InputTokens), nullInt(u.OutputTokens), nullInt(u.CachedTokens),
		nullInt(u.CostMicros), u.Classification, u.PricingVersion, u.Source, u.DedupeKey, u.At.Unix(),
		nullInt(u.CacheReadTokens), nullInt(u.Cache5mTokens), nullInt(u.Cache1hTokens), u.Scope, u.Method, u.Plan, u.Basis, u.Tier)
	return err
}

// DeleteUsageSource removes one session's rows from a source. The Claude
// reader uses it once per session to replace rows written by the older
// transcript reader, which kept no timestamps or cache kinds.
func (s *Store) DeleteUsageSource(sessionID, source string) error {
	_, err := s.DB.Exec(`DELETE FROM usage_events WHERE session_id = ? AND source = ?`, sessionID, source)
	return err
}

// DeleteUsageSourceSince removes every row of a source stamped at or after a
// time. The transcript backfill uses it to retire rows of the older reader,
// which had no cost, no cache kinds and ids that cannot be matched to messages.
func (s *Store) DeleteUsageSourceSince(source string, since time.Time) (int64, error) {
	res, err := s.DB.Exec(`DELETE FROM usage_events WHERE source = ? AND at >= ?`, source, since.Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func nullInt(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

const usageCols = `session_id, tool, model, input_tokens, output_tokens, cached_tokens, cost_micros,
		classification, pricing_version, source, dedupe_key, at,
		cache_read_tokens, cache_5m_tokens, cache_1h_tokens, scope, method, plan, basis, tier`

// ListUsage returns usage events since a time, optionally for one session.
func (s *Store) ListUsage(sessionID string, since time.Time) ([]Usage, error) {
	q := `SELECT ` + usageCols + ` FROM usage_events WHERE at >= ?`
	args := []any{since.Unix()}
	if sessionID != "" {
		q += ` AND session_id = ?`
		args = append(args, sessionID)
	}
	return s.queryUsage(q+` ORDER BY at, id`, args...)
}

// UsageOfSessions returns every usage event of the named sessions, oldest first, in one query
// whatever the number of ids (they travel as one JSON array, so SQLite's cap on bound parameters
// does not apply).
func (s *Store) UsageOfSessions(ids []string) ([]Usage, error) {
	if len(ids) == 0 {
		return []Usage{}, nil
	}
	list, err := jsonList(ids)
	if err != nil {
		return nil, err
	}
	return s.queryUsage(usageOfSessionsQuery, list)
}

// usageOfSessionsQuery reads the usage of the sessions named in a JSON array, through the
// usage_events_session_at index.
const usageOfSessionsQuery = `SELECT ` + usageCols + ` FROM usage_events
	WHERE session_id IN (SELECT value FROM json_each(?)) ORDER BY at, id`

// jsonList is ids as one JSON array, bound as a single parameter and read back with json_each.
func jsonList(ids []string) (string, error) {
	b, err := json.Marshal(ids)
	if err != nil {
		return "", fmt.Errorf("encoding ids: %w", err)
	}
	return string(b), nil
}

// UsageOfSource returns every usage event read by one source, oldest first.
func (s *Store) UsageOfSource(source string) ([]Usage, error) {
	return s.queryUsage(`SELECT `+usageCols+` FROM usage_events WHERE source = ? ORDER BY at, id`, source)
}

// LastUsageSession is the session of the newest usage event that names one (of events stamped
// the same second, the one stored last), or "" when there is none.
func (s *Store) LastUsageSession() (string, error) {
	var id string
	err := s.DB.QueryRow(`SELECT session_id FROM usage_events WHERE session_id != '' ORDER BY at DESC, id DESC LIMIT 1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

func (s *Store) queryUsage(q string, args ...any) ([]Usage, error) {
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Usage{}
	for rows.Next() {
		var u Usage
		var in, outT, cached, cost, cRead, c5, c1 sql.NullInt64
		var at int64
		if err := rows.Scan(&u.SessionID, &u.Tool, &u.Model, &in, &outT, &cached, &cost, &u.Classification, &u.PricingVersion, &u.Source, &u.DedupeKey, &at,
			&cRead, &c5, &c1, &u.Scope, &u.Method, &u.Plan, &u.Basis, &u.Tier); err != nil {
			return nil, err
		}
		u.InputTokens = ptrNull(in)
		u.OutputTokens = ptrNull(outT)
		u.CachedTokens = ptrNull(cached)
		u.CostMicros = ptrNull(cost)
		u.CacheReadTokens, u.Cache5mTokens, u.Cache1hTokens = ptrNull(cRead), ptrNull(c5), ptrNull(c1)
		u.At = time.Unix(at, 0)
		out = append(out, u)
	}
	return out, rows.Err()
}

func ptrNull(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	v := n.Int64
	return &v
}

// AddActivity increments a minute bucket.
func (s *Store) AddActivity(a Activity) error {
	_, err := s.DB.Exec(`INSERT INTO activity(bucket, session_id, repo, tool, typed_sec, viewed_sec, agent_sec)
		VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(bucket, session_id) DO UPDATE SET
		 typed_sec = typed_sec + excluded.typed_sec,
		 viewed_sec = viewed_sec + excluded.viewed_sec,
		 agent_sec = agent_sec + excluded.agent_sec,
		 repo = excluded.repo, tool = excluded.tool`,
		a.Bucket, a.SessionID, a.Repo, a.Tool, a.TypedSec, a.ViewedSec, a.AgentSec)
	return err
}

// ListActivity returns buckets in [from, to).
func (s *Store) ListActivity(from, to time.Time) ([]Activity, error) {
	rows, err := s.DB.Query(`SELECT bucket, session_id, repo, tool, typed_sec, viewed_sec, agent_sec
		FROM activity WHERE bucket >= ? AND bucket < ? ORDER BY bucket`, from.Unix()/60, to.Unix()/60)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Activity
	for rows.Next() {
		var a Activity
		if err := rows.Scan(&a.Bucket, &a.SessionID, &a.Repo, &a.Tool, &a.TypedSec, &a.ViewedSec, &a.AgentSec); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if out == nil {
		out = []Activity{}
	}
	return out, rows.Err()
}

// SaveMeeting upserts a meeting.
func (s *Store) SaveMeeting(m Meeting) error {
	if err := s.ensureMeetingCols(); err != nil {
		return err
	}
	if m.Kind == "" {
		m.Kind = "meeting"
	}
	if m.Kind != "meeting" && m.Kind != "ooo" {
		return fmt.Errorf("meeting kind must be meeting or ooo, not %q", m.Kind)
	}
	_, err := s.DB.Exec(`INSERT INTO meetings(id, title, start_at, end_at, repo, kind, category) VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET title=excluded.title, start_at=excluded.start_at, end_at=excluded.end_at, repo=excluded.repo,
		 kind=excluded.kind, category=excluded.category`,
		m.ID, m.Title, m.Start.Unix(), m.End.Unix(), m.Repo, m.Kind, m.Category)
	return err
}

// ListMeetings returns every imported meeting.
func (s *Store) ListMeetings() ([]Meeting, error) {
	if err := s.ensureMeetingCols(); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(`SELECT id, title, start_at, end_at, repo, kind, category FROM meetings ORDER BY start_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Meeting
	for rows.Next() {
		var m Meeting
		var a, b int64
		if err := rows.Scan(&m.ID, &m.Title, &a, &b, &m.Repo, &m.Kind, &m.Category); err != nil {
			return nil, err
		}
		m.Start = time.Unix(a, 0)
		m.End = time.Unix(b, 0)
		out = append(out, m)
	}
	if out == nil {
		out = []Meeting{}
	}
	return out, rows.Err()
}

// ClearMeetings deletes every meeting.
func (s *Store) ClearMeetings() error {
	_, err := s.DB.Exec(`DELETE FROM meetings`)
	return err
}

// NormalizeTags trims tags, drops empties and case-insensitive duplicates, and keeps the first spelling.
func NormalizeTags(tags []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range tags {
		t = strings.Join(strings.Fields(t), " ")
		k := strings.ToLower(t)
		if t == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, t)
	}
	return out
}

// TagCount is a tag and how many open to-dos carry it.
type TagCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// TodoTags lists every tag in use, most used first then alphabetical. Count is every to-do carrying it.
func (s *Store) TodoTags() ([]TagCount, error) {
	list, err := s.ListTodos("")
	if err != nil {
		return nil, err
	}
	counts := map[string]*TagCount{}
	for _, td := range list {
		for _, t := range td.Tags {
			k := strings.ToLower(t)
			if counts[k] == nil {
				counts[k] = &TagCount{Name: t}
			}
			counts[k].Count++
		}
	}
	out := []TagCount{}
	for _, c := range counts {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// SaveTodo upserts a todo. Finishing one stamps done_at; reopening clears it.
func (s *Store) SaveTodo(td Todo) error {
	done := 0
	var doneAt int64
	if td.Done {
		done = 1
		if td.DoneAt.IsZero() {
			td.DoneAt = time.Now()
		}
		doneAt = td.DoneAt.Unix()
	}
	tagsJSON := ""
	if tags := NormalizeTags(td.Tags); len(tags) > 0 {
		raw, _ := json.Marshal(tags)
		tagsJSON = string(raw)
	}
	_, err := s.DB.Exec(`INSERT INTO todos(id, repo, title, notes, prompt, priority, session_id, done, done_at, created_at, tags, issue_number, issue_url, issue_state, work_id) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET repo=excluded.repo, title=excluded.title, notes=excluded.notes, prompt=excluded.prompt,
		 priority=excluded.priority, session_id=excluded.session_id, done=excluded.done, done_at=excluded.done_at, tags=excluded.tags,
		 issue_number=excluded.issue_number, issue_url=excluded.issue_url, issue_state=excluded.issue_state, work_id=excluded.work_id`,
		td.ID, td.Repo, td.Title, td.Notes, td.Prompt, td.Priority, td.SessionID, done, doneAt, td.CreatedAt.Unix(), tagsJSON,
		td.IssueNumber, td.IssueURL, td.IssueState, td.WorkID)
	return err
}

// RenameTodoFrom changes a to-do's title only while it is still from, so a title the owner typed
// in the meantime is kept. It reports whether the title changed.
func (s *Store) RenameTodoFrom(id, from, to string) (bool, error) {
	res, err := s.DB.Exec(`UPDATE todos SET title=? WHERE id=? AND title=?`, to, id, from)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ListTodos returns todos in the order to work on them: open ones first (highest
// priority, then oldest), finished ones last (most recently finished first).
// An empty repo returns every todo.
func (s *Store) ListTodos(repo string) ([]Todo, error) {
	q := `SELECT id, repo, title, notes, prompt, priority, session_id, done, done_at, created_at, tags, issue_number, issue_url, issue_state, work_id FROM todos`
	var args []any
	if repo != "" {
		q += ` WHERE repo = ?`
		args = append(args, repo)
	}
	q += ` ORDER BY done, CASE WHEN done = 1 THEN -done_at ELSE -priority END, created_at`
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Todo
	for rows.Next() {
		var td Todo
		var done int
		var at, doneAt int64
		var tags string
		if err := rows.Scan(&td.ID, &td.Repo, &td.Title, &td.Notes, &td.Prompt, &td.Priority, &td.SessionID, &done, &doneAt, &at, &tags, &td.IssueNumber, &td.IssueURL, &td.IssueState, &td.WorkID); err != nil {
			return nil, err
		}
		if tags != "" {
			_ = json.Unmarshal([]byte(tags), &td.Tags)
		}
		td.Done = done != 0
		td.CreatedAt = time.Unix(at, 0)
		if doneAt > 0 {
			td.DoneAt = time.Unix(doneAt, 0)
		}
		out = append(out, td)
	}
	if out == nil {
		out = []Todo{}
	}
	return out, rows.Err()
}

// DeleteTodo removes a todo. One tied to a GitHub issue is remembered as
// dismissed, so the next issue sync doesn't bring it back.
func (s *Store) DeleteTodo(id string) error {
	if _, err := s.DB.Exec(`INSERT OR IGNORE INTO dismissed_issues(repo, number)
		SELECT repo, issue_number FROM todos WHERE id = ? AND issue_number > 0`, id); err != nil {
		return err
	}
	_, err := s.DB.Exec(`DELETE FROM todos WHERE id = ?`, id)
	return err
}

// DismissedIssues is the set of issue numbers in repo whose to-do was deleted.
func (s *Store) DismissedIssues(repo string) (map[int]bool, error) {
	rows, err := s.DB.Query(`SELECT number FROM dismissed_issues WHERE repo = ?`, repo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out[n] = true
	}
	return out, rows.Err()
}

// SavePrompt inserts or updates a prompt.
func (s *Store) SavePrompt(p Prompt) error {
	_, err := s.DB.Exec(`INSERT INTO prompts(id, title, body, created_at) VALUES(?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET title=excluded.title, body=excluded.body`,
		p.ID, p.Title, p.Body, p.CreatedAt.Unix())
	return err
}

// ListPrompts returns saved prompts, newest first.
func (s *Store) ListPrompts() ([]Prompt, error) {
	rows, err := s.DB.Query(`SELECT id, title, body, created_at FROM prompts ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Prompt
	for rows.Next() {
		var p Prompt
		var at int64
		if err := rows.Scan(&p.ID, &p.Title, &p.Body, &at); err != nil {
			return nil, err
		}
		p.CreatedAt = time.Unix(at, 0)
		out = append(out, p)
	}
	if out == nil {
		out = []Prompt{}
	}
	return out, rows.Err()
}

// DeletePrompt removes a saved prompt.
func (s *Store) DeletePrompt(id string) error {
	_, err := s.DB.Exec(`DELETE FROM prompts WHERE id = ?`, id)
	return err
}

// AddHistory appends a shell history line and keeps the latest 500.
func (s *Store) AddHistory(line string) error {
	if _, err := s.DB.Exec(`INSERT INTO shell_history(line, at) VALUES(?, ?)`, line, time.Now().Unix()); err != nil {
		return err
	}
	_, err := s.DB.Exec(`DELETE FROM shell_history WHERE id NOT IN (SELECT id FROM shell_history ORDER BY id DESC LIMIT 500)`)
	return err
}

// History returns recent shell lines, oldest first.
func (s *Store) History(limit int) ([]string, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.DB.Query(`SELECT line FROM shell_history ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rev []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return nil, err
		}
		rev = append(rev, line)
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	if rev == nil {
		rev = []string{}
	}
	return rev, rows.Err()
}
