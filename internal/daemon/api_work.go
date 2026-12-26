package daemon

import (
	"context"
	crand "crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/grokaccess"
	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/naming"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/usage"
	"github.com/nickreck/guild/internal/work"
)

// WorkCreateRequest is POST /v1/work.
type WorkCreateRequest struct {
	Title string `json:"title,omitempty"`
	Repo  string `json:"repo"`
	// Base is the start point of the manager's read-only scratch checkout (a branch or ref);
	// Branch is accepted as an alias, for a branch or pull request head to look at.
	Base   string `json:"base,omitempty"`
	Branch string `json:"branch,omitempty"`
	// ExtraRepos are more projects the commission changes besides Repo, each with its base (empty
	// for that project's default branch). Each must be a known project, named once, and not Repo.
	ExtraRepos []sessions.RepoRef `json:"extra_repos,omitempty"`
	Objective  string             `json:"objective"`
	// Autonomy is 1 to 9; 0 uses the work_autonomy setting.
	Autonomy int `json:"autonomy,omitempty"`
	// Dials fine-tune the autonomy preset: each 1 to 5, and a dial that is 0 or left out takes the
	// preset's value. Left out entirely, the preset applies as it is. Code review and test level are
	// always at the strictest: values given for them are ignored.
	Dials *work.Dials `json:"dials,omitempty"`
	// PlannerModel and PlannerEffort choose the planner of this request (a Claude chat model);
	// empty uses work_planner_model / work_planner_effort. ManagerModel and ManagerEffort are the
	// older names of the same fields and still work; the planner fields win when both are given.
	PlannerModel  string `json:"planner_model,omitempty"`
	PlannerEffort string `json:"planner_effort,omitempty"`
	ManagerModel  string `json:"manager_model,omitempty"`
	ManagerEffort string `json:"manager_effort,omitempty"`
	// Attachments are saved and their paths go to the manager in its first message.
	Attachments   []sessions.CreateAttachment `json:"attachments,omitempty"`
	ConfirmBudget bool                        `json:"confirm_budget,omitempty"`
	// CostCapUSD is this item's own cost cap in dollars; 0 uses the work_cost_cap_usd setting.
	CostCapUSD float64 `json:"cost_cap_usd,omitempty"`
	// ClientKey makes the request safe to repeat: a request with a key that already created a work
	// item gets that item back instead of a second one. The Idempotency-Key header does the same.
	ClientKey string `json:"client_key,omitempty"`
	// ReviewRounds is how many times the planner may send one of this item's pieces back after a
	// review before it moves to a stronger builder: 1 to 10, 0 uses the default of 3.
	ReviewRounds int `json:"review_rounds,omitempty"`
	// ConsultLimit is how many consults one piece's builder may send before the piece moves to a
	// stronger builder: 1 to 100, 0 uses work_consult_limit.
	ConsultLimit int `json:"consult_limit,omitempty"`
}

// WorkSummary is one item of GET /v1/work.
type WorkSummary struct {
	store.Work
	// NeedsYou counts the open items that wait on the owner.
	NeedsYou int `json:"needs_you"`
	// ChatUnread counts the planner's chat items (replies, questions, updates) the owner has not read.
	ChatUnread int `json:"chat_unread"`
	// ManagerStatus is the manager session's status (working, waiting, stopped...).
	ManagerStatus string `json:"manager_status,omitempty"`
	// PiecesTotal and PiecesDone (merged or skipped) count the pieces of the executed graph;
	// PieceCounts has them by status. CostMicros and CostUSD are what all the item's sessions cost.
	PiecesTotal int              `json:"pieces_total"`
	PiecesDone  int              `json:"pieces_done"`
	PieceCounts work.PieceCounts `json:"piece_counts"`
	CostMicros  int64            `json:"cost_micros"`
	CostUSD     float64          `json:"cost_usd"`
	// PlannerModel and PlannerEffort are what the planner runs on; PlanGrade is the graph's plan
	// grade (0 without a graph); Deliverables are the pull requests.
	PlannerModel  string             `json:"planner_model,omitempty"`
	PlannerEffort string             `json:"planner_effort,omitempty"`
	PlanGrade     int                `json:"plan_grade,omitempty"`
	Deliverables  []work.Deliverable `json:"deliverables"`
}

// WorkList is GET /v1/work.
type WorkList struct {
	Work []WorkSummary `json:"work"`
}

// WorkCost sums the cost of every session of a work item (manager, worker and interim
// implementation sessions) at list price. CostMicros is absent when nothing was priced.
type WorkCost struct {
	CostMicros *int64 `json:"cost_micros,omitempty"`
	Cost       string `json:"cost"`
	LowerBound bool   `json:"lower_bound,omitempty"`
	// CapMicros and Cap are the cost cap in force (the item's own, else the work_cost_cap_usd
	// setting); absent when there is none. Percent is the cost as a share of the cap.
	CapMicros int64  `json:"cap_micros,omitempty"`
	Cap       string `json:"cap,omitempty"`
	Percent   int    `json:"percent,omitempty"`
}

// WorkDetail is GET /v1/work/{id}, and what every owner action answers with.
type WorkDetail struct {
	Work store.Work `json:"work"`
	// Policy is the resolved autonomy policy in force; Groups is its three-group summary.
	Policy       work.Policy     `json:"policy"`
	Groups       work.WorkGroups `json:"groups"`
	Plan         *store.WorkPlan `json:"plan,omitempty"`
	ProposedPlan *store.WorkPlan `json:"proposed_plan,omitempty"`
	// OpenItems are the unresolved owner_question and approval_request entries ("needs you").
	OpenItems []store.WorkEntry `json:"open_items"`
	NeedsYou  int               `json:"needs_you"`
	// ChatUnread counts the planner's chat items the owner has not read (see GET /v1/work/{id}/chat).
	ChatUnread int `json:"chat_unread"`
	// OpenConsults are the worker's consults the manager has not answered yet. They do not need the
	// owner (unless the manager passed one up, which is then an open item too).
	OpenConsults []store.WorkEntry `json:"open_consults"`
	// Sessions are the work item's sessions: the manager, and any session started from its plan.
	Sessions []sessions.Row `json:"sessions"`
	Cost     WorkCost       `json:"cost"`
	// Health is what the orchestrator knows of how the item is going, for debugging.
	Health work.Health `json:"health"`
	// PlannerModel and PlannerEffort are what the planner (manager session) runs on; empty is the
	// tool's default.
	PlannerModel  string `json:"planner_model,omitempty"`
	PlannerEffort string `json:"planner_effort,omitempty"`
	// Graph is the newest plan graph with each piece's grade, tier, assignment and estimate; absent
	// until the planner submits one. PlanGrade is its plan grade (1 to 5; absent without a graph).
	Graph *work.GraphView `json:"graph,omitempty"`
	// PlanningEstimate is what planning was expected to cost and take, made when the commission
	// started from the cheap model's guess of its size; absent on a commission without one.
	PlanningEstimate *work.PlanningEstimate `json:"planning_estimate,omitempty"`
	PlanGrade        int                    `json:"plan_grade,omitempty"`
	// PieceCounts is how many pieces are in each status (all zero without a graph). Integration is
	// the branch the merged pieces accumulate on; absent until the work starts building.
	PieceCounts work.PieceCounts  `json:"piece_counts"`
	Integration *work.Integration `json:"integration,omitempty"`
	// Deliverables are the pull requests of the request: the integration pull request of each
	// project, the pull requests of builder or single-worker sessions.
	Deliverables []work.Deliverable `json:"deliverables"`
	// Repos are the projects the request changes, the primary one first, each with its integration
	// branch and pull request.
	Repos []work.ProjectPR `json:"repos"`
	// Rubrics says which rubrics the request uses: the ones recorded when it was created.
	Rubrics WorkRubrics `json:"rubrics"`
	// Overlaps are where other open commissions and running errands in the same repo meet this
	// request, as the newest overlap scan found (declared scopes and changed files); empty when
	// there are none or no scan has run yet.
	Overlaps []work.Overlap `json:"overlaps"`
}

// WorkRubrics is which rubrics a work item uses. A request keeps the rubrics (grading, review,
// question and sensitive paths) that were in force when it was created; editing Settings changes
// only requests created afterwards.
type WorkRubrics struct {
	// Hash identifies the rubrics the request uses (12 hex digits); the graph records the same hash.
	Hash string `json:"hash"`
	// CurrentHash is the hash of the rubrics in the settings now.
	CurrentHash string `json:"current_hash"`
	// Differs is true when the settings have changed since the request was created.
	Differs bool `json:"differs"`
	// Shipped is true when the request uses the shipped rubrics (all of them, no customization).
	Shipped bool `json:"shipped"`
}

// WorkEntries is GET /v1/work/{id}/entries. Last is the id of the newest entry returned (or the
// after you passed when there were none): pass it as after next time.
type WorkEntries struct {
	Entries []store.WorkEntry `json:"entries"`
	Last    int64             `json:"last"`
}

// WorkPlans is GET /v1/work/{id}/plans: every version, oldest first.
type WorkPlans struct {
	Plans []store.WorkPlan `json:"plans"`
}

// WorkPolicyReply is GET /v1/work/policy: the slider's nine positions, so the app does not
// duplicate the matrix.
type WorkPolicyReply struct {
	Default int `json:"default"`
	// Classes lists the decision classes in display order.
	Classes []string `json:"classes"`
	// Dispositions lists what a class can be: decide, inform, ask.
	Dispositions []string          `json:"dispositions"`
	Presets      []work.PresetInfo `json:"presets"`
	// Dials are the job settings the owner can fine-tune, in display order, with the label and
	// description of every level. Code review and test level are left out: they are always at the
	// strictest.
	Dials []work.DialInfo `json:"dials"`
}

// WorkAutonomyRequest is POST /v1/work/{id}/autonomy. Level alone resets the job to that preset;
// with dials the preset is fine-tuned (each 1 to 5, 0 takes the preset's value), and level 0 then
// keeps the job's level. Code review and test level stay at the strictest whatever is sent.
type WorkAutonomyRequest struct {
	Level int         `json:"level"`
	Dials *work.Dials `json:"dials,omitempty"`
}

// WorkAnswerRequest is POST /v1/work/{id}/answer: answer one open question with answers (keyed by
// question text), free text, or you_decide to hand that decision to the manager.
type WorkAnswerRequest struct {
	Entry     int64             `json:"entry"`
	Answers   map[string]string `json:"answers,omitempty"`
	Text      string            `json:"text,omitempty"`
	YouDecide bool              `json:"you_decide,omitempty"`
}

// WorkMessageRequest is POST /v1/work/{id}/message.
type WorkMessageRequest struct {
	Text string `json:"text"`
}

// WorkApproveRequest is POST /v1/work/{id}/approve and /reject; Reason is for reject.
type WorkApproveRequest struct {
	Version int    `json:"version"`
	Reason  string `json:"reason,omitempty"`
	// RaiseTo, for approving a cost cap request, is the new cap in dollars; absent raises it by half.
	RaiseTo float64 `json:"raise_to,omitempty"`
}

// WorkCapRequest is POST /v1/work/{id}/cap: this item's own cost cap in dollars; 0 removes it, so
// the work_cost_cap_usd setting applies again.
type WorkCapRequest struct {
	USD float64 `json:"usd"`
}

// WorkHandoffRequest is POST /v1/work/{id}/handoff-session.
type WorkHandoffRequest struct {
	Model         string `json:"model,omitempty"`
	Effort        string `json:"effort,omitempty"`
	ConfirmBudget bool   `json:"confirm_budget,omitempty"`
}

// WorkCallRequest is POST /v1/work/call, what `guild work-mcp` forwards for a session.
type WorkCallRequest struct {
	Session   string         `json:"session"`
	Token     string         `json:"token"`
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments,omitempty"`
	IdemKey   string         `json:"idem_key,omitempty"`
}

// WorkCallReply is the result of a work tool call.
type WorkCallReply struct {
	Result any `json:"result"`
}

func (s *Server) getWorkOr404(w http.ResponseWriter, r *http.Request) (store.Work, bool) {
	wk, err := s.store.GetWork(r.PathValue("id"))
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, store.ErrNoWork) {
			code = http.StatusNotFound
		}
		writeErr(w, code, err.Error())
		return wk, false
	}
	return wk, true
}

// workErr answers a failed owner action: 409 for a closed item, 404 for a missing one, else 400.
func workErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNoWork):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, work.ErrClosed), errors.Is(err, work.ErrConflict):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeErr(w, http.StatusBadRequest, err.Error())
	}
}

func (s *Server) listWork(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListWork(r.URL.Query().Get("all") == "1")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	limit := 200
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			writeErr(w, http.StatusBadRequest, "limit must be 1 to 1000")
			return
		}
		limit = n
	}
	if len(items) > limit { // newest first
		items = items[:limit]
	}
	rowsOf := make([][]sessions.Row, len(items))
	var ids []string
	for i, it := range items {
		rowsOf[i] = s.workSessions(it.ID)
		ids = append(ids, rowIDs(rowsOf[i])...)
	}
	spent, err := s.usageOf(ids)
	if err != nil {
		slog.Warn("the commissions' costs are unavailable: their usage cannot be read", "err", err)
	}
	prs := s.prsOf(ids)
	svc := s.workSvc()
	out := make([]WorkSummary, 0, len(items))
	for i, it := range items {
		open, _ := s.store.OwnerItems(it.ID)
		sum := WorkSummary{Work: it, NeedsYou: len(open), ChatUnread: svc.ChatUnread(it.ID)}
		rows := rowsOf[i]
		if mgr, err := s.sessionOf(rows, it.ManagerSession); err == nil {
			sum.ManagerStatus, sum.PlannerModel, sum.PlannerEffort = mgr.Status, mgr.Model, mgr.Effort
		}
		if c := workCostFrom(spent, rows); c.CostMicros != nil {
			sum.CostMicros, sum.CostUSD = *c.CostMicros, float64(*c.CostMicros)/1e6
		}
		graphs := svc.ReadGraphs(it)
		if pr, err := graphs.PieceRows(); err == nil {
			sum.PieceCounts, sum.PiecesDone, sum.PiecesTotal = piecesProgress(pr)
		}
		sum.PlanGrade = graphs.PlanGrade()
		sum.Deliverables = s.workDeliverables(it, rows, prs)
		out = append(out, sum)
	}
	writeJSON(w, http.StatusOK, WorkList{Work: out})
}

// sessionOf returns session id as the session manager sees it: from rows when it is there, else
// from the manager. An empty id is an error.
func (s *Server) sessionOf(rows []sessions.Row, id string) (store.Session, error) {
	if id == "" {
		return store.Session{}, errors.New("no session")
	}
	if i := slices.IndexFunc(rows, func(row sessions.Row) bool { return row.ID == id }); i >= 0 {
		return rows[i].Session, nil
	}
	row, err := s.sess.Get(id)
	return row.Session, err
}

func (s *Server) workPolicy(w http.ResponseWriter, r *http.Request) {
	classes := make([]string, len(work.Classes))
	for i, c := range work.Classes {
		classes[i] = string(c)
	}
	writeJSON(w, http.StatusOK, WorkPolicyReply{Default: work.DefaultLevel, Classes: classes,
		Dispositions: []string{string(work.Decide), string(work.Inform), string(work.Ask)}, Presets: work.Presets(), Dials: work.DialInfos()})
}

// workSessions are a work item's sessions, the open ones first.
func (s *Server) workSessions(workID string) []sessions.Row {
	out := []sessions.Row{}
	recs, err := s.store.SessionsOfWork(workID)
	if err != nil {
		slog.Warn("a work item's sessions are left out: they cannot be read", "work", workID, "err", err)
		return out
	}
	for _, rec := range recs {
		out = append(out, s.sess.RowOf(rec))
	}
	return out
}

func (s *Server) workCost(rows []sessions.Row) WorkCost {
	spent, err := s.usageOf(rowIDs(rows))
	if err != nil {
		return WorkCost{Cost: "unavailable"}
	}
	return workCostFrom(spent, rows)
}

// rowIDs are the ids of the sessions.
func rowIDs(rows []sessions.Row) []string {
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	return ids
}

// usageBySession is the usage events grouped by session, so a session's cost reads only its own.
type usageBySession map[string][]store.Usage

// usageOf reads the usage of the sessions only, grouped by session.
func (s *Server) usageOf(ids []string) (usageBySession, error) {
	events, err := s.store.UsageOfSessions(ids)
	if err != nil {
		return usageBySession{}, fmt.Errorf("reading usage: %w", err)
	}
	return groupUsage(events), nil
}

// groupUsage groups the events by session, each session's in the order they came.
func groupUsage(events []store.Usage) usageBySession {
	out := usageBySession{}
	for _, e := range events {
		out[e.SessionID] = append(out[e.SessionID], e)
	}
	return out
}

// of is what the session cost, from its own events.
func (u usageBySession) of(sessionID string) usage.SessionCost {
	return usage.Session(sessionID, u[sessionID])
}

// workCostFrom is workCost over usage events that are already loaded.
func workCostFrom(spent usageBySession, rows []sessions.Row) WorkCost {
	var total int64
	priced, lower := false, false
	for _, row := range rows {
		c := spent.of(row.ID)
		if c.CostMicros != nil {
			total += *c.CostMicros
			priced = true
		}
		lower = lower || c.LowerBound
	}
	if !priced {
		return WorkCost{Cost: "unavailable"}
	}
	return WorkCost{CostMicros: &total, Cost: fmt.Sprintf("$%.2f", float64(total)/1e6), LowerBound: lower}
}

// workDetail assembles what GET /v1/work/{id} returns.
func (s *Server) workDetail(wk store.Work) WorkDetail {
	pol := work.ParsePolicy(wk.PolicyJSON, wk.Autonomy)
	d := WorkDetail{Work: wk, Policy: pol, Groups: pol.Groups()}
	if p, ok, _ := s.store.PlanInState(wk.ID, store.PlanCurrent); ok {
		d.Plan = &p
	}
	if p, ok, _ := s.store.PlanInState(wk.ID, store.PlanProposed); ok {
		d.ProposedPlan = &p
	}
	d.OpenItems, _ = s.store.OwnerItems(wk.ID)
	d.NeedsYou = len(d.OpenItems)
	d.ChatUnread = s.workSvc().ChatUnread(wk.ID)
	cfg := configOf(s.store)
	ov := s.workOverviewAlone(wk, cfg)
	d.OpenConsults, d.Sessions, d.Cost, d.Health, d.PieceCounts = ov.OpenConsults, ov.Sessions, ov.Cost, ov.Health, ov.PieceCounts
	d.Deliverables, d.Overlaps = ov.Deliverables, ov.Overlaps
	if rec, err := s.sessionOf(ov.Sessions, wk.ManagerSession); err == nil {
		d.PlannerModel, d.PlannerEffort = rec.Model, rec.Effort
	}
	if ov.Graph != nil {
		d.Graph, d.PlanGrade = ov.Graph, ov.Graph.PlanGrade
	}
	d.PlanningEstimate = s.workSvc().PlanningEstimateOf(wk.ID)
	d.Repos = s.workSvc().ProjectPRs(wk, ov.Graph)
	if wk.IntegrationBranch != "" {
		in := &work.Integration{Branch: wk.IntegrationBranch, Worktree: wk.IntegrationWorktree}
		if repo, err := s.repoPathIn(cfg, wk.Repo); err == nil {
			in.Tip = gitx.BranchTip(repo, wk.IntegrationBranch)
		}
		d.Integration = in
	}
	d.Rubrics = WorkRubrics{Hash: work.RubricHashOf(wk), CurrentHash: s.workRubrics(cfg, wk.Repo).Hash()}
	d.Rubrics.Differs = d.Rubrics.Hash != d.Rubrics.CurrentHash
	d.Rubrics.Shipped = d.Rubrics.Hash == factory.DefaultRubrics().Hash()
	return d
}

// workOverview is what a commission's page shows of how it is going, read once for both
// GET /v1/work/{id} and the commission's cloud record.
type workOverview struct {
	// OpenConsults are the builders' questions the master has not answered.
	OpenConsults []store.WorkEntry
	// Sessions are every session of the commission, open or closed.
	Sessions []sessions.Row
	// Cost is what the sessions cost, with the cap in force.
	Cost   WorkCost
	Health work.Health
	// Graph is the newest plan graph with what each piece cost; nil before the first.
	Graph *work.GraphView
	// PieceCounts, PiecesDone and PiecesTotal count the pieces being built.
	PieceCounts             work.PieceCounts
	PiecesDone, PiecesTotal int
	Deliverables            []work.Deliverable
	Overlaps                []work.Overlap
}

// workPricing is what a commission's costs are summed over: its sessions and each piece's builder
// and reviewer sessions.
type workPricing struct {
	sessions []sessions.Row
	byPiece  map[string][]string
}

// workPricingOf reads the sessions a commission's costs are summed over.
func (s *Server) workPricingOf(wk store.Work) workPricing {
	return workPricing{sessions: s.workSessions(wk.ID), byPiece: s.pieceSessions(wk.ID)}
}

// ids are every session whose usage the commission's costs need.
func (p workPricing) ids() []string {
	return append(rowIDs(p.sessions), pieceSessionIDs(p.byPiece)...)
}

// workOverviewAlone reads one commission's overview with its own usage (none when it cannot be
// read, which leaves the cost unavailable).
func (s *Server) workOverviewAlone(wk store.Work, cfg config.Config) workOverview {
	p := s.workPricingOf(wk)
	spent, err := s.usageOf(p.ids())
	if err != nil {
		slog.Warn("a commission's cost is unavailable: its usage cannot be read", "work", wk.ID, "err", err)
	}
	return s.workOverview(wk, p, spent, cfg)
}

// workOverview reads a commission's overview, its costs summed over p from usage that is already
// loaded and capped by the settings cfg.
func (s *Server) workOverview(wk store.Work, p workPricing, spent usageBySession, cfg config.Config) workOverview {
	ov := workOverview{Sessions: p.sessions, Health: s.workHealth(wk), Overlaps: s.overlaps.get(wk.ID)}
	var err error
	if ov.OpenConsults, err = s.store.OpenConsults(wk.ID); err != nil {
		slog.Warn("a commission's open consults are left out: they cannot be read", "work", wk.ID, "err", err)
	}
	ov.Cost = cappedCost(cfg, wk, workCostFrom(spent, ov.Sessions))
	svc := s.workSvc()
	graphs := svc.ReadGraphs(wk)
	if g, err := svc.GraphOf(graphs); err == nil && g != nil {
		fillPieceCosts(g, pieceCostsFrom(p.byPiece, spent))
		ov.Graph = g
	}
	if rows, err := graphs.PieceRows(); err == nil {
		ov.PieceCounts, ov.PiecesDone, ov.PiecesTotal = piecesProgress(rows)
	}
	ov.Deliverables = s.workDeliverables(wk, ov.Sessions, s.prsOf(rowIDs(ov.Sessions)))
	return ov
}

// piecesProgress counts the pieces being built by status, and how many of them are done (merged
// or skipped).
func piecesProgress(rows []store.WorkPiece) (counts work.PieceCounts, done, total int) {
	counts = work.CountPieces(rows)
	return counts, counts.Merged + counts.Skipped, len(rows)
}

// cappedCost is the cost with the cap in force: the item's own, else the work_cost_cap_usd setting
// of cfg.
func cappedCost(cfg config.Config, wk store.Work, c WorkCost) WorkCost {
	limit := work.EffectiveCap(wk, work.MicrosOfUSD(cfg.WorkCostCapUSD))
	if limit <= 0 {
		return c
	}
	c.CapMicros, c.Cap = limit, work.USDText(limit)
	if c.CostMicros != nil {
		c.Percent = int(*c.CostMicros * 100 / limit)
	}
	return c
}

// workHealth is what the orchestrator counts of how the item is going, with the loop guard's rounds.
func (s *Server) workHealth(wk store.Work) work.Health {
	var h work.Health
	if o := s.orch.Load(); o != nil {
		h = o.Health(wk.ID)
	}
	h.Rounds = work.ParseLoopState(wk.LoopState).Rounds
	return h
}

// decorateGraph fills in what each piece's builders have cost.
func (s *Server) decorateGraph(workID string, g *work.GraphView) {
	fillPieceCosts(g, s.pieceCosts(workID))
}

// fillPieceCosts sets the cost of each piece of the graph from costs, by piece id.
func fillPieceCosts(g *work.GraphView, costs map[string]int64) {
	for i := range g.Pieces {
		c := costs[g.Pieces[i].ID]
		g.Pieces[i].CostMicros, g.Pieces[i].CostUSD = c, float64(c)/1e6
	}
}

// workDeliverables is the single source of a request's pull request links: the integration pull
// request of each project (the ledger's deliverable entries), then the pull requests that any
// session of the work item opened (builders, the single worker of a work item without a graph, a
// session started from the plan), from the recorded session pull requests. A pull request is listed
// once, by its repository and number: Mend runs work on the commission's pull request's branch, so
// their sessions record it too.
// prs holds the sessions' recorded pull requests by session (see prsOf).
func (s *Server) workDeliverables(wk store.Work, rows []sessions.Row, prs map[string][]store.SessionPR) []work.Deliverable {
	out := s.workSvc().Deliverables(wk.ID)
	seen := map[string]bool{}
	for _, d := range out {
		seen[deliverableKey(d.URL, d.Number)] = true
	}
	for _, row := range rows {
		if row.Role == sessions.RoleManager {
			continue
		}
		for _, pr := range prs[row.ID] {
			k := deliverableKey(pr.URL, pr.Number)
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, work.Deliverable{Kind: "pr", URL: pr.URL, Number: pr.Number, Title: pr.Title, State: pr.State})
		}
	}
	return out
}

// prsOf is the pull requests the sessions recorded, by session, without their comments; none when
// they cannot be read.
func (s *Server) prsOf(ids []string) map[string][]store.SessionPR {
	prs, err := s.store.PRsOfSessions(ids)
	if err != nil {
		slog.Warn("the sessions' pull requests are left out: they cannot be read", "err", err)
		return map[string][]store.SessionPR{}
	}
	return prs
}

// deliverableKey tells pull requests apart: by repository (read from the link) and number, else
// (no number recorded) by link.
func deliverableKey(url string, number int) string {
	if number > 0 {
		return store.PRRepo(url) + "#" + strconv.Itoa(number)
	}
	return url
}

func (s *Server) getWork(w http.ResponseWriter, r *http.Request) {
	if wk, ok := s.getWorkOr404(w, r); ok {
		writeJSON(w, http.StatusOK, s.workDetail(wk))
	}
}

// reply answers an owner action with the item as it is now.
func (s *Server) replyWork(w http.ResponseWriter, id string, err error) {
	if err != nil {
		workErr(w, err)
		return
	}
	wk, err := s.store.GetWork(id)
	if err != nil {
		workErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.workDetail(wk))
}

func (s *Server) createWork(w http.ResponseWriter, r *http.Request) {
	var req WorkCreateRequest
	if err := readJSONLimit(r, &req, maxChatSendBytes); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	key := strings.TrimSpace(firstNonEmptyStr(r.Header.Get("Idempotency-Key"), req.ClientKey))
	if len(key) > 200 {
		writeErr(w, http.StatusBadRequest, "the idempotency key is longer than 200 characters")
		return
	}
	if existing, err := s.store.WorkByClientKey(key); err == nil {
		writeJSON(w, http.StatusOK, s.workDetail(existing)) // a repeated request: the item it created
		return
	}
	if warning := s.budgetWarning(); warning != "" && !req.ConfirmBudget {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "budget warning: " + warning, "budget_warning": warning})
		return
	}
	wk, err := s.newWork(req, key)
	if err != nil {
		code := http.StatusInternalServerError
		if errors.As(err, new(*badWorkRequest)) {
			code = http.StatusBadRequest
		}
		writeErr(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.workDetail(wk))
}

// badWorkRequest is a work item newWork refuses to create as asked: the API answers it with 400.
type badWorkRequest struct{ msg string }

func (e *badWorkRequest) Error() string { return e.msg }

func badWork(format string, args ...any) error {
	return &badWorkRequest{msg: fmt.Sprintf(format, args...)}
}

// undoNewWork removes a work item newWork could not finish creating, with its attachments. A
// failure to remove it is logged, and the item then stays listed.
func (s *Server) undoNewWork(workID string) {
	if err := s.store.DeleteWork(workID); err != nil {
		slog.Warn("a commission that failed to start stays listed because removing it failed", "work", workID, "err", err)
	}
	removeAttachments(workID)
}

// newWork creates the work item req asks for, under the idempotency key (empty for none): its row,
// the kickoff for its manager and the manager's session. A twin request with the same key that saved
// first wins, and its item is returned. A request it refuses is a *badWorkRequest; the budget is
// the caller's to check.
func (s *Server) newWork(req WorkCreateRequest, key string) (store.Work, error) {
	cfg := configOf(s.store)
	objective := strings.TrimSpace(req.Objective)
	switch {
	case objective == "":
		return store.Work{}, badWork("objective is required")
	case strings.TrimSpace(req.Repo) == "":
		return store.Work{}, badWork("repo is required")
	case req.CostCapUSD < 0 || req.CostCapUSD != req.CostCapUSD || req.CostCapUSD > 1e6:
		return store.Work{}, badWork("cost_cap_usd must be 0 (use the setting) to 1000000")
	case req.ReviewRounds < 0 || req.ReviewRounds > work.MaxReviewRounds:
		return store.Work{}, badWork("review_rounds must be 1 to %d, or 0 to use the work_review_rounds setting", work.MaxReviewRounds)
	case req.ConsultLimit < 0 || req.ConsultLimit > work.MaxConsultLimit:
		return store.Work{}, badWork("consult_limit must be 1 to %d, or 0 to use the work_consult_limit setting", work.MaxConsultLimit)
	}
	level := req.Autonomy
	if level == 0 {
		level = cfg.WorkAutonomy
	}
	if level == 0 {
		level = work.DefaultLevel
	}
	if !work.ValidLevel(level) {
		return store.Work{}, badWork("autonomy must be %d to %d", work.MinLevel, work.MaxLevel)
	}
	if req.Dials != nil {
		if err := req.Dials.ValidateAt(level); err != nil {
			return store.Work{}, badWork("%s", err)
		}
	}
	effort := firstNonEmptyStr(req.PlannerEffort, req.ManagerEffort, cfg.PlannerEffort())
	if err := agents.ValidEffort(agents.Claude, effort); err != nil {
		return store.Work{}, badWork("%s", err)
	}
	model := firstNonEmptyStr(req.PlannerModel, req.ManagerModel, cfg.PlannerModel())
	if model != "" && agents.OwnerOf(grokaccess.Paths(s.sess.GrokAccess, cfg), model) == agents.Grok {
		return store.Work{}, badWork("planner_model %q is not a Claude model: the planner must be a Claude chat model, because its read-only limits are enforced by Claude Code", model)
	}
	title := strings.TrimSpace(req.Title)
	untitled := title == ""
	if untitled {
		title = firstWordsOf(objective, 8)
	}
	if err := s.checkExtraRepos(req); err != nil {
		return store.Work{}, badWork("extra_repos: %s", err)
	}
	base := firstNonEmptyStr(req.Base, req.Branch)
	dials, arm := s.assignDialArm(cfg, level, req.Dials)
	pol := work.PolicyFor(level, dials)
	pol.Experiment = arm
	workID, mgrID := id.New(), id.New()
	files, err := saveAttachments(workID, attachmentsOf(req.Attachments))
	if err != nil {
		removeAttachments(workID)
		return store.Work{}, badWork("%s", err)
	}
	wk := store.Work{ID: workID, Title: title, Repo: req.Repo, Base: base, Objective: objective, Autonomy: level,
		PolicyJSON: pol.Marshal(), Phase: work.PhasePlanning, ManagerSession: mgrID, CostCapMicros: work.MicrosOfUSD(req.CostCapUSD), ClientKey: key,
		ReviewRounds: req.ReviewRounds, ConsultLimit: req.ConsultLimit}
	work.RecordRubrics(&wk, s.workRubrics(cfg, req.Repo)) // the request keeps these whatever the settings become
	for _, ref := range req.ExtraRepos {
		repo := store.WorkRepo{Repo: ref.Repo, Base: ref.Base}
		work.RecordRepoRubrics(&repo, s.workRubrics(cfg, ref.Repo))
		wk.ExtraRepos = append(wk.ExtraRepos, repo)
	}
	if err := s.store.SaveWork(wk); err != nil {
		removeAttachments(workID)
		if winner, werr := s.store.WorkByClientKey(key); werr == nil { // a twin of this request saved first
			return winner, nil
		}
		return store.Work{}, err
	}
	var attPaths []string
	for _, f := range files {
		attPaths = append(attPaths, f.Path)
	}
	// The kickoff is queued before the session starts, so a crash between the two leaves a work
	// item whose first reconcile creates the manager (the kickoff never reached it) and delivers it.
	if _, _, err := s.store.AppendEntry(store.WorkEntry{WorkID: workID, Kind: work.KindDirective, FromRole: work.RoleSystem, ToRole: work.RoleManager,
		Title: "Kickoff", Body: work.KickoffMessage(wk, pol, attPaths, base), IdemKey: work.KickoffKey(workID)}); err != nil {
		s.undoNewWork(workID)
		return store.Work{}, err
	}
	if err := s.startManager(wk, model, effort); err != nil {
		s.undoNewWork(workID)
		s.workTokens.forget(mgrID)
		return store.Work{}, badWork("%s", err)
	}
	s.workChanged(workID)
	s.wakeWork(workID)
	// Read the item before the namer starts: the reply is the commission as it was saved, with its
	// placeholder title, not whatever the model has renamed it to by then.
	out, err := s.store.GetWork(workID)
	if untitled {
		go s.nameWork(workID, title, objective)
	}
	if s.sizer != nil {
		s.triages.run(func(ctx context.Context) { s.estimatePlanning(ctx, workID, title, objective) })
	}
	s.suggestLinksSoon(LinkItem{Kind: naming.LinkCommission, ID: workID, Title: title, Repo: wk.Repo}, s.workRepoKey(wk), title+"\n\n"+objective)
	return out, err
}

// assignDialArm is the dials a new commission runs on once the dial experiment has had its say, and
// the arm it put the commission in (work.AssignDialArm). A store that cannot be read counts as no
// commissions yet, which only makes the first assignments less balanced.
func (s *Server) assignDialArm(cfg config.Config, level int, d *work.Dials) (*work.Dials, string) {
	share := cfg.DialExperimentShare()
	var counts work.ArmCounts
	if share > 0 {
		works, err := s.store.ListWork(true)
		if err != nil {
			slog.Warn("dial experiment: counting the arms so far failed, assigning without balance", "error", err)
		}
		counts = work.CountArms(works, level)
	}
	roll := func() float64 { return float64(randUint(1<<53)) / (1 << 53) }
	coin := func() bool { return randUint(2) == 1 }
	return work.AssignDialArm(d, share, counts, roll, coin)
}

// randUint is a uniform number in [0, n) from the system's random source.
func randUint(n uint64) uint64 {
	var b [8]byte
	if _, err := crand.Read(b[:]); err != nil {
		return 0
	}
	return binary.BigEndian.Uint64(b[:]) % n
}

// checkExtraRepos refuses the extra projects of a commission request that its planner could not
// get a scratch checkout of: an unknown project, one named twice, or the main project again. It
// asks the sessions manager, which checks the planner session the same way when it is created.
func (s *Server) checkExtraRepos(req WorkCreateRequest) error {
	if len(req.ExtraRepos) == 0 {
		return nil
	}
	_, err := s.sess.Preflight(sessions.CreateRequest{Repo: req.Repo, ExtraRepos: req.ExtraRepos, Tool: agents.Claude,
		Role: sessions.RoleManager, Policy: sessions.PolicyReadOnly, Mode: sessions.ModeChat})
	return err
}

// extraRepoRefs are the work item's extra projects as a session asks for them.
func extraRepoRefs(wk store.Work) []sessions.RepoRef {
	var refs []sessions.RepoRef
	for _, r := range wk.ExtraRepos {
		refs = append(refs, sessions.RepoRef{Repo: r.Repo, Base: r.Base})
	}
	return refs
}

// startManager creates the read-only planner session recorded on a work item, with a scratch
// checkout in each of its projects, and records in the ledger which model and effort it runs on
// (once per session, so the orchestrator's repair of a manager that was never created does not
// write a second).
func (s *Server) startManager(wk store.Work, model, effort string) error {
	row, err := s.sess.Create(sessions.CreateRequest{ID: wk.ManagerSession, Name: "Plan: " + wk.Title, Repo: wk.Repo, Base: wk.Base, ExtraRepos: extraRepoRefs(wk),
		Tool: agents.Claude, Model: model, Effort: effort, Role: sessions.RoleManager, WorkID: wk.ID, Policy: sessions.PolicyReadOnly, Mode: sessions.ModeChat,
		Skills: s.plannerSkills(wk)})
	if err != nil {
		return err
	}
	s.workSvc().SessionStarted(wk.ID, wk.ManagerSession, work.RoleManager, firstNonEmptyStr(row.Model, model), firstNonEmptyStr(row.Effort, effort), firstNonEmptyStr(row.Tool, agents.Claude))
	s.cancelIdleQuit("new work")
	return nil
}

func (s *Server) workEntries(w http.ResponseWriter, r *http.Request) {
	wk, ok := s.getWorkOr404(w, r)
	if !ok {
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := s.store.ListEntries(wk.ID, after, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	last := after
	if len(list) > 0 {
		last = list[len(list)-1].ID
	}
	writeJSON(w, http.StatusOK, WorkEntries{Entries: list, Last: last})
}

func (s *Server) workPlans(w http.ResponseWriter, r *http.Request) {
	wk, ok := s.getWorkOr404(w, r)
	if !ok {
		return
	}
	plans, err := s.store.ListPlans(wk.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, WorkPlans{Plans: plans})
}

func (s *Server) workPlan(w http.ResponseWriter, r *http.Request) {
	wk, ok := s.getWorkOr404(w, r)
	if !ok {
		return
	}
	v, err := strconv.Atoi(r.PathValue("version"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "version must be a number")
		return
	}
	p, err := s.store.GetPlan(wk.ID, v)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) workAutonomy(w http.ResponseWriter, r *http.Request) {
	var req WorkAutonomyRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	_, err := s.workSvc().SetPolicy(id, req.Level, req.Dials)
	s.replyWork(w, id, err)
}

func (s *Server) workAnswer(w http.ResponseWriter, r *http.Request) {
	var req WorkAnswerRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	// Some questions are answered by an action of the daemon, not (only) by a message to the manager.
	if q, err := s.store.GetEntry(req.Entry); err == nil && q.WorkID == id && q.Kind == work.KindOwnerQuestion {
		switch {
		case q.Data["kind"] == "session_closed": // an action on the sessions
			s.replyWork(w, id, s.answerSessionClosed(id, q, req))
			return
		case q.Data["kind"] == "loop_guard":
			s.replyWork(w, id, s.answerLoopGuard(id, q, req))
			return
		case prQuestion(q):
			s.replyWork(w, id, s.answerPRQuestion(id, q, req))
			return
		}
	}
	_, err := s.workSvc().AnswerQuestion(id, req.Entry, work.Answer{Answers: req.Answers, Text: req.Text, YouDecide: req.YouDecide})
	s.replyWork(w, id, err)
}

// answerSessionClosed carries out the owner's choice on a "a session was closed" item: restart the
// session, close the work, or (anything else) resume.
func (s *Server) answerSessionClosed(id string, q store.WorkEntry, req WorkAnswerRequest) error {
	if q.ResolvedAt != nil {
		return fmt.Errorf("%w: question #%d is already answered", work.ErrConflict, q.ID)
	}
	choice := answerChoice(req)
	wk, err := s.store.GetWork(id)
	if err != nil {
		return err
	}
	switch {
	case strings.Contains(choice, "close"):
		_, err = s.finishWork(id, false)
	case strings.Contains(choice, "restart"):
		role, _ := q.Data["role"].(string)
		piece := ""
		if sid, _ := q.Data["session"].(string); sid != "" {
			if p, ok, _ := s.store.PieceBySession(id, sid); ok {
				piece = p.ID
			}
		}
		err = s.restartWorkRole(id, role, piece)
	default:
		if err = s.reopenWorkSessions(wk); err == nil {
			_, err = s.workSvc().SetPaused(id, false)
		}
	}
	return err
}

// answerLoopGuard carries out the owner's choice on the loop guard's question: Continue resets the
// counter and resumes, Cancel ends the work, and anything else is a redirection, delivered to the
// manager as the owner's directive.
func (s *Server) answerLoopGuard(id string, q store.WorkEntry, req WorkAnswerRequest) error {
	if q.ResolvedAt != nil {
		return fmt.Errorf("%w: question #%d is already answered", work.ErrConflict, q.ID)
	}
	text := strings.TrimSpace(req.Text)
	for _, v := range req.Answers {
		text = strings.TrimSpace(text + " " + v)
	}
	if req.YouDecide {
		text = "continue"
	}
	low := strings.ToLower(text)
	switch {
	case strings.HasPrefix(low, "continue"):
		_, err := s.workSvc().LoopContinue(id)
		return err
	case strings.HasPrefix(low, "cancel"):
		_, err := s.finishWork(id, true)
		return err
	}
	text = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(text, "Redirect:"), "Redirect"))
	_, err := s.workSvc().LoopRedirect(id, text)
	return err
}

func (s *Server) workMessage(w http.ResponseWriter, r *http.Request) {
	var req WorkMessageRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	_, err := s.workSvc().SendMessage(id, req.Text)
	s.replyWork(w, id, err)
}

func (s *Server) workApprove(w http.ResponseWriter, r *http.Request) {
	var req WorkApproveRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	_, err := s.workSvc().ApproveRaise(id, req.Version, req.RaiseTo)
	s.replyWork(w, id, err)
}

func (s *Server) workCap(w http.ResponseWriter, r *http.Request) {
	var req WorkCapRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	_, err := s.workSvc().SetCap(id, req.USD)
	s.replyWork(w, id, err)
}

func (s *Server) workReject(w http.ResponseWriter, r *http.Request) {
	var req WorkApproveRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	_, err := s.workSvc().Reject(id, req.Version, req.Reason)
	s.replyWork(w, id, err)
}

func (s *Server) workPause(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	wk, err := s.workSvc().SetPaused(id, true)
	if err == nil {
		s.interruptWork(wk) // stop the turns in progress; the conversations stay open
	}
	s.replyWork(w, id, err)
}

// interruptWork stops the turn in progress of both agents of a work item.
func (s *Server) interruptWork(wk store.Work) {
	for _, sid := range s.workSessionIDs(wk) {
		if sid == "" {
			continue
		}
		if ch, err := s.sess.Chat(sid); err == nil {
			_ = ch.Interrupt()
		}
	}
}

func (s *Server) workResume(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	wk, err := s.store.GetWork(id)
	if err == nil && !wk.Closed {
		err = s.reopenWorkSessions(wk) // a session closed by hand comes back before the work resumes
	}
	if err == nil {
		_, err = s.workSvc().SetPaused(id, false)
	}
	s.replyWork(w, id, err)
}

func (s *Server) workCancel(w http.ResponseWriter, r *http.Request) { s.endWork(w, r, true) }
func (s *Server) workClose(w http.ResponseWriter, r *http.Request)  { s.endWork(w, r, false) }

// endWork cancels or closes a work item: the item is marked closed first (so the orchestrator
// stops), then its sessions are closed and the manager's scratch worktree is removed, forced.
func (s *Server) endWork(w http.ResponseWriter, r *http.Request, cancel bool) {
	id := r.PathValue("id")
	_, err := s.finishWork(id, cancel)
	s.replyWork(w, id, err)
}

// finishWork ends a work item and closes its sessions.
func (s *Server) finishWork(id string, cancel bool) (store.Work, error) {
	wk, err := s.workSvc().Finish(id, cancel)
	if err != nil {
		return wk, err
	}
	defer s.teardownWork(wk, cancel)
	for _, sid := range []string{wk.ManagerSession, wk.WorkerSession} {
		if sid != "" {
			_ = workAgents{m: s.sess, srv: s}.Close(sid)
		}
	}
	return wk, nil
}

// WorkRestartRequest is POST /v1/work/{id}/restart: relaunch a session on a fresh conversation.
type WorkRestartRequest struct {
	// Role is manager or worker.
	Role string `json:"role"`
	// Piece names the piece whose builder to restart, when the work is built by pieces (role worker).
	Piece string `json:"piece,omitempty"`
}

// workRestart relaunches the manager or the worker on a fresh conversation built from the plan and
// the ledger (also when the session was closed), and resumes the work. Same session id, so the
// work's cost keeps summing.
func (s *Server) workRestart(w http.ResponseWriter, r *http.Request) {
	var req WorkRestartRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	err := s.restartWorkRole(id, req.Role, req.Piece)
	s.replyWork(w, id, err)
}

// restartWorkRole relaunches the manager, the single worker or, with piece, that piece's builder.
func (s *Server) restartWorkRole(id, role, piece string) error {
	wk, err := s.store.GetWork(id)
	if err != nil {
		return err
	}
	if wk.Closed || wk.Phase == work.PhaseCancelled {
		return work.ErrClosed
	}
	o := s.orch.Load()
	if o == nil {
		return errors.New("the work orchestrator is not running")
	}
	if role == work.RoleWorker && wk.IntegrationBranch != "" {
		if piece == "" {
			return fmt.Errorf("%w: piece is required: this work item is built by pieces", work.ErrBadRequest)
		}
		if err := o.RestartPiece(id, piece); err != nil {
			return err
		}
	} else if err := o.RestartRole(id, role); err != nil {
		return err
	}
	if _, err := s.workSvc().SetPaused(id, false); err != nil {
		return err
	}
	s.workSvc().ResolveSessionClosed(id)
	s.wakeWork(id)
	return nil
}

// reopenWorkSessions reopens the sessions of a work item that were closed by hand, on their own
// conversations.
func (s *Server) reopenWorkSessions(wk store.Work) error {
	for _, sid := range s.workSessionIDs(wk) {
		if sid == "" {
			continue
		}
		if l := s.sess.Liveness(sid); l.Exists && l.Closed {
			if _, err := s.sess.Reopen(sid); err != nil {
				return fmt.Errorf("reopening session %s: %w", sid, err)
			}
		}
	}
	return nil
}

// workHandoffSession is the interim handoff: a normal chat session in the same repository whose
// first message is the current plan, so the owner can have it carried out before the work item
// runs a worker itself. It carries the work item's id, so its cost counts with the item.
func (s *Server) workHandoffSession(w http.ResponseWriter, r *http.Request) {
	wk, ok := s.getWorkOr404(w, r)
	if !ok {
		return
	}
	var req WorkHandoffRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	plan, found, _ := s.store.PlanInState(wk.ID, store.PlanCurrent)
	if !found {
		writeErr(w, http.StatusConflict, "this work item has no plan yet")
		return
	}
	if warning := s.budgetWarning(); warning != "" && !req.ConfirmBudget {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "budget warning: " + warning, "budget_warning": warning})
		return
	}
	cfg := configOf(s.store)
	effort := firstNonEmptyStr(req.Effort, cfg.WorkWorkerEffort)
	if err := agents.ValidEffort(agents.Claude, effort); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	row, err := s.startSession(sessions.CreateRequest{Name: "Implement: " + wk.Title, Repo: wk.Repo, Base: wk.Base, ExtraRepos: extraRepoRefs(wk), Tool: agents.Claude,
		Model: firstNonEmptyStr(req.Model, cfg.WorkWorkerModel), Effort: effort, Role: sessions.RoleQuick, WorkID: wk.ID, Mode: sessions.ModeChat,
		Prompt: work.HandoffPrompt(wk, plan)})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	_, _, _ = s.workSvc().Record(wk.ID, store.WorkEntry{Kind: work.KindProgress, FromRole: work.RoleOwner, Title: "Started a session from the plan",
		Body: fmt.Sprintf("Session %q was started on plan version %d.", row.Name, plan.Version),
		Data: map[string]any{"session": row.ID, "plan_version": plan.Version, "handoff_session": true}})
	writeJSON(w, http.StatusOK, row)
}

// workCall runs a tool of the work server for the session that calls it. The session and its
// per-launch token must match, and the tool must be one its role has.
func (s *Server) workCall(w http.ResponseWriter, r *http.Request) {
	var req WorkCallRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	sess, err := s.store.GetSession(req.Session)
	if err != nil || sess.WorkID == "" || sess.Closed || !s.workTokens.valid(req.Session, req.Token) {
		writeErr(w, http.StatusForbidden, "not authorized")
		return
	}
	out, err := s.workSvc().CallSession(sess.WorkID, sess.Role, sess.ID, req.Name, req.Arguments, req.IdemKey)
	if err != nil {
		workErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, WorkCallReply{Result: out})
}

// WorkToolsRequest is POST /v1/work/tools, how `guild work-mcp` asks for its tool list.
type WorkToolsRequest struct {
	Session string `json:"session"`
	Token   string `json:"token"`
}

// WorkToolsReply is the tool list of a work session: its role's tools with the schemas generated
// from the rubrics of its work item.
type WorkToolsReply struct {
	Tools []work.ToolSpec `json:"tools"`
}

// workTools serves the tools of a work session. The schemas of submit_plan_graph and answer_worker
// come from the rubrics recorded on the session's work item, so they match what the gate and the
// grading will check, whatever the settings are now.
func (s *Server) workTools(w http.ResponseWriter, r *http.Request) {
	var req WorkToolsRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	sess, err := s.store.GetSession(req.Session)
	if err != nil || sess.WorkID == "" || sess.Closed || !s.workTokens.valid(req.Session, req.Token) {
		writeErr(w, http.StatusForbidden, "not authorized")
		return
	}
	wk, err := s.store.GetWork(sess.WorkID)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, WorkToolsReply{Tools: work.ToolsForWork(sess.Role, work.RubricsOf(wk), s.workSkills(wk))})
}

func attachmentsOf(in []sessions.CreateAttachment) []ChatAttachment {
	out := make([]ChatAttachment, len(in))
	for i, a := range in {
		out[i] = ChatAttachment(a)
	}
	return out
}

func firstNonEmptyStr(list ...string) string {
	for _, s := range list {
		if s != "" {
			return s
		}
	}
	return ""
}

func firstWordsOf(s string, n int) string {
	f := strings.Fields(s)
	if len(f) > n {
		f = f[:n]
	}
	return strings.Join(f, " ")
}
