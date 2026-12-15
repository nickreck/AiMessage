package store

import (
	"sync"
	"time"
)

// History tables hold time reconstructed from sources that predate aimessage
// (Claude Code transcripts, grok prompt logs, git commits). They are kept
// apart from the live activity table so a report can leave them out and so
// the live log is never overwritten.
const historySchema = `
CREATE TABLE IF NOT EXISTS history_activity (
  bucket INTEGER NOT NULL,
  source TEXT NOT NULL,
  session_id TEXT NOT NULL,
  repo TEXT NOT NULL DEFAULT '',
  branch TEXT NOT NULL DEFAULT '',
  pr INTEGER NOT NULL DEFAULT 0,
  tool TEXT NOT NULL DEFAULT '',
  typed_sec INTEGER NOT NULL DEFAULT 0,
  viewed_sec INTEGER NOT NULL DEFAULT 0,
  agent_sec INTEGER NOT NULL DEFAULT 0,
  prompts INTEGER NOT NULL DEFAULT 0,
  tool_calls INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (bucket, source, session_id)
);
CREATE INDEX IF NOT EXISTS history_activity_repo ON history_activity(repo);
CREATE TABLE IF NOT EXISTS history_files (
  path TEXT PRIMARY KEY,
  size INTEGER NOT NULL DEFAULT 0,
  mtime INTEGER NOT NULL DEFAULT 0,
  off INTEGER NOT NULL DEFAULT 0,
  sig TEXT NOT NULL DEFAULT ''
);`

// HistoryRow is one minute of imported history.
type HistoryRow struct {
	Bucket    int64
	Source    string // claude, grok, git
	SessionID string
	Repo      string
	Branch    string
	PR        int
	Tool      string
	TypedSec  int
	ViewedSec int
	AgentSec  int
	Prompts   int // prompts you sent in the minute
	ToolCalls int // tool calls the agent made in the minute
}

// HistoryFile is the import progress for one source file (or "git:<repo>").
// Off is a byte offset for transcripts and the newest commit time for git.
type HistoryFile struct {
	Path  string
	Size  int64
	MTime int64
	Off   int64
	Sig   string
}

var historyReady sync.Map // *Store -> struct{}

func (s *Store) ensureHistory() error {
	if _, ok := historyReady.Load(s); ok {
		return nil
	}
	if _, err := s.DB.Exec(historySchema); err != nil {
		return err
	}
	// Databases created before the count columns existed.
	for _, col := range []string{"prompts", "tool_calls"} {
		var n int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('history_activity') WHERE name = ?`, col).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := s.DB.Exec(`ALTER TABLE history_activity ADD COLUMN ` + col + ` INTEGER NOT NULL DEFAULT 0`); err != nil {
				return err
			}
		}
	}
	historyReady.Store(s, struct{}{})
	return nil
}

// PutHistory stores minutes. A minute already stored keeps the larger of each
// counter, so importing the same file twice changes nothing.
func (s *Store) PutHistory(rows []HistoryRow) error {
	if err := s.ensureHistory(); err != nil || len(rows) == 0 {
		return err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT INTO history_activity(bucket, source, session_id, repo, branch, pr, tool, typed_sec, viewed_sec, agent_sec, prompts, tool_calls)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(bucket, source, session_id) DO UPDATE SET
		 typed_sec = MAX(typed_sec, excluded.typed_sec),
		 viewed_sec = MAX(viewed_sec, excluded.viewed_sec),
		 agent_sec = MAX(agent_sec, excluded.agent_sec),
		 prompts = MAX(prompts, excluded.prompts),
		 tool_calls = MAX(tool_calls, excluded.tool_calls),
		 repo = excluded.repo,
		 branch = CASE WHEN excluded.branch <> '' THEN excluded.branch ELSE branch END,
		 pr = MAX(pr, excluded.pr)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range rows {
		if _, err := stmt.Exec(r.Bucket, r.Source, r.SessionID, r.Repo, r.Branch, r.PR, r.Tool, r.TypedSec, r.ViewedSec, r.AgentSec, r.Prompts, r.ToolCalls); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListHistory returns imported minutes in [from, to).
func (s *Store) ListHistory(from, to time.Time) ([]HistoryRow, error) {
	if err := s.ensureHistory(); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(`SELECT bucket, source, session_id, repo, branch, pr, tool, typed_sec, viewed_sec, agent_sec, prompts, tool_calls
		FROM history_activity WHERE bucket >= ? AND bucket < ? ORDER BY bucket`, from.Unix()/60, to.Unix()/60)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HistoryRow{}
	for rows.Next() {
		var r HistoryRow
		if err := rows.Scan(&r.Bucket, &r.Source, &r.SessionID, &r.Repo, &r.Branch, &r.PR, &r.Tool, &r.TypedSec, &r.ViewedSec, &r.AgentSec, &r.Prompts, &r.ToolCalls); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// HistoryFileState returns the saved progress for a path.
func (s *Store) HistoryFileState(path string) (HistoryFile, bool, error) {
	if err := s.ensureHistory(); err != nil {
		return HistoryFile{}, false, err
	}
	f := HistoryFile{Path: path}
	err := s.DB.QueryRow(`SELECT size, mtime, off, sig FROM history_files WHERE path = ?`, path).Scan(&f.Size, &f.MTime, &f.Off, &f.Sig)
	if err != nil {
		return f, false, nil //nolint:nilerr // no row means no progress yet
	}
	return f, true, nil
}

// SetHistoryFileState records progress for a path.
func (s *Store) SetHistoryFileState(f HistoryFile) error {
	if err := s.ensureHistory(); err != nil {
		return err
	}
	_, err := s.DB.Exec(`INSERT INTO history_files(path, size, mtime, off, sig) VALUES(?,?,?,?,?)
		ON CONFLICT(path) DO UPDATE SET size=excluded.size, mtime=excluded.mtime, off=excluded.off, sig=excluded.sig`,
		f.Path, f.Size, f.MTime, f.Off, f.Sig)
	return err
}

// PruneHistory deletes imported minutes for repos not in keep, which is how a
// removed repo stops showing up. It returns the rows removed.
func (s *Store) PruneHistory(keep []string) (int64, error) {
	if err := s.ensureHistory(); err != nil {
		return 0, err
	}
	q := `DELETE FROM history_activity`
	args := make([]any, len(keep))
	if len(keep) > 0 {
		q += ` WHERE repo NOT IN (?` + repeatComma(len(keep)-1) + `)`
		for i, k := range keep {
			args[i] = k
		}
	}
	res, err := s.DB.Exec(q, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func repeatComma(n int) string {
	b := make([]byte, 0, n*2)
	for i := 0; i < n; i++ {
		b = append(b, ',', '?')
	}
	return string(b)
}

var meetingColsReady sync.Map // *Store -> struct{}

// ensureMeetingCols adds the kind and category columns that the first meetings
// table lacked, for databases created before they existed.
func (s *Store) ensureMeetingCols() error {
	if _, ok := meetingColsReady.Load(s); ok {
		return nil
	}
	for _, c := range [][2]string{{"kind", "TEXT NOT NULL DEFAULT 'meeting'"}, {"category", "TEXT NOT NULL DEFAULT ''"}} {
		var n int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('meetings') WHERE name = ?`, c[0]).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := s.DB.Exec(`ALTER TABLE meetings ADD COLUMN ` + c[0] + ` ` + c[1]); err != nil {
				return err
			}
		}
	}
	meetingColsReady.Store(s, struct{}{})
	return nil
}
