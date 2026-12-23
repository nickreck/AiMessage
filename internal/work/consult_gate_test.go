//go:build integration

package work

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
)

// noFacts is the five facts all false.
func noFacts() map[string]any {
	return factsWith()
}

func factsWith(yes ...string) map[string]any {
	m := map[string]any{}
	for _, k := range AnswerFacts {
		m[k] = false
	}
	for _, k := range yes {
		m[k] = true
	}
	return m
}

func (f *svcFixture) newConsult(t *testing.T, n int) store.WorkEntry {
	t.Helper()
	c, _, err := f.st.AppendEntry(store.WorkEntry{WorkID: "w1", Kind: KindConsult, FromRole: RoleWorker, ToRole: RoleManager, Body: "Which way?",
		Data: map[string]any{"kind": "ambiguity", "question": "Which way?", "context": "two readings", "piece": "p1"}, IdemKey: fmt.Sprintf("c%d", n)})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (f *svcFixture) answer(t *testing.T, c store.WorkEntry, class string, facts map[string]any) map[string]any {
	t.Helper()
	return f.call(t, "answer_worker", map[string]any{"consult_id": float64(c.ID), "answer": "Go left.", "class": class, "facts": facts}, "")
}

func (f *svcFixture) kinds(kind string) []store.WorkEntry {
	es, _ := f.st.EntriesOfKind("w1", kind)
	return es
}

func TestAnswerWorkerIsGatedByTheAutonomyPolicy(t *testing.T) {
	cases := []struct {
		name  string
		class string
		facts []string
		// what happens at levels 1, 5 and 9: decide/inform/ask
		want [3]string
		eff  string
	}{
		{"fact lookup", "none", nil, [3]string{"decide", "decide", "decide"}, "none"},
		{"unimportant approach", "approach", nil, [3]string{"decide", "inform", "ask"}, "approach"},
		{"security fact forces risky", "approach", []string{"security_relevant"}, [3]string{"ask", "ask", "ask"}, "risky"},
		{"scope fact forces scope", "approach", []string{"changes_acceptance_or_scope"}, [3]string{"inform", "ask", "ask"}, "scope"},
		{"irreversible beats scope", "scope", []string{"changes_acceptance_or_scope", "irreversible_or_external"}, [3]string{"ask", "ask", "ask"}, "risky"},
	}
	for _, tc := range cases {
		for i, level := range []int{1, 5, 9} {
			t.Run(fmt.Sprintf("%s/level%d", tc.name, level), func(t *testing.T) {
				f := newSvc(t, level)
				c := f.newConsult(t, 1)
				out := f.answer(t, c, tc.class, factsWith(tc.facts...))
				ans, answered, _ := f.st.AnswerOf(c.ID)
				switch tc.want[i] {
				case "decide", "inform":
					if out["status"] != "sent" || !answered {
						t.Fatalf("delivered: %v", out)
					}
					if ans.Data["disposition"] != tc.want[i] || ans.Data["held"] != false || ans.Data["effective_class"] != tc.eff || ans.Data["class"] != tc.class {
						t.Fatalf("%+v", ans.Data)
					}
					cps := f.kinds(KindCheckpoint)
					if tc.want[i] == "inform" {
						if len(cps) != 1 || !strings.HasPrefix(cps[0].Title, "Answered the builder: Which way?") || cps[0].Body == "" || !strings.Contains(cps[0].Body, "Go left.") || cps[0].ToRole != RoleOwner {
							t.Fatalf("a checkpoint to the owner: %+v", cps)
						}
					} else if len(cps) != 0 {
						t.Fatalf("no checkpoint: %+v", cps)
					}
					if len(f.kinds(KindOwnerQuestion)) != 0 {
						t.Fatal("no question for the owner")
					}
				case "ask":
					if out["status"] != "held" || answered {
						t.Fatalf("held, not delivered: %v", out)
					}
					qs := f.kinds(KindOwnerQuestion)
					if len(qs) != 1 || qs[0].Data["kind"] != "consult" || qs[0].Data["recommended_answer"] != "Go left." || int64(qs[0].Data["consult"].(float64)) != c.ID || qs[0].Data["class"] != tc.eff || qs[0].Data["question"] != "Which way?" {
						t.Fatalf("%+v", qs)
					}
					if int64(out["question"].(int64)) != qs[0].ID {
						t.Fatalf("%v", out)
					}
					held := f.kinds(KindConsultHeld)
					if len(held) != 1 || held[0].ReplyTo != c.ID || held[0].FromRole != RoleManager || held[0].ToRole != RoleOwner || held[0].Body != "Go left." ||
						held[0].Data["held"] != true || held[0].Data["disposition"] != "ask" || held[0].Data["effective_class"] != tc.eff {
						t.Fatalf("%+v", held)
					}
				}
			})
		}
	}
}

func TestAnswerWorkerNeedsClassAndEveryFact(t *testing.T) {
	f := newSvc(t, 5)
	c := f.newConsult(t, 1)
	for _, args := range []map[string]any{
		{"consult_id": float64(c.ID), "answer": "x"},
		{"consult_id": float64(c.ID), "answer": "x", "class": "none"},
		{"consult_id": float64(c.ID), "answer": "x", "class": "bogus", "facts": noFacts()},
		{"consult_id": float64(c.ID), "answer": "x", "class": "none", "facts": map[string]any{"adds_cost": false}},
	} {
		if _, err := f.Call("w1", RoleManager, "answer_worker", args, ""); err == nil {
			t.Fatalf("refused: %v", args)
		}
	}
	if _, ok, _ := f.st.AnswerOf(c.ID); ok {
		t.Fatal("nothing was answered")
	}
}

func TestHeldAnswerIsDeliveredOnlyAfterTheOwnerAnswers(t *testing.T) {
	f := newSvc(t, 5)
	c := f.newConsult(t, 1)
	first := f.answer(t, c, "scope", noFacts())
	if first["status"] != "held" {
		t.Fatalf("%v", first)
	}
	// Idempotent: the same question, no second one, still held, whatever the class says now.
	again := f.answer(t, c, "none", noFacts())
	if again["status"] != "held" || again["question"] != first["question"] || len(f.kinds(KindOwnerQuestion)) != 1 || len(f.kinds(KindConsultHeld)) != 1 {
		t.Fatalf("%v %v", first, again)
	}
	// A held answer is not an answer: the waiting builder is not woken by it.
	if _, ok, _ := f.st.AnswerOf(c.ID); ok {
		t.Fatal("AnswerOf must not find a consult_held entry")
	}
	if open, _ := f.st.OpenConsults("w1"); len(open) != 1 {
		t.Fatalf("still open: %+v", open)
	}
	qid := int64(first["question"].(int64))
	if _, err := f.AnswerQuestion("w1", qid, Answer{Text: "Go right."}); err != nil {
		t.Fatal(err)
	}
	out := f.answer(t, c, "scope", noFacts())
	if out["status"] != "sent" || out["disposition"] != DispositionOwnerAnswered {
		t.Fatalf("%v", out)
	}
	ans, ok, _ := f.st.AnswerOf(c.ID)
	if !ok || ans.Data["disposition"] != DispositionOwnerAnswered || ans.Data["held"] != false || int64(ans.Data["owner_question"].(float64)) != qid {
		t.Fatalf("%+v", ans)
	}
	owner := f.kinds(KindOwnerAnswer)
	if len(owner) != 1 || int64(owner[0].Data["consult"].(float64)) != c.ID || !strings.Contains(EntryText(owner[0]), fmt.Sprintf("answer_worker(consult_id=%d", c.ID)) {
		t.Fatalf("the owner's answer points the manager back at the consult: %+v", owner)
	}
}

func TestAskOwnerLinkedConsultIsHeldThenDelivered(t *testing.T) {
	f := newSvc(t, 1) // the policy alone would let this through
	c := f.newConsult(t, 1)
	q := f.call(t, "ask_owner", map[string]any{"questions": []any{"Which way?"}, "consult_id": float64(c.ID)}, "")
	if out := f.answer(t, c, "approach", noFacts()); out["status"] != "held" || out["question"] != q["question"] {
		t.Fatalf("an open linked question holds it: %v", out)
	}
	if _, err := f.AnswerQuestion("w1", q["question"].(int64), Answer{Text: "left"}); err != nil {
		t.Fatal(err)
	}
	if out := f.answer(t, c, "approach", noFacts()); out["status"] != "sent" {
		t.Fatalf("%v", out)
	}
}

// The builder's in-band wait is not ended by a held answer and gets the real answer when it comes.
func TestWaitingBuilderIsNotWokenByAHeldAnswer(t *testing.T) {
	f := newOrch(t)
	f.startedWork(t)
	f.svc.ConsultWait = 30 * time.Second
	done := make(chan map[string]any, 1)
	go func() {
		out, _ := f.svc.Call("w1", RoleWorker, "consult_manager", map[string]any{"kind": "approach_change", "question": "Rewrite it?"}, "c1")
		m, _ := out.(map[string]any)
		done <- m
	}()
	var c store.WorkEntry
	waitUntil(t, "the consult is recorded", func() bool {
		cs, _ := f.st.OpenConsults("w1")
		if len(cs) == 1 {
			c = cs[0]
		}
		return len(cs) == 1
	})
	waitUntil(t, "the builder waits", func() bool { return f.svc.isWaiting(c.ID) })
	held := f.callAs(t, RoleManager, "answer_worker", map[string]any{"consult_id": float64(c.ID), "answer": "Yes.", "class": "scope", "facts": factsWith("changes_acceptance_or_scope")}, "")
	if held["status"] != "held" {
		t.Fatalf("%v", held)
	}
	select {
	case r := <-done:
		t.Fatalf("the builder was woken by a held answer: %v", r)
	case <-time.After(600 * time.Millisecond): // a short window only asserts that nothing happens
	}
	qid := held["question"].(int64)
	if _, err := f.svc.AnswerQuestion("w1", qid, Answer{Text: "No, keep it."}); err != nil {
		t.Fatal(err)
	}
	f.callAs(t, RoleManager, "answer_worker", map[string]any{"consult_id": float64(c.ID), "answer": "No, keep it.", "class": "scope", "facts": factsWith("changes_acceptance_or_scope")}, "")
	select {
	case r := <-done:
		if r["status"] != "answered" || r["answer"] != "No, keep it." {
			t.Fatalf("%v", r)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the builder never got the answer")
	}
}

// When the builder's wait has already ended, the answer released by the owner goes as one message.
func TestReleasedAnswerReachesAnExpiredWaitAsAMessage(t *testing.T) {
	f := newOrch(t)
	wid := f.startedWork(t)
	f.svc.ConsultWait = time.Millisecond
	out := f.callAs(t, RoleWorker, "consult_manager", map[string]any{"kind": "approach_change", "question": "Rewrite it?"}, "c1")
	if out["status"] != "pending" {
		t.Fatalf("%v", out)
	}
	cs, _ := f.st.OpenConsults("w1")
	held := f.callAs(t, RoleManager, "answer_worker", map[string]any{"consult_id": float64(cs[0].ID), "answer": "Rewrite.", "class": "risky", "facts": noFacts()}, "")
	if held["status"] != "held" {
		t.Fatalf("risky is always asked: %v", held)
	}
	for i := 0; i < 3; i++ {
		f.orch.Reconcile("w1")
	}
	for _, s := range f.agents.sendsTo(wid) {
		if strings.Contains(s.text, "Rewrite.") {
			t.Fatalf("the builder is told nothing while it is held: %+v", s)
		}
	}
	if _, err := f.svc.AnswerQuestion("w1", held["question"].(int64), Answer{Text: "Rewrite, carefully."}); err != nil {
		t.Fatal(err)
	}
	f.callAs(t, RoleManager, "answer_worker", map[string]any{"consult_id": float64(cs[0].ID), "answer": "Rewrite, carefully.", "class": "risky", "facts": noFacts()}, "")
	for i := 0; i < 3; i++ {
		f.orch.Reconcile("w1")
	}
	n := 0
	for _, s := range f.agents.sendsTo(wid) {
		if strings.Contains(s.text, "Rewrite, carefully.") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("exactly one message to the builder: %d", n)
	}
}

func TestConsultNudgeIsSilentWhileHeldForTheOwner(t *testing.T) {
	f := newOrch(t)
	f.startedWork(t)
	f.svc.ConsultWait = time.Millisecond
	f.callAs(t, RoleWorker, "consult_manager", map[string]any{"kind": "approach_change", "question": "Rewrite it?"}, "c1")
	cs, _ := f.st.OpenConsults("w1")
	f.orch.Reconcile("w1")
	f.ackAll("m1")
	f.orch.Reconcile("w1")
	held := f.callAs(t, RoleManager, "answer_worker", map[string]any{"consult_id": float64(cs[0].ID), "answer": "Yes.", "class": "risky", "facts": noFacts()}, "")
	if held["status"] != "held" {
		t.Fatalf("%v", held)
	}
	f.agents.set("m1", SessionInfo{Exists: true, ChatID: "chat1", Settled: true})
	f.agents.mu.Lock()
	f.agents.last["m1"] = [2]string{"a1", "Waiting for the owner."}
	f.agents.mu.Unlock()
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	for _, e := range f.entriesOfKind(KindDirective) {
		if strings.HasPrefix(e.Title, "Reminder: answer consult") {
			t.Fatalf("held for the owner is not a stall: %+v", e)
		}
	}
	if len(f.entriesOfKind(KindStalled)) != 0 {
		t.Fatal("not stalled")
	}
}
