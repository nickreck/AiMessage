//go:build integration

package work

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
)

// readyWork makes the fixture's work item a handed-off one: a current plan, version 1 approved.
func (f *orchFixture) readyWork(t *testing.T) {
	t.Helper()
	if _, err := f.st.SavePlan("w1", "Plan body: do X.", "first", "plan_revision", store.PlanCurrent); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.UpdateWork("w1", func(w *store.Work) error { w.Phase = PhaseReady; w.ApprovedVersion = 1; return nil }); err != nil {
		t.Fatal(err)
	}
}

// startedWork readies the work item and lets the orchestrator start the worker; it returns the worker's id.
func (f *orchFixture) startedWork(t *testing.T) string {
	t.Helper()
	f.readyWork(t)
	f.orch.Reconcile("w1")
	w, _ := f.st.GetWork("w1")
	if w.WorkerSession == "" || w.Phase != PhaseImplementing {
		t.Fatalf("the worker should have started: %+v", w)
	}
	return w.WorkerSession
}

func (f *orchFixture) callAs(t *testing.T, role, name string, args map[string]any, idem string) map[string]any {
	t.Helper()
	out, err := f.svc.Call("w1", role, name, args, idem)
	if err != nil {
		t.Fatalf("%s as %s: %v", name, role, err)
	}
	m, _ := out.(map[string]any)
	return m
}

func (f *orchFixture) entriesOfKind(kind string) []store.WorkEntry {
	es, _ := f.st.EntriesOfKind("w1", kind)
	return es
}

func (f *orchFixture) ackAll(session string) {
	for _, s := range f.agents.sendsTo(session) {
		f.agents.ack(s.id)
	}
}

func TestReadyWorkStartsExactlyOneWorkerEvenWithConcurrentTriggers(t *testing.T) {
	f := newOrch(t)
	f.readyWork(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); f.orch.Reconcile("w1") }()
	}
	wg.Wait()
	f.orch.Reconcile("w1")
	if n := len(f.agents.started); n != 1 {
		t.Fatalf("%d workers started", n)
	}
	w, _ := f.st.GetWork("w1")
	if w.WorkerSession != f.agents.started[0] || w.Phase != PhaseImplementing {
		t.Fatalf("%+v", w)
	}
	// The manager hears of it, with the worktree path and how to read it.
	mgr := f.agents.sendsTo("m1")
	if len(mgr) != 1 || !strings.Contains(mgr[0].text, "/wt/"+w.WorkerSession) || !strings.Contains(mgr[0].text, "git -C /wt/") || !strings.Contains(mgr[0].text, "answer_worker") {
		t.Fatalf("%+v", mgr)
	}
}

func TestClaimWorkerHasOneWinner(t *testing.T) {
	f := newOrch(t)
	f.readyWork(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	won := 0
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, claimed, err := f.svc.ClaimWorker("w1", fmt.Sprintf("s%d", i))
			if err != nil {
				t.Error(err)
			}
			if claimed {
				mu.Lock()
				won++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if won != 1 {
		t.Fatalf("%d claims won", won)
	}
}

func TestBudgetWarningHoldsTheWorkerUntilTheOwnerApproves(t *testing.T) {
	f := newOrch(t)
	f.agents.budget = "You have used 91% of your monthly budget."
	f.readyWork(t)
	for i := 0; i < 3; i++ {
		f.orch.Reconcile("w1")
	}
	if len(f.agents.started) != 0 {
		t.Fatal("the worker must not start over the budget warning")
	}
	items, _ := f.st.OwnerItems("w1")
	if len(items) != 1 || items[0].Kind != KindApprovalRequest || items[0].Data["kind"] != "budget" {
		t.Fatalf("one open budget request, not three: %+v", items)
	}
	w, _ := f.st.GetWork("w1")
	if w.Phase != PhaseReady {
		t.Fatalf("still ready: %s", w.Phase)
	}
	if _, err := f.svc.Approve("w1", 1); err != nil {
		t.Fatal(err)
	}
	f.orch.Reconcile("w1")
	if len(f.agents.started) != 1 {
		t.Fatalf("approved: the worker starts: %d", len(f.agents.started))
	}
	if items, _ = f.st.OwnerItems("w1"); len(items) != 0 {
		t.Fatalf("%+v", items)
	}
	// The manager was not told about the budget approval.
	for _, s := range f.agents.sendsTo("m1") {
		if strings.Contains(s.text, "budget") {
			t.Fatalf("not for the manager: %s", s.text)
		}
	}
}

func TestDecliningTheBudgetPausesTheWork(t *testing.T) {
	f := newOrch(t)
	f.agents.budget = "over budget"
	f.readyWork(t)
	f.orch.Reconcile("w1")
	if _, err := f.svc.Reject("w1", 1, "not now"); err != nil {
		t.Fatal(err)
	}
	f.orch.Reconcile("w1")
	w, _ := f.st.GetWork("w1")
	if !w.Paused || len(f.agents.started) != 0 {
		t.Fatalf("%+v %v", w, f.agents.started)
	}
}

func TestConsultAnsweredInTimeIsReturnedInBandAndNeverSentAsAMessage(t *testing.T) {
	f := newOrch(t)
	wid := f.startedWork(t)
	f.ackAll("m1")
	f.svc.ConsultWait = 20 * time.Second
	type res struct {
		out map[string]any
		err error
	}
	done := make(chan res, 1)
	go func() {
		out, err := f.svc.Call("w1", RoleWorker, "consult_manager", map[string]any{"kind": "ambiguity", "question": "Cache or not?", "context": "two readings"}, "c1")
		m, _ := out.(map[string]any)
		done <- res{m, err}
	}()
	var consult store.WorkEntry
	waitUntil(t, "the consult is recorded", func() bool {
		cs, _ := f.st.OpenConsults("w1")
		if len(cs) == 1 {
			consult = cs[0]
		}
		return len(cs) == 1
	})
	f.orch.Reconcile("w1")
	mgrSends := f.agents.sendsTo("m1")
	last := mgrSends[len(mgrSends)-1]
	if last.source != RoleWorker || !strings.Contains(last.text, fmt.Sprintf("Consult #%d", consult.ID)) || !strings.Contains(last.text, "Cache or not?") || !strings.Contains(last.text, "answer_worker") {
		t.Fatalf("%+v", last)
	}
	f.callAs(t, RoleManager, "answer_worker", map[string]any{"consult_id": float64(consult.ID), "answer": "Cache it.", "class": "none", "facts": noFacts()}, "")
	r := <-done
	if r.err != nil || r.out["status"] != "answered" || r.out["answer"] != "Cache it." {
		t.Fatalf("%+v", r)
	}
	for i := 0; i < 3; i++ {
		f.orch.Reconcile("w1")
	}
	for _, s := range f.agents.sendsTo(wid) {
		if strings.Contains(s.text, "Cache it.") {
			t.Fatalf("answered in-band, so not also a message: %+v", s)
		}
	}
	ans, _, _ := f.st.AnswerOf(consult.ID)
	if ans.DeliveredAt == nil {
		t.Fatal("the in-band answer is delivered")
	}
	// A retry of the same call (a restart in between) returns the same answer, not a second consult.
	again := f.callAs(t, RoleWorker, "consult_manager", map[string]any{"kind": "ambiguity", "question": "Cache or not?", "context": "two readings"}, "c1")
	if again["status"] != "answered" || len(f.entriesOfKind(KindConsult)) != 1 {
		t.Fatalf("%v %d", again, len(f.entriesOfKind(KindConsult)))
	}
}

func TestSlowAnswerReturnsPendingThenArrivesAsOneMessage(t *testing.T) {
	f := newOrch(t)
	wid := f.startedWork(t)
	f.svc.ConsultWait = 30 * time.Millisecond
	out := f.callAs(t, RoleWorker, "consult_manager", map[string]any{"kind": "blocker", "question": "The API is gone."}, "c1")
	if out["status"] != "pending" || !strings.Contains(fmt.Sprint(out["note"]), "pending: continue with work that does not depend on this") {
		t.Fatalf("%v", out)
	}
	cs, _ := f.st.OpenConsults("w1")
	f.callAs(t, RoleManager, "answer_worker", map[string]any{"consult_id": float64(cs[0].ID), "answer": "Use the v2 API.", "class": "none", "facts": noFacts()}, "")
	for i := 0; i < 3; i++ {
		f.orch.Reconcile("w1")
	}
	var got []sentRecord
	for _, s := range f.agents.sendsTo(wid) {
		if strings.Contains(s.text, "Use the v2 API.") {
			got = append(got, s)
		}
	}
	if len(got) != 1 || got[0].source != RoleManager {
		t.Fatalf("exactly one message from the manager: %+v", got)
	}
	f.agents.ack(got[0].id)
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	ans, _, _ := f.st.AnswerOf(cs[0].ID)
	if ans.DeliveredAt == nil {
		t.Fatal("delivered after the ack")
	}
	n := 0
	for _, s := range f.agents.sendsTo(wid) {
		if strings.Contains(s.text, "Use the v2 API.") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d", n)
	}
	// Asking the same thing again finds the consult it made, which is answered by message already.
	again := f.callAs(t, RoleWorker, "consult_manager", map[string]any{"kind": "blocker", "question": "The API is gone."}, "c1")
	if len(f.entriesOfKind(KindConsult)) != 1 {
		t.Fatalf("%v", again)
	}
}

// An answer that arrives while the daemon is down for the waiting call (nobody waits any more) goes as a message.
func TestAnswerWithNoLiveWaiterGoesAsAMessage(t *testing.T) {
	f := newOrch(t)
	wid := f.startedWork(t)
	c, _, err := f.st.AppendEntry(store.WorkEntry{WorkID: "w1", Kind: KindConsult, FromRole: RoleWorker, ToRole: RoleManager, Body: "q", Data: map[string]any{"kind": "ambiguity", "question": "q"}, IdemKey: "orphan"})
	if err != nil {
		t.Fatal(err)
	}
	f.callAs(t, RoleManager, "answer_worker", map[string]any{"consult_id": float64(c.ID), "answer": "A.", "class": "none", "facts": noFacts()}, "")
	f.orch.Reconcile("w1")
	n := 0
	for _, s := range f.agents.sendsTo(wid) {
		if strings.Contains(s.text, "A.") && strings.Contains(s.text, "consult") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d", n)
	}
}

// Whatever the interleaving of the answer and the timeout, the answer is delivered one way only.
func TestConsultAnswerAndTimeoutRaceDeliversExactlyOnce(t *testing.T) {
	f := newOrch(t)
	f.startedWork(t)
	inband, message := 0, 0
	for i := 0; i < 150; i++ {
		f.svc.ConsultWait = time.Duration(i%4) * time.Millisecond
		idem := fmt.Sprintf("race%d", i)
		done := make(chan map[string]any, 1)
		go func() {
			out, err := f.svc.Call("w1", RoleWorker, "consult_manager", map[string]any{"kind": "ambiguity", "question": fmt.Sprintf("q%d", i)}, idem)
			if err != nil {
				t.Error(err)
			}
			m, _ := out.(map[string]any)
			done <- m
		}()
		var cid int64
		for cid == 0 {
			if e, ok, _ := f.st.EntryByIdem(key("w1", idem, "")); ok {
				cid = e.ID
			}
		}
		if _, err := f.svc.Call("w1", RoleManager, "answer_worker", map[string]any{"consult_id": float64(cid), "answer": fmt.Sprintf("a%d", i), "class": "none", "facts": noFacts()}, ""); err != nil {
			t.Fatal(err)
		}
		out := <-done
		ans, ok, _ := f.st.AnswerOf(cid)
		if !ok {
			t.Fatal("no answer")
		}
		// The orchestrator's view once nobody waits any more.
		deliverable := f.svc.Deliverable(ans)
		switch out["status"] {
		case "answered":
			inband++
			if deliverable || out["answer"] != fmt.Sprintf("a%d", i) {
				t.Fatalf("iteration %d: delivered in-band and also deliverable as a message (%v)", i, deliverable)
			}
		case "pending":
			message++
			if !deliverable {
				t.Fatalf("iteration %d: neither in-band nor deliverable as a message", i)
			}
		default:
			t.Fatalf("%v", out)
		}
	}
	t.Logf("in-band %d, message %d", inband, message)
}

func TestManagerAnsweringInProseGetsOneNudgeThenTheWorkIsStalled(t *testing.T) {
	f := newOrch(t)
	f.startedWork(t)
	f.svc.ConsultWait = time.Millisecond
	f.callAs(t, RoleWorker, "consult_manager", map[string]any{"kind": "plan_gap", "question": "Which module?"}, "c1")
	cs, _ := f.st.OpenConsults("w1")
	consult := cs[0]
	f.orch.Reconcile("w1") // the consult goes to the manager
	f.ackAll("m1")
	f.orch.Reconcile("w1")
	// The manager settles on its turn having written prose.
	f.agents.set("m1", SessionInfo{Exists: true, ChatID: "chat1", Settled: true})
	f.agents.mu.Lock()
	f.agents.last["m1"] = [2]string{"a1", "The worker should use the billing module."}
	f.agents.mu.Unlock()
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	nudges := f.entriesOfKind(KindDirective)
	count := 0
	for _, e := range nudges {
		if strings.HasPrefix(e.Title, "Reminder: answer consult") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("one nudge: %d", count)
	}
	if len(f.entriesOfKind(KindStalled)) != 0 {
		t.Fatal("not stalled yet")
	}
	// The nudge reaches the manager, which writes prose again.
	f.orch.Reconcile("w1")
	f.ackAll("m1")
	f.orch.Reconcile("w1")
	f.agents.mu.Lock()
	f.agents.last["m1"] = [2]string{"a2", "As I said, billing."}
	f.agents.mu.Unlock()
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	st := f.entriesOfKind(KindStalled)
	if len(st) != 1 || st[0].Data["consult"] == nil || int64(st[0].Data["consult"].(float64)) != consult.ID {
		t.Fatalf("%+v", st)
	}
	f.orch.Reconcile("w1")
	if len(f.entriesOfKind(KindStalled)) != 1 {
		t.Fatal("stalled once")
	}
}

func TestConsultPassedToTheOwnerIsNotNudged(t *testing.T) {
	f := newOrch(t)
	f.startedWork(t)
	f.svc.ConsultWait = time.Millisecond
	f.callAs(t, RoleWorker, "consult_manager", map[string]any{"kind": "approach_change", "question": "Rewrite it?"}, "c1")
	cs, _ := f.st.OpenConsults("w1")
	f.orch.Reconcile("w1")
	f.ackAll("m1")
	f.orch.Reconcile("w1")
	q := f.callAs(t, RoleManager, "ask_owner", map[string]any{"questions": []any{"Rewrite the module?"}, "context": "worker proposes it", "consult_id": float64(cs[0].ID)}, "")
	if q["status"] != "asked" {
		t.Fatalf("%v", q)
	}
	f.agents.set("m1", SessionInfo{Exists: true, ChatID: "chat1", Settled: true})
	f.agents.mu.Lock()
	f.agents.last["m1"] = [2]string{"a1", "I asked the owner."}
	f.agents.mu.Unlock()
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	for _, e := range f.entriesOfKind(KindDirective) {
		if strings.HasPrefix(e.Title, "Reminder: answer consult") {
			t.Fatalf("waiting on the owner is not a stall: %+v", e)
		}
	}
}

func TestWorkerIdleIsToldToTheManagerOncePerWorkerTurn(t *testing.T) {
	f := newOrch(t)
	wid := f.startedWork(t)
	f.ackAll("m1")
	setLast := func(id, text string) {
		f.agents.mu.Lock()
		f.agents.last[wid] = [2]string{id, text}
		f.agents.mu.Unlock()
	}
	// Working: nothing.
	setLast("a1", "Working on it.")
	f.orch.Reconcile("w1")
	if len(f.entriesOfKind(KindWorkerIdle)) != 0 {
		t.Fatal("a worker that is working is not idle")
	}
	f.agents.set(wid, SessionInfo{Exists: true, ChatID: "wchat-" + wid, Settled: true})
	for i := 0; i < 3; i++ {
		f.orch.Reconcile("w1")
	}
	idle := f.entriesOfKind(KindWorkerIdle)
	if len(idle) != 1 || idle[0].ToRole != RoleManager || !strings.Contains(idle[0].Body, "Working on it.") {
		t.Fatalf("%+v", idle)
	}
	// The manager sends it on; the next turn ends the same way: a second notice, for the new turn.
	f.callAs(t, RoleManager, "instruct_worker", map[string]any{"message": "Run the tests."}, "")
	f.orch.Reconcile("w1")
	f.ackAll(wid)
	f.orch.Reconcile("w1")
	setLast("a2", "Tests run, all green.")
	for i := 0; i < 3; i++ {
		f.orch.Reconcile("w1")
	}
	if n := len(f.entriesOfKind(KindWorkerIdle)); n != 2 {
		t.Fatalf("one per turn: %d", n)
	}
}

func TestWorkerWithAnOpenConsultIsNotIdle(t *testing.T) {
	f := newOrch(t)
	wid := f.startedWork(t)
	f.svc.ConsultWait = time.Millisecond
	f.callAs(t, RoleWorker, "consult_manager", map[string]any{"kind": "blocker", "question": "stuck"}, "c1")
	f.agents.set(wid, SessionInfo{Exists: true, ChatID: "wchat-" + wid, Settled: true})
	f.agents.mu.Lock()
	f.agents.last[wid] = [2]string{"a1", "Waiting for the manager."}
	f.agents.mu.Unlock()
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if len(f.entriesOfKind(KindWorkerIdle)) != 0 {
		t.Fatal("waiting on a consult is not idle")
	}
}

func TestReportDoneVerifyInstructBackAndComplete(t *testing.T) {
	f := newOrch(t)
	wid := f.startedWork(t)
	f.callAs(t, RoleWorker, "report_progress", map[string]any{"milestone": "schema migrated", "summary": "tables exist"}, "")
	out := f.callAs(t, RoleWorker, "report_done", map[string]any{"summary": "Implemented X.", "verification": "go test ./... passed"}, "d1")
	if out["status"] != "reported" {
		t.Fatalf("%v", out)
	}
	if w, _ := f.st.GetWork("w1"); w.Phase != PhaseVerifying {
		t.Fatalf("%s", w.Phase)
	}
	f.callAs(t, RoleWorker, "report_done", map[string]any{"summary": "Implemented X."}, "d2") // again: no change
	f.orch.Reconcile("w1")
	var told string
	for _, s := range f.agents.sendsTo("m1") {
		if strings.Contains(s.text, "reports it is done") {
			told = s.text
			if s.source != RoleWorker {
				t.Fatalf("source %s", s.source)
			}
		}
	}
	if !strings.Contains(told, "go test ./... passed") || !strings.Contains(told, "complete_work") {
		t.Fatalf("%q", told)
	}
	// Not idle while verifying.
	f.agents.set(wid, SessionInfo{Exists: true, ChatID: "wchat-" + wid, Settled: true})
	f.agents.mu.Lock()
	f.agents.last[wid] = [2]string{"a9", "Done."}
	f.agents.mu.Unlock()
	f.orch.Reconcile("w1")
	if len(f.entriesOfKind(KindWorkerIdle)) != 0 {
		t.Fatal("a worker waiting to be verified is not idle")
	}

	// The manager sends it back.
	f.callAs(t, RoleManager, "instruct_worker", map[string]any{"message": "Handle the empty case too."}, "")
	if w, _ := f.st.GetWork("w1"); w.Phase != PhaseImplementing {
		t.Fatalf("%s", w.Phase)
	}
	f.orch.Reconcile("w1")
	found := false
	for _, s := range f.agents.sendsTo(wid) {
		if strings.Contains(s.text, "Handle the empty case too.") && s.source == RoleManager {
			found = true
		}
	}
	if !found {
		t.Fatal("the instruction reaches the worker from the manager")
	}

	// Done again, then the manager completes the work.
	f.callAs(t, RoleWorker, "report_done", map[string]any{"summary": "Handled."}, "d3")
	if _, err := f.svc.Call("w1", RoleManager, "complete_work", map[string]any{"report": "All criteria hold."}, ""); err == nil || !strings.Contains(err.Error(), "type is required") {
		t.Fatalf("complete_work without a type must be refused: %v", err)
	}
	if _, err := f.svc.Call("w1", RoleManager, "complete_work", map[string]any{"type": "bogus", "report": "All criteria hold."}, ""); err == nil {
		t.Fatal("an unknown type is refused")
	}
	f.callAs(t, RoleManager, "complete_work", map[string]any{"type": "fix", "type_reason": "it repaired the empty case", "report": "All criteria hold."}, "")
	if w, _ := f.st.GetWork("w1"); w.Type != "fix" || w.TypeLabel != "Fix" || w.TypeSource != "planner" || w.TypeReason != "it repaired the empty case" {
		t.Fatalf("type not stored: %+v", w)
	}
	if w, _ := f.st.GetWork("w1"); w.Phase != PhaseDone {
		t.Fatalf("%s", w.Phase)
	}
	cps := f.entriesOfKind(KindCheckpoint)
	if len(cps) != 1 || cps[0].Data["completion"] != true || cps[0].ToRole != RoleOwner || !strings.Contains(cps[0].Body, "All criteria hold.") {
		t.Fatalf("%+v", cps)
	}
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	closed := fmt.Sprint(f.agents.closed)
	if strings.Contains(closed, "m1") || !strings.Contains(closed, wid) {
		t.Fatalf("the worker is closed and the master stays: %v", f.agents.closed)
	}
	if w, _ := f.st.GetWork("w1"); w.Closed || w.Phase != PhasePROpen {
		t.Fatalf("the item waits on its pull request: %+v", w)
	}
}

func TestPlanRevisionAfterHandoffIsGatedByThePolicy(t *testing.T) {
	for _, tc := range []struct {
		level    int
		toldNow  bool
		proposed bool
	}{{1, true, false}, {3, true, false}, {5, true, false}, {7, false, true}, {9, false, true}} {
		t.Run(fmt.Sprintf("level %d", tc.level), func(t *testing.T) {
			f := newOrch(t)
			if _, err := f.st.UpdateWork("w1", func(w *store.Work) error {
				w.Autonomy = tc.level
				w.PolicyJSON = Resolve(tc.level).Marshal()
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			wid := f.startedWork(t)
			f.ackAll("m1")
			out := f.callAs(t, RoleManager, "update_plan", map[string]any{"body": "Plan body: do X and Y.", "change_note": "also Y", "change_class": "plan_revision"}, "")
			if (out["state"] == store.PlanProposed) != tc.proposed {
				t.Fatalf("%v", out)
			}
			f.orch.Reconcile("w1")
			told := func() []sentRecord {
				var r []sentRecord
				for _, s := range f.agents.sendsTo(wid) {
					if strings.Contains(s.text, "Plan version 2") {
						r = append(r, s)
					}
				}
				return r
			}
			if (len(told()) == 1) != tc.toldNow {
				t.Fatalf("worker told = %d, want told %v", len(told()), tc.toldNow)
			}
			if tc.toldNow {
				if !strings.Contains(told()[0].text, "also Y") || !strings.Contains(told()[0].text, "get_plan") {
					t.Fatalf("%q", told()[0].text)
				}
				if plan := f.callAs(t, RoleWorker, "get_plan", nil, ""); plan["version"] != 2 {
					t.Fatalf("%v", plan)
				}
				return
			}
			// Waiting for the owner: the worker still sees version 1, and the owner has an item.
			if plan := f.callAs(t, RoleWorker, "get_plan", nil, ""); plan["version"] != 1 {
				t.Fatalf("%v", plan)
			}
			items, _ := f.st.OwnerItems("w1")
			if len(items) != 1 || items[0].Data["kind"] != "plan_revision" {
				t.Fatalf("%+v", items)
			}
			if _, err := f.svc.Approve("w1", 2); err != nil {
				t.Fatal(err)
			}
			f.orch.Reconcile("w1")
			if len(told()) != 1 {
				t.Fatalf("told only after approval: %d", len(told()))
			}
		})
	}
}

func TestRejectedRevisionTellsTheManagerWhyAndNeverTheWorker(t *testing.T) {
	f := newOrch(t)
	if _, err := f.st.UpdateWork("w1", func(w *store.Work) error { w.Autonomy = 7; w.PolicyJSON = Resolve(7).Marshal(); return nil }); err != nil {
		t.Fatal(err)
	}
	wid := f.startedWork(t)
	f.callAs(t, RoleManager, "update_plan", map[string]any{"body": "Plan body: do Z.", "change_note": "switch to Z"}, "")
	if _, err := f.svc.Reject("w1", 2, "Z is out of scope"); err != nil {
		t.Fatal(err)
	}
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	for _, s := range f.agents.sendsTo(wid) {
		if strings.Contains(s.text, "Plan version") || strings.Contains(s.text, "Z is out of scope") {
			t.Fatalf("the worker never sees a rejected revision: %+v", s)
		}
	}
	got := false
	for _, s := range f.agents.sendsTo("m1") {
		if strings.Contains(s.text, "Z is out of scope") {
			got = true
		}
	}
	if !got {
		t.Fatal("the manager is told the owner's reason")
	}
}

func TestAutonomyChangesAreNeverToldToTheWorker(t *testing.T) {
	f := newOrch(t)
	wid := f.startedWork(t)
	if _, err := f.svc.SetAutonomy("w1", 9); err != nil {
		t.Fatal(err)
	}
	f.orch.Reconcile("w1")
	for _, s := range f.agents.sendsTo(wid) {
		if strings.Contains(strings.ToLower(s.text), "autonomy") {
			t.Fatalf("%+v", s)
		}
	}
	mgr := false
	for _, s := range f.agents.sendsTo("m1") {
		mgr = mgr || strings.Contains(s.text, "autonomy")
	}
	if !mgr {
		t.Fatal("the manager is told")
	}
}

func TestTheWorkerHasNoToolThatReachesTheOwner(t *testing.T) {
	f := newOrch(t)
	f.startedWork(t)
	allowed := map[string]bool{"get_plan": true, "consult_manager": true, "report_progress": true, "report_done": true}
	for _, tl := range ToolsFor(RoleWorker) {
		if !allowed[tl.Name] {
			t.Fatalf("unexpected worker tool %q", tl.Name)
		}
	}
	for _, tl := range ManagerTools() {
		if ToolAllowed(RoleWorker, tl.Name) {
			t.Fatalf("the worker must not have %q", tl.Name)
		}
		if _, err := f.svc.Call("w1", RoleWorker, tl.Name, map[string]any{"questions": []any{"?"}, "context": "c", "body": "b", "title": "t", "kind": "finding"}, ""); err == nil {
			t.Fatalf("%s must be refused for the worker", tl.Name)
		}
	}
	for _, name := range []string{"answer_worker", "instruct_worker", "complete_work", "ask_owner"} {
		if ToolAllowed(RoleWorker, name) {
			t.Fatalf("the worker must not have %q", name)
		}
	}
	if items, _ := f.st.OwnerItems("w1"); len(items) != 0 {
		t.Fatalf("nothing reached the owner: %+v", items)
	}
	// And the manager has none of the worker's.
	for _, name := range []string{"consult_manager", "report_done", "get_plan", "report_progress"} {
		if ToolAllowed(RoleManager, name) {
			t.Fatalf("the manager must not have %q", name)
		}
	}
}

func TestClosingAWorkSessionPausesTheWorkAndAsksTheOwner(t *testing.T) {
	f := newOrch(t)
	wid := f.startedWork(t)
	f.agents.set(wid, SessionInfo{Exists: true, Closed: true})
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	w, _ := f.st.GetWork("w1")
	if !w.Paused {
		t.Fatal("paused")
	}
	items, _ := f.st.OwnerItems("w1")
	if len(items) != 1 || items[0].Data["kind"] != "session_closed" || items[0].Data["role"] != RoleWorker || items[0].Title != "A session was closed. Resume, restart it, or close the work?" {
		t.Fatalf("%+v", items)
	}
	if len(f.agents.resumes)+len(f.agents.restarts) != 0 {
		t.Fatal("a closed session is not a crash")
	}
	// Resuming withdraws the item.
	if _, err := f.svc.SetPaused("w1", false); err != nil {
		t.Fatal(err)
	}
	if items, _ = f.st.OwnerItems("w1"); len(items) != 0 {
		t.Fatalf("%+v", items)
	}
}

func TestClosedManagerIsNotACrashEither(t *testing.T) {
	f := newOrch(t)
	f.agents.set("m1", SessionInfo{Exists: true, Closed: true})
	f.orch.Reconcile("w1")
	if len(f.agents.resumes)+len(f.agents.restarts) != 0 {
		t.Fatal("not a crash")
	}
	if items, _ := f.st.OwnerItems("w1"); len(items) != 1 {
		t.Fatalf("%+v", items)
	}
}

func TestExitedWorkerIsResumedOnceThenRelaunchedFreshFromPlanLedgerAndGit(t *testing.T) {
	f := newOrch(t)
	wid := f.startedWork(t)
	f.agents.set(wid, SessionInfo{Exists: true, Exited: true, ChatID: "dead"})
	f.agents.onResume = func(a *fakeAgents, id string) { a.set(id, SessionInfo{Exists: true, Exited: true, ChatID: "dead2"}) }
	f.orch.Reconcile("w1")
	if len(f.agents.resumes) != 1 || f.agents.resumes[0] != wid {
		t.Fatalf("%v", f.agents.resumes)
	}
	f.orch.Reconcile("w1") // still dead: the second attempt is a fresh conversation
	if len(f.agents.restarts) != 1 {
		t.Fatalf("%v", f.agents.restarts)
	}
	p := f.agents.restarts[0]
	for _, want := range []string{"Plan body: do X.", "3 commits, 2 files changed", "taking over as the implementer", "Ledger so far"} {
		if !strings.Contains(p, want) {
			t.Errorf("bootstrap lacks %q:\n%s", want, p)
		}
	}
	notes := 0
	for _, e := range f.entriesOfKind(KindProgress) {
		if e.Title == "Worker restarted" {
			notes++
		}
	}
	if notes != 2 {
		t.Fatalf("%d", notes)
	}
}

func TestDaemonRestartSendsTheWorkerOneResumedMessage(t *testing.T) {
	f := newOrch(t)
	wid := f.startedWork(t)
	f.svc.ConsultWait = time.Millisecond
	f.callAs(t, RoleWorker, "consult_manager", map[string]any{"kind": "ambiguity", "question": "which?"}, "c1")
	f.agents.cutOff[wid] = true
	f.newOrchestrator()
	f.agents.set(wid, SessionInfo{Exists: true, ChatID: "restored"})
	for i := 0; i < 3; i++ {
		f.orch.Reconcile("w1")
	}
	n := 0
	for _, s := range f.agents.sendsTo(wid) {
		if strings.Contains(s.text, "was resumed") {
			n++
			if s.source != RoleSystem || !strings.Contains(s.text, "cut off") || !strings.Contains(s.text, "consult #") || !strings.Contains(s.text, "get_plan") {
				t.Fatalf("%q", s.text)
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d", n)
	}
}

func TestPRMergedIsRoutedToTheWorkItemNotAClose(t *testing.T) {
	f := newOrch(t)
	wid := f.startedWork(t)
	if err := f.svc.PRMerged("w1", wid, []int{42}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.PRMerged("w1", wid, []int{42}); err != nil { // the poller sees it again
		t.Fatal(err)
	}
	w, _ := f.st.GetWork("w1")
	if w.Phase != PhaseVerifying || w.Closed {
		t.Fatalf("%+v", w)
	}
	f.orch.Reconcile("w1")
	n := 0
	for _, s := range f.agents.sendsTo("m1") {
		if strings.Contains(s.text, "pull request (#42)") {
			n++
		}
	}
	if n != 1 || len(f.agents.closed) != 0 {
		t.Fatalf("told %d times, closed %v", n, f.agents.closed)
	}
}

func TestReconcileWithAWorkerIsIdempotent(t *testing.T) {
	f := newOrch(t)
	wid := f.startedWork(t)
	f.svc.ConsultWait = time.Millisecond
	f.callAs(t, RoleWorker, "consult_manager", map[string]any{"kind": "ambiguity", "question": "which?"}, "c1")
	f.ackAll("m1")
	f.ackAll(wid)
	f.orch.Reconcile("w1")
	f.ackAll("m1")
	f.ackAll(wid)
	f.orch.Reconcile("w1")
	snapshot := func() string {
		es, _ := f.st.ListEntries("w1", 0, 0)
		var b strings.Builder
		for _, e := range es {
			fmt.Fprintf(&b, "%d:%s:%v|", e.ID, e.Kind, e.DeliveredAt != nil)
		}
		w, _ := f.st.GetWork("w1")
		fmt.Fprintf(&b, "m=%d w=%d phase=%s started=%d", len(f.agents.sendsTo("m1")), len(f.agents.sendsTo(wid)), w.Phase, len(f.agents.started))
		return b.String()
	}
	first := snapshot()
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if second := snapshot(); second != first {
		t.Fatalf("not idempotent:\n%s\n%s", first, second)
	}
}

func TestFailingToStartTheWorkerIsReportedAfterFourTries(t *testing.T) {
	f := newOrch(t)
	f.agents.startErr = fmt.Errorf("no worktree")
	f.readyWork(t)
	for i := 0; i < 6; i++ {
		f.orch.Reconcile("w1")
	}
	if n := len(f.entriesOfKind(KindStalled)); n != 1 {
		t.Fatalf("%d", n)
	}
	f.agents.startErr = nil
	f.newOrchestrator() // the next daemon tries again
	f.orch.Reconcile("w1")
	if len(f.agents.started) != 1 {
		t.Fatalf("%d", len(f.agents.started))
	}
}
