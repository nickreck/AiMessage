package work

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/store"
)

// SessionInfo is what the orchestrator reads of a session.
type SessionInfo struct {
	Exists  bool
	Closed  bool
	Exited  bool
	Settled bool
	// ChatID names the running conversation; it changes on every relaunch.
	ChatID string
}

// Agents is what the orchestrator does to sessions. The daemon implements it over the session
// manager; tests use a fake.
type Agents interface {
	Info(sessionID string) SessionInfo
	// Send adds a message to the session's conversation and returns its id.
	Send(sessionID, text, source string) (msgID string, err error)
	// SeenEntry reports whether the session's conversation already holds the ledger entry, in a
	// message the agent has started answering. It is how an entry the daemon sent before a restart
	// is told from one that was never sent.
	SeenEntry(sessionID string, entryID int64) bool
	// Delivered reports whether the agent has started answering that message.
	Delivered(sessionID, msgID string) bool
	// CutOff reports whether the last turn of the conversation did not finish (a restart killed it).
	CutOff(sessionID string) bool
	// LastAssistant is the newest assistant message: its id and its text.
	LastAssistant(sessionID string) (msgID, text string)
	// Resume relaunches the session on its own conversation.
	Resume(sessionID string) error
	// Restart relaunches the session on a new conversation whose first message is prompt.
	Restart(sessionID, prompt string) error
	// StartWorker creates the worker session sessionID for the work item, in its own worktree and
	// branch, with kickoff as its first message. It returns the worktree and the branch.
	StartWorker(w store.Work, plan store.WorkPlan, sessionID, kickoff string) (worktree, branch string, err error)
	// StartManager creates the manager session recorded on the work item, which has none yet (the
	// daemon stopped between saving the work item and creating it).
	StartManager(w store.Work) error
	// Summary describes what a session's branch holds (git log and diff stat), for a bootstrap.
	Summary(sessionID string) string
	// Close closes a session by the normal close path (worktree removed unless it holds work;
	// branch and pull request left alone).
	Close(sessionID string) error
	// BudgetWarning is the current budget warning, or "" when starting more work is fine.
	BudgetWarning() string
	// Fingerprint reduces the state of a session's worktree (HEAD, status and diff) to one comparable
	// value for the loop guard; "" when it cannot be read.
	Fingerprint(sessionID string) string
	// Interrupt stops the session's turn in progress without ending its conversation.
	Interrupt(sessionID string) error
	// Cost is what the work item's sessions have cost together, for the cost cap.
	Cost(workID string) CostReading
	// SessionModel is the model a session was created with; "" when it is not known.
	SessionModel(sessionID string) string
	// The methods below serve work items that run a plan graph (see exec.go).
	GraphAgents
}

// Options configures an Orchestrator.
type Options struct {
	Store   store.API
	Service *Service
	Agents  Agents
	// Tick drives the periodic reconcile, the correctness path; the daemon feeds it every 5 seconds.
	Tick <-chan time.Time
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// LoopRounds is the loop guard's limit (work_loop_rounds), read on every reconcile so a setting
	// change applies at once; nil or 0 turns the guard off.
	LoopRounds func() int
	// CostCap is the default cost cap in micro-dollars (work_cost_cap_usd); nil or 0 means none. A
	// work item's own cap wins.
	CostCap func() int64
	// CostEvery is how often a work item's cost is summed for the cap (summing reads every usage
	// event); nil means costEvery.
	CostEvery func() time.Duration
	// Backoff is the wait after a number of failed sends or relaunches in a row; nil means
	// DefaultBackoff with jitter. Tests give it a function returning 0.
	Backoff func(failures int) time.Duration
	// MaxBuilders is work_max_builders: how many builders of one work item run at once; nil means 3.
	MaxBuilders func() int
	// ConsultLimit is work_consult_limit: how many consults one piece's builder may send before
	// the piece goes to a stronger builder; nil means 4.
	ConsultLimit func() int
	// ReviewRounds is how many times the planner may send a piece back after a review before the
	// piece fails for the owner to decide; nil or 0 means 3.
	ReviewRounds func() int
	// Reviewer is the model and effort of the built-in reviewers; nil means sonnet and medium (the
	// only way it is not nil is a test). A piece's reviewer may run on another
	// model its routing script or planner chose (see reviewerChoice).
	Reviewer func() (model, effort string)
}

// costEvery is how often a work item's cost is summed for the cap: summing reads every usage event.
const costEvery = 30 * time.Second

// maxFailures is how many relaunches in a row (without the session ever settling) the
// orchestrator attempts before it stops and tells the owner.
const maxFailures = 4

// Orchestrator drives every open work item: one goroutine per item runs an idempotent reconcile
// that reads only the database and the live session state. The 5 second tick is what guarantees
// progress; events and API calls only make it prompt, because the event bus can drop events.
type Orchestrator struct {
	o Options

	mu      sync.Mutex
	workers map[string]*worker
	states  map[string]*runState
	wg      sync.WaitGroup
}

type worker struct {
	trigger chan struct{}
	stop    chan struct{}
}

// agentState is what reconciling remembers of one session (the manager or the worker).
type agentState struct {
	// sent maps an entry to the message that carried it into the current conversation.
	sent map[int64]sentMsg
	// resumedFor is the conversation the "resumed" message was handled for.
	resumedFor string
	// skipResumed suppresses it for a conversation that started from a bootstrap or a kickoff.
	skipResumed bool
	retried     bool
	failures    int
	gaveUp      bool
	// lastErr is why the last relaunch failed, for the owner.
	lastErr string
	// nextTry is the earliest time of the next relaunch attempt (backoff).
	nextTry time.Time
	// stallGen numbers the notices to the owner about this session in this run of the daemon, so a
	// restart (generation 0 again) finds the notice it already wrote and does not repeat it, while a
	// later incident in the same run gets a notice of its own.
	stallGen int
	// sendFails counts sends that failed in a row; nextSend is when to try again; sendStalled
	// says the owner was told.
	sendFails   int
	nextSend    time.Time
	sendStalled bool
	// rs is the work item's run state, for the health counters.
	rs *runState
}

// runState is what one work item's reconciling remembers in memory. Nothing here is needed for
// correctness after a restart: the database and the sessions say what is left to do.
type runState struct {
	mgr, wrk agentState
	// startFails counts failed attempts to start the worker; startGaveUp stops them.
	startFails  int
	startGaveUp bool
	startNext   time.Time
	// mgrStartFails, mgrStartNext and mgrStartGaveUp are the retries of creating the manager when
	// it was never created.
	mgrStartFails  int
	mgrStartNext   time.Time
	mgrStartGaveUp bool
	// resumeSeeded and resumeID track the owner's resumes after a pause: the newest one seen. A newer
	// one means both agents get a "resumed" message (once). kickMgr and kickWrk say one is owed.
	resumeSeeded     bool
	resumeID         int64
	kickMgr, kickWrk bool
	// lastCost is when the cost was last summed for the cap.
	lastCost time.Time
	// health counts what happened since the daemon started, for GET /v1/work/{id}.
	hm                          sync.Mutex
	restarts, sendFails, panics int
	// anomalies counts inconsistencies the invariant check found since the daemon started.
	anomalies     int
	lastReconcile time.Time
	// run serializes reconciles of one work item (its goroutine and a synchronous Reconcile).
	run sync.Mutex
	// pieces is what reconciling remembers of each piece's builder (plan graphs).
	pieces map[string]*pieceRun
	// swept are the builder sessions known to be closed.
	swept map[string]bool
	// intReady says the integration worktree was verified since the daemon started; intFails,
	// intNext and intGaveUp are the retries of preparing it.
	intReady, intGaveUp bool
	intFails            int
	intNext             time.Time
	// extraReady are the extra projects whose integration worktrees were verified since the daemon
	// started, by the name pieces give them.
	extraReady map[string]bool
	// syncFails and syncNext are the retries of bringing the branch up to date before a tweak round;
	// pushFails and pushNext those of pushing a finished round to the pull request.
	syncFails, pushFails int
	syncNext, pushNext   time.Time
}

// pieceRun is what reconciling remembers of one piece's builder.
type pieceRun struct {
	as agentState
	// rv is the piece's reviewer session; rvStartFails, rvStartNext and rvStartGaveUp are the
	// retries of creating it, rvRefreshFails and rvRefreshNext those of refreshing its checkout
	// before a round.
	rv             agentState
	rvStartFails   int
	rvStartNext    time.Time
	rvStartGaveUp  bool
	rvRefreshFails int
	rvRefreshNext  time.Time
	// startFails, startNext and startGaveUp are the retries of creating its session; mergeFails and
	// mergeNext those of merging it (an error, not a conflict).
	startFails  int
	startNext   time.Time
	startGaveUp bool
	mergeFails  int
	mergeNext   time.Time
	mergeStall  bool
	// mergeChecked says the merged commit was confirmed to be in the integration branch.
	mergeChecked bool
}

// integrationReady says the integration worktree of a project (as pieces name it) was verified
// since the daemon started.
func (st *runState) integrationReady(repo string) bool {
	if repo == "" {
		return st.intReady
	}
	return st.extraReady[repo]
}

func (st *runState) piece(id string) *pieceRun {
	if st.pieces == nil {
		st.pieces = map[string]*pieceRun{}
	}
	p := st.pieces[id]
	if p == nil {
		p = &pieceRun{as: agentState{sent: map[int64]sentMsg{}, rs: st}, rv: agentState{sent: map[int64]sentMsg{}, rs: st}}
		st.pieces[id] = p
	}
	return p
}

type sentMsg struct{ chat, msgID string }

// NewOrchestrator builds an orchestrator; call Run to start it.
func NewOrchestrator(o Options) *Orchestrator {
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Orchestrator{o: o, workers: map[string]*worker{}, states: map[string]*runState{}}
}

// Run supervises the work items until quit closes: each tick it makes sure every open item has a
// goroutine and asks each to reconcile, and it stops the goroutines of items that closed. Before
// the first tick it raises the quality bar of open items stored below the strictest.
func (o *Orchestrator) Run(quit <-chan struct{}) {
	if o.o.Service != nil {
		o.o.Service.RaiseQualityBars()
	}
	o.sync()
	for {
		select {
		case <-quit:
			o.stopAll()
			return
		case <-o.o.Tick:
			o.sync()
			o.mu.Lock()
			for _, w := range o.workers {
				w.poke()
			}
			o.mu.Unlock()
		}
	}
}

// Wait blocks until every worker goroutine has exited; call it after quit closed.
func (o *Orchestrator) Wait() { o.wg.Wait() }

func (w *worker) poke() {
	select {
	case w.trigger <- struct{}{}:
	default: // one is already queued: triggers coalesce
	}
}

// sync starts a goroutine for each open work item and stops those whose item closed, closing their
// master if it is still open.
func (o *Orchestrator) sync() {
	for _, id := range o.syncWorkers() {
		if w, err := o.o.Store.GetWork(id); err == nil && (w.Closed || w.Phase == PhaseCancelled) {
			o.closeRoundSessions(w)
			o.closeMaster(w)
		}
	}
}

// syncWorkers is sync's bookkeeping under the lock; it returns the items whose goroutine it stopped.
func (o *Orchestrator) syncWorkers() []string {
	items, err := o.o.Store.ListWork(false)
	if err != nil {
		return nil
	}
	open := map[string]bool{}
	var ended []string
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, w := range items {
		open[w.ID] = true
		if o.workers[w.ID] != nil {
			continue
		}
		wk := &worker{trigger: make(chan struct{}, 1), stop: make(chan struct{})}
		o.workers[w.ID] = wk
		o.wg.Add(1)
		go func(id string) {
			defer o.wg.Done()
			for {
				select {
				case <-wk.stop:
					return
				case <-wk.trigger:
					o.Reconcile(id)
				}
			}
		}(w.ID)
		wk.poke() // the first reconcile does not wait for the next tick
	}
	for id, wk := range o.workers {
		if !open[id] {
			close(wk.stop)
			delete(o.workers, id)
			delete(o.states, id)
			ended = append(ended, id)
		}
	}
	return ended
}

func (o *Orchestrator) stopAll() {
	o.mu.Lock()
	defer o.mu.Unlock()
	for id, wk := range o.workers {
		close(wk.stop)
		delete(o.workers, id)
	}
}

// Wake asks for a reconcile of one work item soon. It is a hint: a missed wake is covered by the tick.
func (o *Orchestrator) Wake(workID string) {
	o.mu.Lock()
	wk := o.workers[workID]
	o.mu.Unlock()
	if wk != nil {
		wk.poke()
		return
	}
	// A new item gets its goroutine on the next sync; do it now so the first reconcile is prompt.
	o.sync()
}

// stateFor is the in-memory state of a work item's reconciling.
func (o *Orchestrator) stateFor(workID string) *runState {
	o.mu.Lock()
	defer o.mu.Unlock()
	st := o.states[workID]
	if st == nil {
		st = &runState{mgr: agentState{sent: map[int64]sentMsg{}}, wrk: agentState{sent: map[int64]sentMsg{}}}
		st.mgr.rs, st.wrk.rs = st, st
		o.states[workID] = st
	}
	return st
}

// Reconcile runs one reconcile of a work item and returns when it is done. The work item's
// goroutine calls it; so do tests and callers that need the effect before they return. Reconciles
// of one item never overlap.
func (o *Orchestrator) Reconcile(workID string) {
	st := o.stateFor(workID)
	st.run.Lock()
	defer st.run.Unlock()
	defer o.recoverReconcile(workID, st)
	st.hm.Lock()
	st.lastReconcile = o.o.Now()
	st.hm.Unlock()
	o.reconcile(workID, st)
}

// recoverReconcile keeps a panic in one work item's reconcile from taking down the others or the
// daemon: it is logged, counted and, once per kind of panic, written to the ledger as a stalled
// entry for the owner. The next tick reconciles the item again.
func (o *Orchestrator) recoverReconcile(workID string, st *runState) {
	r := recover()
	if r == nil {
		return
	}
	msg := fmt.Sprint(r)
	slog.Error("work: reconcile panicked", "work", workID, "panic", msg, "stack", string(debug.Stack()))
	st.hm.Lock()
	st.panics++
	st.hm.Unlock()
	if o.o.Service != nil {
		sum := sha256.Sum256([]byte(msg))
		_, _, _ = o.o.Service.Record(workID, store.WorkEntry{Kind: KindStalled, FromRole: RoleSystem, ToRole: RoleOwner, Title: "The work item hit an internal error",
			Body:    "Looking after this work item failed with an internal error: " + store.Excerpt(msg, 300) + ". Other work is not affected. The daemon will try again; if it keeps failing, check the daemon log.",
			Data:    map[string]any{"cause": "panic", "panic": store.Excerpt(msg, 300)},
			IdemKey: fmt.Sprintf("stalled:panic:%s:%s", workID, hex.EncodeToString(sum[:6]))})
	}
}

// Health reports the counters of one work item's reconciling (since the daemon started).
func (o *Orchestrator) Health(workID string) Health {
	o.mu.Lock()
	st := o.states[workID]
	o.mu.Unlock()
	if st == nil {
		return Health{}
	}
	st.hm.Lock()
	defer st.hm.Unlock()
	h := Health{Restarts: st.restarts, SendFailures: st.sendFails, Panics: st.panics, Anomalies: st.anomalies}
	if !st.lastReconcile.IsZero() {
		t := st.lastReconcile
		h.LastReconcileAt = &t
	}
	return h
}

func (st *runState) count(counter *int) {
	st.hm.Lock()
	*counter++
	st.hm.Unlock()
}

// closedNow reads the work item afresh and reports whether it was closed or cancelled since the
// reconcile began. A reconcile works on a snapshot taken at its start, so before it creates a session
// or touches git it asks again: the owner may have cancelled in between.
func (o *Orchestrator) closedNow(workID string) bool {
	w, err := o.o.Store.GetWork(workID)
	return err != nil || w.Closed || w.Phase == PhaseCancelled
}

// runnableNow is closedNow that also holds back new sessions while the work is paused.
func (o *Orchestrator) runnableNow(workID string) bool {
	w, err := o.o.Store.GetWork(workID)
	return err == nil && !w.Closed && w.Phase != PhaseCancelled && !w.Paused
}

// closeSpawned closes a session that was created for a work item that closed while it was being
// created. Nothing else would ever find it: the cancel's teardown ran before it existed, and a closed
// item is no longer reconciled.
func (o *Orchestrator) closeSpawned(w store.Work, session string) {
	slog.Info("work: closing a session created while its work item was being closed", "work", w.ID, "session", session)
	if err := o.o.Agents.Close(session); err != nil {
		slog.Warn("work: closing a session created while its work item was being closed", "work", w.ID, "session", session, "err", err)
	}
}

// KickoffKey is the idempotency key of a work item's kickoff entry.
func KickoffKey(workID string) string { return "kickoff:" + workID }

// reconcile is the idempotent step: it reads the work item, the ledger and the sessions, and does
// whatever is still undone. Calling it twice in a row changes nothing the second time.
func (o *Orchestrator) reconcile(workID string, st *runState) {
	w, err := o.o.Store.GetWork(workID)
	if err != nil {
		return
	}
	if w.Closed || w.Phase == PhaseCancelled {
		o.closeRoundSessions(w)
		o.closeMaster(w)
		return
	}
	if w.Phase == PhaseDone {
		o.finish(w, st)
		return
	}
	if w.Paused || w.ManagerSession == "" {
		return
	}
	if o.loopCheck(w) || o.costCheck(w, st) {
		return // the work was paused
	}
	o.noteResume(w, st)
	mgr := o.o.Agents.Info(w.ManagerSession)
	if !mgr.Exists {
		o.startManager(w, st)
		return
	}
	if mgr.Closed {
		// Closed by hand: not a crash. The work is paused and the owner decides what it becomes.
		o.sessionClosed(w, RoleManager, w.ManagerSession)
		return
	}
	if mgr.Exited {
		o.handleExit(w, RoleManager, w.ManagerSession, &st.mgr)
		return
	}
	if mgr.Settled {
		st.mgr.failures, st.mgr.retried, st.mgr.gaveUp = 0, false, false
	}
	// A conversation we have not seen (the first look after a start, or a relaunch): forget what we
	// sent into an old one, and tell a manager that was already working what happened.
	if st.mgr.resumedFor != mgr.ChatID {
		st.mgr.resumedFor = mgr.ChatID
		for id, sm := range st.mgr.sent {
			if sm.chat != mgr.ChatID {
				delete(st.mgr.sent, id)
			}
		}
		if st.mgr.skipResumed {
			st.mgr.skipResumed = false
		} else if o.kickoffDelivered(workID) {
			o.sendResumed(w, mgr, false)
			st.kickMgr = false // that message says it all
		}
	}
	if st.kickMgr {
		st.kickMgr = false
		if o.kickoffDelivered(workID) {
			o.sendResumed(w, mgr, true)
		}
	}
	o.deliver(w, RoleManager, w.ManagerSession, mgr, &st.mgr, "")
	if PRPhase(w.Phase) {
		return // the pull request is open: the master only talks to the owner; nothing is built
	}
	o.nudge(w, mgr)
	o.consultNudge(w, mgr)
	if !o.reconcileGraph(w, st) {
		o.reconcileWorker(w, st)
	}
}

// startManager deals with a work item whose manager session does not exist. If the kickoff never
// reached it, it never ran (the daemon stopped between saving the work item and creating the
// session): create it, with the same retry and report as a worker. If the kickoff did reach it, it
// ran and was removed, which is not ours to undo: the work pauses and the owner decides.
func (o *Orchestrator) startManager(w store.Work, st *runState) {
	if o.kickoffDelivered(w.ID) {
		o.sessionClosed(w, RoleManager, w.ManagerSession)
		return
	}
	if o.o.Service == nil || st.mgrStartGaveUp || o.o.Now().Before(st.mgrStartNext) || !o.runnableNow(w.ID) {
		return
	}
	if err := o.o.Agents.StartManager(w); err != nil {
		slog.Warn("work: starting the manager", "work", w.ID, "err", err)
		st.mgrStartFails++
		st.mgrStartNext = o.o.Now().Add(o.backoff(st.mgrStartFails))
		if st.mgrStartFails >= maxFailures && !st.mgrStartGaveUp {
			st.mgrStartGaveUp = true
			_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindStalled, FromRole: RoleSystem, ToRole: RoleOwner, Title: "The manager could not be started",
				Body: "Starting the manager failed " + fmt.Sprint(st.mgrStartFails) + " times: " + err.Error(), IdemKey: "stalled:startmanager:" + w.ID})
		}
		return
	}
	st.mgrStartFails = 0
	o.o.Service.SessionStarted(w.ID, w.ManagerSession, RoleManager, "", "", "") // once: the daemon may have written it already
	st.mgr.sent = map[int64]sentMsg{}
	st.mgr.skipResumed = true // its first message is the kickoff
	if o.o.Service != nil {
		o.o.Service.changed(w.ID)
	}
}

// loopCheck runs the loop guard for an implementing work item. When it trips, the work is paused
// (by the service) and both agents' turns are interrupted: a loop of messages must stop now, not
// at the end of the turn. It reports whether it tripped.
func (o *Orchestrator) loopCheck(w store.Work) bool {
	limit := 0
	if o.o.LoopRounds != nil {
		limit = o.o.LoopRounds()
	}
	if limit <= 0 || o.o.Service == nil || (w.WorkerSession == "" && w.IntegrationBranch == "") || !buildPhase(w.Phase) {
		return false
	}
	fp := func() string { return o.o.Agents.Fingerprint(w.WorkerSession) }
	if w.IntegrationBranch != "" {
		fp = func() string { return o.combinedFingerprint(w) }
	}
	_, tripped, err := o.o.Service.LoopObserve(w.ID, limit, fp)
	if err != nil {
		slog.Debug("work: loop guard", "work", w.ID, "err", err)
		return false
	}
	if tripped {
		o.interruptBoth(w)
	}
	return tripped
}

// costCheck compares the work item's cost with its cap, at most every costEvery. At the cap the
// work is paused by the service and both agents' turns are interrupted. It reports whether it paused.
func (o *Orchestrator) costCheck(w store.Work, st *runState) bool {
	var def int64
	if o.o.CostCap != nil {
		def = o.o.CostCap()
	}
	if o.o.Service == nil || EffectiveCap(w, def) <= 0 {
		return false
	}
	now := o.o.Now()
	every := costEvery
	if o.o.CostEvery != nil {
		every = o.o.CostEvery()
	}
	if !st.lastCost.IsZero() && now.Sub(st.lastCost) < every {
		return false
	}
	st.lastCost = now
	paused, err := o.o.Service.CostCheck(w.ID, def, o.o.Agents.Cost(w.ID))
	if err != nil {
		slog.Debug("work: cost cap", "work", w.ID, "err", err)
		return false
	}
	if paused {
		o.interruptBoth(w)
	}
	return paused
}

// interruptBoth stops the turn in progress of the manager and the worker. Pausing does it so a
// paused work item does not keep spending while the owner decides.
func (o *Orchestrator) interruptBoth(w store.Work) {
	for _, sid := range append(append([]string{w.ManagerSession, w.WorkerSession}, o.builderSessions(w)...), o.reviewerSessions(w)...) {
		if sid == "" {
			continue
		}
		if err := o.o.Agents.Interrupt(sid); err != nil {
			slog.Debug("work: interrupting a session", "work", w.ID, "session", sid, "err", err)
		}
	}
}

func (o *Orchestrator) kickoffDelivered(workID string) bool {
	e, ok, _ := o.o.Store.EntryByIdem(KickoffKey(workID))
	return ok && e.DeliveredAt != nil
}

// sendResumed tells a manager whose conversation was restored what is open, and to carry on if its
// last turn was cut off. It is not a ledger entry: it is a statement of fact about now.
func (o *Orchestrator) sendResumed(w store.Work, mgr SessionInfo, afterPaused bool) {
	items, _ := o.o.Store.OwnerItems(w.ID)
	open := make([]OpenItem, 0, len(items))
	for _, it := range items {
		open = append(open, OpenItem{ID: it.ID, Kind: it.Kind, Title: it.Title})
	}
	if cs, _ := o.o.Store.OpenConsults(w.ID); len(cs) > 0 {
		for _, c := range cs {
			open = append(open, OpenItem{ID: c.ID, Kind: "consult from the worker (answer with answer_worker)", Title: c.Title})
		}
	}
	text := ResumedMessage(open, o.o.Agents.CutOff(w.ManagerSession))
	if afterPaused {
		text = afterPause(text)
	}
	var plan *store.WorkPlan
	if p, ok, _ := o.o.Store.PlanInState(w.ID, store.PlanCurrent); ok {
		plan = &p
	}
	text += "\n\n" + ManagerStateText(w, ParsePolicy(w.PolicyJSON, w.Autonomy), plan)
	if _, err := o.o.Agents.Send(w.ManagerSession, text, RoleSystem); err != nil {
		slog.Debug("work: resumed message not sent", "work", w.ID, "err", err)
	}
}

// noteResume notices that the owner resumed a paused work item and owes both agents a "resumed"
// message: the pause interrupted their turns. The first look after a start only records the newest
// resume (a restart sends its own message), so every resume is acted on once and a repeat does nothing.
func (o *Orchestrator) noteResume(w store.Work, st *runState) {
	phases, err := o.o.Store.EntriesOfKind(w.ID, KindPhase)
	if err != nil {
		return
	}
	var latest int64
	for _, e := range phases {
		if paused, ok := e.Data["paused"].(bool); ok && !paused && e.ID > latest {
			latest = e.ID
		}
	}
	if !st.resumeSeeded {
		st.resumeSeeded, st.resumeID = true, latest
		return
	}
	if latest > st.resumeID {
		st.resumeID = latest
		st.kickMgr, st.kickWrk = true, w.WorkerSession != "" || w.IntegrationBranch != ""
	}
}

// SourceOf is the message source an entry is delivered under.
func SourceOf(e store.WorkEntry) string {
	switch e.FromRole {
	case RoleOwner, RoleManager, RoleWorker, RoleReviewer:
		return e.FromRole
	}
	return RoleSystem
}

// deliver sends every undelivered entry addressed to the role and marks an entry delivered only
// once the conversation shows the agent has started answering the message that carried it. A
// consult's answer is held back while the worker's call is still waiting for it in-band.
func (o *Orchestrator) deliver(w store.Work, role, session string, info SessionInfo, as *agentState, piece string) {
	var keep func(store.WorkEntry) bool
	if piece != "" { // a builder gets what is addressed to its piece, and nothing of the others'
		keep = func(e store.WorkEntry) bool { p, _ := e.Data["piece"].(string); return p == piece }
	}
	o.deliverTo(w, role, session, info, as, keep)
}

// deliverTo is deliver for the entries keep accepts (nil accepts all).
func (o *Orchestrator) deliverTo(w store.Work, role, session string, info SessionInfo, as *agentState, keep func(store.WorkEntry) bool) {
	pending, err := o.o.Store.PendingDelivery(w.ID, role)
	if err != nil {
		return
	}
	if keep != nil {
		mine := pending[:0:0]
		for _, e := range pending {
			if keep(e) {
				mine = append(mine, e)
			}
		}
		pending = mine
	}
	if o.o.Now().Before(as.nextSend) {
		return // a send failed a moment ago: wait before trying again
	}
	changed := false
	for _, e := range pending {
		if s, ok := as.sent[e.ID]; ok && s.chat == info.ChatID {
			if !o.o.Agents.Delivered(session, s.msgID) {
				continue // in flight: wait for the agent to pick it up
			}
			if won, _ := o.o.Store.ClaimDelivery(e.ID, o.o.Now()); won {
				changed = true
			}
			delete(as.sent, e.ID)
			continue
		}
		if o.o.Service != nil && !o.o.Service.Deliverable(e) {
			continue
		}
		if o.o.Agents.SeenEntry(session, e.ID) {
			// Sent before a restart that lost the memory of it, and the agent has it: delivered.
			if won, _ := o.o.Store.ClaimDelivery(e.ID, o.o.Now()); won {
				changed = true
			}
			continue
		}
		msgID, err := o.o.Agents.Send(session, EntryText(e), SourceOf(e))
		if err != nil {
			o.sendFailed(w, role, session, err, as) // the session went away; try again after a delay
			return
		}
		as.sendFails = 0
		as.sent[e.ID] = sentMsg{chat: info.ChatID, msgID: msgID}
	}
	if changed && o.o.Service != nil {
		o.o.Service.changed(w.ID)
	}
}

// sendFailed records a failed send: the next try waits with growing, jittered delays, and after
// maxSendFailures in a row the owner is told once (the retries go on at the longest delay).
func (o *Orchestrator) sendFailed(w store.Work, role, session string, err error, as *agentState) {
	as.sendFails++
	if as.rs != nil {
		as.rs.count(&as.rs.sendFails)
	}
	as.nextSend = o.o.Now().Add(o.backoff(as.sendFails))
	slog.Debug("work: a message could not be sent", "work", w.ID, "role", role, "failures", as.sendFails, "err", err)
	if as.sendFails >= maxSendFailures && !as.sendStalled && o.o.Service != nil {
		as.sendStalled = true
		_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindStalled, FromRole: RoleSystem, ToRole: RoleOwner, Title: "Messages to the " + role + " cannot be delivered",
			Body:    fmt.Sprintf("Sending to the %s session failed %d times in a row (last error: %s). The daemon keeps trying about once a minute.", role, as.sendFails, store.Excerpt(err.Error(), 200)),
			Data:    map[string]any{"cause": "send", "role": role},
			IdemKey: fmt.Sprintf("stalled:send:%s:%s:%d", w.ID, session, as.stallGen)})
		as.stallGen++
	}
}

// backoff is the delay after the given number of failures in a row.
func (o *Orchestrator) backoff(failures int) time.Duration {
	if o.o.Backoff != nil {
		return o.o.Backoff(failures)
	}
	return DefaultBackoff(failures, nil)
}

// nudge reminds a manager that ended its turn on a question in chat text, which the owner never
// sees, to use ask_owner. At most once per message: the ledger entry's key is the message id.
func (o *Orchestrator) nudge(w store.Work, mgr SessionInfo) {
	if !mgr.Settled || w.Phase != PhasePlanning {
		return
	}
	if pending, _ := o.o.Store.PendingDelivery(w.ID, RoleManager); len(pending) > 0 {
		return
	}
	if items, _ := o.o.Store.OwnerItems(w.ID); len(items) > 0 {
		return
	}
	msgID, text := o.o.Agents.LastAssistant(w.ManagerSession)
	if msgID == "" || !strings.HasSuffix(strings.TrimSpace(text), "?") {
		return
	}
	_, created, err := o.o.Store.AppendEntry(store.WorkEntry{WorkID: w.ID, At: o.o.Now(), Kind: KindDirective, FromRole: RoleSystem, ToRole: RoleManager,
		Title:   "Reminder: questions go through ask_owner",
		Body:    "You ended your turn with a question in chat text. The owner does not see chat text. If you need an answer from them, call ask_owner; otherwise decide as your autonomy policy allows and carry on.",
		IdemKey: "nudge:" + w.ID + ":" + msgID})
	if err == nil && created && o.o.Service != nil {
		o.o.Service.changed(w.ID)
	}
}

// consultNudge deals with a manager that ended its turn while a consult it was given is still
// open and not passed on to the owner: it answered in chat text, which reaches nobody. It gets one
// nudge to use answer_worker; if its next turn ends the same way the work is marked stalled and
// the owner is told.
func (o *Orchestrator) consultNudge(w store.Work, mgr SessionInfo) {
	if !mgr.Settled || !buildPhase(w.Phase) || o.o.Service == nil {
		return
	}
	if pending, _ := o.o.Store.PendingDelivery(w.ID, RoleManager); len(pending) > 0 {
		return
	}
	consults, _ := o.o.Store.OpenConsults(w.ID)
	if len(consults) == 0 {
		return
	}
	msgID, _ := o.o.Agents.LastAssistant(w.ManagerSession)
	if msgID == "" {
		return // the newest word is not the manager's: it has not answered since
	}
	questions, _ := o.o.Store.EntriesOfKind(w.ID, KindOwnerQuestion)
	for _, c := range consults {
		if c.DeliveredAt == nil {
			continue
		}
		escalated := false
		for _, q := range questions {
			if cid, _ := q.Data["consult"].(float64); int64(cid) == c.ID && q.ResolvedAt == nil {
				escalated = true // with the owner: the manager is waiting for them
			}
		}
		if escalated {
			continue
		}
		nudgeKey := fmt.Sprintf("consultnudge:%d", c.ID)
		n, ok, _ := o.o.Store.EntryByIdem(nudgeKey)
		if !ok {
			_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindDirective, FromRole: RoleSystem, ToRole: RoleManager,
				Title: fmt.Sprintf("Reminder: answer consult #%d with answer_worker", c.ID),
				Body: fmt.Sprintf("You ended your turn without answering the worker's consult #%d. A reply in chat text reaches nobody. Call answer_worker(consult_id=%d, answer=...). "+
					"If the decision is beyond your authority under the autonomy policy, put it to the owner with ask_owner (consult_id=%d).", c.ID, c.ID, c.ID),
				Data: map[string]any{"consult": c.ID, "after": msgID}, IdemKey: nudgeKey})
			continue
		}
		if n.DeliveredAt == nil {
			continue // the nudge has not reached the manager yet
		}
		if after, _ := n.Data["after"].(string); msgID != after {
			_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindStalled, FromRole: RoleSystem, ToRole: RoleOwner,
				Title: "The manager is not answering the worker",
				Body: fmt.Sprintf("The worker's consult #%d (%s) is still unanswered: the manager ended two turns without calling answer_worker. Message the manager, or answer it yourself by telling the manager what to say.",
					c.ID, store.Excerpt(c.Body, 200)),
				Data: map[string]any{"consult": c.ID}, IdemKey: fmt.Sprintf("stalled:consult:%d", c.ID)})
		}
	}
}

// sessionClosed hands a session closed by hand to the work item: it pauses and asks the owner.
func (o *Orchestrator) sessionClosed(w store.Work, role, session string) {
	if o.o.Service == nil {
		return
	}
	if err := o.o.Service.SessionClosed(w.ID, role, session); err != nil {
		slog.Debug("work: recording a closed session", "work", w.ID, "err", err)
	}
}

// removeIntegrations removes the integration worktree of every project of the work item. The
// branch of a project with a pull request stays; another project's branch is deleted when it holds
// no commits (a project with no merged piece gets no pull request).
func (o *Orchestrator) removeIntegrations(w store.Work) {
	prs := map[string]bool{}
	if o.o.Service != nil {
		for _, d := range o.o.Service.PRDeliverables(w.ID) {
			prs[d.Repo] = true
		}
	}
	for _, repo := range PieceRepoNames(w) {
		remove := o.o.Agents.DropIntegration
		if prs[repo] {
			remove = o.o.Agents.RemoveIntegration
		}
		if err := remove(w, repo); err != nil {
			slog.Debug("work: removing an integration worktree", "work", w.ID, "repo", repo, "err", err)
		}
	}
}

// finish takes a completed work item to its open pull request: once the draft pull request is
// recorded (and a finished tweak round pushed to it), the builders, the reviewers and the single
// worker are closed by the normal close path (their branches stay), the integration worktree is
// removed and the phase moves to pr_open. The master stays until the work closes (closeMaster).
func (o *Orchestrator) finish(w store.Work, st *runState) {
	if !o.shipGate(w) || !o.shipRound(w, st) {
		return // the pull request is not open or up to date yet: the branch and the work stay until it is
	}
	for _, sid := range append(append([]string{w.WorkerSession}, o.builderSessions(w)...), o.reviewerSessions(w)...) {
		if sid == "" {
			continue
		}
		if err := o.o.Agents.Close(sid); err != nil {
			slog.Debug("work: closing a session of a completed item", "work", w.ID, "session", sid, "err", err)
		}
	}
	if w.IntegrationBranch != "" {
		o.removeIntegrations(w)
		st.intReady, st.extraReady = false, nil // a tweak round attaches them again
	}
	if o.o.Service != nil {
		if err := o.o.Service.PROpened(w.ID); err != nil {
			slog.Debug("work: moving a completed item to its open pull request", "work", w.ID, "err", err)
		}
	}
}

// closeMaster closes the master of a closed work item if it is still open: it outlives done, so the
// merge, a close without merging or a cancel ends it here (the daemon's cancel closes it too, and a
// daemon restart sweeps the sessions of closed work). The news that its pull request was merged or
// closed is put into its conversation first, so its transcript ends with why it stopped; it counts as
// delivered, since the master will never answer it. Nothing else is sent to a closed work's master.
func (o *Orchestrator) closeMaster(w store.Work) {
	if w.ManagerSession == "" {
		return
	}
	if info := o.o.Agents.Info(w.ManagerSession); !info.Exists || info.Closed {
		return
	}
	pending, _ := o.o.Store.PendingDelivery(w.ID, RoleManager)
	for _, e := range pending {
		if e.Kind != KindPRMerged && e.Kind != KindPRClosed {
			continue
		}
		if _, err := o.o.Agents.Send(w.ManagerSession, EntryText(e), SourceOf(e)); err != nil {
			slog.Debug("work: telling a closing master", "work", w.ID, "entry", e.ID, "err", err)
			break
		}
		_, _ = o.o.Store.ClaimDelivery(e.ID, o.o.Now())
	}
	if err := o.o.Agents.Close(w.ManagerSession); err != nil {
		slog.Warn("work: closing the master of a closed item", "work", w.ID, "session", w.ManagerSession, "err", err)
	}
}

// reconcileWorker starts the worker of a ready work item (once, whoever asks), then drives it the
// way the manager is driven: deliveries, a relaunch after an exit, the resumed message after a
// restart, and the idle notice.
func (o *Orchestrator) reconcileWorker(w store.Work, st *runState) {
	if o.o.Service == nil {
		return
	}
	if w.WorkerSession == "" {
		if w.Phase != PhaseReady || st.startGaveUp {
			return
		}
		if !o.o.Service.BudgetGate(w, o.o.Agents.BudgetWarning()) {
			return // the owner is asked; their approval wakes this again
		}
		var claimed bool
		var err error
		w, claimed, err = o.o.Service.ClaimWorker(w.ID, id.New())
		if err != nil || !claimed {
			return
		}
	}
	if w.Phase != PhaseImplementing && w.Phase != PhaseVerifying {
		return
	}
	wi := o.o.Agents.Info(w.WorkerSession)
	if !wi.Exists {
		if _, started, _ := o.o.Store.EntryByIdem("workerstarted:" + w.WorkerSession); started {
			o.sessionClosed(w, RoleWorker, w.WorkerSession) // it ran and was removed: not ours to recreate
			return
		}
		o.startWorker(w, st)
		return
	}
	if wi.Closed {
		o.sessionClosed(w, RoleWorker, w.WorkerSession)
		return
	}
	if wi.Exited {
		o.handleExit(w, RoleWorker, w.WorkerSession, &st.wrk)
		return
	}
	if wi.Settled {
		st.wrk.failures, st.wrk.retried, st.wrk.gaveUp = 0, false, false
	}
	if st.wrk.resumedFor != wi.ChatID {
		st.wrk.resumedFor = wi.ChatID
		for id, sm := range st.wrk.sent {
			if sm.chat != wi.ChatID {
				delete(st.wrk.sent, id)
			}
		}
		if st.wrk.skipResumed {
			st.wrk.skipResumed = false
		} else {
			o.sendWorkerResumed(w, false)
			st.kickWrk = false
		}
	}
	if st.kickWrk {
		st.kickWrk = false
		o.sendWorkerResumed(w, true)
	}
	o.deliver(w, RoleWorker, w.WorkerSession, wi, &st.wrk, "")
	o.idle(w, wi)
}

// startWorker creates the worker session the work item claimed. It is retried each reconcile and,
// after maxFailures in a row, reported to the owner.
func (o *Orchestrator) startWorker(w store.Work, st *runState) {
	if st.startGaveUp || o.o.Now().Before(st.startNext) || !o.runnableNow(w.ID) {
		return
	}
	plan, ok, _ := o.o.Store.PlanInState(w.ID, store.PlanCurrent)
	if !ok {
		return
	}
	worktree, branch, err := o.o.Agents.StartWorker(w, plan, w.WorkerSession, WorkerKickoff(w, plan))
	if err != nil {
		slog.Warn("work: starting the worker", "work", w.ID, "err", err)
		st.startFails++
		st.startNext = o.o.Now().Add(o.backoff(st.startFails))
		if st.startFails >= maxFailures && !st.startGaveUp {
			st.startGaveUp = true
			_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindStalled, FromRole: RoleSystem, ToRole: RoleOwner, Title: "The worker could not be started",
				Body: "Starting the worker failed " + fmt.Sprint(st.startFails) + " times: " + err.Error(), IdemKey: "stalled:start:" + w.ID})
		}
		return
	}
	st.startFails = 0
	o.o.Service.SessionStarted(w.ID, w.WorkerSession, RoleWorker, "", "", "")
	if o.closedNow(w.ID) {
		o.closeSpawned(w, w.WorkerSession)
		return
	}
	o.o.Service.LoopBaseline(w.ID, o.o.Agents.Fingerprint(w.WorkerSession))
	st.wrk.skipResumed = true // its first message is the kickoff
	st.wrk.sent = map[int64]sentMsg{}
	_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindDirective, FromRole: RoleSystem, ToRole: RoleManager, Title: "Worker started",
		Body: WorkerStartedText(worktree, branch), Data: map[string]any{"session": w.WorkerSession, "worktree": worktree, "branch": branch},
		IdemKey: "workerstarted:" + w.WorkerSession})
	_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindProgress, FromRole: RoleSystem, ToRole: RoleOwner, Title: "Worker started",
		Body:    fmt.Sprintf("The worker started on plan version %d (branch %s).", plan.Version, branch),
		Data:    map[string]any{"session": w.WorkerSession, "plan_version": plan.Version, "branch": branch, "worktree": worktree},
		IdemKey: "workerstartednote:" + w.WorkerSession})
}

// sendWorkerResumed tells a worker whose conversation was restored that the daemon restarted.
func (o *Orchestrator) sendWorkerResumed(w store.Work, afterPaused bool) {
	var open []int64
	if cs, _ := o.o.Store.OpenConsults(w.ID); len(cs) > 0 {
		for _, c := range cs {
			open = append(open, c.ID)
		}
	}
	version := w.ApprovedVersion
	var plan *store.WorkPlan
	if p, ok, _ := o.o.Store.PlanInState(w.ID, store.PlanCurrent); ok {
		version, plan = p.Version, &p
	}
	text := WorkerResumedMessage(open, o.o.Agents.CutOff(w.WorkerSession), version)
	if afterPaused {
		text = afterPause(text)
	}
	text += "\n\n" + WorkerStateText(w, plan)
	if _, err := o.o.Agents.Send(w.WorkerSession, text, RoleSystem); err != nil {
		slog.Debug("work: resumed message not sent to the worker", "work", w.ID, "err", err)
	}
}

// idle tells the manager, once per worker turn, that the worker stopped without reporting done and
// without a consult waiting: the manager decides what comes next. The turn is identified by the
// worker's newest assistant message, so the ledger key makes a repeat harmless.
func (o *Orchestrator) idle(w store.Work, wi SessionInfo) {
	if !wi.Settled || w.Phase != PhaseImplementing {
		return
	}
	if pending, _ := o.o.Store.PendingDelivery(w.ID, RoleWorker); len(pending) > 0 {
		return
	}
	if cs, _ := o.o.Store.OpenConsults(w.ID); len(cs) > 0 {
		return
	}
	msgID, text := o.o.Agents.LastAssistant(w.WorkerSession)
	if msgID == "" {
		return // the newest word is a message to the worker: it has not answered yet
	}
	_, created, err := o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindWorkerIdle, FromRole: RoleSystem, ToRole: RoleManager,
		Title: "The worker stopped",
		Body: "The worker ended its turn without reporting done and without a consult waiting. Its last words: " + store.Excerpt(text, 400) +
			"\nLook at what it did (git -C <its worktree> log, diff), then instruct_worker with what to do next, or complete_work if it is finished.",
		Data: map[string]any{"message": msgID}, IdemKey: fmt.Sprintf("idle:%s:%s", w.ID, msgID)})
	if err == nil && created {
		o.o.Service.wake(w.ID)
	}
}

// handleExit relaunches a session whose process ended: first by resuming its conversation, the next
// time on a fresh conversation with a bootstrap prompt built from the work item. After too many in
// a row it stops and tells the owner.
func (o *Orchestrator) handleExit(w store.Work, role, session string, as *agentState) {
	if as.gaveUp || o.o.Now().Before(as.nextTry) {
		return
	}
	if as.failures >= maxFailures {
		as.gaveUp = true
		if o.o.Service != nil {
			_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindStalled, FromRole: RoleSystem, ToRole: RoleOwner, Title: "The " + role + " keeps stopping",
				Body:    "The " + role + " session ended " + fmt.Sprint(as.failures) + " times in a row and could not be restarted." + reasonText(as.lastErr) + " Check the session and the daemon log, then resume the work.",
				IdemKey: fmt.Sprintf("stalled:exit:%s:%s:%d", w.ID, session, as.stallGen)})
			as.stallGen++
		}
		return
	}
	as.failures++
	as.nextTry = o.o.Now().Add(o.backoff(as.failures)) // however this attempt goes, the next waits
	note := "The " + role + " session ended; it was resumed."
	var err error
	if !as.retried {
		as.retried = true
		err = o.o.Agents.Resume(session)
		o.relaunched(w, role, session, RelaunchResume, RelaunchExited, err)
	} else {
		as.retried = false
		note = "The " + role + " conversation could not be resumed; it was relaunched fresh from the plan and the ledger."
		err = o.relaunchFresh(w, role, session, as, RelaunchExited)
	}
	if err != nil {
		slog.Warn("work: relaunching a session", "work", w.ID, "role", role, "err", err)
		as.lastErr = err.Error()
		return
	}
	if as.rs != nil {
		as.rs.count(&as.rs.restarts)
	}
	if o.o.Service != nil {
		title := "Manager restarted"
		if role == RoleWorker {
			title = "Worker restarted"
		} else if role == RoleReviewer {
			title = "Reviewer restarted"
		}
		_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindProgress, FromRole: RoleSystem, Title: title, Body: note})
	}
}

// relaunchFresh starts the manager or the worker on a new conversation whose first message is the
// bootstrap. Everything in the ledger so far is in that message, so what was still undelivered
// counts as delivered.
// reason is why (RelaunchExited, RelaunchOwner), for the session_relaunched entry.
func (o *Orchestrator) relaunchFresh(w store.Work, role, session string, as *agentState, reason string) error {
	if role == RoleWorker && w.IntegrationBranch != "" {
		return o.relaunchPiece(w, session, as, reason)
	}
	if role == RoleReviewer {
		return o.relaunchReviewer(w, session, as, reason)
	}
	var plan *store.WorkPlan
	if p, ok, _ := o.o.Store.PlanInState(w.ID, store.PlanCurrent); ok {
		plan = &p
	}
	entries, _ := o.o.Store.LastEntries(w.ID, 40)
	digest := make([]DigestEntry, 0, len(entries))
	for _, e := range entries {
		digest = append(digest, DigestEntry{ID: e.ID, Kind: e.Kind, From: e.FromRole, Text: store.Excerpt(firstNonEmpty(e.Title, e.Body)+" "+e.Body, 300)})
	}
	pending, _ := o.o.Store.PendingDelivery(w.ID, role)
	var prompt string
	if role == RoleWorker {
		if plan == nil {
			return fmt.Errorf("work %s has no current plan to bootstrap a worker from", w.ID)
		}
		prompt = WorkerBootstrapPrompt(w, *plan, digest, o.o.Agents.Summary(session))
	} else {
		prompt = BootstrapPrompt(w, ParsePolicy(w.PolicyJSON, w.Autonomy), plan, digest)
	}
	err := o.o.Agents.Restart(session, prompt)
	o.relaunched(w, role, session, RelaunchRestart, reason, err)
	if err != nil {
		return err
	}
	for _, e := range pending {
		if e.Kind == KindConsultAnswer {
			// The answer is in the ledger digest only as an excerpt: hand it over in full by leaving it pending.
			continue
		}
		_, _ = o.o.Store.ClaimDelivery(e.ID, o.o.Now())
	}
	as.sent = map[int64]sentMsg{}
	as.skipResumed = true
	return nil
}

// RestartRole relaunches the manager or the worker of a work item on a fresh conversation built
// from the plan and the ledger (the owner's "restart the session"). It works for a session that
// was closed by hand too.
func (o *Orchestrator) RestartRole(workID, role string) error {
	st := o.stateFor(workID)
	st.run.Lock()
	defer st.run.Unlock()
	w, err := o.o.Store.GetWork(workID)
	if err != nil {
		return err
	}
	session, as := w.ManagerSession, &st.mgr
	if role == RoleWorker {
		session, as = w.WorkerSession, &st.wrk
	} else if role != RoleManager {
		return fmt.Errorf("role must be %s or %s", RoleManager, RoleWorker)
	}
	if session == "" {
		return conflict("this work item has no %s session", role)
	}
	as.failures, as.retried, as.gaveUp, as.nextTry = 0, false, false, time.Time{}
	if err := o.relaunchFresh(w, role, session, as, RelaunchOwner); err != nil {
		return err
	}
	st.count(&st.restarts)
	return nil
}

// relaunched records one attempt to relaunch a session (err is how it went) in the ledger.
func (o *Orchestrator) relaunched(w store.Work, role, session, how, reason string, err error) {
	if o.o.Service != nil {
		o.o.Service.SessionRelaunched(w.ID, session, role, how, reason, err)
	}
}

func reasonText(reason string) string {
	if reason == "" {
		return ""
	}
	return " Last error: " + reason + "."
}
