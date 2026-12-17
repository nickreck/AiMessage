package work

import (
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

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

// maxFailures is how many relaunches in a row (without the manager ever settling) the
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

// runState is what one work item's reconciling remembers in memory. Nothing here is needed for
// correctness after a restart: the database and the sessions say what is left to do.
type runState struct {
	// sent maps an entry to the message that carried it into the current conversation.
	sent map[int64]sentMsg
	// resumedFor is the conversation the "resumed" message was handled for.
	resumedFor string
	// skipResumed suppresses it for a conversation that started from a bootstrap prompt.
	skipResumed bool
	retried     bool
	failures    int
	gaveUp      bool
	// lastErr is why the last relaunch failed, for the owner.
	lastErr string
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
		st = &runState{sent: map[int64]sentMsg{}}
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

// reconcile is the idempotent step: it reads the work item, the ledger and the manager session,
// and does whatever is still undone. Calling it twice in a row changes nothing the second time.
func (o *Orchestrator) reconcile(workID string, st *runState) {
	w, err := o.o.Store.GetWork(workID)
	if err != nil || w.Closed || w.Phase == PhaseCancelled || w.Paused || w.ManagerSession == "" {
		return
	}
	mgr := o.o.Agents.Info(w.ManagerSession)
	if !mgr.Exists || mgr.Closed {
		return // closed by hand: nothing to drive, the owner decides what the work becomes
	}
	if mgr.Exited {
		o.handleExit(w, st)
		return
	}
	if mgr.Settled {
		st.failures, st.retried, st.gaveUp = 0, false, false
	}
	// A conversation we have not seen (the first look after a start, or a relaunch): forget what we
	// sent into an old one, and tell a manager that was already working what happened.
	if st.resumedFor != mgr.ChatID {
		st.resumedFor = mgr.ChatID
		for id, sm := range st.sent {
			if sm.chat != mgr.ChatID {
				delete(st.sent, id)
			}
		}
		if st.skipResumed {
			st.skipResumed = false
		} else if o.kickoffDelivered(workID) {
			o.sendResumed(w, mgr)
		}
	}
	o.deliver(w, mgr, st)
	o.nudge(w, mgr)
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
	text := ResumedMessage(open, o.o.Agents.CutOff(w.ManagerSession))
	if _, err := o.o.Agents.Send(w.ManagerSession, text, RoleSystem); err != nil {
		slog.Debug("work: resumed message not sent", "work", w.ID, "err", err)
	}
}

// deliver sends every undelivered entry addressed to the manager, and marks an entry delivered only
// once the conversation shows the agent has started answering the message that carried it.
func (o *Orchestrator) deliver(w store.Work, mgr SessionInfo, st *runState) {
	pending, err := o.o.Store.PendingDelivery(w.ID, RoleManager)
	if err != nil {
		return
	}
	changed := false
	for _, e := range pending {
		if s, ok := st.sent[e.ID]; ok && s.chat == mgr.ChatID {
			if !o.o.Agents.Delivered(w.ManagerSession, s.msgID) {
				continue // in flight: wait for the agent to pick it up
			}
			if won, _ := o.o.Store.ClaimDelivery(e.ID, o.o.Now()); won {
				changed = true
			}
			delete(st.sent, e.ID)
			continue
		}
		source := RoleSystem
		if e.FromRole == RoleOwner {
			source = RoleOwner
		}
		msgID, err := o.o.Agents.Send(w.ManagerSession, EntryText(e), source)
		if err != nil {
			return // the session went away; the next reconcile finds out why
		}
		st.sent[e.ID] = sentMsg{chat: mgr.ChatID, msgID: msgID}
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

// handleExit relaunches a manager whose process ended: first by resuming its conversation, the next
// time on a fresh conversation with a bootstrap prompt built from the work item. After too many in
// a row it stops and tells the owner.
func (o *Orchestrator) handleExit(w store.Work, st *runState) {
	if st.gaveUp {
		return
	}
	if st.failures >= maxFailures {
		st.gaveUp = true
		if o.o.Service != nil {
			_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindStalled, FromRole: RoleSystem, ToRole: RoleOwner, Title: "The manager keeps stopping",
				Body:    "The manager session ended " + fmt.Sprint(st.failures) + " times in a row and could not be restarted. Check the session and the daemon log, then resume the work.",
				IdemKey: fmt.Sprintf("stalled:exit:%s:%d", w.ID, time.Now().UnixNano())})
		}
		return
	}
	st.failures++
	note := "The manager session ended; it was resumed."
	var err error
	if !st.retried {
		st.retried = true
		err = o.o.Agents.Resume(w.ManagerSession)
	} else {
		st.retried = false
		note = "The manager conversation could not be resumed; it was relaunched fresh from the plan and the ledger."
		err = o.relaunchFresh(w, st)
	}
	if err != nil {
		slog.Warn("work: relaunching the manager", "work", w.ID, "err", err)
		st.lastErr = err.Error()
		return
	}
	if o.o.Service != nil {
		_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindProgress, FromRole: RoleSystem, Title: "Manager restarted", Body: note})
	}
}

// relaunchFresh starts the manager on a new conversation whose first message is the bootstrap.
// Everything in the ledger so far is in that message, so what was still undelivered counts as delivered.
func (o *Orchestrator) relaunchFresh(w store.Work, st *runState) error {
	pol := ParsePolicy(w.PolicyJSON, w.Autonomy)
	var plan *store.WorkPlan
	if p, ok, _ := o.o.Store.PlanInState(w.ID, store.PlanCurrent); ok {
		plan = &p
	}
	entries, _ := o.o.Store.LastEntries(w.ID, 40)
	digest := make([]DigestEntry, 0, len(entries))
	for _, e := range entries {
		digest = append(digest, DigestEntry{ID: e.ID, Kind: e.Kind, From: e.FromRole, Text: store.Excerpt(firstNonEmpty(e.Title, e.Body)+" "+e.Body, 300)})
	}
	pending, _ := o.o.Store.PendingDelivery(w.ID, RoleManager)
	if err := o.o.Agents.Restart(w.ManagerSession, BootstrapPrompt(w, pol, plan, digest)); err != nil {
		return err
	}
	for _, e := range pending {
		_, _ = o.o.Store.ClaimDelivery(e.ID, o.o.Now())
	}
	st.sent = map[int64]sentMsg{}
	st.skipResumed = true
	return nil
}

func reasonText(reason string) string {
	if reason == "" {
		return ""
	}
	return " Last error: " + reason + "."
}
