package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Bug statuses. A bug is open until a fix starts (fixing); it ends fixed (the fix's pull request
// was merged), wont_fix or duplicate, and any end can be reopened. A deployment bug whose fix merged
// waits for a successful deployment (awaiting_deploy) before it is fixed.
const (
	BugOpen           = "open"
	BugFixing         = "fixing"
	BugAwaitingDeploy = "awaiting_deploy"
	BugFixed          = "fixed"
	BugWontFix        = "wont_fix"
	BugDuplicate      = "duplicate"
)

// BugStatuses are the statuses in the order a bug moves through them.
var BugStatuses = []string{BugOpen, BugFixing, BugAwaitingDeploy, BugFixed, BugWontFix, BugDuplicate}

// Bug severities, mildest first.
const (
	SeverityLow      = "low"
	SeverityMedium   = "medium"
	SeverityHigh     = "high"
	SeverityCritical = "critical"
)

// Severities are the severities, mildest first.
var Severities = []string{SeverityLow, SeverityMedium, SeverityHigh, SeverityCritical}

// Bug categories: what kind of problem a bug is.
const (
	// CategoryUserFacing is wrong in what people using the product see or do.
	CategoryUserFacing = "user_facing"
	// CategoryDeployment is in the build, CI, release, infrastructure, configuration or rollout of a
	// running service.
	CategoryDeployment = "deployment"
	// CategoryData is stored data that is wrong, lost or corrupted.
	CategoryData = "data"
	// CategorySecurity is a hole, a leak or a lost limit.
	CategorySecurity = "security"
	// CategoryPerformance is too slow or too heavy.
	CategoryPerformance = "performance"
	// CategoryDeveloper is in the tests, tooling, docs or development setup.
	CategoryDeveloper = "developer"
)

// Categories are the bug categories.
var Categories = []string{CategoryUserFacing, CategoryDeployment, CategoryData, CategorySecurity, CategoryPerformance, CategoryDeveloper}

// Bug impacts: how far a bug reaches, narrowest first. Impact is apart from severity: a critical bug
// can hit one person.
const (
	// ImpactOne hits one person or one workflow.
	ImpactOne = "one"
	// ImpactSome hits some people or workflows.
	ImpactSome = "some"
	// ImpactEveryone hits everyone using the product.
	ImpactEveryone = "everyone"
)

// Impacts are the bug impacts, narrowest first.
var Impacts = []string{ImpactOne, ImpactSome, ImpactEveryone}

// MaxBugArea caps a bug's area (where in the product it is), in runes.
const MaxBugArea = 60

// Who set a bug's severity, category, impact or area.
const (
	SetByTriage = "haiku"
	SetByOwner  = "owner"
)

// Where a bug came from.
const (
	BugSourceOwner = "owner"
	BugSourceIssue = "github_issue"
)

// How a bug is fixed: an errand (one quick session) or a new commission.
const (
	BugFixErrand     = "errand"
	BugFixCommission = "commission"
)

// Bug event kinds: the audit trail of a bug.
const (
	BugEventFiled           = "filed"
	BugEventTriaged         = "triaged"
	BugEventSeverityChanged = "severity_changed"
	BugEventCategoryChanged = "category_changed"
	BugEventImpactChanged   = "impact_changed"
	BugEventAreaChanged     = "area_changed"
	BugEventFixStarted      = "fix_started"
	BugEventFixAbandoned    = "fix_abandoned"
	BugEventFixed           = "fixed"
	// BugEventMergedAwaitingDeploy is a deployment bug's fix merged (data pr_number, pr_url and sha,
	// the merge commit): the bug waits for a deploy.
	BugEventMergedAwaitingDeploy = "merged_awaiting_deploy"
	// BugEventDeployFailed is a deploy run containing the fix that failed (data run_id, attempt,
	// run_url, sha and conclusion), once per attempt; the bug keeps waiting.
	BugEventDeployFailed = "deploy_failed"
	// BugEventDeployed is the fix deployed (data run_id, attempt, run_url and sha, or by owner): the
	// bug is fixed.
	BugEventDeployed  = "deployed"
	BugEventReopened  = "reopened"
	BugEventWontFix   = "wont_fix"
	BugEventDuplicate = "duplicate"
	// BugEventLinked records what the cheap model linked a bug filed on its own to: data work_id or
	// session_id, or none; model and reason; failed and error when it could not tell.
	BugEventLinked = "linked"
)

// Link states of a bug filed on its own, which the cheap model links to the commission or errand it
// came from. A bug filed in a commission has no link state ("").
const (
	LinkStatePending = "pending"
	LinkStateLinked  = "linked"
	// LinkStateNone is a bug the model found no commission or errand for: it stays on its own.
	LinkStateNone = "none"
	// LinkStateFailed is a bug the model could not judge (missing, failed or an unusable reply).
	LinkStateFailed = "failed"
)

// Triage states of a bug, derived from its triage fields: pending until triage recorded its model,
// then done (a suggestion) or failed (none).
const (
	TriageStatePending = "pending"
	TriageStateDone    = "done"
	TriageStateFailed  = "failed"
)

// ErrNoBug is returned for a bug id that does not exist.
var ErrNoBug = errors.New("no such bug")

// ErrIssueFiled is returned when a GitHub issue is already attached to a bug of its repo.
var ErrIssueFiled = errors.New("this issue is already filed as a bug")

// Bug is a problem found in a commission or an errand (the feature) after it was delivered, or on its
// own when nothing it came from is known.
type Bug struct {
	ID string `json:"id"`
	// WorkID is the commission the bug was found in; empty for a bug of an errand or on its own.
	WorkID string `json:"work_id"`
	// SessionID is the errand the bug was found in; empty for a bug of a commission or on its own.
	SessionID string `json:"session_id"`
	Repo      string `json:"repo"`
	// LinkState is how linking a bug filed on its own went: pending, linked, none or failed; empty for
	// a bug filed in a commission. LinkReason is the model's reason and LinkModel the model.
	LinkState  string `json:"link_state"`
	LinkReason string `json:"link_reason,omitempty"`
	LinkModel  string `json:"link_model,omitempty"`
	Title      string `json:"title"`
	// Description is the owner's words, or the GitHub issue's body.
	Description string `json:"description"`
	// Severity is low, medium, high or critical; empty until triage or the owner sets one.
	// SeveritySource says who set it (haiku or owner) and SuggestedSeverity is triage's suggestion.
	Severity          string `json:"severity,omitempty"`
	SeveritySource    string `json:"severity_source,omitempty"`
	SuggestedSeverity string `json:"suggested_severity,omitempty"`
	// Category is what kind of bug it is (user_facing, deployment, data, security, performance or
	// developer), Impact how far it reaches (one, some or everyone) and Area where in the product it is
	// (short free text, at most MaxBugArea runes). Each is empty until triage or the owner sets it; its
	// source says who set it (haiku or owner) and its suggestion is triage's.
	Category          string `json:"category,omitempty"`
	CategorySource    string `json:"category_source,omitempty"`
	SuggestedCategory string `json:"suggested_category,omitempty"`
	Impact            string `json:"impact,omitempty"`
	ImpactSource      string `json:"impact_source,omitempty"`
	SuggestedImpact   string `json:"suggested_impact,omitempty"`
	Area              string `json:"area,omitempty"`
	AreaSource        string `json:"area_source,omitempty"`
	SuggestedArea     string `json:"suggested_area,omitempty"`
	// Source is owner or github_issue; IssueNumber and IssueURL name the issue (0 and empty otherwise).
	Source      string    `json:"source"`
	IssueNumber int       `json:"issue_number,omitempty"`
	IssueURL    string    `json:"issue_url,omitempty"`
	FoundAt     time.Time `json:"found_at"`
	// The feature as it was when the bug was filed: when its pull request was merged (absent when it
	// was not), the pull request, its changed lines (additions plus deletions) and the commission's
	// cost. Absent numbers were not known.
	FeatureMergedAt     *time.Time `json:"feature_merged_at,omitempty"`
	FeaturePRNumber     int        `json:"feature_pr_number,omitempty"`
	FeaturePRURL        string     `json:"feature_pr_url,omitempty"`
	FeatureChangedLines *int       `json:"feature_changed_lines,omitempty"`
	FeatureCostMicros   *int64     `json:"feature_cost_micros,omitempty"`
	// Triage's suggestion: fix it as an errand or a commission, and why, by which model. TriageFailed
	// says triage gave nothing usable, so there is no suggestion.
	TriageKind   string `json:"triage_kind,omitempty"`
	TriageReason string `json:"triage_reason,omitempty"`
	TriageModel  string `json:"triage_model,omitempty"`
	TriageFailed bool   `json:"triage_failed,omitempty"`
	// TriageState is pending (triage runs after filing), done or failed. It is derived, never stored:
	// pending while TriageModel is empty.
	TriageState string `json:"triage_state"`
	// FixKind is how the owner chose to fix it (errand or commission), with the fix's session (an
	// errand) or work item (a commission). They name the fix in progress or the one that fixed it;
	// an abandoned fix is cleared, and its ids stay in the fix_abandoned event.
	FixKind      string `json:"fix_kind,omitempty"`
	FixSessionID string `json:"fix_session_id,omitempty"`
	FixWorkID    string `json:"fix_work_id,omitempty"`
	Status       string `json:"status"`
	// DuplicateOf is the bug this one duplicates (status duplicate).
	DuplicateOf string `json:"duplicate_of,omitempty"`
	ReopenCount int    `json:"reopen_count"`
	// FixingAt is when the first fix started, FixedAt when the bug was last fixed and ClosedAt when it
	// last ended (fixed, won't fix or duplicate); a reopen clears ClosedAt.
	FixingAt *time.Time `json:"fixing_at,omitempty"`
	FixedAt  *time.Time `json:"fixed_at,omitempty"`
	ClosedAt *time.Time `json:"closed_at,omitempty"`
	// The pull request that fixed it.
	FixPRNumber int    `json:"fix_pr_number,omitempty"`
	FixPRURL    string `json:"fix_pr_url,omitempty"`
	// A deployment bug's wait for its fix to deploy: DeploySHA is the fix's merge commit (empty when
	// GitHub did not say, so only the owner can mark it deployed), DeployWaitingAt when the fix merged
	// and DeployedAt when it deployed. DeployRunURL is the page of the last deploy run attempt seen
	// that contained the fix: the one that deployed it, or the last that failed. DeployFailures counts
	// the failed attempts. A reopen clears them all.
	DeploySHA       string     `json:"deploy_sha,omitempty"`
	DeployWaitingAt *time.Time `json:"deploy_waiting_at,omitempty"`
	DeployedAt      *time.Time `json:"deployed_at,omitempty"`
	DeployRunURL    string     `json:"deploy_run_url,omitempty"`
	DeployFailures  int        `json:"deploy_failures,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// BugEvent is one change of a bug: its kind, the status before and after, and what changed.
type BugEvent struct {
	ID         int64          `json:"id"`
	BugID      string         `json:"bug_id"`
	At         time.Time      `json:"at"`
	Kind       string         `json:"kind"`
	FromStatus string         `json:"from_status,omitempty"`
	ToStatus   string         `json:"to_status"`
	Data       map[string]any `json:"data,omitempty"`
}

// BugQuery narrows ListBugs; empty fields match every bug.
type BugQuery struct {
	WorkID       string
	SessionID    string
	Repo         string
	Status       string
	Category     string
	FixSessionID string
	FixWorkID    string
}

// ValidBugStatus reports whether s is a bug status.
func ValidBugStatus(s string) bool { return slices.Contains(BugStatuses, s) }

// ValidSeverity reports whether s is a severity.
func ValidSeverity(s string) bool { return slices.Contains(Severities, s) }

// ValidCategory reports whether s is a bug category.
func ValidCategory(s string) bool { return slices.Contains(Categories, s) }

// ValidImpact reports whether s is a bug impact.
func ValidImpact(s string) bool { return slices.Contains(Impacts, s) }

// bugColumns are the bugs table's columns, id first; bugArgs gives their values in this order.
var bugColumns = []string{"id", "work_id", "repo", "title", "description", "severity", "severity_source", "suggested_severity", "source",
	"issue_number", "issue_url", "found_at", "feature_merged_at", "feature_pr_number", "feature_pr_url", "feature_changed_lines",
	"feature_cost_micros", "triage_kind", "triage_reason", "triage_model", "triage_failed", "fix_kind", "fix_session_id",
	"fix_work_id", "status", "duplicate_of", "reopen_count", "fixing_at", "fixed_at", "closed_at", "fix_pr_number", "fix_pr_url",
	"created_at", "updated_at", "session_id", "link_state", "link_reason", "link_model",
	"category", "category_source", "suggested_category", "impact", "impact_source", "suggested_impact", "area", "area_source", "suggested_area",
	"deploy_sha", "deploy_waiting_at", "deployed_at", "deploy_run_url", "deploy_failures"}

var (
	bugCols   = strings.Join(bugColumns, ", ")
	bugInsert = `INSERT INTO bugs(` + bugCols + `) VALUES(` + strings.TrimSuffix(strings.Repeat("?,", len(bugColumns)), ",") + `)`
	// bugUpdate sets every column but id; its arguments are bugArgs without the id, then the id.
	bugUpdate = `UPDATE bugs SET ` + strings.Join(bugColumns[1:], " = ?, ") + ` = ? WHERE id = ?`
)

func scanBug(sc rowScanner) (Bug, error) {
	var b Bug
	var found, created, updated int64
	var triageFailed int
	var mergedAt, lines, cost, fixingAt, fixedAt, closedAt, deployWaitingAt, deployedAt sql.NullInt64
	if err := sc.Scan(&b.ID, &b.WorkID, &b.Repo, &b.Title, &b.Description, &b.Severity, &b.SeveritySource, &b.SuggestedSeverity, &b.Source,
		&b.IssueNumber, &b.IssueURL, &found, &mergedAt, &b.FeaturePRNumber, &b.FeaturePRURL, &lines,
		&cost, &b.TriageKind, &b.TriageReason, &b.TriageModel, &triageFailed, &b.FixKind, &b.FixSessionID,
		&b.FixWorkID, &b.Status, &b.DuplicateOf, &b.ReopenCount, &fixingAt, &fixedAt, &closedAt, &b.FixPRNumber, &b.FixPRURL,
		&created, &updated, &b.SessionID, &b.LinkState, &b.LinkReason, &b.LinkModel,
		&b.Category, &b.CategorySource, &b.SuggestedCategory, &b.Impact, &b.ImpactSource, &b.SuggestedImpact, &b.Area, &b.AreaSource, &b.SuggestedArea,
		&b.DeploySHA, &deployWaitingAt, &deployedAt, &b.DeployRunURL, &b.DeployFailures); err != nil {
		return Bug{}, err
	}
	b.FoundAt, b.CreatedAt, b.UpdatedAt = time.UnixMilli(found), time.UnixMilli(created), time.UnixMilli(updated)
	b.TriageFailed = triageFailed != 0
	switch {
	case b.TriageModel == "":
		b.TriageState = TriageStatePending
	case b.TriageFailed:
		b.TriageState = TriageStateFailed
	default:
		b.TriageState = TriageStateDone
	}
	b.FeatureMergedAt, b.FixingAt, b.FixedAt, b.ClosedAt = msTime(mergedAt), msTime(fixingAt), msTime(fixedAt), msTime(closedAt)
	b.DeployWaitingAt, b.DeployedAt = msTime(deployWaitingAt), msTime(deployedAt)
	b.FeatureCostMicros = ptrNull(cost)
	if lines.Valid {
		n := int(lines.Int64)
		b.FeatureChangedLines = &n
	}
	return b, nil
}

// bugArgs are the values of bugCols for b, in order.
func bugArgs(b Bug) []any {
	var lines any
	if b.FeatureChangedLines != nil {
		lines = *b.FeatureChangedLines
	}
	var cost any
	if b.FeatureCostMicros != nil {
		cost = *b.FeatureCostMicros
	}
	return []any{b.ID, b.WorkID, b.Repo, b.Title, b.Description, b.Severity, b.SeveritySource, b.SuggestedSeverity, b.Source,
		b.IssueNumber, b.IssueURL, b.FoundAt.UnixMilli(), nullMS(b.FeatureMergedAt), b.FeaturePRNumber, b.FeaturePRURL, lines,
		cost, b.TriageKind, b.TriageReason, b.TriageModel, b2i(b.TriageFailed), b.FixKind, b.FixSessionID,
		b.FixWorkID, b.Status, b.DuplicateOf, b.ReopenCount, nullMS(b.FixingAt), nullMS(b.FixedAt), nullMS(b.ClosedAt), b.FixPRNumber, b.FixPRURL,
		b.CreatedAt.UnixMilli(), b.UpdatedAt.UnixMilli(), b.SessionID, b.LinkState, b.LinkReason, b.LinkModel,
		b.Category, b.CategorySource, b.SuggestedCategory, b.Impact, b.ImpactSource, b.SuggestedImpact, b.Area, b.AreaSource, b.SuggestedArea,
		b.DeploySHA, nullMS(b.DeployWaitingAt), nullMS(b.DeployedAt), b.DeployRunURL, b.DeployFailures}
}

func msTime(n sql.NullInt64) *time.Time {
	if !n.Valid {
		return nil
	}
	t := time.UnixMilli(n.Int64)
	return &t
}

func nullMS(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UnixMilli()
}

// FileBug records a new bug, open, with its filed event, and returns it as stored. Its times default
// to now and its source to owner. It needs an id and a repo; the commission (WorkID) or errand
// (SessionID) it was found in is optional, but not both. A GitHub issue already filed in the repo is
// ErrIssueFiled.
func (s *Store) FileBug(b Bug) (Bug, error) {
	now := time.Now()
	if b.FoundAt.IsZero() {
		b.FoundAt = now
	}
	b.CreatedAt, b.UpdatedAt = b.FoundAt, b.FoundAt
	b.Status = BugOpen
	if b.Source == "" {
		b.Source = BugSourceOwner
	}
	switch {
	case b.ID == "" || b.Repo == "":
		return Bug{}, errors.New("a bug needs an id and a repo")
	case b.WorkID != "" && b.SessionID != "":
		return Bug{}, errors.New("a bug is found in a commission or an errand, not both")
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return Bug{}, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(bugInsert, bugArgs(b)...); err != nil {
		if b.IssueNumber > 0 && strings.Contains(err.Error(), "UNIQUE constraint failed: bugs.repo, bugs.issue_number") {
			return Bug{}, ErrIssueFiled
		}
		return Bug{}, err
	}
	data := map[string]any{"source": b.Source}
	if b.IssueNumber > 0 {
		data["issue_number"] = b.IssueNumber
	}
	if err := addBugEvent(tx, BugEvent{BugID: b.ID, At: b.FoundAt, Kind: BugEventFiled, ToStatus: BugOpen, Data: data}); err != nil {
		return Bug{}, err
	}
	return commitBug(tx, b.ID)
}

// BugNote is one event a change of a bug writes: its kind and what changed.
type BugNote struct {
	Kind string
	Data map[string]any
}

// UpdateBug reads a bug, lets fn change it and say what changed, and writes it back with one event per
// note fn returns, in order and in one transaction; it returns the bug as stored. The last note
// carries the status change (from the status before to the status after); the ones before it keep
// the status before. fn may return no notes only for a change that keeps the status, which then
// writes no event: every status change is in the audit trail. An error from fn leaves the bug alone.
func (s *Store) UpdateBug(id string, fn func(*Bug) ([]BugNote, error)) (Bug, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return Bug{}, err
	}
	defer tx.Rollback()
	b, err := txBug(tx, id)
	if err != nil {
		return Bug{}, err
	}
	from := b.Status
	notes, err := fn(&b)
	if err != nil {
		return Bug{}, err
	}
	switch {
	case b.ID != id:
		return Bug{}, errors.New("a bug's id cannot change")
	case !ValidBugStatus(b.Status):
		return Bug{}, fmt.Errorf("unknown bug status %q", b.Status)
	case b.Status != from && len(notes) == 0:
		return Bug{}, fmt.Errorf("the change from %s to %s needs an event", from, b.Status)
	}
	b.UpdatedAt = time.Now()
	if _, err := tx.Exec(bugUpdate, append(bugArgs(b)[1:], id)...); err != nil {
		return Bug{}, err
	}
	for i, n := range notes {
		if n.Kind == "" {
			return Bug{}, errors.New("a bug event needs a kind")
		}
		to := from
		if i == len(notes)-1 {
			to = b.Status
		}
		if err := addBugEvent(tx, BugEvent{BugID: id, At: b.UpdatedAt, Kind: n.Kind, FromStatus: from, ToStatus: to, Data: n.Data}); err != nil {
			return Bug{}, err
		}
	}
	return commitBug(tx, id)
}

func txBug(tx *sql.Tx, id string) (Bug, error) {
	b, err := scanBug(tx.QueryRow(`SELECT `+bugCols+` FROM bugs WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Bug{}, ErrNoBug
	}
	return b, err
}

// commitBug commits tx and returns the bug as stored, so its times have the stored precision.
func commitBug(tx *sql.Tx, id string) (Bug, error) {
	b, err := txBug(tx, id)
	if err != nil {
		return Bug{}, err
	}
	return b, tx.Commit()
}

func addBugEvent(tx *sql.Tx, e BugEvent) error {
	raw := ""
	if len(e.Data) > 0 {
		b, err := json.Marshal(e.Data)
		if err != nil {
			return err
		}
		raw = string(b)
	}
	_, err := tx.Exec(`INSERT INTO bug_events(bug_id, at, kind, from_status, to_status, data) VALUES(?,?,?,?,?,?)`,
		e.BugID, e.At.UnixMilli(), e.Kind, e.FromStatus, e.ToStatus, raw)
	return err
}

// GetBug loads one bug; ErrNoBug when there is none.
func (s *Store) GetBug(id string) (Bug, error) {
	b, err := scanBug(s.DB.QueryRow(`SELECT `+bugCols+` FROM bugs WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Bug{}, ErrNoBug
	}
	return b, err
}

// BugByIssue is the bug a GitHub issue of repo is filed as; ErrNoBug when there is none.
func (s *Store) BugByIssue(repo string, number int) (Bug, error) {
	b, err := scanBug(s.DB.QueryRow(`SELECT `+bugCols+` FROM bugs WHERE repo = ? AND issue_number = ? AND issue_number > 0`, repo, number))
	if errors.Is(err, sql.ErrNoRows) {
		return Bug{}, ErrNoBug
	}
	return b, err
}

// ListBugs returns the bugs q matches, newest first.
func (s *Store) ListBugs(q BugQuery) ([]Bug, error) {
	var where []string
	var args []any
	for _, f := range []struct {
		col, val string
	}{{"work_id", q.WorkID}, {"session_id", q.SessionID}, {"repo", q.Repo}, {"status", q.Status}, {"category", q.Category}, {"fix_session_id", q.FixSessionID}, {"fix_work_id", q.FixWorkID}} {
		if f.val != "" {
			where = append(where, f.col+" = ?")
			args = append(args, f.val)
		}
	}
	query := `SELECT ` + bugCols + ` FROM bugs`
	if len(where) > 0 {
		query += ` WHERE ` + strings.Join(where, " AND ")
	}
	rows, err := s.DB.Query(query+` ORDER BY found_at DESC, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Bug{}
	for rows.Next() {
		b, err := scanBug(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// BugEvents returns the events of the given bugs (every bug when none is given), oldest first.
func (s *Store) BugEvents(bugIDs ...string) ([]BugEvent, error) {
	query := `SELECT id, bug_id, at, kind, from_status, to_status, data FROM bug_events`
	var args []any
	if len(bugIDs) > 0 {
		query += ` WHERE bug_id IN (` + strings.TrimSuffix(strings.Repeat("?,", len(bugIDs)), ",") + `)`
		for _, id := range bugIDs {
			args = append(args, id)
		}
	}
	rows, err := s.DB.Query(query+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BugEvent{}
	for rows.Next() {
		var e BugEvent
		var at int64
		var raw string
		if err := rows.Scan(&e.ID, &e.BugID, &at, &e.Kind, &e.FromStatus, &e.ToStatus, &raw); err != nil {
			return nil, err
		}
		e.At = time.UnixMilli(at)
		if raw != "" {
			if err := json.Unmarshal([]byte(raw), &e.Data); err != nil {
				return nil, fmt.Errorf("bug event %d: %w", e.ID, err)
			}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
