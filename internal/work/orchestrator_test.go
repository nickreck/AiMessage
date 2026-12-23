//go:build integration

package work

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
)

type sentRecord struct {
	session, text, source, id string
	// chat is the conversation the message went into.
	chat string
}

// fakeAgents is the session side of the orchestrator: scripted sessions and a log of what was done to them.
type fakeAgents struct {
	mu        sync.Mutex
	info      map[string]SessionInfo
	sends     []sentRecord
	delivered map[string]bool
	cutOff    map[string]bool
	last      map[string][2]string
	resumes   []string
	restarts  []string // prompts
	resumeErr error
	started   []string
	// mgrStarted are the managers StartManager created; mgrStartErr makes it fail.
	mgrStarted []string
	// seenEntries are the ledger entries ("session/id") a session's conversation already holds.
	seenEntries map[string]bool
	mgrStartErr error
	closed      []string
	startErr    error
	budget      string
	n           int
	// prints are the worktree fingerprints sessions report; interrupted logs Interrupt calls.
	prints map[string]string
	// sendErr makes every Send fail (and counts the attempts); panicOn makes Info panic for a session.
	sendErr      error
	sendAttempts int
	panicOn      string
	restartIDs   []string
	cost         CostReading
	interrupted  []string
	// onResume changes the session when it is resumed (a new conversation, no longer exited).
	onResume func(f *fakeAgents, id string)
	// fakeGraph is the git side of plan graphs (integration branch, builders, merges, the PR).
	fakeGraph
}

func newFakeAgents() *fakeAgents {
	return &fakeAgents{info: map[string]SessionInfo{}, delivered: map[string]bool{}, cutOff: map[string]bool{}, last: map[string][2]string{}, prints: map[string]string{}}
}

func (f *fakeAgents) set(id string, si SessionInfo) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.info[id] = si
}

func (f *fakeAgents) Info(id string) SessionInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.panicOn != "" && f.panicOn == id {
		panic("boom in " + id)
	}
	return f.info[id]
}
func (f *fakeAgents) Send(id, text, source string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.info[id].Exited {
		return "", errors.New("exited")
	}
	if f.sendErr != nil {
		f.sendAttempts++
		return "", f.sendErr
	}
	f.n++
	mid := fmt.Sprintf("m%d", f.n)
	f.sends = append(f.sends, sentRecord{id, text, source, mid, f.info[id].ChatID})
	return mid, nil
}
func (f *fakeAgents) Delivered(id, msgID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.delivered[msgID]
}
func (f *fakeAgents) CutOff(id string) bool { f.mu.Lock(); defer f.mu.Unlock(); return f.cutOff[id] }
func (f *fakeAgents) LastAssistant(id string) (string, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := f.last[id]
	return l[0], l[1]
}
func (f *fakeAgents) Resume(id string) error {
	f.mu.Lock()
	f.resumes = append(f.resumes, id)
	cb, err := f.onResume, f.resumeErr
	f.mu.Unlock()
	if err != nil {
		return err
	}
	if cb != nil {
		cb(f, id)
	}
	return nil
}
func (f *fakeAgents) Restart(id, prompt string) error {
	f.mu.Lock()
	f.restarts = append(f.restarts, prompt)
	f.restartIDs = append(f.restartIDs, id)
	f.mu.Unlock()
	f.set(id, SessionInfo{Exists: true, ChatID: fmt.Sprintf("fresh-%d", len(f.restarts))})
	return nil
}

func (f *fakeAgents) StartWorker(w store.Work, plan store.WorkPlan, id, kickoff string) (string, string, error) {
	f.mu.Lock()
	err := f.startErr
	f.mu.Unlock()
	if err != nil {
		return "", "", err
	}
	f.mu.Lock()
	f.started = append(f.started, id)
	f.mu.Unlock()
	f.set(id, SessionInfo{Exists: true, ChatID: "wchat-" + id})
	f.gmu.Lock()
	hook := f.onStart
	if f.placed == nil {
		f.placed = map[string][2]string{}
	}
	f.placed[id] = [2]string{"/wt/" + id, "agent/branch-" + id}
	f.gmu.Unlock()
	if hook != nil {
		hook("worker")
	}
	return "/wt/" + id, "agent/branch-" + id, nil
}
func (f *fakeAgents) SeenEntry(session string, entry int64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.seenEntries[fmt.Sprintf("%s/%d", session, entry)]
}

func (f *fakeAgents) StartManager(w store.Work) error {
	f.mu.Lock()
	err := f.mgrStartErr
	if err == nil {
		f.mgrStarted = append(f.mgrStarted, w.ManagerSession)
	}
	f.mu.Unlock()
	if err != nil {
		return err
	}
	f.set(w.ManagerSession, SessionInfo{Exists: true, ChatID: "mchat-" + w.ManagerSession})
	return nil
}
func (f *fakeAgents) Summary(id string) string { return "3 commits, 2 files changed" }
func (f *fakeAgents) Close(id string) error {
	f.mu.Lock()
	f.closed = append(f.closed, id)
	f.mu.Unlock()
	return nil
}
func (f *fakeAgents) BudgetWarning() string { f.mu.Lock(); defer f.mu.Unlock(); return f.budget }

func (f *fakeAgents) Fingerprint(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.prints[id]
}

func (f *fakeAgents) Cost(workID string) CostReading {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cost
}

func (f *fakeAgents) Interrupt(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.interrupted = append(f.interrupted, id)
	return nil
}

func (f *fakeAgents) sendsTo(id string) []sentRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []sentRecord
	for _, s := range f.sends {
		if s.session == id {
			out = append(out, s)
		}
	}
	return out
}

func (f *fakeAgents) ack(msgID string) { f.mu.Lock(); f.delivered[msgID] = true; f.mu.Unlock() }

type orchFixture struct {
	st     *store.Store
	svc    *Service
	agents *fakeAgents
	orch   *Orchestrator
	tick   chan time.Time
	now    time.Time
	limit  int // the loop guard limit
	// capDefault is the default cost cap in micro-dollars.
	capDefault int64
	seq        int
	// backoff is the retry delay; zero in most tests so reconciles can follow each other.
	backoff func(int) time.Duration
}

func newOrch(t *testing.T) *orchFixture {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	f := &orchFixture{backoff: func(int) time.Duration { return 0 }, st: st, agents: newFakeAgents(), tick: make(chan time.Time), now: time.Unix(1_700_000_000, 0)}
	f.svc = &Service{Store: st}
	pol := Resolve(5)
	if err := st.SaveWork(store.Work{ID: "w1", Title: "T", Repo: "r", Objective: "ship the thing", Autonomy: 5, PolicyJSON: pol.Marshal(), Phase: PhasePlanning, ManagerSession: "m1"}); err != nil {
		t.Fatal(err)
	}
	f.agents.set("m1", SessionInfo{Exists: true, ChatID: "chat1"})
	f.newOrchestrator()
	return f
}

// newOrchestrator replaces the orchestrator, as a daemon restart does: its memory is gone, the database stays.
func (f *orchFixture) newOrchestrator() {
	f.orch = NewOrchestrator(Options{Store: f.st, Service: f.svc, Agents: f.agents, Tick: f.tick, Now: func() time.Time { return f.now }, LoopRounds: func() int { return f.limit },
		CostCap: func() int64 { return f.capDefault }, Backoff: f.backoff})
}

func (f *orchFixture) kickoff(t *testing.T) store.WorkEntry {
	t.Helper()
	w, _ := f.st.GetWork("w1")
	e, _, err := f.st.AppendEntry(store.WorkEntry{WorkID: "w1", Kind: KindDirective, FromRole: RoleSystem, ToRole: RoleManager, Title: "Kickoff",
		Body: KickoffMessage(w, Resolve(5), []string{"/tmp/shot.png"}, "main"), IdemKey: KickoffKey("w1")})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func (f *orchFixture) entry(t *testing.T, id int64) store.WorkEntry {
	t.Helper()
	e, err := f.st.GetEntry(id)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestKickoffIsDeliveredExactlyOnce(t *testing.T) {
	f := newOrch(t)
	k := f.kickoff(t)
	f.orch.Reconcile("w1")
	sends := f.agents.sendsTo("m1")
	if len(sends) != 1 || sends[0].source != RoleSystem || !strings.Contains(sends[0].text, "ship the thing") || !strings.Contains(sends[0].text, fmt.Sprintf("ledger #%d", k.ID)) || !strings.Contains(sends[0].text, "/tmp/shot.png") {
		t.Fatalf("%+v", sends)
	}
	// Not acknowledged yet: reconciling again neither resends nor marks it delivered.
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if n := len(f.agents.sendsTo("m1")); n != 1 || f.entry(t, k.ID).DeliveredAt != nil {
		t.Fatalf("sends %d, delivered %v", n, f.entry(t, k.ID).DeliveredAt)
	}
	f.agents.ack(sends[0].id)
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if f.entry(t, k.ID).DeliveredAt == nil || len(f.agents.sendsTo("m1")) != 1 {
		t.Fatalf("the ack marks it delivered, and nothing more is sent: %d", len(f.agents.sendsTo("m1")))
	}
}

func TestReconcileTwiceYieldsTheSameState(t *testing.T) {
	f := newOrch(t)
	f.kickoff(t)
	_, _ = f.svc.SendMessage("w1", "hello manager")
	f.orch.Reconcile("w1")
	for _, s := range f.agents.sendsTo("m1") {
		f.agents.ack(s.id)
	}
	f.orch.Reconcile("w1")
	snapshot := func() string {
		es, _ := f.st.ListEntries("w1", 0, 0)
		var b strings.Builder
		for _, e := range es {
			fmt.Fprintf(&b, "%d:%s:%v|", e.ID, e.Kind, e.DeliveredAt != nil)
		}
		fmt.Fprintf(&b, "sends=%d", len(f.agents.sendsTo("m1")))
		return b.String()
	}
	first := snapshot()
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if second := snapshot(); second != first {
		t.Fatalf("not idempotent:\n%s\n%s", first, second)
	}
}

func TestOwnerAnswerReachesTheManagerOnceWithItsSource(t *testing.T) {
	f := newOrch(t)
	k := f.kickoff(t)
	f.orch.Reconcile("w1")
	f.agents.ack(f.agents.sendsTo("m1")[0].id)
	f.orch.Reconcile("w1")
	q, _, _ := f.st.AppendEntry(store.WorkEntry{WorkID: "w1", Kind: KindOwnerQuestion, FromRole: RoleManager, ToRole: RoleOwner, Title: "Which?"})
	ans, err := f.svc.AnswerQuestion("w1", q.ID, Answer{Text: "the second one"})
	if err != nil {
		t.Fatal(err)
	}
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	sends := f.agents.sendsTo("m1")
	if len(sends) != 2 || sends[1].source != RoleOwner || !strings.Contains(sends[1].text, "the second one") || !strings.Contains(sends[1].text, fmt.Sprintf("#%d", q.ID)) {
		t.Fatalf("%+v", sends)
	}
	f.agents.ack(sends[1].id)
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if len(f.agents.sendsTo("m1")) != 2 || f.entry(t, ans.ID).DeliveredAt == nil || f.entry(t, k.ID).DeliveredAt == nil {
		t.Fatal("the answer is delivered once")
	}
}

func TestAnUnackedMessageIsResentAfterARelaunch(t *testing.T) {
	f := newOrch(t)
	k := f.kickoff(t)
	f.orch.Reconcile("w1")
	// The process dies before the agent picks it up, and comes back as a new conversation.
	f.agents.set("m1", SessionInfo{Exists: true, ChatID: "chat2"})
	f.orch.Reconcile("w1")
	sends := f.agents.sendsTo("m1")
	if len(sends) != 2 || sends[0].text != sends[1].text {
		t.Fatalf("resent into the new conversation, same text (same ledger id): %+v", sends)
	}
	f.agents.ack(sends[1].id)
	f.orch.Reconcile("w1")
	if f.entry(t, k.ID).DeliveredAt == nil {
		t.Fatal("delivered after the ack in the new conversation")
	}
	// An ack in the old conversation would not have counted.
}

func TestDaemonRestartSendsOneResumedMessageAndNoSecondKickoff(t *testing.T) {
	f := newOrch(t)
	k := f.kickoff(t)
	f.orch.Reconcile("w1")
	f.agents.ack(f.agents.sendsTo("m1")[0].id)
	f.orch.Reconcile("w1")
	q, _, _ := f.st.AppendEntry(store.WorkEntry{WorkID: "w1", Kind: KindOwnerQuestion, FromRole: RoleManager, ToRole: RoleOwner, Title: "Which db?"})
	f.agents.cutOff["m1"] = true

	f.newOrchestrator() // the daemon restarted
	f.agents.set("m1", SessionInfo{Exists: true, ChatID: "chat-after-restore"})
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	sends := f.agents.sendsTo("m1")
	if len(sends) != 2 {
		t.Fatalf("kickoff once, resumed once: %+v", sends)
	}
	r := sends[1]
	if r.source != RoleSystem || !strings.Contains(r.text, "resumed") || !strings.Contains(r.text, "cut off") || !strings.Contains(r.text, fmt.Sprintf("#%d", q.ID)) || !strings.Contains(r.text, "Which db?") {
		t.Fatalf("%q", r.text)
	}
	if strings.Count(sends[0].text, "ship the thing") != 1 || f.entry(t, k.ID).DeliveredAt == nil {
		t.Fatal("the kickoff is not sent again")
	}
}

func TestResumedMessageWithoutCutOffAndNothingOpen(t *testing.T) {
	f := newOrch(t)
	f.kickoff(t)
	f.orch.Reconcile("w1")
	f.agents.ack(f.agents.sendsTo("m1")[0].id)
	f.orch.Reconcile("w1")
	f.newOrchestrator()
	f.agents.set("m1", SessionInfo{Exists: true, ChatID: "c2"})
	f.orch.Reconcile("w1")
	sends := f.agents.sendsTo("m1")
	if len(sends) != 2 || strings.Contains(sends[1].text, "cut off") || !strings.Contains(sends[1].text, "Nothing is waiting") {
		t.Fatalf("%+v", sends)
	}
}

func TestAKickoffNotYetDeliveredIsResentAfterRestartWithoutAResumedMessage(t *testing.T) {
	f := newOrch(t)
	f.kickoff(t)
	f.orch.Reconcile("w1") // sent, never acked
	f.newOrchestrator()
	f.agents.set("m1", SessionInfo{Exists: true, ChatID: "c2"})
	f.orch.Reconcile("w1")
	sends := f.agents.sendsTo("m1")
	if len(sends) != 2 || strings.Contains(sends[1].text, "resumed") {
		t.Fatalf("%+v", sends)
	}
}

func TestExitedManagerIsResumedOnceThenRelaunchedFresh(t *testing.T) {
	f := newOrch(t)
	k := f.kickoff(t)
	f.orch.Reconcile("w1")
	f.agents.ack(f.agents.sendsTo("m1")[0].id)
	f.orch.Reconcile("w1")
	if _, err := f.svc.SendMessage("w1", "an owner note that was never delivered"); err != nil {
		t.Fatal(err)
	}
	f.svc.Store.SavePlan("w1", "THE PLAN BODY", "n", "", store.PlanCurrent)

	f.agents.set("m1", SessionInfo{Exists: true, Exited: true, ChatID: "chat1"})
	f.orch.Reconcile("w1")
	if len(f.agents.resumes) != 1 || len(f.agents.restarts) != 0 {
		t.Fatalf("first a resume: %v %v", f.agents.resumes, f.agents.restarts)
	}
	// The resume did not take: still exited.
	f.orch.Reconcile("w1")
	if len(f.agents.resumes) != 1 || len(f.agents.restarts) != 1 {
		t.Fatalf("then a fresh launch: %v %v", f.agents.resumes, len(f.agents.restarts))
	}
	boot := f.agents.restarts[0]
	for _, want := range []string{"ship the thing", "THE PLAN BODY", "Balanced", "Ledger so far", fmt.Sprintf("#%d", k.ID), "an owner note that was never delivered"} {
		if !strings.Contains(boot, want) {
			t.Errorf("bootstrap lacks %q:\n%s", want, boot)
		}
	}
	// Everything in the digest counts as delivered, and the fresh conversation gets no resumed message.
	if pend, _ := f.st.PendingDelivery("w1", RoleManager); len(pend) != 0 {
		t.Fatalf("%v", pend)
	}
	before := len(f.agents.sendsTo("m1"))
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if len(f.agents.sendsTo("m1")) != before {
		t.Fatalf("nothing is sent into a conversation that started from the bootstrap: %+v", f.agents.sendsTo("m1"))
	}
	// The manager shows in the ledger that it was restarted.
	es, _ := f.st.ListEntries("w1", 0, 0)
	n := 0
	for _, e := range es {
		if e.Kind == KindProgress && e.Title == "Manager restarted" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("two restarts recorded, got %d", n)
	}
}

func TestAManagerThatKeepsDyingEndsInAStalledEntry(t *testing.T) {
	f := newOrch(t)
	f.kickoff(t)
	f.agents.set("m1", SessionInfo{Exists: true, Exited: true, ChatID: "x"})
	f.agents.onResume = func(f *fakeAgents, id string) {} // resume "works" but the process stays exited
	for i := 0; i < 12; i++ {
		f.agents.set("m1", SessionInfo{Exists: true, Exited: true, ChatID: "x"})
		f.orch.Reconcile("w1")
	}
	es, _ := f.st.ListEntries("w1", 0, 0)
	stalled := 0
	for _, e := range es {
		if e.Kind == KindStalled {
			stalled++
			if e.ToRole != RoleOwner {
				t.Fatalf("%+v", e)
			}
		}
	}
	if stalled != 1 {
		t.Fatalf("one stalled entry, got %d", stalled)
	}
	if len(f.agents.resumes)+len(f.agents.restarts) != maxFailures {
		t.Fatalf("gave up after %d attempts, made %d", maxFailures, len(f.agents.resumes)+len(f.agents.restarts))
	}
}

func TestPausedClosedAndCancelledWorkIsLeftAlone(t *testing.T) {
	f := newOrch(t)
	f.kickoff(t)
	if _, err := f.svc.SetPaused("w1", true); err != nil {
		t.Fatal(err)
	}
	f.orch.Reconcile("w1")
	if len(f.agents.sendsTo("m1")) != 0 {
		t.Fatal("paused work delivers nothing")
	}
	f.svc.SetPaused("w1", false)
	f.orch.Reconcile("w1")
	if len(f.agents.sendsTo("m1")) == 0 {
		t.Fatal("resumed work delivers")
	}
	f.svc.Finish("w1", true)
	n := len(f.agents.sendsTo("m1"))
	f.svc.Store.AppendEntry(store.WorkEntry{WorkID: "w1", Kind: KindDirective, ToRole: RoleManager, Body: "late"})
	f.orch.Reconcile("w1")
	if len(f.agents.sendsTo("m1")) != n {
		t.Fatal("closed work delivers nothing")
	}
}

func TestNudgeOnAQuestionInProseHappensOnce(t *testing.T) {
	f := newOrch(t)
	f.kickoff(t)
	f.orch.Reconcile("w1")
	f.agents.ack(f.agents.sendsTo("m1")[0].id)
	f.orch.Reconcile("w1")
	f.agents.set("m1", SessionInfo{Exists: true, ChatID: "chat1", Settled: true})
	f.agents.last["m1"] = [2]string{"a1", "Should I use Postgres or SQLite?"}
	f.orch.Reconcile("w1") // appends the nudge
	f.orch.Reconcile("w1") // delivers it
	sends := f.agents.sendsTo("m1")
	if len(sends) != 2 || !strings.Contains(sends[1].text, "ask_owner") {
		t.Fatalf("%+v", sends)
	}
	f.agents.ack(sends[1].id)
	for i := 0; i < 3; i++ {
		f.orch.Reconcile("w1")
	}
	if len(f.agents.sendsTo("m1")) != 2 {
		t.Fatalf("one nudge per message: %+v", f.agents.sendsTo("m1"))
	}
	// A statement, or an item already open for the owner, is not nudged.
	f.agents.last["m1"] = [2]string{"a2", "Done investigating."}
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if len(f.agents.sendsTo("m1")) != 2 {
		t.Fatal("no nudge for a statement")
	}
}

func TestRunReconcilesOnTickAndOnWake(t *testing.T) {
	f := newOrch(t)
	f.kickoff(t)
	quit := make(chan struct{})
	done := make(chan struct{})
	go func() { defer close(done); f.orch.Run(quit) }()
	t.Cleanup(func() { close(quit); <-done; f.orch.Wait() })
	waitUntil(t, "kickoff sent after start", func() bool { return len(f.agents.sendsTo("m1")) == 1 })
	f.agents.ack(f.agents.sendsTo("m1")[0].id)
	// The tick is the correctness path: it alone finishes the delivery.
	waitUntil(t, "delivered on a tick", func() bool {
		select {
		case f.tick <- f.now:
		case <-time.After(20 * time.Millisecond):
		}
		e, _, _ := f.st.EntryByIdem(KickoffKey("w1"))
		return e.DeliveredAt != nil
	})
	// A wake delivers a new entry without waiting for a tick.
	if _, err := f.svc.SendMessage("w1", "psst"); err != nil {
		t.Fatal(err)
	}
	f.orch.Wake("w1")
	waitUntil(t, "message sent on wake", func() bool { return len(f.agents.sendsTo("m1")) == 2 })
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestConcurrentReconcilesNeverDoubleSend(t *testing.T) {
	f := newOrch(t)
	f.kickoff(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); f.orch.Reconcile("w1") }()
	}
	wg.Wait()
	if n := len(f.agents.sendsTo("m1")); n != 1 {
		t.Fatalf("%d sends", n)
	}
}

// After a restart the orchestrator no longer remembers what it sent. An entry the agent's
// conversation already holds (and has started answering) is marked delivered, not sent again.
func TestAnEntryTheAgentAlreadyHasIsNotSentAgainAfterARestart(t *testing.T) {
	f := newOrch(t)
	k := f.kickoff(t)
	f.orch.Reconcile("w1")
	sends := f.agents.sendsTo("m1")
	if len(sends) != 1 {
		t.Fatalf("setup: %+v", sends)
	}
	f.agents.ack(sends[0].id)
	f.agents.mu.Lock()
	f.agents.seenEntries = map[string]bool{fmt.Sprintf("m1/%d", k.ID): true}
	f.agents.mu.Unlock()
	f.newOrchestrator() // the memory of what was sent is gone; the delivered mark was never written
	f.orch.Reconcile("w1")
	if n := len(f.agents.sendsTo("m1")); n != 1 {
		t.Fatalf("the kickoff was sent again: %d sends", n)
	}
	if f.entry(t, k.ID).DeliveredAt == nil {
		t.Fatal("the kickoff should be marked delivered")
	}
}

// A restart forgets that the owner was told a manager keeps dying; telling them again for the same
// incident would stack a second notice on the first.
func TestARestartDoesNotRepeatAStalledNotice(t *testing.T) {
	f := newOrch(t)
	f.kickoff(t)
	f.agents.onResume = func(f *fakeAgents, id string) {}
	stalledCount := func() int {
		n := 0
		es, _ := f.st.ListEntries("w1", 0, 0)
		for _, e := range es {
			if e.Kind == KindStalled {
				n++
			}
		}
		return n
	}
	drive := func() {
		for i := 0; i < 12; i++ {
			f.agents.set("m1", SessionInfo{Exists: true, Exited: true, ChatID: "x"})
			f.orch.Reconcile("w1")
		}
	}
	drive()
	if stalledCount() != 1 {
		t.Fatalf("setup: %d", stalledCount())
	}
	f.newOrchestrator() // the daemon restarts: the memory of having told the owner is gone
	drive()
	if n := stalledCount(); n != 1 {
		t.Fatalf("the owner was told %d times about one incident", n)
	}
}
