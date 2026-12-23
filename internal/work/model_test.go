//go:build integration

package work

import (
	"fmt"
	"math/rand"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
)

// legalPhase lists the phase moves a work item may make; everything else is a bug.
var legalPhase = map[string]map[string]bool{
	PhasePlanning:         {PhaseAwaitingApproval: true, PhaseReady: true},
	PhaseAwaitingApproval: {PhasePlanning: true, PhaseReady: true},
	PhaseReady:            {PhaseImplementing: true},
	PhaseImplementing:     {PhaseVerifying: true, PhaseDone: true},
	PhaseVerifying:        {PhaseImplementing: true, PhaseDone: true},
	PhaseDone:             {},
}

var ledgerMark = regexp.MustCompile(`\(ledger #(\d+)\)`)

// TestReconcileModel applies random sequences of events (owner messages and answers, plan
// revisions, approvals, crashes and restarts of either agent, daemon restarts, pause and resume,
// consults, the worker stopping or reporting done) and checks the invariants after each run:
// exactly one worker, no ledger entry delivered twice into one conversation, no lost owner answer,
// phases only move in legal ways, and no reconcile panicked.
func TestReconcileModel(t *testing.T) {
	for seed := int64(1); seed <= 25; seed++ {
		seed := seed
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) { runModel(t, seed) })
	}
}

func runModel(t *testing.T, seed int64) {
	rng := rand.New(rand.NewSource(seed))
	f := newOrch(t)
	f.svc.ConsultWait = time.Millisecond
	f.limit = 0
	f.newOrchestrator()
	f.kickoff(t)
	chat := 0
	newChat := func(id string) {
		chat++
		f.agents.set(id, SessionInfo{Exists: true, ChatID: fmt.Sprintf("%s-chat%d", id, chat)})
	}
	f.agents.onResume = func(a *fakeAgents, id string) { newChat2(a, id, &chat) }
	_ = newChat
	call := func(role, name string, args map[string]any, idem string) {
		_, _ = f.svc.Call("w1", role, name, args, idem)
	}
	n := 0
	uniq := func() string { n++; return fmt.Sprintf("k%d", n) }
	workerID := func() string { w, _ := f.st.GetWork("w1"); return w.WorkerSession }
	ackAll := func() {
		f.ackAll("m1")
		if wid := workerID(); wid != "" {
			f.ackAll(wid)
		}
	}
	plan := 0
	ops := []func(){
		func() { f.orch.Reconcile("w1") },
		func() { f.orch.Reconcile("w1"); ackAll() },
		func() { _, _ = f.svc.SendMessage("w1", "msg "+uniq()) },
		func() {
			call(RoleManager, "ask_owner", map[string]any{"questions": []any{"q " + uniq()}, "context": "c"}, uniq())
		},
		func() {
			if items, _ := f.st.OwnerItems("w1"); len(items) > 0 && items[0].Kind == KindOwnerQuestion {
				_, _ = f.svc.AnswerQuestion("w1", items[0].ID, Answer{Text: "a " + uniq()})
			}
		},
		func() {
			plan++
			call(RoleManager, "update_plan", map[string]any{"body": fmt.Sprintf("plan %d", plan), "change_note": "n", "change_class": []string{"plan_revision", "scope"}[rng.Intn(2)]}, uniq())
		},
		func() { call(RoleManager, "submit_plan", nil, uniq()) },
		func() {
			if items, _ := f.st.OwnerItems("w1"); len(items) > 0 && items[0].Kind == KindApprovalRequest {
				v, _ := items[0].Data["version"].(float64)
				if rng.Intn(4) == 0 {
					_, _ = f.svc.Reject("w1", int(v), "no")
				} else {
					_, _ = f.svc.Approve("w1", int(v))
				}
			}
		},
		func() { // the manager crashes
			if i := f.agents.Info("m1"); i.Exists {
				f.agents.set("m1", SessionInfo{Exists: true, Exited: true, ChatID: i.ChatID})
			}
		},
		func() { // the worker crashes
			if wid := workerID(); wid != "" {
				if i := f.agents.Info(wid); i.Exists {
					f.agents.set(wid, SessionInfo{Exists: true, Exited: true, ChatID: i.ChatID})
				}
			}
		},
		func() { // the daemon restarts: new orchestrator and service, sessions restored on new conversations
			f.svc = &Service{Store: f.st, ConsultWait: time.Millisecond}
			f.newOrchestrator()
			for _, id := range []string{"m1", workerID()} {
				if id != "" && f.agents.Info(id).Exists {
					newChat2(f.agents, id, &chat)
				}
			}
		},
		func() { _, _ = f.svc.SetPaused("w1", rng.Intn(2) == 0) },
		func() { // settled sessions
			f.agents.mu.Lock()
			f.agents.last["m1"] = [2]string{"mm" + uniq(), "done thinking"}
			if wid := workerID(); wid != "" {
				f.agents.last[wid] = [2]string{"wm" + uniq(), "stopped"}
			}
			f.agents.mu.Unlock()
			for _, id := range []string{"m1", workerID()} {
				if i := f.agents.Info(id); id != "" && i.Exists && !i.Exited {
					i.Settled = true
					f.agents.set(id, i)
				}
			}
		},
		func() {
			call(RoleWorker, "consult_manager", map[string]any{"kind": "ambiguity", "question": "q " + uniq()}, uniq())
		},
		func() {
			if cs, _ := f.st.OpenConsults("w1"); len(cs) > 0 {
				call(RoleManager, "answer_worker", map[string]any{"consult_id": float64(cs[0].ID), "answer": "ans " + uniq(), "class": "none", "facts": noFacts()}, "")
			}
		},
		func() { call(RoleWorker, "report_done", map[string]any{"summary": "s " + uniq()}, uniq()) },
		func() { call(RoleManager, "instruct_worker", map[string]any{"message": "do " + uniq()}, uniq()) },
		func() { f.now = f.now.Add(time.Minute) },
	}
	for i := 0; i < 80; i++ {
		ops[rng.Intn(len(ops))]()
		if i%7 == 0 {
			f.orch.Reconcile("w1")
		}
		checkModel(t, f, seed, i)
	}

	// Quiesce: resume, revive crashed sessions, and let reconciling and acknowledging run until
	// nothing is pending.
	for _, id := range []string{"m1", workerID()} {
		if id != "" {
			if i := f.agents.Info(id); i.Exists && i.Exited {
				f.agents.set(id, SessionInfo{Exists: true, ChatID: i.ChatID + "-up"})
			}
		}
	}
	if w, _ := f.st.GetWork("w1"); w.Paused {
		_, _ = f.svc.SetPaused("w1", false)
	}
	f.agents.onResume = nil
	for i := 0; i < 30; i++ {
		f.orch.Reconcile("w1")
		ackAll()
	}
	checkModel(t, f, seed, -1)
	fw, _ := f.st.GetWork("w1")
	t.Logf("seed %d ended in %s, worker %q, %d ledger entries", seed, fw.Phase, fw.WorkerSession, len(f.entriesOfKind(KindDirective)))
	// No lost answers: every owner answer and consult answer addressed to a live session reached it.
	for _, kind := range []string{KindOwnerAnswer, KindConsultAnswer} {
		for _, e := range f.entriesOfKind(kind) {
			if cur, _ := f.st.GetEntry(e.ID); cur.DeliveredAt == nil {
				t.Errorf("seed %d: %s #%d was never delivered", seed, kind, e.ID)
			}
		}
	}
}

func newChat2(a *fakeAgents, id string, chat *int) {
	*chat++
	a.set(id, SessionInfo{Exists: true, ChatID: fmt.Sprintf("%s-chat%d", id, *chat)})
}

func checkModel(t *testing.T, f *orchFixture, seed int64, step int) {
	t.Helper()
	w, err := f.st.GetWork("w1")
	if err != nil {
		t.Fatal(err)
	}
	// Exactly one worker: one start at most, and it is the item's worker.
	f.agents.mu.Lock()
	started := append([]string(nil), f.agents.started...)
	sends := append([]sentRecord(nil), f.agents.sends...)
	f.agents.mu.Unlock()
	if len(started) > 1 || (len(started) == 1 && started[0] != w.WorkerSession) {
		t.Fatalf("seed %d step %d: workers started %v, work says %q", seed, step, started, w.WorkerSession)
	}
	// No entry twice into one conversation of one session.
	seen := map[string]bool{}
	for _, s := range sends {
		for _, m := range ledgerMark.FindAllStringSubmatch(s.text, -1) {
			key := s.session + "|" + s.chat + "|" + m[1]
			if seen[key] {
				t.Fatalf("seed %d step %d: ledger #%s sent twice into %s/%s", seed, step, m[1], s.session, s.chat)
			}
			seen[key] = true
		}
	}
	// Phases move legally.
	phases, _ := f.st.EntriesOfKind("w1", KindPhase)
	for _, e := range phases {
		from, _ := e.Data["from"].(string)
		to, _ := e.Data["to"].(string)
		if from == "" || to == "" {
			continue // a pause, resume or close entry
		}
		if !legalPhase[from][to] {
			t.Fatalf("seed %d step %d: illegal phase move %s -> %s", seed, step, from, to)
		}
	}
	if h := f.orch.Health("w1"); h.Panics != 0 {
		t.Fatalf("seed %d step %d: a reconcile panicked", seed, step)
	}
	if strings.Contains(w.Phase, "?") {
		t.Fatal(w.Phase)
	}
	_ = store.PlanCurrent
}
