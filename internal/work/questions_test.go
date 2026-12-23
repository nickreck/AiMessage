//go:build integration

package work

import (
	"testing"
	"time"
)

func TestQuestionsReadModelAndSummary(t *testing.T) {
	f := newSvc(t, 5)
	now := time.Unix(1_700_000_000, 0)
	f.Now = func() time.Time { return now }

	alone := f.newConsult(t, 1)   // answered at once: nothing for the owner
	told := f.newConsult(t, 2)    // approach at level 5: answered and the owner told
	held := f.newConsult(t, 3)    // scope at level 5: held for the owner
	waiting := f.newConsult(t, 4) // not answered

	f.answer(t, alone, "none", noFacts())
	f.answer(t, told, "approach", noFacts())
	h := f.answer(t, held, "approach", factsWith("changes_acceptance_or_scope"))
	if h["status"] != "held" {
		t.Fatalf("%v", h)
	}

	rows, err := f.Questions("w1")
	if err != nil || len(rows) != 4 {
		t.Fatalf("%v %v", err, rows)
	}
	by := map[int64]QuestionRow{}
	for _, r := range rows {
		by[r.ID] = r
	}
	if rows[0].ID != alone.ID || rows[3].ID != waiting.ID {
		t.Fatalf("oldest first: %v", rows)
	}
	a := by[alone.ID]
	if a.Status != QuestionAnswered || a.Answer != "Go left." || a.AskerRole != "builder" || a.Piece != "p1" || a.Kind != "ambiguity" || a.Question != "Which way?" || a.Context != "two readings" ||
		a.Class != "none" || a.Disposition != "decide" || a.Held || a.WentToOwner || a.WorkTitle != "T" || a.AnsweredAt == nil {
		t.Fatalf("%+v", a)
	}
	if a.Delivered != "" {
		t.Fatalf("nothing waited for it, so it is not delivered yet: %q", a.Delivered)
	}
	if tl := by[told.ID]; tl.Disposition != "inform" || tl.WentToOwner || tl.Status != QuestionAnswered {
		t.Fatalf("%+v", tl)
	}
	hr := by[held.ID]
	if hr.Status != QuestionWithOwner || !hr.Held || !hr.WentToOwner || hr.Answer != "" || hr.OwnerQuestion != int64(h["question"].(int64)) || hr.EffectiveClass != "scope" || hr.Class != "approach" ||
		hr.Disposition != "ask" || !hr.Facts["changes_acceptance_or_scope"] || hr.Facts["adds_cost"] {
		t.Fatalf("%+v", hr)
	}
	if w := by[waiting.ID]; w.Status != QuestionWaiting || w.WentToOwner || w.Answer != "" {
		t.Fatalf("%+v", w)
	}

	sum := SummarizeQuestions(rows)
	if sum.Asked != 4 || sum.AnsweredAlone != 1 || sum.AnsweredAndTold != 1 || sum.SentToOwner != 1 || sum.Waiting != 2 {
		t.Fatalf("%+v", sum)
	}

	// The owner answers and the planner releases the answer: it is answered, and it went to the owner.
	if _, err := f.AnswerQuestion("w1", h["question"].(int64), Answer{Text: "Go right."}); err != nil {
		t.Fatal(err)
	}
	f.answer(t, held, "approach", factsWith("changes_acceptance_or_scope"))
	rows, _ = f.Questions("w1")
	for _, r := range rows {
		if r.ID != held.ID {
			continue
		}
		if r.Status != QuestionAnswered || r.Disposition != DispositionOwnerAnswered || !r.Held || !r.WentToOwner || r.OwnerAnswer != "Go right." || r.OwnerAnswerAt == nil || r.Answer != "Go left." {
			t.Fatalf("%+v", r)
		}
	}
	sum = SummarizeQuestions(rows)
	if sum.Asked != 4 || sum.AnsweredAlone != 1 || sum.AnsweredAndTold != 1 || sum.SentToOwner != 1 || sum.Waiting != 1 {
		t.Fatalf("%+v", sum)
	}
}

func TestQuestionsDeliveredInBandOrByMessage(t *testing.T) {
	f := newOrch(t)
	wid := f.startedWork(t)
	f.svc.ConsultWait = 30 * time.Second
	done := make(chan map[string]any, 1)
	go func() {
		out, _ := f.svc.Call("w1", RoleWorker, "consult_manager", map[string]any{"kind": "ambiguity", "question": "Fast?"}, "fast")
		m, _ := out.(map[string]any)
		done <- m
	}()
	var fast int64
	waitUntil(t, "the waiting consult", func() bool {
		cs, _ := f.st.OpenConsults("w1")
		if len(cs) == 1 && f.svc.isWaiting(cs[0].ID) {
			fast = cs[0].ID
		}
		return fast != 0
	})
	f.callAs(t, RoleManager, "answer_worker", map[string]any{"consult_id": float64(fast), "answer": "Yes.", "class": "none", "facts": noFacts()}, "")
	if r := <-done; r["status"] != "answered" {
		t.Fatalf("%v", r)
	}
	f.svc.ConsultWait = time.Millisecond
	f.callAs(t, RoleWorker, "consult_manager", map[string]any{"kind": "ambiguity", "question": "Slow?"}, "slow")
	var slow int64
	for _, c := range f.entriesOfKind(KindConsult) {
		if c.ID != fast {
			slow = c.ID
		}
	}
	f.callAs(t, RoleManager, "answer_worker", map[string]any{"consult_id": float64(slow), "answer": "Later.", "class": "none", "facts": noFacts()}, "")
	waitUntil(t, "the answer goes out as a message", func() bool {
		f.orch.Reconcile("w1")
		f.ackAll(wid)
		f.orch.Reconcile("w1")
		a, _, _ := f.st.AnswerOf(slow)
		return a.DeliveredAt != nil
	})
	rows, err := f.svc.Questions("w1")
	if err != nil || len(rows) != 2 {
		t.Fatalf("%v %v", err, rows)
	}
	if rows[0].Delivered != "in_band" || rows[1].Delivered != "message" {
		t.Fatalf("%q %q", rows[0].Delivered, rows[1].Delivered)
	}
	if rows[0].AskerRole != "worker" {
		t.Fatalf("a consult without a piece is the worker's: %+v", rows[0])
	}
}

func TestSummarizeQuestionsMedianWait(t *testing.T) {
	rows := []QuestionRow{
		{Status: QuestionAnswered, WaitSeconds: 10}, {Status: QuestionAnswered, WaitSeconds: 30},
		{Status: QuestionAnswered, WaitSeconds: 100}, {Status: QuestionWaiting, WaitSeconds: 9999},
	}
	if s := SummarizeQuestions(rows); s.MedianWaitSeconds != 30 || s.Waiting != 1 || s.AnsweredAlone != 3 {
		t.Fatalf("%+v", s)
	}
	if s := SummarizeQuestions(rows[:2]); s.MedianWaitSeconds != 20 {
		t.Fatalf("%+v", s)
	}
	if s := SummarizeQuestions(nil); s.Asked != 0 || s.MedianWaitSeconds != 0 {
		t.Fatalf("%+v", s)
	}
}
