//go:build integration

package work

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
)

// settled makes a started work item quiet: every message sent so far is acknowledged and nothing
// is pending.
func (f *orchFixture) settled(t *testing.T) string {
	t.Helper()
	f.kickoff(t)
	wid := f.startedWork(t)
	for i := 0; i < 3; i++ {
		f.orch.Reconcile("w1")
		f.ackAll("m1")
		f.ackAll(wid)
	}
	return wid
}

func TestResumeAfterAPauseKicksBothAgentsOnceAndIsIdempotent(t *testing.T) {
	f := newOrch(t)
	wid := f.settled(t)
	mBefore, wBefore := len(f.agents.sendsTo("m1")), len(f.agents.sendsTo(wid))

	if _, err := f.svc.SetPaused("w1", true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetPaused("w1", true); err != nil { // pausing twice is fine
		t.Fatal(err)
	}
	f.orch.Reconcile("w1")
	if len(f.agents.sendsTo("m1")) != mBefore || len(f.agents.sendsTo(wid)) != wBefore {
		t.Fatal("a paused work item sends nothing")
	}
	if _, err := f.svc.SetPaused("w1", false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetPaused("w1", false); err != nil { // resuming twice is fine
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		f.orch.Reconcile("w1")
	}
	ms, ws := f.agents.sendsTo("m1")[mBefore:], f.agents.sendsTo(wid)[wBefore:]
	if len(ms) != 1 || len(ws) != 1 {
		t.Fatalf("each agent hears once that the work resumed: %+v / %+v", ms, ws)
	}
	for _, s := range []sentRecord{ms[0], ws[0]} {
		if s.source != RoleSystem || !strings.Contains(s.text, "paused this work and has now resumed it") || !strings.Contains(s.text, "plan in force is version 1") ||
			!strings.Contains(s.text, PlanHash("Plan body: do X.")) {
			t.Fatalf("the message carries the state: %q", s.text)
		}
	}
	if !strings.Contains(ms[0].text, "Autonomy policy in force") {
		t.Fatalf("the manager gets the policy: %q", ms[0].text)
	}
	if strings.Contains(ws[0].text, "Autonomy policy") {
		t.Fatalf("the worker is never told the autonomy policy: %q", ws[0].text)
	}
	// A second pause and resume is a second kick, and only one.
	_, _ = f.svc.SetPaused("w1", true)
	_, _ = f.svc.SetPaused("w1", false)
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if n := len(f.agents.sendsTo("m1")) - mBefore; n != 2 {
		t.Fatalf("%d", n)
	}
}

func TestDaemonRestartWhilePausedSendsNothingUntilResumed(t *testing.T) {
	f := newOrch(t)
	wid := f.settled(t)
	_, _ = f.svc.SetPaused("w1", true)
	n := len(f.agents.sends)
	f.newOrchestrator() // the daemon restarted; the sessions were restored on new conversations
	f.agents.set("m1", SessionInfo{Exists: true, ChatID: "after"})
	f.agents.set(wid, SessionInfo{Exists: true, ChatID: "wafter"})
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if w, _ := f.st.GetWork("w1"); !w.Paused || len(f.agents.sends) != n {
		t.Fatal("still paused and silent")
	}
	_, _ = f.svc.SetPaused("w1", false)
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	ms := f.agents.sendsTo("m1")
	resumed := 0
	for _, s := range ms {
		if strings.Contains(s.text, "resumed") {
			resumed++
		}
	}
	if resumed != 1 {
		t.Fatalf("one resumed message for the manager, got %d", resumed)
	}
}

func TestAPausedWorkItemIsNotRelaunched(t *testing.T) {
	f := newOrch(t)
	wid := f.settled(t)
	_, _ = f.svc.SetPaused("w1", true)
	f.agents.set("m1", SessionInfo{Exists: true, Exited: true, ChatID: "dead"})
	f.agents.set(wid, SessionInfo{Exists: true, Exited: true, ChatID: "wdead"})
	for i := 0; i < 4; i++ {
		f.orch.Reconcile("w1")
	}
	if len(f.agents.resumes)+len(f.agents.restarts) != 0 {
		t.Fatalf("a paused work item's sessions are left alone: %v %v", f.agents.resumes, f.agents.restarts)
	}
}

func TestRelaunchesAndSendsBackOffInsteadOfSpinning(t *testing.T) {
	f := newOrch(t)
	f.backoff = func(n int) time.Duration { return time.Duration(n) * 10 * time.Second }
	f.newOrchestrator()
	f.kickoff(t)
	f.agents.set("m1", SessionInfo{Exists: true, Exited: true, ChatID: "x"})
	f.agents.resumeErr = errors.New("cannot start")
	for i := 0; i < 5; i++ {
		f.orch.Reconcile("w1")
	}
	if len(f.agents.resumes) != 1 {
		t.Fatalf("one attempt, then it waits: %d", len(f.agents.resumes))
	}
	f.now = f.now.Add(11 * time.Second)
	f.orch.Reconcile("w1")
	if len(f.agents.resumes)+len(f.agents.restarts) != 2 {
		t.Fatalf("the next attempt after the delay: %d %d", len(f.agents.resumes), len(f.agents.restarts))
	}
	f.now = f.now.Add(5 * time.Second)
	f.orch.Reconcile("w1")
	if len(f.agents.resumes)+len(f.agents.restarts) != 2 {
		t.Fatal("the delay grew: 20 seconds after the second failure")
	}

	// Sends: the same.
	g := newOrch(t)
	g.backoff = func(n int) time.Duration { return time.Minute }
	g.newOrchestrator()
	g.kickoff(t)
	g.agents.sendErr = errors.New("pipe closed")
	for i := 0; i < 6; i++ {
		g.orch.Reconcile("w1")
	}
	if g.agents.sendAttempts != 1 {
		t.Fatalf("%d attempts without time passing", g.agents.sendAttempts)
	}
	for i := 0; i < maxSendFailures+2; i++ {
		g.now = g.now.Add(2 * time.Minute)
		g.orch.Reconcile("w1")
	}
	stalled := 0
	for _, e := range g.entriesOfKind(KindStalled) {
		if e.Data["cause"] == "send" {
			stalled++
		}
	}
	if stalled != 1 {
		t.Fatalf("the owner is told once: %d", stalled)
	}
	if h := g.orch.Health("w1"); h.SendFailures < maxSendFailures {
		t.Fatalf("%+v", h)
	}
	// It recovers when the send works again.
	g.agents.sendErr = nil
	g.now = g.now.Add(2 * time.Minute)
	g.orch.Reconcile("w1")
	if len(g.agents.sendsTo("m1")) != 1 {
		t.Fatalf("%+v", g.agents.sendsTo("m1"))
	}
}

func TestDefaultBackoffGrowsIsCappedAndJittered(t *testing.T) {
	mid := func() float64 { return 0.5 } // no jitter
	var prev time.Duration
	for n := 1; n <= 4; n++ {
		d := DefaultBackoff(n, mid)
		if d <= prev {
			t.Fatalf("%d: %v not above %v", n, d, prev)
		}
		prev = d
	}
	if d := DefaultBackoff(30, mid); d != backoffMax {
		t.Fatalf("%v", d)
	}
	lo, hi := DefaultBackoff(3, func() float64 { return 0 }), DefaultBackoff(3, func() float64 { return 1 })
	if lo >= hi || lo < 6*time.Second-1 || hi > 10*time.Second+1 {
		t.Fatalf("75%%..125%% of 8s: %v %v", lo, hi)
	}
	if DefaultBackoff(0, nil) != 0 {
		t.Fatal("no failures, no delay")
	}
}

func TestAPanicInOneWorkItemDoesNotTouchTheOthers(t *testing.T) {
	f := newOrch(t)
	if err := f.st.SaveWork(store.Work{ID: "w2", Title: "Other", Repo: "r", Objective: "other", Autonomy: 5, PolicyJSON: Resolve(5).Marshal(), Phase: PhasePlanning, ManagerSession: "m2"}); err != nil {
		t.Fatal(err)
	}
	f.agents.set("m2", SessionInfo{Exists: true, ChatID: "c2"})
	f.agents.panicOn = "m1"
	f.orch.Reconcile("w1") // must not panic
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w2")
	if h := f.orch.Health("w1"); h.Panics != 2 || h.LastReconcileAt == nil {
		t.Fatalf("%+v", h)
	}
	if h := f.orch.Health("w2"); h.Panics != 0 || h.LastReconcileAt == nil {
		t.Fatalf("%+v", h)
	}
	n := 0
	for _, e := range f.entriesOfKind(KindStalled) {
		if e.Data["cause"] == "panic" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("the owner hears of it once: %d", n)
	}
	// The reconcile lock was released: the item recovers when whatever broke is fixed.
	f.agents.panicOn = ""
	f.kickoff(t)
	f.orch.Reconcile("w1")
	if len(f.agents.sendsTo("m1")) != 1 {
		t.Fatal("w1 works again")
	}
}

func TestHealthCountsRestartsAndRounds(t *testing.T) {
	f := newOrch(t)
	f.limit = 100
	f.newOrchestrator()
	wid := f.settled(t)
	f.svc.LoopBaseline("w1", "A")
	f.agents.mu.Lock()
	f.agents.prints[wid] = "A"
	f.agents.mu.Unlock()
	f.round(t)
	f.agents.set("m1", SessionInfo{Exists: true, Exited: true, ChatID: "dead"})
	f.orch.Reconcile("w1")
	h := f.orch.Health("w1")
	if h.Restarts != 1 || h.LastReconcileAt == nil {
		t.Fatalf("%+v", h)
	}
	if st := f.loop(t); st.Rounds != 1 {
		t.Fatalf("%+v", st)
	}
}

func TestDaemonRestartGivesBothAgentsTheStateInBand(t *testing.T) {
	f := newOrch(t)
	wid := f.settled(t)
	f.newOrchestrator()
	f.agents.set("m1", SessionInfo{Exists: true, ChatID: "m-new"})
	f.agents.set(wid, SessionInfo{Exists: true, ChatID: "w-new"})
	f.orch.Reconcile("w1")
	ms, ws := f.agents.sendsTo("m1"), f.agents.sendsTo(wid)
	mLast, wLast := ms[len(ms)-1].text, ws[len(ws)-1].text
	hash := PlanHash("Plan body: do X.")
	for who, text := range map[string]string{"manager": mLast, "worker": wLast} {
		if !strings.Contains(text, "daemon restarted") || !strings.Contains(text, "version 1") || !strings.Contains(text, hash) {
			t.Errorf("%s lacks the plan version and hash: %q", who, text)
		}
	}
	if !strings.Contains(mLast, "Autonomy policy in force") || !strings.Contains(mLast, Resolve(5).Name) {
		t.Errorf("the manager is told the policy: %q", mLast)
	}
}

func TestGetWorkStateAndGetPlanReturnTheFullState(t *testing.T) {
	f := newOrch(t)
	wid := f.settled(t)
	_ = wid
	st := f.callAs(t, RoleManager, "get_work_state", nil, "")
	plan, _ := st["plan"].(map[string]any)
	if plan == nil || plan["body"] != "Plan body: do X." || plan["hash"] != PlanHash("Plan body: do X.") {
		t.Fatalf("%+v", st["plan"])
	}
	if st["policy_text"] == "" || st["worker_session"] != wid || st["open_items"] == nil || st["health"] == nil {
		t.Fatalf("%+v", st)
	}
	gp := f.callAs(t, RoleWorker, "get_plan", nil, "")
	if gp["body"] != "Plan body: do X." || gp["hash"] != PlanHash("Plan body: do X.") || gp["objective"] != "ship the thing" {
		t.Fatalf("%+v", gp)
	}
}

func TestFreshBootstrapKeepsTheSessionAndCarriesPlanLedgerAndGit(t *testing.T) {
	f := newOrch(t)
	wid := f.settled(t)
	// Both agents lose their conversations: the owner restarts each fresh.
	for _, role := range []string{RoleManager, RoleWorker} {
		if err := f.orch.RestartRole("w1", role); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.agents.restartIDs) != 2 || f.agents.restartIDs[0] != "m1" || f.agents.restartIDs[1] != wid {
		t.Fatalf("the same session ids, so the cost keeps summing: %v", f.agents.restartIDs)
	}
	for i, want := range [][]string{
		{"taking over as manager", "Plan body: do X.", "Ledger so far", "ship the thing", "Autonomy level 5"},
		{"taking over as the implementer", "Plan body: do X.", "Ledger so far", "3 commits, 2 files changed"},
	} {
		for _, w := range want {
			if !strings.Contains(f.agents.restarts[i], w) {
				t.Errorf("bootstrap %d lacks %q:\n%s", i, w, f.agents.restarts[i])
			}
		}
	}
	if w, _ := f.st.GetWork("w1"); w.ManagerSession != "m1" || w.WorkerSession != wid {
		t.Fatalf("%+v", w)
	}
	if n := len(f.agents.started); n != 1 {
		t.Fatalf("no second worker: %d", n)
	}
}

func TestRestartRoleWithoutASessionIsAConflict(t *testing.T) {
	f := newOrch(t)
	err := f.orch.RestartRole("w1", RoleWorker)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("%v", err)
	}
	if err := f.orch.RestartRole("w1", "nobody"); err == nil || errors.Is(err, ErrConflict) {
		t.Fatalf("a bad role is a bad request: %v", err)
	}
	_ = fmt.Sprint
}
