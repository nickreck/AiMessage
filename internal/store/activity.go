package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func fromUnix(n int64) time.Time {
	if n <= 0 {
		return time.Time{}
	}
	return time.Unix(n, 0)
}

// Check is one CI check on a pull request.
type Check struct {
	Name  string `json:"name"`
	State string `json:"state"` // passing, failing, pending or skipped
	URL   string `json:"url,omitempty"`
}

// PRComment is a comment, review or inline review comment on a pull request.
type PRComment struct {
	ID     string    `json:"id"`
	Author string    `json:"author"`
	Kind   string    `json:"kind"` // comment, review or inline
	Body   string    `json:"body"`
	Path   string    `json:"path,omitempty"`
	URL    string    `json:"url,omitempty"`
	At     time.Time `json:"at"`
}

// SessionPR is a pull request recorded against a session, with its CI state
// and comments.
type SessionPR struct {
	// Repo is the lower-cased owner/name of the pull request's repository, read from its URL by
	// PRRepo; '' for a URL it cannot read. A session keeps one pull request per Repo and Number.
	Repo      string      `json:"repo,omitempty"`
	Number    int         `json:"number"`
	URL       string      `json:"url"`
	Title     string      `json:"title"`
	State     string      `json:"state"`
	Base      string      `json:"base,omitempty"`
	Head      string      `json:"head,omitempty"`
	Draft     bool        `json:"draft,omitempty"`
	Review    string      `json:"review,omitempty"` // APPROVED, CHANGES_REQUESTED, REVIEW_REQUIRED or empty
	CI        string      `json:"ci"`               // passing, failing, pending, none or empty when unknown
	Checks    []Check     `json:"checks"`
	Comments  []PRComment `json:"comments"`
	UpdatedAt time.Time   `json:"updated_at"`
	// Lifecycle and size, filled from GitHub when known.
	CreatedAt    time.Time `json:"created_at,omitzero"`
	MergedAt     time.Time `json:"merged_at,omitzero"`
	ClosedAt     time.Time `json:"closed_at,omitzero"`
	Additions    int       `json:"additions,omitempty"`
	Deletions    int       `json:"deletions,omitempty"`
	ChangedFiles int       `json:"changed_files,omitempty"`
	CommitCount  int       `json:"commit_count,omitempty"`
	Author       string    `json:"author,omitempty"`
	Labels       []string  `json:"labels,omitempty"`
}

// SessionCommit is a commit recorded against a session.
type SessionCommit struct {
	SHA     string    `json:"sha"`
	Subject string    `json:"subject"`
	Author  string    `json:"author,omitempty"`
	At      time.Time `json:"at"`
	// Size of the change; zero when it was not measured.
	Additions int `json:"additions,omitempty"`
	Deletions int `json:"deletions,omitempty"`
	Files     int `json:"files,omitempty"`
}

// PRRepo is the lower-cased owner/name of a pull request URL such as
// https://github.com/Owner/Name/pull/5, or "" when the URL has no owner/name before "/pull/".
// The migration that keyed session_prs by repository reads old URLs the same way.
func PRRepo(url string) string {
	if _, rest, ok := strings.Cut(url, "://"); ok {
		url = rest
	}
	_, path, _ := strings.Cut(url, "/")
	repo, _, ok := strings.Cut(path, "/pull/")
	if !ok || !strings.Contains(repo, "/") {
		return ""
	}
	return strings.ToLower(repo)
}

// SavePR inserts or replaces a pull request and its comments for a session, keyed by its
// repository and number. An empty Repo is filled from the URL by PRRepo. Comments replace the
// stored set; pass nil to keep the stored comments.
func (s *Store) SavePR(sessionID string, pr SessionPR, comments []PRComment) error {
	if pr.Repo == "" {
		pr.Repo = PRRepo(pr.URL)
	}
	checks, err := json.Marshal(pr.Checks)
	if err != nil {
		return err
	}
	if pr.Checks == nil {
		checks = []byte("[]")
	}
	draft := 0
	if pr.Draft {
		draft = 1
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO session_prs(session_id, repo, number, url, title, state, base, head, draft, review, ci_state, checks, updated_at,
		 created_at, merged_at, closed_at, additions, deletions, changed_files, commit_count, author, labels)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(session_id, repo, number) DO UPDATE SET url=excluded.url, title=excluded.title, state=excluded.state,
		 base=excluded.base, head=excluded.head, draft=excluded.draft, review=excluded.review,
		 ci_state=excluded.ci_state, checks=excluded.checks, updated_at=excluded.updated_at,
		 created_at=excluded.created_at, merged_at=excluded.merged_at, closed_at=excluded.closed_at,
		 additions=excluded.additions, deletions=excluded.deletions, changed_files=excluded.changed_files,
		 commit_count=excluded.commit_count, author=excluded.author, labels=excluded.labels`,
		sessionID, pr.Repo, pr.Number, pr.URL, pr.Title, pr.State, pr.Base, pr.Head, draft, pr.Review, pr.CI, string(checks), time.Now().Unix(),
		unixOrZero(pr.CreatedAt), unixOrZero(pr.MergedAt), unixOrZero(pr.ClosedAt), pr.Additions, pr.Deletions, pr.ChangedFiles,
		pr.CommitCount, pr.Author, strings.Join(pr.Labels, ",")); err != nil {
		return err
	}
	if comments != nil {
		if _, err := tx.Exec(`DELETE FROM pr_comments WHERE session_id = ? AND repo = ? AND pr_number = ?`, sessionID, pr.Repo, pr.Number); err != nil {
			return err
		}
		for _, c := range comments {
			if _, err := tx.Exec(`INSERT OR REPLACE INTO pr_comments(session_id, repo, pr_number, id, author, kind, body, path, url, at)
				VALUES(?,?,?,?,?,?,?,?,?,?)`, sessionID, pr.Repo, pr.Number, c.ID, c.Author, c.Kind, c.Body, c.Path, c.URL, c.At.Unix()); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// prCols are the columns of a recorded pull request, in the order scanPR reads them.
const prCols = `repo, number, url, title, state, base, head, draft, review, ci_state, checks, updated_at,
	created_at, merged_at, closed_at, additions, deletions, changed_files, commit_count, author, labels`

// scanPR reads one pull request of prCols, after the columns lead are scanned into. Its comments
// are left empty.
func scanPR(rows *sql.Rows, lead ...any) (SessionPR, error) {
	var pr SessionPR
	var draft int
	var checks string
	var at, created, merged, closed int64
	var labels string
	dest := append(lead, &pr.Repo, &pr.Number, &pr.URL, &pr.Title, &pr.State, &pr.Base, &pr.Head, &draft, &pr.Review, &pr.CI, &checks, &at,
		&created, &merged, &closed, &pr.Additions, &pr.Deletions, &pr.ChangedFiles, &pr.CommitCount, &pr.Author, &labels)
	if err := rows.Scan(dest...); err != nil {
		return SessionPR{}, err
	}
	pr.Draft = draft != 0
	pr.UpdatedAt = time.Unix(at, 0)
	pr.CreatedAt, pr.MergedAt, pr.ClosedAt = fromUnix(created), fromUnix(merged), fromUnix(closed)
	if labels != "" {
		pr.Labels = strings.Split(labels, ",")
	}
	if err := json.Unmarshal([]byte(checks), &pr.Checks); err != nil || pr.Checks == nil {
		pr.Checks = []Check{}
	}
	pr.Comments = []PRComment{}
	return pr, nil
}

// PRsOfSessions returns the pull requests of the named sessions in one query, by session, each
// session's newest number first (then by repository), without their comments (Comments is empty). A session with none
// is absent. The ids travel as one JSON array, so SQLite's cap on bound parameters does not apply.
func (s *Store) PRsOfSessions(ids []string) (map[string][]SessionPR, error) {
	out := map[string][]SessionPR{}
	if len(ids) == 0 {
		return out, nil
	}
	list, err := jsonList(ids)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(`SELECT session_id, `+prCols+` FROM session_prs
		WHERE session_id IN (SELECT value FROM json_each(?)) ORDER BY session_id, number DESC, repo`, list)
	if err != nil {
		return nil, fmt.Errorf("reading the sessions' pull requests: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		pr, err := scanPR(rows, &id)
		if err != nil {
			return nil, fmt.Errorf("reading a session's pull request: %w", err)
		}
		out[id] = append(out[id], pr)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the sessions' pull requests: %w", err)
	}
	return out, nil
}

// ListPRs returns a session's pull requests, newest number first (then by
// repository), each with its comments oldest first.
func (s *Store) ListPRs(sessionID string) ([]SessionPR, error) {
	rows, err := s.DB.Query(`SELECT `+prCols+` FROM session_prs WHERE session_id = ? ORDER BY number DESC, repo`, sessionID)
	if err != nil {
		return nil, err
	}
	out := []SessionPR{}
	for rows.Next() {
		pr, err := scanPR(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, pr)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	for i := range out {
		crows, err := s.DB.Query(`SELECT id, author, kind, body, path, url, at FROM pr_comments
			WHERE session_id = ? AND repo = ? AND pr_number = ? ORDER BY at, id`, sessionID, out[i].Repo, out[i].Number)
		if err != nil {
			return nil, err
		}
		for crows.Next() {
			var c PRComment
			var at int64
			if err := crows.Scan(&c.ID, &c.Author, &c.Kind, &c.Body, &c.Path, &c.URL, &at); err != nil {
				_ = crows.Close()
				return nil, err
			}
			c.At = time.Unix(at, 0)
			out[i].Comments = append(out[i].Comments, c)
		}
		if err := crows.Err(); err != nil {
			_ = crows.Close()
			return nil, err
		}
		_ = crows.Close()
	}
	return out, nil
}

// SaveCommits records commits for a session; ones already recorded are kept.
func (s *Store) SaveCommits(sessionID string, commits []SessionCommit) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, c := range commits {
		if _, err := tx.Exec(`INSERT INTO session_commits(session_id, sha, subject, author, at, additions, deletions, files) VALUES(?,?,?,?,?,?,?,?)
			ON CONFLICT(session_id, sha) DO UPDATE SET subject=excluded.subject, author=excluded.author, at=excluded.at,
			 additions=CASE WHEN excluded.additions+excluded.deletions+excluded.files > 0 THEN excluded.additions ELSE additions END,
			 deletions=CASE WHEN excluded.additions+excluded.deletions+excluded.files > 0 THEN excluded.deletions ELSE deletions END,
			 files=CASE WHEN excluded.additions+excluded.deletions+excluded.files > 0 THEN excluded.files ELSE files END`,
			sessionID, c.SHA, c.Subject, c.Author, c.At.Unix(), c.Additions, c.Deletions, c.Files); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListCommits returns a session's recorded commits, newest first.
func (s *Store) ListCommits(sessionID string) ([]SessionCommit, error) {
	rows, err := s.DB.Query(`SELECT sha, subject, author, at, additions, deletions, files FROM session_commits WHERE session_id = ? ORDER BY at DESC, sha`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SessionCommit{}
	for rows.Next() {
		var c SessionCommit
		var at int64
		if err := rows.Scan(&c.SHA, &c.Subject, &c.Author, &at, &c.Additions, &c.Deletions, &c.Files); err != nil {
			return nil, err
		}
		c.At = time.Unix(at, 0)
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteSessionActivity drops a session's PRs, comments and commits.
func (s *Store) DeleteSessionActivity(sessionID string) error {
	for _, q := range []string{`DELETE FROM session_prs WHERE session_id = ?`, `DELETE FROM pr_comments WHERE session_id = ?`, `DELETE FROM session_commits WHERE session_id = ?`} {
		if _, err := s.DB.Exec(q, sessionID); err != nil {
			return err
		}
	}
	return nil
}
