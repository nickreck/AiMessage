package work

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/nickreck/guild/cloudapi/forecast"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// Phases of a work item.
const (
	PhasePlanning         = "planning"
	PhaseAwaitingApproval = "awaiting_approval"
	// PhaseReady is a plan handed off and approved, waiting for the worker to be started (the
	// orchestrator does it, after the budget check).
	PhaseReady        = "ready"
	PhaseImplementing = "implementing"
	PhaseVerifying    = "verifying"
	// PhaseDone is the master's complete_work: the draft pull request is being opened. It is
	// transient for open work; work closed before pull requests were watched kept it.
	PhaseDone = "done"
	// PhasePROpen is a draft pull request whose CI is pending or failing.
	PhasePROpen = "pr_open"
	// PhaseDraftReady is a draft pull request whose CI is green (or that has no checks after
	// NoChecksGrace): ready for the owner to look at, not yet for review.
	PhaseDraftReady = "draft_ready"
	// PhaseInReview is a pull request marked ready for review.
	PhaseInReview = "in_review"
	// PhaseTweaking is a tweak round building on the open pull request's branch: the owner asked the
	// master for changes, and builders make them before the pull request is merged.
	PhaseTweaking = "tweaking"
	// PhaseMerged is a merged pull request; the work is closed.
	PhaseMerged = "merged"
	// PhaseNotMerged is a pull request closed without merging; the work is closed.
	PhaseNotMerged = "not_merged"
	PhaseCancelled = "cancelled"
)

// PRPhase reports whether the phase is one of a work item whose pull request is open: the master
// is kept alive for the owner and the pull request is watched.
func PRPhase(phase string) bool {
	return phase == PhasePROpen || phase == PhaseDraftReady || phase == PhaseInReview
}

// PRWatched reports whether the work item's pull request is open and watched: a pull request phase,
// or a tweak round building on it.
func PRWatched(phase string) bool { return PRPhase(phase) || phase == PhaseTweaking }

// PostDone reports whether the master has completed the work once: done, a pull request phase or a
// tweak round on its pull request.
func PostDone(phase string) bool { return phase == PhaseDone || PRWatched(phase) }

// Ledger roles and entry kinds.
const (
	RoleOwner   = "owner"
	RoleManager = "manager"
	RoleWorker  = "worker"
	RoleSystem  = "system"

	KindCheckpoint      = "checkpoint"
	KindDecision        = "decision"
	KindOwnerQuestion   = "owner_question"
	KindOwnerAnswer     = "owner_answer"
	KindDirective       = "directive"
	KindPlannerReply    = "planner_reply" // the planner answering an owner message in the chat
	KindPlanRevised     = "plan_revised"
	KindApprovalRequest = "approval_request"
	KindApproval        = "approval"
	KindPhase           = "phase"
	KindAutonomy        = "autonomy_changed"
	KindViolation       = "violation"
	KindStalled         = "stalled"
	KindProgress        = "progress"
	KindConsult         = "consult"
	KindConsultAnswer   = "consult_answer"
	KindConsultHeld     = "consult_held" // a consult answer held back until the owner has answered
	KindWorkerIdle      = "worker_idle"
	// KindSessionStarted records that the planner or the single worker started, with the model,
	// effort and tool it runs on; once per session (builders and reviewers have piece_started and
	// review_started). From the system to the owner, like routing: no agent is sent one.
	KindSessionStarted = "session_started"
	// KindSessionRelaunched records one attempt to relaunch a session: on its own conversation
	// (how "resume") or a fresh one (how "restart"), and why. From the system to the owner.
	KindSessionRelaunched = "session_relaunched"
	// KindModelChanged records that the owner switched a work session to another model on its own
	// conversation: data.session, data.role, data.from, data.to. From the system to the owner.
	KindModelChanged = "model_changed"
)

// ErrClosed is returned for a change to a work item that was cancelled or closed.
var ErrClosed = errors.New("this work item is closed")

// ErrConflict is returned for a change the work item's state does not allow (nothing waits for that
// approval, the question was answered already, the session does not exist). The API answers 409.
var ErrConflict = errors.New("conflict")

// ErrBadRequest is returned for a request that is malformed whatever the state. The API answers 400.
var ErrBadRequest = errors.New("bad request")

// conflict makes an ErrConflict with a message for the owner.
func conflict(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrConflict, fmt.Sprintf(format, a...))
}

// Service is the work item logic over the store: what the manager's tools do and what the owner's
// actions do. Every change to one work item runs under that item's lock, so concurrent tool calls,
// answers and the orchestrator never interleave halfway.
type Service struct {
	Store store.API
	// Changed is called after every change to a work item (the daemon publishes a bus event).
	Changed func(workID string)
	// OwnerNeeded is called when a new item needs the owner (a question or an approval request).
	OwnerNeeded func(w store.Work, e store.WorkEntry)
	// Wake asks the orchestrator to reconcile a work item soon.
	Wake func(workID string)
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// ConsultWait is how long consult_manager waits for the manager's answer before it returns
	// "pending"; DefaultConsultWait when zero.
	ConsultWait time.Duration
	// Quit, when closed, ends every waiting consult.
	Quit <-chan struct{}
	// Refresh checks the worker's branch tip (or ref) out into the manager's scratch tree of the
	// work item's project number project (its place in w.Repos(), 0 the main one); the daemon runs
	// the git commands. Nil makes refresh_workspace unavailable.
	Refresh func(w store.Work, project int, ref string) (RefreshResult, error)
	// Routing supplies what routing needs for a work item: the configuration, what is installed
	// and rate limited, prices and the remaining budget. Nil makes submit_plan_graph unavailable.
	Routing func(w store.Work) RoutingEnv
	// Skills lists the skills of the library that the work item's project may use, with what the
	// planner may see of them (never a secret). Nil means there are none.
	Skills func(w store.Work) []SkillInfo
	// ReviewRounds is how many send-backs a piece gets by default; nil or 0 means 3. (The review rubric is the work item's own
	// recorded one, see RubricsOf.)
	ReviewRounds func() int
	// RunChecks runs the owner's rubric checks (Python scripts) on a branch or commit and says
	// which passed. Nil makes every check fail with a note, so nothing passes unchecked.
	RunChecks func(w store.Work, t ChecksTarget, checks []factory.RubricCheck) []factory.CheckResult
	// Activity gathers the work item's own activity and the other live work in its repo (open
	// commissions and running errands); the daemon runs the git commands. Nil makes related_work
	// unavailable and overlap scans do nothing.
	Activity func(w store.Work) (self Activity, others []Activity, err error)
	// Links lists the commissions and errands linked to the work item, for related_work. Nil lists
	// none.
	Links func(w store.Work) ([]LinkedWork, error)
	// StartErrand starts the errand the owner approved for this work item (one agent in its repo,
	// linked to it) and returns its session id. Nil means errands cannot be started.
	StartErrand func(w store.Work, title, prompt string) (session string, err error)
	// OverlapScanSoon asks the daemon to rescan overlaps in the work item's repo soon (debounced).
	// Nil is a no-op.
	OverlapScanSoon func(workID string)
	// RepoPath is the checkout of the work item's repository, which the owner's estimating and
	// routing scripts are told about. Nil tells them the work item's repo as it is recorded.
	RepoPath func(w store.Work) (string, error)
	// ScriptTimeout is how long one estimating or routing script may run; DefaultScriptTimeout
	// when zero.
	ScriptTimeout time.Duration

	// Forecast is the forecast model the Guild cloud last served; ok is false when there is none.
	// Nil, or not ok, makes the forecasts use the shipped first cut (forecast.DefaultModels).
	Forecast func() (forecast.Models, bool)

	mu      sync.Mutex
	locks   map[string]*sync.Mutex
	waiters map[int64][]chan struct{}
	// checking holds the keys of check runs in progress.
	checking map[string]bool
	// noGraphOK lets submit_plan hand off without a graph, like work from before graphs were
	// required. Tests of the worker flow use it (SetNoGraphOK); nothing else does.
	noGraphOK bool
}

// SetNoGraphOK allows or forbids submit_plan without a graph for the plan version. Only tests
// call it.
func (s *Service) SetNoGraphOK(ok bool) {
	s.mu.Lock()
	s.noGraphOK = ok
	s.mu.Unlock()
}

func (s *Service) graphOptional() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.noGraphOK
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// lock takes the work item's lock and returns the unlock function.
func (s *Service) lock(workID string) func() {
	s.mu.Lock()
	if s.locks == nil {
		s.locks = map[string]*sync.Mutex{}
	}
	m := s.locks[workID]
	if m == nil {
		m = &sync.Mutex{}
		s.locks[workID] = m
	}
	s.mu.Unlock()
	m.Lock()
	return m.Unlock
}

// Lock lets the orchestrator and the API serialize their own multi-step changes with the tools.
func (s *Service) Lock(workID string) func() { return s.lock(workID) }

func (s *Service) changed(id string) {
	if s.Changed != nil {
		s.Changed(id)
	}
}

// overlapScanSoon asks for an overlap scan of the work item soon. It never scans here: a scan of
// other items must not nest inside this item's lock.
func (s *Service) overlapScanSoon(id string) {
	if s.OverlapScanSoon != nil {
		s.OverlapScanSoon(id)
	}
}

func (s *Service) wake(id string) {
	if s.Wake != nil {
		s.Wake(id)
	}
}

func (s *Service) open(workID string) (store.Work, error) {
	w, err := s.Store.GetWork(workID)
	if err != nil {
		return w, err
	}
	if w.Closed || w.Phase == PhaseCancelled {
		return w, ErrClosed
	}
	return w, nil
}

// key namespaces a caller's idempotency key to the work item; empty stays empty.
func key(workID, idem, suffix string) string {
	if idem == "" {
		return ""
	}
	return "w:" + workID + ":" + idem + suffix
}

// append writes an entry and tells the owner about it when it needs them.
func (s *Service) appendEntry(w store.Work, e store.WorkEntry) (store.WorkEntry, bool, error) {
	e.WorkID = w.ID
	if e.At.IsZero() {
		e.At = s.now()
	}
	got, created, err := s.Store.AppendEntry(e)
	if err != nil {
		return got, created, err
	}
	completion, _ := got.Data["completion"].(bool)
	notify, _ := got.Data["notify"].(bool)
	if created && s.OwnerNeeded != nil && (got.Kind == KindOwnerQuestion || got.Kind == KindApprovalRequest || got.Kind == KindStalled || got.Kind == KindViolation || completion || notify) {
		s.OwnerNeeded(w, got)
	}
	return got, created, nil
}

// note appends a ledger entry that records what happened and drives nothing, so a failure to write it
// is logged and not allowed to fail the operation it describes. Entries that are the message to an
// agent or the owner (a directive, a question) are appended with appendEntry and their errors returned.
func (s *Service) note(w store.Work, e store.WorkEntry) {
	if _, _, err := s.appendEntry(w, e); err != nil {
		slog.Warn("work: a ledger note could not be written", "work", w.ID, "kind", e.Kind, "title", e.Title, "err", err)
	}
}

// setPhase moves the work item to a phase and records it. It does nothing when already there.
func (s *Service) setPhase(w *store.Work, to, note string) error {
	return s.setPhaseWith(w, to, note, nil)
}

// setPhaseWith is setPhase that also changes other fields of the work item in the same transaction
// as the phase, so a failure cannot leave one without the other. With mutate it always writes.
func (s *Service) setPhaseWith(w *store.Work, to, note string, mutate func(*store.Work)) error {
	if w.Phase == to && mutate == nil {
		return nil
	}
	from := w.Phase
	updated, err := s.Store.UpdateWork(w.ID, func(x *store.Work) error {
		x.Phase = to
		if mutate != nil {
			mutate(x)
		}
		return nil
	})
	if err != nil {
		return err
	}
	*w = updated
	if from == to {
		return nil
	}
	_, _, err = s.appendEntry(*w, store.WorkEntry{Kind: KindPhase, FromRole: RoleSystem, Title: to, Body: note,
		Data: map[string]any{"from": from, "to": to}})
	return err
}

// OwnerItems are the open entries that need the owner.
func (s *Service) OwnerItems(workID string) ([]store.WorkEntry, error) {
	return s.Store.OwnerItems(workID)
}

// Call runs a work tool for a session of the given role. idem is the caller's idempotency key
// (empty for none): calling again with the same key repeats the first call's effect, not its twin.
func (s *Service) Call(workID, role, name string, args map[string]any, idem string) (any, error) {
	return s.CallSession(workID, role, "", name, args, idem)
}

// CallSession is Call for a known session. A builder's session is mapped to the piece it serves
// (work_pieces.session_id), so its tools act on that piece; a worker session that serves no piece
// of a work item that runs a plan graph (a builder that was replaced) has no tools.
//
// Every call is recorded in work_tool_calls (allowed or refused, with its duration and error); a
// failure to record it is logged and changes nothing about the call.
func (s *Service) CallSession(workID, role, session, name string, args map[string]any, idem string) (any, error) {
	at, start := s.now(), time.Now()
	argsBytes := 0
	if b, err := json.Marshal(args); err == nil && len(args) > 0 {
		argsBytes = len(b)
	}
	var piece string
	out, err := s.callSession(workID, role, session, name, args, idem, &piece)
	c := store.WorkToolCall{WorkID: workID, SessionID: session, Role: role, PieceID: piece, Name: name, At: at,
		DurationMS: time.Since(start).Milliseconds(), OK: err == nil, ArgsBytes: argsBytes, IdemKey: idem}
	if err != nil {
		c.Error = err.Error()
	}
	if _, rerr := s.Store.AddToolCall(c); rerr != nil {
		slog.Warn("work: a tool call could not be recorded", "work", workID, "tool", name, "err", rerr)
	}
	return out, err
}

// callSession is CallSession without the record; it sets *piece to the piece the call acts on once
// that is known (empty for the manager and the integration reviewer).
func (s *Service) callSession(workID, role, session, name string, args map[string]any, idem string, piece *string) (any, error) {
	clean := make(map[string]any, len(args)+1)
	for k, v := range args {
		if k != pieceArg && k != integrationArg && k != roleArg && k != sessionArg {
			clean[k] = v
		}
	}
	args = clean
	if !ToolAllowed(role, name) {
		*piece = s.servedPiece(workID, role, session)
		return nil, fmt.Errorf("tool %q is not available to this session", name)
	}
	if role == RoleWorker && session != "" {
		if p, ok, _ := s.Store.PieceBySession(workID, session); ok {
			args[pieceArg] = p.ID
		} else if w, err := s.Store.GetWork(workID); err == nil && w.IntegrationBranch != "" && session != w.WorkerSession {
			return nil, errors.New("this builder no longer serves a piece: it was replaced or its piece is done")
		}
	}
	if role == RoleReviewer {
		if session == "" {
			return nil, errors.New("a reviewer's tools need its session")
		}
		w, err := s.Store.GetWork(workID)
		if err != nil {
			return nil, err
		}
		if p, ok, _ := s.Store.PieceByReviewer(workID, session); ok {
			args[pieceArg] = p.ID
		} else if w.IntegrationReviewer != "" && w.IntegrationReviewer == session {
			args[integrationArg] = "1"
		} else {
			return nil, errors.New("this reviewer no longer serves a review: its piece is done or it was replaced")
		}
		args[roleArg], args[sessionArg] = RoleReviewer, session
	}
	*piece = str(args, pieceArg)
	switch name {
	case "consult_manager":
		return s.consultManager(workID, args, idem) // waits: it must not hold the work item's lock
	case "submit_plan_graph":
		return s.submitPlanGraph(workID, args) // runs the owner's scripts before it takes the lock
	}
	defer s.lock(workID)()
	if err := s.prPhaseGuard(workID, name); err != nil {
		return nil, err
	}
	switch name {
	case "get_plan":
		if role == RoleReviewer {
			w, err := s.Store.GetWork(workID)
			if err != nil {
				return nil, err
			}
			return s.reviewerPlan(w, str(args, pieceArg), str(args, integrationArg) != "")
		}
		return s.getPlan(workID, str(args, pieceArg))
	case "submit_review":
		w, err := s.open(workID)
		if err != nil {
			return nil, err
		}
		return s.submitReview(w, args, idem)
	case "accept_piece":
		return s.acceptPiece(workID, args, idem)
	case "report_progress":
		return s.reportProgress(workID, args, idem)
	case "report_done":
		return s.reportDone(workID, args, idem)
	case "answer_worker":
		return s.answerWorker(workID, args)
	case "instruct_worker":
		return s.instructWorker(workID, args, idem)
	case "message_reviewer":
		return s.messageReviewer(workID, args, idem)
	case "manage_session":
		return s.manageSession(workID, args, idem)
	case "retry_piece":
		return s.retryPieceTool(workID, args, idem)
	case "complete_work":
		return s.completeWork(workID, args, idem)
	case "refresh_workspace":
		return s.refreshWorkspace(workID, args, idem)
	case "get_work_state":
		return s.getWorkState(workID)
	case "related_work":
		return s.relatedWork(workID)
	case "post_checkpoint":
		return s.postCheckpoint(workID, args, idem)
	case "ask_owner":
		return s.askOwner(workID, args, idem)
	case "request_errand":
		return s.requestErrand(workID, args, idem)
	case "reply_owner":
		return s.replyOwner(workID, args, idem)
	case "update_plan":
		return s.updatePlan(workID, args, idem)
	case "submit_plan":
		return s.submitPlan(workID, idem)
	}
	return nil, fmt.Errorf("unknown tool %q", name)
}

// prPhaseTools are the tools that work while the pull request is open: the master reads, talks to
// the owner, and plans a tweak round (submit_plan starts it; builders then make it).
var prPhaseTools = map[string]bool{"get_work_state": true, "related_work": true, "post_checkpoint": true, "ask_owner": true, "request_errand": true, "reply_owner": true,
	"update_plan": true, "submit_plan_graph": true, "submit_plan": true}

// prPhaseGuard refuses the tools that would change the work once its pull request is open.
func (s *Service) prPhaseGuard(workID, name string) error {
	if prPhaseTools[name] {
		return nil
	}
	w, err := s.Store.GetWork(workID)
	if err != nil || !PRPhase(w.Phase) {
		return err
	}
	return fmt.Errorf("%s is not available: the work is complete and its pull request is open (phase %s). Answer the owner with reply_owner or ask them with ask_owner; to change the pull request, start a tweak round with update_plan, submit_plan_graph and submit_plan", name, w.Phase)
}

// servedPiece is the piece a builder or reviewer session serves, for the record of a refused call; ""
// when it serves none or is the manager.
func (s *Service) servedPiece(workID, role, session string) string {
	if session == "" {
		return ""
	}
	var p store.WorkPiece
	var ok bool
	switch role {
	case RoleWorker:
		p, ok, _ = s.Store.PieceBySession(workID, session)
	case RoleReviewer:
		p, ok, _ = s.Store.PieceByReviewer(workID, session)
	}
	if !ok {
		return ""
	}
	return p.ID
}

func str(args map[string]any, k string) string {
	v, _ := args[k].(string)
	return strings.TrimSpace(v)
}

func boolArg(args map[string]any, k string) bool {
	b, _ := args[k].(bool)
	return b
}

// planBrief is a plan version without its history.
func planBrief(p store.WorkPlan) map[string]any {
	return map[string]any{"version": p.Version, "state": p.State, "body": p.Body, "change_note": p.ChangeNote, "change_class": p.ChangeClass, "hash": PlanHash(p.Body)}
}

func (s *Service) getWorkState(workID string) (any, error) {
	w, err := s.Store.GetWork(workID)
	if err != nil {
		return nil, err
	}
	pol := ParsePolicy(w.PolicyJSON, w.Autonomy)
	out := map[string]any{
		"work": map[string]any{
			"id": w.ID, "title": w.Title, "repo": w.Repo, "objective": w.Objective, "shape": w.Shape, "phase": w.Phase,
			"paused": w.Paused, "autonomy": w.Autonomy, "plan_version": w.PlanVersion, "approved_version": w.ApprovedVersion,
			"closed": w.Closed,
		},
		"policy": pol, "policy_text": pol.Render(),
	}
	if len(w.ExtraRepos) > 0 {
		out["repos"] = s.stateRepos(w)
	}
	if p, ok, _ := s.Store.PlanInState(workID, store.PlanCurrent); ok {
		out["plan"] = planBrief(p)
	}
	if p, ok, _ := s.Store.PlanInState(workID, store.PlanProposed); ok {
		out["proposed_plan"] = planBrief(p)
	}
	if gv, err := s.graphView(w, 0); err == nil && gv != nil {
		out["graph"] = gv
	}
	items, _ := s.Store.OwnerItems(workID)
	open := make([]map[string]any, 0, len(items))
	for _, it := range items {
		open = append(open, map[string]any{"id": it.ID, "kind": it.Kind, "title": it.Title, "class": it.Class})
	}
	out["open_items"] = open
	if sk := s.allowedSkills(w); len(sk) > 0 {
		out["allowed_skills"] = stateSkills(sk)
	}
	if rows, _ := s.PieceRows(w); len(rows) > 0 {
		out["piece_counts"] = CountPieces(rows)
		out["integration_branch"] = w.IntegrationBranch
		pieces := make([]map[string]any, 0, len(rows))
		for _, r := range rows {
			pieces = append(pieces, map[string]any{"id": r.ID, "status": r.Status, "model": r.Model, "effort": r.Effort, "branch": r.Branch, "worktree": r.Worktree,
				"rejections": r.Rejections, "escalations": r.Escalations, "accepted": r.Accepted, "merged_sha": r.MergedSHA})
		}
		out["pieces"] = pieces
	}
	if w.WorkerSession != "" || w.IntegrationBranch != "" {
		if w.WorkerSession != "" {
			out["worker_session"] = w.WorkerSession
		}
		consults, _ := s.Store.OpenConsults(workID)
		oc := make([]map[string]any, 0, len(consults))
		for _, c := range consults {
			oc = append(oc, map[string]any{"id": c.ID, "kind": c.Data["kind"], "question": c.Body})
		}
		out["open_consults"] = oc
	}
	recent, _ := s.Store.LastEntries(workID, 20)
	rec := make([]map[string]any, 0, len(recent))
	for _, e := range recent {
		rec = append(rec, map[string]any{"id": e.ID, "kind": e.Kind, "from": e.FromRole, "title": e.Title, "class": e.Class, "resolved": e.ResolvedAt != nil})
	}
	out["recent_entries"] = rec
	out["health"] = map[string]any{"rounds": ParseLoopState(w.LoopState).Rounds}
	if limit := EffectiveCap(w, 0); limit > 0 {
		out["cost_cap_usd"] = float64(limit) / 1e6
	}
	return out, nil
}

// stateRepos is every project of the work item as get_work_state shows it: the repository, its
// base and the manager's read-only scratch folder in it ("" while the manager has none there). The
// manager's folders are in the order the item lists its projects, because it is created so.
func (s *Service) stateRepos(w store.Work) []map[string]any {
	var folders []string
	if mgr, err := s.Store.GetSession(w.ManagerSession); err == nil {
		folders = append(folders, mgr.Worktree)
		for _, t := range mgr.ExtraWorktrees {
			folders = append(folders, t.Worktree)
		}
	}
	repos := w.Repos()
	out := make([]map[string]any, len(repos))
	for i, r := range repos {
		entry := map[string]any{"repo": r.Repo, "base": r.Base, "main": i == 0, "scratch": ""}
		if i < len(folders) {
			entry["scratch"] = folders[i]
		}
		out[i] = entry
	}
	return out
}

// Checkpoint kinds the manager may post.
var checkpointKinds = []string{"finding", "hypothesis", "risk", "alternative", "decision", "direction", "shape"}

func (s *Service) postCheckpoint(workID string, args map[string]any, idem string) (any, error) {
	w, err := s.open(workID)
	if err != nil {
		return nil, err
	}
	kind, title, body := str(args, "kind"), str(args, "title"), str(args, "body")
	if kind == "" {
		kind = "finding"
	}
	valid := false
	for _, k := range checkpointKinds {
		valid = valid || k == kind
	}
	if !valid {
		return nil, fmt.Errorf("kind must be one of %s", strings.Join(checkpointKinds, ", "))
	}
	if title == "" {
		return nil, errors.New("title is required")
	}
	switch kind {
	case "shape":
		if !ValidShape(title) || title == "" {
			return nil, errors.New("for kind shape, title must be solution, outcome, experiment or exploratory")
		}
		if _, err := s.Store.UpdateWork(workID, func(x *store.Work) error { x.Shape = title; return nil }); err != nil {
			return nil, err
		}
	case "decision", "direction":
		return s.decide(w, kind, title, body, str(args, "class"), boolArg(args, "important"), idem)
	}
	e, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindCheckpoint, FromRole: RoleManager, ToRole: RoleOwner, Title: title, Body: body,
		Class: str(args, "class"), Data: map[string]any{"checkpoint_kind": kind}, IdemKey: key(workID, idem, "")})
	if err != nil {
		return nil, err
	}
	s.changed(workID)
	return map[string]any{"result": "posted", "entry": e.ID}, nil
}

// decide records a decision and answers proceed or ask by the policy.
func (s *Service) decide(w store.Work, kind, title, body, class string, important bool, idem string) (any, error) {
	if class == "" {
		class = string(ClassApproach)
		if kind == "direction" {
			class = string(ClassScope)
		}
	}
	if !ValidClass(class) {
		return nil, fmt.Errorf("class must be one of %s", classNames())
	}
	if old, ok, _ := s.Store.EntryByIdem(key(w.ID, idem, "")); ok && idem != "" {
		res, _ := old.Data["result"].(string)
		return decisionReply(res, old.ID, 0), nil
	}
	disp := ParsePolicy(w.PolicyJSON, w.Autonomy).DispositionFor(Class(class), important)
	result := "proceed"
	if disp == Ask {
		result = "ask"
	}
	e, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindDecision, FromRole: RoleManager, ToRole: RoleOwner, Title: title, Body: body, Class: class,
		Data: map[string]any{"disposition": string(disp), "result": result, "decision_kind": kind, "important": important}, IdemKey: key(w.ID, idem, "")})
	if err != nil {
		return nil, err
	}
	var qid int64
	if disp == Ask {
		q, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindOwnerQuestion, FromRole: RoleManager, ToRole: RoleOwner, Title: title, Body: body, Class: class,
			ReplyTo: e.ID, Data: map[string]any{"decision": e.ID, "context": body, "questions": []any{map[string]any{"question": title, "header": "Decision"}}},
			IdemKey: key(w.ID, idem, "#q")})
		if err != nil {
			return nil, err
		}
		qid = q.ID
	}
	s.changed(w.ID)
	return decisionReply(result, e.ID, qid), nil
}

func decisionReply(result string, entry, question int64) map[string]any {
	out := map[string]any{"result": result, "entry": entry}
	if result == "ask" {
		out["question"] = question
		out["note"] = "The policy requires the owner to decide this. It was put to them as an open question; do not act on this decision until their answer arrives as a message. Carry on with work that does not depend on it, or end your turn."
	}
	return out
}

func classNames() string {
	names := make([]string, len(Classes))
	for i, c := range Classes {
		names[i] = string(c)
	}
	return strings.Join(names, ", ")
}

// normalizeQuestions turns the questions argument into the stored shape: question, header and options.
func normalizeQuestions(v any) ([]any, error) {
	list, ok := v.([]any)
	if !ok || len(list) == 0 {
		return nil, errors.New("questions must be a non-empty list")
	}
	out := make([]any, 0, len(list))
	for _, item := range list {
		q := map[string]any{}
		switch t := item.(type) {
		case string:
			q["question"] = strings.TrimSpace(t)
		case map[string]any:
			q["question"] = strings.TrimSpace(fmt.Sprint(t["question"]))
			if h, ok := t["header"].(string); ok && h != "" {
				q["header"] = h
			}
			if opts, ok := t["options"].([]any); ok {
				var no []any
				for _, o := range opts {
					switch ot := o.(type) {
					case string:
						no = append(no, map[string]any{"label": ot})
					case map[string]any:
						m := map[string]any{"label": fmt.Sprint(ot["label"])}
						if d, ok := ot["description"].(string); ok && d != "" {
							m["description"] = d
						}
						no = append(no, m)
					}
				}
				if len(no) > 0 {
					q["options"] = no
				}
			}
			if ms, ok := t["multi_select"].(bool); ok && ms {
				q["multi_select"] = true
			}
		default:
			return nil, errors.New("each question is a string or an object with question, header and options")
		}
		if q["question"] == "" || q["question"] == "<nil>" {
			return nil, errors.New("a question has no text")
		}
		out = append(out, q)
	}
	return out, nil
}

func (s *Service) askOwner(workID string, args map[string]any, idem string) (any, error) {
	w, err := s.open(workID)
	if err != nil {
		return nil, err
	}
	qs, err := normalizeQuestions(args["questions"])
	if err != nil {
		return nil, err
	}
	class := str(args, "class")
	if class != "" && !ValidClass(class) {
		return nil, fmt.Errorf("class must be one of %s", classNames())
	}
	context := str(args, "context")
	first, _ := qs[0].(map[string]any)
	title := store.Excerpt(fmt.Sprint(first["question"]), 140)
	data := map[string]any{"questions": qs, "context": context}
	if cid, ok := args["consult_id"].(float64); ok && cid > 0 {
		if c, err := s.Store.GetEntry(int64(cid)); err != nil || c.WorkID != workID || c.Kind != KindConsult {
			return nil, fmt.Errorf("consult_id %v is not a consult of this work item", args["consult_id"])
		}
		data["consult"] = int64(cid) // the question is the manager passing a worker's consult up
	}
	e, created, err := s.appendEntry(w, store.WorkEntry{Kind: KindOwnerQuestion, FromRole: RoleManager, ToRole: RoleOwner, Title: title, Body: context, Class: class,
		Data: data, IdemKey: key(workID, idem, "")})
	if err != nil {
		return nil, err
	}
	if created {
		s.changed(workID)
	}
	return map[string]any{"status": "asked", "question": e.ID, "note": "Recorded for the owner; this returns at once. Their answer arrives later as a message that names question #" + fmt.Sprint(e.ID) + ". Carry on with work that does not depend on it, or end your turn."}, nil
}

// replyOwner is the manager's reply_owner tool: a short conversational answer to a message the owner
// sent. It is for the owner only; no session is sent it.
func (s *Service) replyOwner(workID string, args map[string]any, idem string) (any, error) {
	w, err := s.open(workID)
	if err != nil {
		return nil, err
	}
	text := str(args, "text")
	if text == "" {
		return nil, errors.New("text is required")
	}
	var replyTo int64
	if v, ok := args["reply_to"].(float64); ok && v > 0 {
		replyTo = int64(v)
		if m, err := s.Store.GetEntry(replyTo); err != nil || m.WorkID != workID {
			return nil, fmt.Errorf("reply_to %d is not an entry of this work item", replyTo)
		}
	}
	e, created, err := s.appendEntry(w, store.WorkEntry{Kind: KindPlannerReply, FromRole: RoleManager, ToRole: RoleOwner,
		Title: store.Excerpt(text, 80), Body: text, ReplyTo: replyTo, IdemKey: key(workID, idem, "")})
	if err != nil {
		return nil, err
	}
	if created {
		s.changed(workID)
	}
	return map[string]any{"status": "sent", "entry": e}, nil
}

func (s *Service) updatePlan(workID string, args map[string]any, idem string) (any, error) {
	w, err := s.open(workID)
	if err != nil {
		return nil, err
	}
	body := strings.TrimSpace(fmt.Sprint(args["body"]))
	if args["body"] == nil || body == "" {
		return nil, errors.New("body is required: the whole plan, not a diff")
	}
	note := str(args, "change_note")
	class := str(args, "change_class")
	if class == "" {
		class = string(ClassPlanRevision)
	}
	if !ValidClass(class) {
		return nil, fmt.Errorf("change_class must be one of %s", classNames())
	}
	if idem != "" {
		if old, ok, _ := s.Store.EntryByIdem(key(workID, idem, "")); ok {
			return planReply(old.Data["version"], old.Data["state"], true), nil
		}
	}
	// The same text as the newest version is not a new version.
	for _, st := range []string{store.PlanProposed, store.PlanCurrent} {
		if p, ok, _ := s.Store.PlanInState(workID, st); ok && p.Body == body {
			return planReply(p.Version, p.State, true), nil
		}
	}
	pol := ParsePolicy(w.PolicyJSON, w.Autonomy)
	state := store.PlanCurrent
	disp := pol.Disposition(Class(class))
	if w.ApprovedVersion > 0 && disp == Ask && !PRPhase(w.Phase) { // in a pull request phase submit_plan asks the owner
		state = store.PlanProposed // the plan was handed off: the owner approves this kind of change first
	}
	// A superseded proposal's approval request is withdrawn below, so remember which are open.
	staleItems, _ := s.Store.OwnerItems(workID)
	p, err := s.Store.SavePlan(workID, body, note, class, state)
	if err != nil {
		return nil, err
	}
	now := s.now()
	for _, it := range staleItems {
		if it.Kind == KindApprovalRequest {
			_, _ = s.Store.ResolveEntry(it.ID, now)
		}
	}
	if w.Phase == PhaseAwaitingApproval {
		// The plan the owner was asked to approve is gone; the manager submits the new one when ready.
		if err := s.setPhase(&w, PhasePlanning, "the plan changed while awaiting approval"); err != nil {
			return nil, err
		}
	}
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindPlanRevised, FromRole: RoleManager, ToRole: RoleOwner, Title: fmt.Sprintf("Plan version %d", p.Version),
		Body: note, Class: class, Data: map[string]any{"version": p.Version, "state": state, "disposition": string(disp), "change_class": class},
		IdemKey: key(workID, idem, "")}); err != nil {
		return nil, err
	}
	if state == store.PlanCurrent && w.ApprovedVersion > 0 && !PRPhase(w.Phase) {
		// A revision after handoff that the policy lets the manager make alone: it is the plan now, and
		// the worker is told. (A proposed one is not told until the owner approves.)
		nw, err := s.Store.UpdateWork(workID, func(x *store.Work) error { x.ApprovedVersion = p.Version; return nil })
		if err != nil {
			return nil, err
		}
		w = nw
		if err := s.tellWorkerPlan(w, p); err != nil {
			return nil, err
		}
	}
	if state == store.PlanProposed {
		if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindApprovalRequest, FromRole: RoleManager, ToRole: RoleOwner,
			Title: fmt.Sprintf("Approve plan version %d", p.Version), Body: note, Class: class,
			Data: map[string]any{"kind": "plan_revision", "version": p.Version}}); err != nil {
			return nil, err
		}
	}
	s.changed(workID)
	return planReply(p.Version, state, false), nil
}

func planReply(version, state any, duplicate bool) map[string]any {
	out := map[string]any{"version": version, "state": state}
	if state == store.PlanProposed {
		out["note"] = "This change needs the owner's approval under the current policy, so it is proposed, not current. Carry on; you will be told when it is decided."
	}
	if duplicate {
		out["unchanged"] = true
	}
	return out
}

// ErrGraphRequired is what submit_plan answers when the plan version has no graph.
const ErrGraphRequired = "grade and slice the plan with submit_plan_graph first; a small change is one piece"

func (s *Service) submitPlan(workID, idem string) (any, error) {
	w, err := s.open(workID)
	if err != nil {
		return nil, err
	}
	cur, ok, err := s.Store.PlanInState(workID, store.PlanCurrent)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("there is no plan yet: write it with update_plan first")
	}
	tweak := PRPhase(w.Phase)
	if tweak {
		if err := s.tweakRefusal(w, cur.Version); err != nil {
			return nil, err
		}
	}
	if w.ApprovedVersion == cur.Version {
		return map[string]any{"status": "ready", "version": cur.Version, "note": "This plan version is already handed off."}, nil
	}
	if _, has, err := s.Store.GetGraph(workID, cur.Version); err != nil {
		return nil, err
	} else if !has && !s.graphOptional() {
		return nil, errors.New(ErrGraphRequired)
	}
	items, _ := s.Store.OwnerItems(workID)
	for _, it := range items {
		if it.Kind == KindApprovalRequest && it.Data["kind"] == "handoff" {
			if v, _ := it.Data["version"].(float64); int(v) == cur.Version {
				return map[string]any{"status": "awaiting_approval", "version": cur.Version, "note": "Already submitted; waiting for the owner."}, nil
			}
			_, _ = s.Store.ResolveEntry(it.ID, s.now()) // a request for an older version
		}
	}
	pol := ParsePolicy(w.PolicyJSON, w.Autonomy)
	disp := pol.Disposition(ClassHandoff)
	// A plan that gives builders a skill that can change things is a risky decision too: the policy
	// for risky decisions applies besides the one for the handoff.
	refs, writeNames := s.planSkills(w, cur.Version)
	class, body := ClassHandoff, ""
	if len(writeNames) > 0 && pol.Disposition(ClassRisky) == Ask {
		disp, class, body = Ask, ClassRisky, skillsApprovalLine(writeNames)
	}
	if disp == Ask {
		data := map[string]any{"kind": "handoff", "version": cur.Version}
		if tweak {
			data["tweak"] = true // the pull request stays watched: the phase moves only when the round starts
		} else if err := s.setPhase(&w, PhaseAwaitingApproval, fmt.Sprintf("plan version %d submitted", cur.Version)); err != nil {
			return nil, err
		}
		for k, v := range s.graphEstimate(w, cur.Version) { // the owner sees the cost before approving
			data[k] = v
		}
		if len(refs) > 0 {
			data["skills"] = refs
		}
		if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindApprovalRequest, FromRole: RoleManager, ToRole: RoleOwner,
			Title: fmt.Sprintf("Approve plan version %d", cur.Version), Body: body, Class: string(class),
			Data: data, IdemKey: key(workID, idem, "")}); err != nil {
			return nil, err
		}
		s.changed(workID)
		return map[string]any{"status": "awaiting_approval", "version": cur.Version, "note": "Submitted. The owner must approve the plan before it is handed off; their decision arrives as a message."}, nil
	}
	if err := s.handoff(&w, cur.Version, fmt.Sprintf("plan version %d handed off (the policy does not require approval)", cur.Version)); err != nil {
		return nil, err
	}
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindApproval, FromRole: RoleSystem, Title: fmt.Sprintf("plan version %d", cur.Version),
		Data: map[string]any{"approved": true, "auto": true, "kind": "handoff", "version": cur.Version}}); err != nil {
		return nil, err
	}
	s.changed(workID)
	if tweak {
		return map[string]any{"status": PhaseTweaking, "version": cur.Version, "note": "Under the current policy the tweak round started without waiting for the owner, who was told. Builders make the new pieces on the pull request's branch; supervise them as before, then complete_work."}, nil
	}
	return map[string]any{"status": "ready", "version": cur.Version, "note": "Under the current policy the plan was handed off without waiting for the owner, who was told."}, nil
}

// planSkills are the skills the graph stored for a plan version lists, and the names of those that
// are not read-only.
func (s *Service) planSkills(w store.Work, version int) (refs []SkillRef, writeNames []string) {
	g, ok, _ := s.Store.GetGraph(w.ID, version)
	if !ok {
		return nil, nil
	}
	var graph factory.Graph
	if json.Unmarshal([]byte(g.GraphJSON), &graph) != nil {
		return nil, nil
	}
	refs = graphSkillRefs(graph, skillByID(s.allowedSkills(w)))
	return refs, writeSkillNames(refs)
}

// handoff records the plan version as approved and moves the work to ready, in one transaction. A
// work item whose pull request is open starts a tweak round instead (startTweak).
func (s *Service) handoff(w *store.Work, version int, note string) error {
	if PRPhase(w.Phase) {
		return s.startTweak(w, version, note)
	}
	return s.setPhaseWith(w, PhaseReady, note, func(x *store.Work) { x.ApprovedVersion = version })
}
