//go:build integration

package work

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/nickreck/guild/internal/store"
)

func TestFingerprintChangesWithAnyPartOfTheBranch(t *testing.T) {
	base := Fingerprint("abc", " M a.go", "diff1")
	if base != Fingerprint("abc\n", " M a.go", "diff1") {
		t.Fatal("surrounding whitespace of HEAD is not a change")
	}
	for name, other := range map[string]string{
		"head":   Fingerprint("abd", " M a.go", "diff1"),
		"status": Fingerprint("abc", " M a.go\n?? new.go", "diff1"),
		"diff":   Fingerprint("abc", " M a.go", "diff2"),
		// The parts are separated: moving text between them is a change.
		"shifted": Fingerprint("abc", " M a.godiff1", ""),
	} {
		if other == base {
			t.Errorf("a different %s gives the same fingerprint", name)
		}
	}
}

func TestRoundKinds(t *testing.T) {
	for _, c := range []struct {
		e    store.WorkEntry
		want string
	}{
		{store.WorkEntry{Kind: KindConsultAnswer}, "consult_answer"},
		{store.WorkEntry{Kind: KindWorkerIdle}, "worker_idle"},
		{store.WorkEntry{Kind: KindProgress, Data: map[string]any{"done": true}}, "worker_done"},
		{store.WorkEntry{Kind: KindProgress, Data: map[string]any{"milestone": "x"}}, ""},
		{store.WorkEntry{Kind: KindConsult}, ""},
		{store.WorkEntry{Kind: KindDirective}, ""},
	} {
		if got := RoundKind(c.e); got != c.want {
			t.Errorf("%s: %q, want %q", c.e.Kind, got, c.want)
		}
	}
}

func rounds(ids ...int64) []store.WorkEntry {
	out := make([]store.WorkEntry, len(ids))
	for i, id := range ids {
		out[i] = store.WorkEntry{ID: id, Kind: KindWorkerIdle, Title: fmt.Sprint("round ", id)}
	}
	return out
}

func TestObserveCountsUnchangedRoundsAndResetsOnProgress(t *testing.T) {
	var st LoopState
	fp := "A"
	get := func() string { return fp }
	// The first look is the baseline: its rounds count for nothing.
	if !st.observe(rounds(1), get) || st.Rounds != 0 || st.Print != "A" || st.After != 1 {
		t.Fatalf("%+v", st)
	}
	st.observe(rounds(2, 3), get)
	if st.Rounds != 2 || len(st.Last) != 2 {
		t.Fatalf("two rounds with the branch unchanged: %+v", st)
	}
	// Nothing new to judge: no fingerprint is even read.
	if st.observe(nil, func() string { t.Fatal("fingerprint read without a round"); return "" }) {
		t.Fatal("no change expected")
	}
	// The worker's branch moved: real progress, the count starts over.
	fp = "B"
	st.observe(rounds(4), get)
	if st.Rounds != 0 || st.Print != "B" || len(st.Last) != 0 {
		t.Fatalf("progress resets: %+v", st)
	}
	st.observe(rounds(5), get)
	if st.Rounds != 1 {
		t.Fatalf("%+v", st)
	}
	// An unreadable branch judges nothing and keeps the count.
	st.observe(rounds(6), func() string { return "" })
	if st.Rounds != 1 || st.After != 5 {
		t.Fatalf("%+v", st)
	}
}

func TestObserveKeepsOnlyTheLastRounds(t *testing.T) {
	st := LoopState{Print: "A"}
	var ids []int64
	for i := int64(1); i <= 12; i++ {
		ids = append(ids, i)
	}
	st.observe(rounds(ids...), func() string { return "A" })
	if st.Rounds != 12 || len(st.Last) != loopKeep || st.Last[len(st.Last)-1].Entry != 12 {
		t.Fatalf("%d rounds, %d kept: %+v", st.Rounds, len(st.Last), st.Last)
	}
}

// loopFixture is a started work item whose worker's branch reports prints[wid].
func loopFixture(t *testing.T, limit int) (*orchFixture, string, *[]store.WorkEntry) {
	t.Helper()
	f := newOrch(t)
	var mu sync.Mutex
	var notified []store.WorkEntry
	f.svc.OwnerNeeded = func(w store.Work, e store.WorkEntry) {
		mu.Lock()
		notified = append(notified, e)
		mu.Unlock()
	}
	f.setLimit(limit)
	wid := f.startedWork(t)
	f.agents.mu.Lock()
	f.agents.prints[wid] = "A"
	f.agents.mu.Unlock()
	f.svc.LoopBaseline("w1", "A")
	return f, wid, &notified
}

func (f *orchFixture) setLimit(limit int) {
	f.limit = limit
	f.newOrchestrator()
}

// round adds one finished manager and worker round to the ledger and reconciles.
func (f *orchFixture) round(t *testing.T) {
	t.Helper()
	f.seq++
	if _, _, err := f.st.AppendEntry(store.WorkEntry{WorkID: "w1", Kind: KindWorkerIdle, FromRole: RoleSystem, ToRole: RoleManager,
		Title: "The worker stopped", Body: "idle", IdemKey: fmt.Sprintf("test-round-%d", f.seq)}); err != nil {
		t.Fatal(err)
	}
	f.orch.Reconcile("w1")
}

func (f *orchFixture) loop(t *testing.T) LoopState {
	t.Helper()
	w, err := f.st.GetWork("w1")
	if err != nil {
		t.Fatal(err)
	}
	return ParseLoopState(w.LoopState)
}

func TestLoopGuardPausesAfterNRoundsWithoutProgress(t *testing.T) {
	f, wid, notified := loopFixture(t, 3)
	f.round(t)
	f.round(t)
	if st := f.loop(t); st.Rounds != 2 || st.Tripped {
		t.Fatalf("%+v", st)
	}
	if w, _ := f.st.GetWork("w1"); w.Paused {
		t.Fatal("not yet")
	}
	f.round(t)
	w, _ := f.st.GetWork("w1")
	if !w.Paused || !f.loop(t).Tripped {
		t.Fatalf("paused %v, %+v", w.Paused, f.loop(t))
	}
	stalled := f.entriesOfKind(KindStalled)
	if len(stalled) != 1 || stalled[0].Data["cause"] != "loop" || stalled[0].ToRole != RoleOwner {
		t.Fatalf("%+v", stalled)
	}
	last, _ := stalled[0].Data["last"].([]any)
	if len(last) != 3 || stalled[0].Data["rounds"] != float64(3) {
		t.Fatalf("the last rounds are in the data: %+v", stalled[0].Data)
	}
	items, _ := f.st.OwnerItems("w1")
	var q *store.WorkEntry
	for i := range items {
		if items[i].Data["kind"] == "loop_guard" {
			q = &items[i]
		}
	}
	if q == nil {
		t.Fatalf("the owner has a question: %+v", items)
	}
	qs, _ := q.Data["questions"].([]any)
	opts, _ := qs[0].(map[string]any)["options"].([]any)
	var labels []string
	for _, o := range opts {
		labels = append(labels, o.(map[string]any)["label"].(string))
	}
	if strings.Join(labels, ",") != "Continue,Redirect,Cancel the work" {
		t.Fatalf("%v", labels)
	}
	// The owner is notified once (the stalled entry; the question does not notify a second time).
	n := 0
	for _, e := range *notified {
		if e.Kind == KindStalled {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("notified %d times: %+v", n, *notified)
	}
	got := map[string]bool{}
	for _, id := range f.agents.interrupted {
		got[id] = true
	}
	if !got["m1"] || !got[wid] {
		t.Fatalf("both agents are interrupted: %v", f.agents.interrupted)
	}
	// Paused: more rounds are not counted and nothing more is written.
	f.round(t)
	f.round(t)
	if len(f.entriesOfKind(KindStalled)) != 1 || f.loop(t).Rounds != 3 {
		t.Fatalf("%+v", f.loop(t))
	}
}

func TestLoopGuardRealProgressResetsTheCount(t *testing.T) {
	f, wid, _ := loopFixture(t, 3)
	f.round(t)
	f.round(t)
	f.agents.mu.Lock()
	f.agents.prints[wid] = "B" // the worker committed something
	f.agents.mu.Unlock()
	f.round(t)
	if st := f.loop(t); st.Rounds != 0 || st.Print != "B" {
		t.Fatalf("%+v", st)
	}
	f.round(t)
	f.round(t)
	if w, _ := f.st.GetWork("w1"); w.Paused {
		t.Fatal("progress in between: two rounds after it are below the limit")
	}
	f.round(t)
	if w, _ := f.st.GetWork("w1"); !w.Paused {
		t.Fatal("three rounds since the last change")
	}
}

func TestLoopGuardSurvivesRestartsWithoutLosingOrDoubleCountingRounds(t *testing.T) {
	f, _, _ := loopFixture(t, 4)
	f.round(t)
	f.round(t)
	// A daemon restart: a new orchestrator and a new service over the same database.
	f.svc = &Service{Store: f.st}
	f.newOrchestrator()
	f.orch.Reconcile("w1")
	f.orch.Reconcile("w1")
	if st := f.loop(t); st.Rounds != 2 {
		t.Fatalf("reconciling again does not count a round twice: %+v", st)
	}
	f.round(t)
	if w, _ := f.st.GetWork("w1"); w.Paused || f.loop(t).Rounds != 3 {
		t.Fatalf("%+v", f.loop(t))
	}
	f.svc = &Service{Store: f.st}
	f.newOrchestrator()
	f.round(t)
	if w, _ := f.st.GetWork("w1"); !w.Paused {
		t.Fatalf("the fourth round trips it, as if the daemon never restarted: %+v", f.loop(t))
	}
}

func TestLoopGuardIsOffAtZero(t *testing.T) {
	f, _, _ := loopFixture(t, 0)
	for i := 0; i < 10; i++ {
		f.round(t)
	}
	if w, _ := f.st.GetWork("w1"); w.Paused || f.loop(t).Rounds != 0 {
		t.Fatalf("%+v", f.loop(t))
	}
}

func TestLoopContinueResetsAndResumes(t *testing.T) {
	f, _, _ := loopFixture(t, 2)
	f.round(t)
	f.round(t)
	if w, _ := f.st.GetWork("w1"); !w.Paused {
		t.Fatal("tripped")
	}
	if _, err := f.svc.LoopContinue("w1"); err != nil {
		t.Fatal(err)
	}
	w, _ := f.st.GetWork("w1")
	st := f.loop(t)
	if w.Paused || st.Rounds != 0 || st.Tripped {
		t.Fatalf("%v %+v", w.Paused, st)
	}
	for _, it := range func() []store.WorkEntry { x, _ := f.st.OwnerItems("w1"); return x }() {
		if it.Data["kind"] == "loop_guard" {
			t.Fatal("the question is withdrawn")
		}
	}
	f.round(t)
	if w, _ := f.st.GetWork("w1"); w.Paused {
		t.Fatal("counting starts over: one round is below the limit")
	}
	f.round(t)
	if w, _ := f.st.GetWork("w1"); !w.Paused {
		t.Fatal("and trips again at the limit")
	}
	if len(f.entriesOfKind(KindStalled)) != 2 {
		t.Fatal("a second notice")
	}
}

func TestLoopRedirectTellsTheManagerAndResumes(t *testing.T) {
	f, _, _ := loopFixture(t, 2)
	f.round(t)
	f.round(t)
	if _, err := f.svc.LoopRedirect("w1", "  "); err == nil {
		t.Fatal("a redirection needs words")
	}
	if _, err := f.svc.LoopRedirect("w1", "stop polishing, ship the parser first"); err != nil {
		t.Fatal(err)
	}
	if w, _ := f.st.GetWork("w1"); w.Paused || f.loop(t).Rounds != 0 {
		t.Fatal("resumed")
	}
	f.orch.Reconcile("w1")
	var found bool
	for _, s := range f.agents.sendsTo("m1") {
		if strings.Contains(s.text, "stop polishing, ship the parser first") && s.source == RoleOwner {
			found = true
		}
	}
	if !found {
		t.Fatalf("the manager gets the owner's directive: %+v", f.agents.sendsTo("m1"))
	}
}

func TestPlainResumeAlsoCountsAsContinue(t *testing.T) {
	f, _, _ := loopFixture(t, 2)
	f.round(t)
	f.round(t)
	if _, err := f.svc.SetPaused("w1", false); err != nil {
		t.Fatal(err)
	}
	if st := f.loop(t); st.Tripped || st.Rounds != 0 {
		t.Fatalf("%+v", st)
	}
}
