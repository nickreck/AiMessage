package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Work is a structured work item: an objective, an autonomy level, a versioned plan, a ledger of
// events and the sessions that carry it out.
type Work struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Repo      string `json:"repo"`
	Base      string `json:"base,omitempty"`
	Objective string `json:"objective"`
	// Shape is what kind of objective this is: "" (the manager judges), "solution", "outcome",
	// "experiment" or "exploratory".
	Shape string `json:"shape,omitempty"`
	// Autonomy is the slider, 1 (free rein) to 5 (strict). PolicyJSON is the policy it resolved to
	// when it was set, stored so per-class overrides can be added without a schema change.
	Autonomy   int    `json:"autonomy"`
	PolicyJSON string `json:"-"`
	// Phase is planning, awaiting_approval, ready, implementing, verifying, done or cancelled.
	Phase string `json:"phase"`
	// Paused stops the orchestrator delivering to the sessions; the phase is kept.
	Paused         bool   `json:"paused,omitempty"`
	ManagerSession string `json:"manager_session,omitempty"`
	WorkerSession  string `json:"worker_session,omitempty"`
	// PlanVersion is the newest plan version written; ApprovedVersion is the one handed off (0 before).
	PlanVersion     int       `json:"plan_version"`
	ApprovedVersion int       `json:"approved_version"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	Closed          bool      `json:"closed"`
	// CostCapMicros is this item's own cost cap in micro-dollars; 0 means the work_cost_cap_usd
	// setting applies (itself 0 = no cap).
	CostCapMicros int64 `json:"cost_cap_micros,omitempty"`
	// LoopState is the loop guard's persisted counter (JSON, see internal/work).
	LoopState string `json:"-"`
	// IntegrationBranch is the branch every merged piece lands on (v2 builders; empty for a work
	// item without a plan graph) and IntegrationWorktree the daemon's own worktree of it.
	IntegrationBranch   string `json:"integration_branch,omitempty"`
	IntegrationWorktree string `json:"integration_worktree,omitempty"`
	// IntegrationReviewer is the session that reviews the whole integrated change (empty until
	// every piece is merged).
	IntegrationReviewer string `json:"integration_reviewer,omitempty"`
	// RubricsJSON is the rubrics (grading, review, question, sensitive paths) in force when the
	// item was created and RubricsHash their hash. Both are set once, at creation: editing the
	// settings never changes a request that exists. Empty on an item from before they were
	// recorded, which uses the shipped rubrics.
	RubricsJSON string `json:"-"`
	RubricsHash string `json:"-"`
	// Type is what kind of request this turned out to be (see WorkTypeKeys), set by the planner in
	// complete_work; TypeSource is "planner" and TypeReason its one-line why. TypeLabel is derived.
	Type       string `json:"type"`
	TypeLabel  string `json:"type_label"`
	TypeSource string `json:"type_source"`
	TypeReason string `json:"type_reason"`
	// ClientKey is the idempotency key the client created the item with ("" for none). It is set
	// once, when the item is created.
	ClientKey string `json:"-"`
	// ReviewRounds is how many times the planner may send one of this item's pieces back after a
	// review before it moves to a stronger builder, and ConsultLimit how many consults one piece's
	// builder may send before it does. Both are set once, when the item is created; 0 means the
	// work_review_rounds / work_consult_limit setting applies.
	ReviewRounds int `json:"review_rounds,omitempty"`
	ConsultLimit int `json:"consult_limit,omitempty"`
	// ExtraRepos are the projects the item changes besides its primary one (Repo), in the order
	// they were picked, each with the rubrics in force when the item was created. Empty for an
	// item that changes one project.
	ExtraRepos []WorkRepo `json:"extra_repos,omitempty"`
}

// WorkRepo is one project a work item changes: its repository, the base branch the change
// starts from, and the rubrics recorded for it at creation (see Work.RubricsJSON).
type WorkRepo struct {
	Repo        string `json:"repo"`
	Base        string `json:"base,omitempty"`
	RubricsJSON string `json:"-"`
	RubricsHash string `json:"-"`
}

// workRepoRow is the stored form of a WorkRepo, rubrics included.
type workRepoRow struct {
	Repo        string `json:"repo"`
	Base        string `json:"base,omitempty"`
	RubricsJSON string `json:"rubrics_json,omitempty"`
	RubricsHash string `json:"rubrics_hash,omitempty"`
}

// Repos is every project the item changes, the primary one first.
func (w Work) Repos() []WorkRepo {
	primary := WorkRepo{Repo: w.Repo, Base: w.Base, RubricsJSON: w.RubricsJSON, RubricsHash: w.RubricsHash}
	return append([]WorkRepo{primary}, w.ExtraRepos...)
}

// RepoNames are the names of every project the item changes, the primary one first.
func (w Work) RepoNames() []string {
	names := make([]string, 0, 1+len(w.ExtraRepos))
	names = append(names, w.Repo)
	for _, r := range w.ExtraRepos {
		names = append(names, r.Repo)
	}
	return names
}

// JoinProjects is how a list of projects reads wherever one label names them all: "app + mobile".
func JoinProjects(names []string) string {
	return strings.Join(names, " + ")
}

// RepoNamed is the item's project of that repository; an empty name is the primary one. ok is
// false for a repository the item does not change.
func (w Work) RepoNamed(name string) (repo WorkRepo, ok bool) {
	if name == "" {
		name = w.Repo
	}
	for _, r := range w.Repos() {
		if r.Repo == name {
			return r, true
		}
	}
	return WorkRepo{}, false
}

// extraReposJSON is the stored form of a work item's extra projects: a JSON array, or "" for none.
func extraReposJSON(repos []WorkRepo) (string, error) {
	if len(repos) == 0 {
		return "", nil
	}
	rows := make([]workRepoRow, len(repos))
	for i, r := range repos {
		rows[i] = workRepoRow(r)
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		return "", fmt.Errorf("encoding the work item's projects: %w", err)
	}
	return string(raw), nil
}

// parseExtraRepos reads the stored form of a work item's extra projects.
func parseExtraRepos(raw string) ([]WorkRepo, error) {
	if raw == "" {
		return nil, nil
	}
	var rows []workRepoRow
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, fmt.Errorf("reading the work item's projects: %w", err)
	}
	repos := make([]WorkRepo, len(rows))
	for i, r := range rows {
		repos[i] = WorkRepo(r)
	}
	return repos, nil
}

// Plan states.
const (
	PlanCurrent    = "current"
	PlanProposed   = "proposed"
	PlanSuperseded = "superseded"
	PlanRejected   = "rejected"
)

// WorkPlan is one version of a work item's plan.
type WorkPlan struct {
	WorkID      string    `json:"work_id"`
	Version     int       `json:"version"`
	Body        string    `json:"body"`
	ChangeNote  string    `json:"change_note,omitempty"`
	ChangeClass string    `json:"change_class,omitempty"`
	State       string    `json:"state"`
	CreatedAt   time.Time `json:"created_at"`
}

// WorkEntry is one row of a work item's ledger.
type WorkEntry struct {
	ID       int64     `json:"id"`
	WorkID   string    `json:"work_id"`
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	FromRole string    `json:"from_role,omitempty"`
	ToRole   string    `json:"to_role,omitempty"`
	Title    string    `json:"title,omitempty"`
	Class    string    `json:"class,omitempty"`
	Body     string    `json:"body,omitempty"`
	// Data is the entry's structured payload, which depends on its kind.
	Data    map[string]any `json:"data,omitempty"`
	ReplyTo int64          `json:"reply_to,omitempty"`
	// DeliveredAt is when the entry reached the session it is addressed to; ResolvedAt when an
	// open owner item was answered or withdrawn.
	DeliveredAt *time.Time `json:"delivered_at,omitempty"`
	ResolvedAt  *time.Time `json:"resolved_at,omitempty"`
	// IdemKey makes appending idempotent: the same key twice is one row.
	IdemKey string `json:"-"`
}

// ErrNoWork is returned for a work id that does not exist.
var ErrNoWork = errors.New("no such work item")

const workCols = `id, title, repo, base, objective, shape, autonomy, policy_json, phase, paused, manager_session,
	worker_session, plan_version, approved_version, created_at, updated_at, closed, cost_cap_micros, loop_state,
	integration_branch, integration_worktree, integration_reviewer, rubrics_json, rubrics_hash,
	type, type_source, type_reason, client_key, review_rounds, consult_limit, extra_repos`

func scanWork(sc rowScanner) (Work, error) {
	var w Work
	var paused, closed int
	var created, updated int64
	var extras string
	if err := sc.Scan(&w.ID, &w.Title, &w.Repo, &w.Base, &w.Objective, &w.Shape, &w.Autonomy, &w.PolicyJSON, &w.Phase,
		&paused, &w.ManagerSession, &w.WorkerSession, &w.PlanVersion, &w.ApprovedVersion, &created, &updated, &closed, &w.CostCapMicros, &w.LoopState,
		&w.IntegrationBranch, &w.IntegrationWorktree, &w.IntegrationReviewer, &w.RubricsJSON, &w.RubricsHash,
		&w.Type, &w.TypeSource, &w.TypeReason, &w.ClientKey, &w.ReviewRounds, &w.ConsultLimit, &extras); err != nil {
		return Work{}, err
	}
	extraRepos, err := parseExtraRepos(extras)
	if err != nil {
		return Work{}, fmt.Errorf("work item %s: %w", w.ID, err)
	}
	w.ExtraRepos = extraRepos
	w.Paused, w.Closed = paused != 0, closed != 0
	w.TypeLabel = WorkTypeLabel(w.Type)
	w.CreatedAt, w.UpdatedAt = time.UnixMilli(created), time.UnixMilli(updated)
	return w, nil
}

// SaveWork inserts or replaces a work row.
func (s *Store) SaveWork(w Work) error {
	if w.UpdatedAt.IsZero() {
		w.UpdatedAt = time.Now()
	}
	if w.CreatedAt.IsZero() {
		w.CreatedAt = w.UpdatedAt
	}
	extras, err := extraReposJSON(w.ExtraRepos)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(`INSERT INTO work(`+workCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
		 integration_branch=excluded.integration_branch, integration_worktree=excluded.integration_worktree, integration_reviewer=excluded.integration_reviewer,
		 type=excluded.type, type_source=excluded.type_source, type_reason=excluded.type_reason,
		 title=excluded.title, repo=excluded.repo, base=excluded.base, objective=excluded.objective, shape=excluded.shape,
		 autonomy=excluded.autonomy, policy_json=excluded.policy_json, phase=excluded.phase, paused=excluded.paused,
		 manager_session=excluded.manager_session, worker_session=excluded.worker_session,
		 plan_version=excluded.plan_version, approved_version=excluded.approved_version,
		 updated_at=excluded.updated_at, closed=excluded.closed, cost_cap_micros=excluded.cost_cap_micros, loop_state=excluded.loop_state,
		 extra_repos=excluded.extra_repos`,
		w.ID, w.Title, w.Repo, w.Base, w.Objective, w.Shape, w.Autonomy, w.PolicyJSON, w.Phase, b2i(w.Paused),
		w.ManagerSession, w.WorkerSession, w.PlanVersion, w.ApprovedVersion, w.CreatedAt.UnixMilli(), w.UpdatedAt.UnixMilli(), b2i(w.Closed), w.CostCapMicros, w.LoopState,
		w.IntegrationBranch, w.IntegrationWorktree, w.IntegrationReviewer, w.RubricsJSON, w.RubricsHash,
		w.Type, w.TypeSource, w.TypeReason, w.ClientKey, w.ReviewRounds, w.ConsultLimit, extras)
	return err
}

// WorkByClientKey finds the work item created with an idempotency key; ErrNoWork when there is none.
func (s *Store) WorkByClientKey(key string) (Work, error) {
	if key == "" {
		return Work{}, ErrNoWork
	}
	w, err := scanWork(s.DB.QueryRow(`SELECT `+workCols+` FROM work WHERE client_key = ?`, key))
	if errors.Is(err, sql.ErrNoRows) {
		return Work{}, ErrNoWork
	}
	return w, err
}

// GetWork loads one work item; ErrNoWork when there is none.
func (s *Store) GetWork(id string) (Work, error) {
	w, err := scanWork(s.DB.QueryRow(`SELECT `+workCols+` FROM work WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Work{}, ErrNoWork
	}
	return w, err
}

// ListWork returns open work items (or, with closed, every item), newest first.
func (s *Store) ListWork(includeClosed bool) ([]Work, error) {
	q := `SELECT ` + workCols + ` FROM work`
	if !includeClosed {
		q += ` WHERE closed = 0`
	}
	rows, err := s.DB.Query(q + ` ORDER BY created_at DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Work{}
	for rows.Next() {
		w, err := scanWork(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// UpdateWork reads a work item, lets fn change it and writes it back in one transaction.
// An error from fn leaves the row alone.
func (s *Store) UpdateWork(id string, fn func(*Work) error) (Work, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return Work{}, err
	}
	defer tx.Rollback()
	w, err := txWork(tx, id)
	if err != nil {
		return Work{}, err
	}
	if err := fn(&w); err != nil {
		return Work{}, err
	}
	w.UpdatedAt = time.Now()
	if err := txSaveWork(tx, w); err != nil {
		return Work{}, err
	}
	return w, tx.Commit()
}

func txWork(tx *sql.Tx, id string) (Work, error) {
	w, err := scanWork(tx.QueryRow(`SELECT `+workCols+` FROM work WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Work{}, ErrNoWork
	}
	return w, err
}

func txSaveWork(tx *sql.Tx, w Work) error {
	extras, err := extraReposJSON(w.ExtraRepos)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE work SET title=?, repo=?, base=?, objective=?, shape=?, autonomy=?, policy_json=?, phase=?, paused=?,
		manager_session=?, worker_session=?, plan_version=?, approved_version=?, updated_at=?, closed=?, cost_cap_micros=?, loop_state=?,
		integration_branch=?, integration_worktree=?, integration_reviewer=?, type=?, type_source=?, type_reason=?, extra_repos=? WHERE id = ?`,
		w.Title, w.Repo, w.Base, w.Objective, w.Shape, w.Autonomy, w.PolicyJSON, w.Phase, b2i(w.Paused),
		w.ManagerSession, w.WorkerSession, w.PlanVersion, w.ApprovedVersion, w.UpdatedAt.UnixMilli(), b2i(w.Closed), w.CostCapMicros, w.LoopState,
		w.IntegrationBranch, w.IntegrationWorktree, w.IntegrationReviewer, w.Type, w.TypeSource, w.TypeReason, extras, w.ID)
	return err
}

// DeleteWork removes a work item with its plans, ledger and links.
func (s *Store) DeleteWork(id string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{`DELETE FROM work_entries WHERE work_id = ?`, `DELETE FROM work_tool_calls WHERE work_id = ?`, `DELETE FROM work_pieces WHERE work_id = ?`, `DELETE FROM work_graphs WHERE work_id = ?`, `DELETE FROM work_plans WHERE work_id = ?`, `DELETE FROM work WHERE id = ?`, deleteLinksOf} {
		if _, err := tx.Exec(q, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// --- plans ---

const planCols = `work_id, version, body, change_note, change_class, state, created_at`

func scanPlan(sc rowScanner) (WorkPlan, error) {
	var p WorkPlan
	var at int64
	if err := sc.Scan(&p.WorkID, &p.Version, &p.Body, &p.ChangeNote, &p.ChangeClass, &p.State, &at); err != nil {
		return WorkPlan{}, err
	}
	p.CreatedAt = time.UnixMilli(at)
	return p, nil
}

// SavePlan writes the next version of a work item's plan, in one transaction, and returns it.
// state is PlanCurrent or PlanProposed. A new current version supersedes the previous current one;
// either kind supersedes a proposed version that was still waiting (at most one is proposed).
// Versions only go up: the number is the work item's plan_version plus one.
func (s *Store) SavePlan(workID, body, note, class, state string) (WorkPlan, error) {
	if state != PlanCurrent && state != PlanProposed {
		return WorkPlan{}, fmt.Errorf("a new plan version is current or proposed, not %q", state)
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return WorkPlan{}, err
	}
	defer tx.Rollback()
	w, err := txWork(tx, workID)
	if err != nil {
		return WorkPlan{}, err
	}
	if _, err := tx.Exec(`UPDATE work_plans SET state = ? WHERE work_id = ? AND state = ?`, PlanSuperseded, workID, PlanProposed); err != nil {
		return WorkPlan{}, err
	}
	if state == PlanCurrent {
		if _, err := tx.Exec(`UPDATE work_plans SET state = ? WHERE work_id = ? AND state = ?`, PlanSuperseded, workID, PlanCurrent); err != nil {
			return WorkPlan{}, err
		}
	}
	p := WorkPlan{WorkID: workID, Version: w.PlanVersion + 1, Body: body, ChangeNote: note, ChangeClass: class, State: state, CreatedAt: time.Now()}
	if _, err := tx.Exec(`INSERT INTO work_plans(`+planCols+`) VALUES(?,?,?,?,?,?,?)`,
		p.WorkID, p.Version, p.Body, p.ChangeNote, p.ChangeClass, p.State, p.CreatedAt.UnixMilli()); err != nil {
		return WorkPlan{}, err
	}
	w.PlanVersion = p.Version
	w.UpdatedAt = time.Now()
	if err := txSaveWork(tx, w); err != nil {
		return WorkPlan{}, err
	}
	return p, tx.Commit()
}

// ResolveProposed settles the proposed plan version: approve makes it current (the previous current
// version becomes superseded), otherwise it is rejected. It reports false, changing nothing, when
// that version is not proposed (already settled, or superseded by a newer one).
func (s *Store) ResolveProposed(workID string, version int, approve bool) (WorkPlan, bool, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return WorkPlan{}, false, err
	}
	defer tx.Rollback()
	p, err := scanPlan(tx.QueryRow(`SELECT `+planCols+` FROM work_plans WHERE work_id = ? AND version = ?`, workID, version))
	if errors.Is(err, sql.ErrNoRows) {
		return WorkPlan{}, false, fmt.Errorf("work %s has no plan version %d", workID, version)
	}
	if err != nil {
		return WorkPlan{}, false, err
	}
	if p.State != PlanProposed {
		return p, false, nil
	}
	next := PlanRejected
	if approve {
		next = PlanCurrent
		if _, err := tx.Exec(`UPDATE work_plans SET state = ? WHERE work_id = ? AND state = ?`, PlanSuperseded, workID, PlanCurrent); err != nil {
			return WorkPlan{}, false, err
		}
	}
	if _, err := tx.Exec(`UPDATE work_plans SET state = ? WHERE work_id = ? AND version = ?`, next, workID, version); err != nil {
		return WorkPlan{}, false, err
	}
	p.State = next
	return p, true, tx.Commit()
}

// GetPlan loads one plan version.
func (s *Store) GetPlan(workID string, version int) (WorkPlan, error) {
	p, err := scanPlan(s.DB.QueryRow(`SELECT `+planCols+` FROM work_plans WHERE work_id = ? AND version = ?`, workID, version))
	if errors.Is(err, sql.ErrNoRows) {
		return WorkPlan{}, fmt.Errorf("work %s has no plan version %d", workID, version)
	}
	return p, err
}

// PlanInState is the newest plan version of a work item in the given state, if any.
func (s *Store) PlanInState(workID, state string) (WorkPlan, bool, error) {
	p, err := scanPlan(s.DB.QueryRow(`SELECT `+planCols+` FROM work_plans WHERE work_id = ? AND state = ? ORDER BY version DESC LIMIT 1`, workID, state))
	if errors.Is(err, sql.ErrNoRows) {
		return WorkPlan{}, false, nil
	}
	return p, err == nil, err
}

// ListPlans returns every plan version, oldest first.
func (s *Store) ListPlans(workID string) ([]WorkPlan, error) {
	rows, err := s.DB.Query(`SELECT `+planCols+` FROM work_plans WHERE work_id = ? ORDER BY version`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkPlan{}
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// --- ledger ---

const entryCols = `id, work_id, at, kind, from_role, to_role, title, class, body, data, reply_to, delivered_at, resolved_at, idem_key`

func scanEntry(sc rowScanner) (WorkEntry, error) {
	var e WorkEntry
	var at int64
	var data string
	var delivered, resolved sql.NullInt64
	var idem sql.NullString
	if err := sc.Scan(&e.ID, &e.WorkID, &at, &e.Kind, &e.FromRole, &e.ToRole, &e.Title, &e.Class, &e.Body, &data,
		&e.ReplyTo, &delivered, &resolved, &idem); err != nil {
		return WorkEntry{}, err
	}
	e.At = time.UnixMilli(at)
	if delivered.Valid {
		t := time.UnixMilli(delivered.Int64)
		e.DeliveredAt = &t
	}
	if resolved.Valid {
		t := time.UnixMilli(resolved.Int64)
		e.ResolvedAt = &t
	}
	e.IdemKey = idem.String
	if data != "" {
		_ = json.Unmarshal([]byte(data), &e.Data)
	}
	return e, nil
}

// AppendEntry adds a ledger entry. With an IdemKey it is idempotent: when an entry with that key
// exists, nothing is written and the existing entry comes back with created false.
func (s *Store) AppendEntry(e WorkEntry) (WorkEntry, bool, error) {
	if e.At.IsZero() {
		e.At = time.Now()
	}
	data := ""
	if len(e.Data) > 0 {
		raw, err := json.Marshal(e.Data)
		if err != nil {
			return WorkEntry{}, false, err
		}
		data = string(raw)
	}
	var idem any
	if e.IdemKey != "" {
		idem = e.IdemKey
	}
	res, err := s.DB.Exec(`INSERT INTO work_entries(work_id, at, kind, from_role, to_role, title, class, body, data, reply_to, idem_key)
		VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(idem_key) DO NOTHING`,
		e.WorkID, e.At.UnixMilli(), e.Kind, e.FromRole, e.ToRole, e.Title, e.Class, e.Body, data, e.ReplyTo, idem)
	if err != nil {
		return WorkEntry{}, false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		old, err := scanEntry(s.DB.QueryRow(`SELECT `+entryCols+` FROM work_entries WHERE idem_key = ?`, e.IdemKey))
		return old, false, err
	}
	e.ID, _ = res.LastInsertId()
	return e, true, nil
}

// EntryByIdem finds the entry appended under an idempotency key.
func (s *Store) EntryByIdem(key string) (WorkEntry, bool, error) {
	e, err := scanEntry(s.DB.QueryRow(`SELECT `+entryCols+` FROM work_entries WHERE idem_key = ?`, key))
	if errors.Is(err, sql.ErrNoRows) {
		return WorkEntry{}, false, nil
	}
	return e, err == nil, err
}

// GetEntry loads one ledger entry.
func (s *Store) GetEntry(id int64) (WorkEntry, error) {
	e, err := scanEntry(s.DB.QueryRow(`SELECT `+entryCols+` FROM work_entries WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return WorkEntry{}, fmt.Errorf("no ledger entry %d", id)
	}
	return e, err
}

// ListEntries returns a work item's ledger oldest first: entries with an id above after, at most
// limit of them (0 means all).
func (s *Store) ListEntries(workID string, after int64, limit int) ([]WorkEntry, error) {
	q := `SELECT ` + entryCols + ` FROM work_entries WHERE work_id = ? AND id > ? ORDER BY id`
	args := []any{workID, after}
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	return s.queryEntries(q, args...)
}

// LastEntries returns the newest n entries of a work item, oldest first.
func (s *Store) LastEntries(workID string, n int) ([]WorkEntry, error) {
	list, err := s.queryEntries(`SELECT `+entryCols+` FROM work_entries WHERE work_id = ? ORDER BY id DESC LIMIT ?`, workID, n)
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
	return list, err
}

// PendingDelivery returns the entries addressed to a role that have not been delivered, oldest first.
func (s *Store) PendingDelivery(workID, toRole string) ([]WorkEntry, error) {
	return s.queryEntries(pendingDeliveryQuery, workID, toRole)
}

// pendingDeliveryQuery reads a role's undelivered entries through the work_entries_undelivered index.
const pendingDeliveryQuery = `SELECT ` + entryCols + ` FROM work_entries WHERE work_id = ? AND to_role = ? AND delivered_at IS NULL ORDER BY id`

// OwnerItems are the open entries that need the owner: unresolved questions and approval requests.
func (s *Store) OwnerItems(workID string) ([]WorkEntry, error) {
	return s.queryEntries(`SELECT `+entryCols+` FROM work_entries WHERE work_id = ? AND kind IN ('owner_question','approval_request')
		AND resolved_at IS NULL ORDER BY id`, workID)
}

func (s *Store) queryEntries(q string, args ...any) ([]WorkEntry, error) {
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkEntry{}
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ClaimDelivery marks an entry delivered with a single conditional UPDATE. Of any number of
// concurrent attempts exactly one gets true; the others see it already claimed.
func (s *Store) ClaimDelivery(id int64, at time.Time) (bool, error) {
	res, err := s.DB.Exec(`UPDATE work_entries SET delivered_at = ? WHERE id = ? AND delivered_at IS NULL`, at.UnixMilli(), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// ResolveEntry marks an open owner item answered or withdrawn. It reports false when it already was.
func (s *Store) ResolveEntry(id int64, at time.Time) (bool, error) {
	res, err := s.DB.Exec(`UPDATE work_entries SET resolved_at = ? WHERE id = ? AND resolved_at IS NULL`, at.UnixMilli(), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// WorkOfManager finds the work item a manager session belongs to.
func (s *Store) WorkOfSession(session string) (Work, error) {
	w, err := scanWork(s.DB.QueryRow(`SELECT `+workCols+` FROM work WHERE manager_session = ? OR worker_session = ?`, session, session))
	if errors.Is(err, sql.ErrNoRows) {
		return Work{}, ErrNoWork
	}
	return w, err
}

// Excerpt shortens text to at most n runes for one-line displays.
func Excerpt(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > n {
		return string(r[:n]) + "…"
	}
	return text
}
