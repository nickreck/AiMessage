package store

import (
	"time"
)

// Fact is one minute of what a transcript recorded for one session, split by
// model, tool and effort. It holds the numbers the time log cannot: tokens,
// tool calls, errors, thinking, lines changed. Every counter adds up, so a
// row is the sum of the lines read into it.
type Fact struct {
	File      string // transcript the row came from; a re-read replaces its rows
	Bucket    int64  // minute
	SessionID string
	Model     string
	Kind      string // tool name for tool-call rows, empty otherwise
	Sub       bool   // made by a sub-agent
	Effort    string
	Source    string
	Repo      string
	Branch    string
	Tool      string
	Tier      string
	Entry     string // entrypoint: cli, sdk-cli, ...
	PermMode  string

	Messages        int64
	InputTokens     int64
	OutputTokens    int64
	CacheReadTokens int64
	CacheWriteTok   int64
	CacheWrite1hTok int64 // part of CacheWriteTok kept for an hour
	ThinkingTokens  int64
	ThinkingMS      int64
	WebSearches     int64
	WebFetches      int64
	Prompts         int64
	PromptChars     int64
	ToolCalls       int64
	ToolErrors      int64
	ToolDenied      int64
	APIErrors       int64
	Turns           int64
	TurnMS          int64
	Compactions     int64
	LinesAdded      int64
	LinesRemoved    int64
}

const factCols = `file, bucket, session_id, model, kind, sub, effort, source, repo, branch, tool, tier, entrypoint, perm_mode,
	messages, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cache_write_1h_tokens, thinking_tokens, thinking_ms,
	web_searches, web_fetches, prompts, prompt_chars, tool_calls, tool_errors, tool_denied, api_errors,
	turns, turn_ms, compactions, lines_added, lines_removed`

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// AddFacts stores rows read from a transcript. fresh means the file was read
// from its start, so the rows it stored before are dropped first; otherwise
// the rows add to what is stored (a minute can straddle two reads).
func (s *Store) AddFacts(file string, fresh bool, rows []Fact) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if fresh {
		if _, err := tx.Exec(`DELETE FROM facts WHERE file = ?`, file); err != nil {
			return err
		}
	}
	stmt, err := tx.Prepare(`INSERT INTO facts(` + factCols + `) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(file, bucket, session_id, model, kind, sub, effort) DO UPDATE SET
		 repo=excluded.repo, branch=CASE WHEN excluded.branch <> '' THEN excluded.branch ELSE branch END,
		 tier=excluded.tier, entrypoint=excluded.entrypoint, perm_mode=excluded.perm_mode,
		 messages=messages+excluded.messages, input_tokens=input_tokens+excluded.input_tokens,
		 output_tokens=output_tokens+excluded.output_tokens, cache_read_tokens=cache_read_tokens+excluded.cache_read_tokens,
		 cache_write_tokens=cache_write_tokens+excluded.cache_write_tokens,
		 cache_write_1h_tokens=cache_write_1h_tokens+excluded.cache_write_1h_tokens, thinking_tokens=thinking_tokens+excluded.thinking_tokens,
		 thinking_ms=thinking_ms+excluded.thinking_ms, web_searches=web_searches+excluded.web_searches,
		 web_fetches=web_fetches+excluded.web_fetches, prompts=prompts+excluded.prompts,
		 prompt_chars=prompt_chars+excluded.prompt_chars, tool_calls=tool_calls+excluded.tool_calls,
		 tool_errors=tool_errors+excluded.tool_errors, tool_denied=tool_denied+excluded.tool_denied,
		 api_errors=api_errors+excluded.api_errors, turns=turns+excluded.turns, turn_ms=turn_ms+excluded.turn_ms,
		 compactions=compactions+excluded.compactions, lines_added=lines_added+excluded.lines_added,
		 lines_removed=lines_removed+excluded.lines_removed`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, f := range rows {
		if _, err := stmt.Exec(file, f.Bucket, f.SessionID, f.Model, f.Kind, b2i(f.Sub), f.Effort, f.Source, f.Repo, f.Branch, f.Tool, f.Tier, f.Entry, f.PermMode,
			f.Messages, f.InputTokens, f.OutputTokens, f.CacheReadTokens, f.CacheWriteTok, f.CacheWrite1hTok, f.ThinkingTokens, f.ThinkingMS,
			f.WebSearches, f.WebFetches, f.Prompts, f.PromptChars, f.ToolCalls, f.ToolErrors, f.ToolDenied, f.APIErrors,
			f.Turns, f.TurnMS, f.Compactions, f.LinesAdded, f.LinesRemoved); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListFacts returns the fact rows in [from, to).
func (s *Store) ListFacts(from, to time.Time) ([]Fact, error) {
	rows, err := s.DB.Query(`SELECT `+factCols+` FROM facts WHERE bucket >= ? AND bucket < ? ORDER BY bucket`, from.Unix()/60, to.Unix()/60)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Fact{}
	for rows.Next() {
		var f Fact
		var sub int
		if err := rows.Scan(&f.File, &f.Bucket, &f.SessionID, &f.Model, &f.Kind, &sub, &f.Effort, &f.Source, &f.Repo, &f.Branch, &f.Tool, &f.Tier, &f.Entry, &f.PermMode,
			&f.Messages, &f.InputTokens, &f.OutputTokens, &f.CacheReadTokens, &f.CacheWriteTok, &f.CacheWrite1hTok, &f.ThinkingTokens, &f.ThinkingMS,
			&f.WebSearches, &f.WebFetches, &f.Prompts, &f.PromptChars, &f.ToolCalls, &f.ToolErrors, &f.ToolDenied, &f.APIErrors,
			&f.Turns, &f.TurnMS, &f.Compactions, &f.LinesAdded, &f.LinesRemoved); err != nil {
			return nil, err
		}
		f.Sub = sub != 0
		out = append(out, f)
	}
	return out, rows.Err()
}

// PruneFacts deletes fact rows for repos not in keep, like PruneHistory.
func (s *Store) PruneFacts(keep []string) error {
	q := `DELETE FROM facts`
	args := make([]any, len(keep))
	if len(keep) > 0 {
		q += ` WHERE repo NOT IN (?` + repeatComma(len(keep)-1) + `)`
		for i, k := range keep {
			args[i] = k
		}
	}
	_, err := s.DB.Exec(q, args...)
	return err
}

// SessionEvent is one thing that happened to a session: a status change, a
// prompt, a close, a model fallback.
type SessionEvent struct {
	SessionID string    `json:"session_id"`
	At        time.Time `json:"at"`
	Kind      string    `json:"kind"` // created, status, prompt, closed, reopened, fallback, exit
	From      string    `json:"from,omitempty"`
	To        string    `json:"to,omitempty"`
	Detail    string    `json:"detail,omitempty"`
}

// AddSessionEvent appends to a session's event log.
func (s *Store) AddSessionEvent(e SessionEvent) error {
	if e.At.IsZero() {
		e.At = time.Now()
	}
	_, err := s.DB.Exec(`INSERT INTO session_events(session_id, at, kind, from_value, to_value, detail) VALUES(?,?,?,?,?,?)`,
		e.SessionID, e.At.Unix(), e.Kind, e.From, e.To, e.Detail)
	return err
}

// ListSessionEvents returns events at or after since, oldest first.
func (s *Store) ListSessionEvents(since time.Time) ([]SessionEvent, error) {
	rows, err := s.DB.Query(`SELECT session_id, at, kind, from_value, to_value, detail FROM session_events WHERE at >= ? ORDER BY at, id`, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SessionEvent{}
	for rows.Next() {
		var e SessionEvent
		var at int64
		if err := rows.Scan(&e.SessionID, &at, &e.Kind, &e.From, &e.To, &e.Detail); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0)
		out = append(out, e)
	}
	return out, rows.Err()
}

// AllCommits returns every recorded commit with its session, newest first.
func (s *Store) AllCommits() (map[string][]SessionCommit, error) {
	rows, err := s.DB.Query(`SELECT session_id, sha, subject, author, at, additions, deletions, files FROM session_commits ORDER BY at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]SessionCommit{}
	for rows.Next() {
		var id string
		var c SessionCommit
		var at int64
		if err := rows.Scan(&id, &c.SHA, &c.Subject, &c.Author, &at, &c.Additions, &c.Deletions, &c.Files); err != nil {
			return nil, err
		}
		c.At = time.Unix(at, 0)
		out[id] = append(out[id], c)
	}
	return out, rows.Err()
}

// AllPRs returns every recorded pull request, keyed by session.
func (s *Store) AllPRs() (map[string][]SessionPR, error) {
	ids, err := s.DB.Query(`SELECT DISTINCT session_id FROM session_prs`)
	if err != nil {
		return nil, err
	}
	var list []string
	for ids.Next() {
		var id string
		if err := ids.Scan(&id); err != nil {
			_ = ids.Close()
			return nil, err
		}
		list = append(list, id)
	}
	_ = ids.Close()
	out := map[string][]SessionPR{}
	for _, id := range list {
		prs, err := s.ListPRs(id)
		if err != nil {
			return nil, err
		}
		out[id] = prs
	}
	return out, nil
}

// AllSessions returns open and closed sessions together.
func (s *Store) AllSessions() ([]Session, error) {
	var out []Session
	for _, closed := range []bool{false, true} {
		list, err := s.ListSessions(closed)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	return out, nil
}

// CostSnapshot is a session's cumulative usage and cost for one model, as
// Claude Code recorded it. It is the ground truth rates are learned from.
type CostSnapshot struct {
	SessionID string
	StartTime int64
	Model     string
	Input     int64
	Output    int64
	CacheRead int64
	Cache5m   int64
	Cache1h   int64
	CostUSD   float64
}

// PutCostSnapshots stores snapshots; a later one for the same session, run and
// model replaces the earlier, since each is cumulative.
func (s *Store) PutCostSnapshots(list []CostSnapshot) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, c := range list {
		if _, err := tx.Exec(`INSERT INTO cost_snapshots(session_id, start_time, model, input_tokens, output_tokens, cache_read_tokens, cache_5m_tokens, cache_1h_tokens, cost_usd)
			VALUES(?,?,?,?,?,?,?,?,?)
			ON CONFLICT(session_id, start_time, model) DO UPDATE SET input_tokens=excluded.input_tokens, output_tokens=excluded.output_tokens,
			 cache_read_tokens=excluded.cache_read_tokens, cache_5m_tokens=excluded.cache_5m_tokens, cache_1h_tokens=excluded.cache_1h_tokens, cost_usd=excluded.cost_usd
			WHERE excluded.cost_usd >= cost_usd`,
			c.SessionID, c.StartTime, c.Model, c.Input, c.Output, c.CacheRead, c.Cache5m, c.Cache1h, c.CostUSD); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListCostSnapshots returns every stored snapshot.
func (s *Store) ListCostSnapshots() ([]CostSnapshot, error) {
	rows, err := s.DB.Query(`SELECT session_id, start_time, model, input_tokens, output_tokens, cache_read_tokens, cache_5m_tokens, cache_1h_tokens, cost_usd FROM cost_snapshots`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CostSnapshot
	for rows.Next() {
		var c CostSnapshot
		if err := rows.Scan(&c.SessionID, &c.StartTime, &c.Model, &c.Input, &c.Output, &c.CacheRead, &c.Cache5m, &c.Cache1h, &c.CostUSD); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
