package work

import (
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/nickreck/aimessage/internal/id"
	"github.com/nickreck/aimessage/internal/store"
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
	// Summary describes what a session's branch holds (git log and diff stat), for a bootstrap.
	Summary(sessionID string) string
	// Close closes a session by the normal close path (worktree removed unless it holds work;
	// branch and pull request left alone).
	Close(sessionID string) error
	// BudgetWarning is the current budget warning, or "" when starting more work is fine.
	BudgetWarning() string
}

// Options configures an Orchestrator.
type Options struct {
	Store   *store.Store
	Service *Service
	Agents  Agents
	// Tick drives the periodic reconcile, the correctness path; the daemon feeds it every 5 seconds.
	Tick <-chan time.Time
	// Now is the clock; time.Now when nil.
	Now func() time.Time
}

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
}

// runState is what one work item's reconciling remembers in memory. Nothing here is needed for
// correctness after a restart: the database and the sessions say what is left to do.
type runState struct {
	mgr, wrk agentState
	// startFails counts failed attempts to start the worker; startGaveUp stops them.
	startFails  int
	startGaveUp bool
	// run serializes reconciles of one work item (its goroutine and a synchronous Reconcile).
	run sync.Mutex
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
// goroutine and asks each to reconcile, and it stops the goroutines of items that closed.
func (o *Orchestrator) Run(quit <-chan struct{}) {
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

// sync starts a goroutine for each open work item and stops those whose item closed.
func (o *Orchestrator) sync() {
	items, err := o.o.Store.ListWork(false)
	if err != nil {
		return
	}
	open := map[string]bool{}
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
		}
	}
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
	o.reconcile(workID, st)
}

// KickoffKey is the idempotency key of a work item's kickoff entry.
func KickoffKey(workID string) string { return "kickoff:" + workID }

// reconcile is the idempotent step: it reads the work item, the ledger and the sessions, and does
// whatever is still undone. Calling it twice in a row changes nothing the second time.
func (o *Orchestrator) reconcile(workID string, st *runState) {
	w, err := o.o.Store.GetWork(workID)
	if err != nil || w.Closed || w.Phase == PhaseCancelled {
		return
	}
	if w.Phase == PhaseDone {
		o.finish(w)
		return
	}
	if w.Paused || w.ManagerSession == "" {
		return
	}
	mgr := o.o.Agents.Info(w.ManagerSession)
	if !mgr.Exists {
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
			o.sendResumed(w, mgr)
		}
	}
	o.deliver(w, RoleManager, w.ManagerSession, mgr, &st.mgr)
	o.nudge(w, mgr)
	o.consultNudge(w, mgr)
	o.reconcileWorker(w, st)
}

func (o *Orchestrator) kickoffDelivered(workID string) bool {
	e, ok, _ := o.o.Store.EntryByIdem(KickoffKey(workID))
	return ok && e.DeliveredAt != nil
}

// sendResumed tells a manager whose conversation was restored what is open, and to carry on if its
// last turn was cut off. It is not a ledger entry: it is a statement of fact about now.
func (o *Orchestrator) sendResumed(w store.Work, mgr SessionInfo) {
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
	if _, err := o.o.Agents.Send(w.ManagerSession, text, RoleSystem); err != nil {
		slog.Debug("work: resumed message not sent", "work", w.ID, "err", err)
	}
}

// sourceOf is the message source an entry is delivered under.
func sourceOf(e store.WorkEntry) string {
	switch e.FromRole {
	case RoleOwner, RoleManager, RoleWorker:
		return e.FromRole
	}
	return RoleSystem
}

// deliver sends every undelivered entry addressed to the role and marks an entry delivered only
// once the conversation shows the agent has started answering the message that carried it. A
// consult's answer is held back while the worker's call is still waiting for it in-band.
func (o *Orchestrator) deliver(w store.Work, role, session string, info SessionInfo, as *agentState) {
	pending, err := o.o.Store.PendingDelivery(w.ID, role)
	if err != nil {
		return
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
		msgID, err := o.o.Agents.Send(session, EntryText(e), sourceOf(e))
		if err != nil {
			return // the session went away; the next reconcile finds out why
		}
		as.sent[e.ID] = sentMsg{chat: info.ChatID, msgID: msgID}
	}
	if changed && o.o.Service != nil {
		o.o.Service.changed(w.ID)
	}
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
	if !mgr.Settled || (w.Phase != PhaseImplementing && w.Phase != PhaseVerifying) || o.o.Service == nil {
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

// finish ends a completed work item: both sessions are closed by the normal close path (branch and
// pull request are left for the owner) and the item is closed.
func (o *Orchestrator) finish(w store.Work) {
	for _, sid := range []string{w.ManagerSession, w.WorkerSession} {
		if sid == "" {
			continue
		}
		if err := o.o.Agents.Close(sid); err != nil {
			slog.Debug("work: closing a session of a finished item", "work", w.ID, "session", sid, "err", err)
		}
	}
	if o.o.Service != nil {
		if _, err := o.o.Service.Finish(w.ID, false); err != nil {
			slog.Debug("work: closing a finished item", "work", w.ID, "err", err)
		}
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
			o.sendWorkerResumed(w)
		}
	}
	o.deliver(w, RoleWorker, w.WorkerSession, wi, &st.wrk)
	o.idle(w, wi)
}

// startWorker creates the worker session the work item claimed. It is retried each reconcile and,
// after maxFailures in a row, reported to the owner.
func (o *Orchestrator) startWorker(w store.Work, st *runState) {
	if st.startGaveUp {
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
		if st.startFails >= maxFailures && !st.startGaveUp {
			st.startGaveUp = true
			_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindStalled, FromRole: RoleSystem, ToRole: RoleOwner, Title: "The worker could not be started",
				Body: "Starting the worker failed " + fmt.Sprint(st.startFails) + " times: " + err.Error(), IdemKey: "stalled:start:" + w.ID})
		}
		return
	}
	st.startFails = 0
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
func (o *Orchestrator) sendWorkerResumed(w store.Work) {
	var open []int64
	if cs, _ := o.o.Store.OpenConsults(w.ID); len(cs) > 0 {
		for _, c := range cs {
			open = append(open, c.ID)
		}
	}
	version := w.ApprovedVersion
	if p, ok, _ := o.o.Store.PlanInState(w.ID, store.PlanCurrent); ok {
		version = p.Version
	}
	text := WorkerResumedMessage(open, o.o.Agents.CutOff(w.WorkerSession), version)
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
	if as.gaveUp {
		return
	}
	if as.failures >= maxFailures {
		as.gaveUp = true
		if o.o.Service != nil {
			_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindStalled, FromRole: RoleSystem, ToRole: RoleOwner, Title: "The " + role + " keeps stopping",
				Body:    "The " + role + " session ended " + fmt.Sprint(as.failures) + " times in a row and could not be restarted." + reasonText(as.lastErr) + " Check the session and the daemon log, then resume the work.",
				IdemKey: fmt.Sprintf("stalled:exit:%s:%s:%d", w.ID, role, time.Now().UnixNano())})
		}
		return
	}
	as.failures++
	note := "The " + role + " session ended; it was resumed."
	var err error
	if !as.retried {
		as.retried = true
		err = o.o.Agents.Resume(session)
	} else {
		as.retried = false
		note = "The " + role + " conversation could not be resumed; it was relaunched fresh from the plan and the ledger."
		err = o.relaunchFresh(w, role, session, as)
	}
	if err != nil {
		slog.Warn("work: relaunching a session", "work", w.ID, "role", role, "err", err)
		as.lastErr = err.Error()
		return
	}
	if o.o.Service != nil {
		title := "Manager restarted"
		if role == RoleWorker {
			title = "Worker restarted"
		}
		_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindProgress, FromRole: RoleSystem, Title: title, Body: note})
	}
}

// relaunchFresh starts the manager or the worker on a new conversation whose first message is the
// bootstrap. Everything in the ledger so far is in that message, so what was still undelivered
// counts as delivered.
func (o *Orchestrator) relaunchFresh(w store.Work, role, session string, as *agentState) error {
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
	if err := o.o.Agents.Restart(session, prompt); err != nil {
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
		return fmt.Errorf("this work item has no %s session", role)
	}
	as.failures, as.retried, as.gaveUp = 0, false, false
	return o.relaunchFresh(w, role, session, as)
}

func reasonText(reason string) string {
	if reason == "" {
		return ""
	}
	return " Last error: " + reason + "."
}
