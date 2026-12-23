//go:build integration

package work

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
)

// capFixture is a work item with a default cap of $10 and a fake cost source.
func capFixture(t *testing.T) (*orchFixture, *[]store.WorkEntry) {
	t.Helper()
	f := newOrch(t)
	var notified []store.WorkEntry
	f.svc.OwnerNeeded = func(w store.Work, e store.WorkEntry) { notified = append(notified, e) }
	f.capDefault = MicrosOfUSD(10)
	f.newOrchestrator()
	return f, &notified
}

// spend sets what the sessions have cost and lets enough time pass for the next check to run.
func (f *orchFixture) spend(t *testing.T, usd float64, lowerBound bool) {
	t.Helper()
	f.agents.mu.Lock()
	f.agents.cost = CostReading{Micros: MicrosOfUSD(usd), Priced: true, LowerBound: lowerBound}
	f.agents.mu.Unlock()
	f.now = f.now.Add(costEvery + time.Second)
	f.orch.Reconcile("w1")
}

func (f *orchFixture) paused(t *testing.T) bool {
	t.Helper()
	w, err := f.st.GetWork("w1")
	if err != nil {
		t.Fatal(err)
	}
	return w.Paused
}

func capRequest(f *orchFixture) (store.WorkEntry, bool) {
	items, _ := f.st.OwnerItems("w1")
	for _, it := range items {
		if it.Kind == KindApprovalRequest && it.Data["cost_cap"] == true {
			return it, true
		}
	}
	return store.WorkEntry{}, false
}

func TestNoCapMeansNoChecks(t *testing.T) {
	f := newOrch(t)
	f.spend(t, 1000, false)
	if f.paused(t) || len(f.entriesOfKind(KindCheckpoint)) != 0 {
		t.Fatal("without a cap nothing happens")
	}
}

func TestCostCapWarnsAtEightyPercentOnce(t *testing.T) {
	f, notified := capFixture(t)
	f.spend(t, 7.9, false)
	if len(f.entriesOfKind(KindCheckpoint)) != 0 {
		t.Fatal("below 80% is silent")
	}
	f.spend(t, 8.0, false)
	f.spend(t, 9.5, false)
	cps := f.entriesOfKind(KindCheckpoint)
	if len(cps) != 1 || cps[0].Data["checkpoint_kind"] != "cost_cap" || !strings.Contains(cps[0].Title, "Approaching") || cps[0].ToRole != RoleOwner {
		t.Fatalf("one warning: %+v", cps)
	}
	if cps[0].Data["cap_usd"] != float64(10) || len(*notified) != 1 || (*notified)[0].ID != cps[0].ID {
		t.Fatalf("the owner is notified once: %+v", *notified)
	}
	if f.paused(t) {
		t.Fatal("a warning pauses nothing")
	}
}

func TestCostCapPausesAtTheCapAndAsksTheOwner(t *testing.T) {
	f, notified := capFixture(t)
	wid := f.startedWork(t)
	f.spend(t, 10.5, true)
	if !f.paused(t) {
		t.Fatal("paused at the cap")
	}
	req, ok := capRequest(f)
	if !ok || req.Data["kind"] != "budget" || req.Data["version"] != float64(1) || req.Data["lower_bound"] != true {
		t.Fatalf("a budget approval request with the contract fields: %+v", req)
	}
	if w, _ := req.Data["warning"].(string); !strings.Contains(w, "at least $10.50") || !strings.Contains(w, "$10.00") {
		t.Fatalf("the warning says what it cost and that it is a lower bound: %q", w)
	}
	got := map[string]bool{}
	for _, id := range f.agents.interrupted {
		got[id] = true
	}
	if !got["m1"] || !got[wid] {
		t.Fatalf("both turns are interrupted, nothing is killed: %v", f.agents.interrupted)
	}
	if len(*notified) == 0 || (*notified)[len(*notified)-1].Kind != KindApprovalRequest {
		t.Fatalf("%+v", *notified)
	}
	// Paused: no new request, however often it is looked at.
	f.spend(t, 11, true)
	f.spend(t, 12, true)
	n := 0
	for _, e := range f.entriesOfKind(KindApprovalRequest) {
		if e.Data["cost_cap"] == true {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d requests", n)
	}
}

func TestCostCheckIsThrottled(t *testing.T) {
	f, _ := capFixture(t)
	f.spend(t, 1, false)
	f.agents.mu.Lock()
	f.agents.cost = CostReading{Micros: MicrosOfUSD(50), Priced: true}
	f.agents.mu.Unlock()
	f.now = f.now.Add(time.Second)
	f.orch.Reconcile("w1")
	if f.paused(t) {
		t.Fatal("summing the cost reads every usage event: it happens at most every costEvery")
	}
	f.now = f.now.Add(costEvery)
	f.orch.Reconcile("w1")
	if !f.paused(t) {
		t.Fatal("and does happen after it")
	}
}

func TestUnpricedWorkIsNeverCapped(t *testing.T) {
	f, _ := capFixture(t)
	f.agents.mu.Lock()
	f.agents.cost = CostReading{}
	f.agents.mu.Unlock()
	f.now = f.now.Add(time.Minute)
	f.orch.Reconcile("w1")
	if f.paused(t) {
		t.Fatal("nothing priced")
	}
}

func TestApprovingTheCapRaisesItAndResumes(t *testing.T) {
	f, _ := capFixture(t)
	f.spend(t, 10.5, false)
	req, _ := capRequest(f)
	if _, err := f.svc.ApproveRaise("w1", 0, 10); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("raising to the same cap is refused: %v", err)
	}
	if !f.paused(t) {
		t.Fatal("still paused")
	}
	w, err := f.svc.ApproveRaise("w1", 0, 25)
	if err != nil || w.Paused || w.CostCapMicros != MicrosOfUSD(25) {
		t.Fatalf("%+v %v", w, err)
	}
	if e, _ := f.st.GetEntry(req.ID); e.ResolvedAt == nil {
		t.Fatal("the request is resolved")
	}
	aps := f.entriesOfKind(KindApproval)
	if len(aps) != 1 || aps[0].Data["approved"] != true || aps[0].Data["cost_cap"] != true || aps[0].ToRole != RoleSystem {
		t.Fatalf("%+v", aps)
	}
	// Approving again changes nothing and is not an error that corrupts state.
	if _, err := f.svc.ApproveRaise("w1", 0, 50); !errors.Is(err, ErrConflict) {
		t.Fatalf("nothing is waiting any more: %v", err)
	}
	// The new cap applies: $20 is below it, $26 is over.
	f.spend(t, 20, false)
	if f.paused(t) {
		t.Fatal("under the raised cap")
	}
	f.spend(t, 26, false)
	if !f.paused(t) {
		t.Fatal("over the raised cap: asked again")
	}
	if r, ok := capRequest(f); !ok || r.ID == req.ID {
		t.Fatalf("a new request for the new cap: %+v", r)
	}
}

func TestApprovingTheCapWithoutAFigureRaisesItByHalf(t *testing.T) {
	f, _ := capFixture(t)
	f.spend(t, 10, false)
	w, err := f.svc.Approve("w1", 0)
	if err != nil || w.CostCapMicros != MicrosOfUSD(15) || w.Paused {
		t.Fatalf("%+v %v", w, err)
	}
}

func TestRejectingTheCapKeepsTheWorkPaused(t *testing.T) {
	f, _ := capFixture(t)
	f.spend(t, 11, false)
	if _, err := f.svc.Reject("w1", 0, "too expensive"); err != nil {
		t.Fatal(err)
	}
	if !f.paused(t) {
		t.Fatal("stays paused until the owner raises the cap, resumes or cancels")
	}
	if _, ok := capRequest(f); ok {
		t.Fatal("the request is settled")
	}
	// Resuming anyway is the owner's decision: it is not asked again for the same cap.
	if _, err := f.svc.SetPaused("w1", false); err != nil {
		t.Fatal(err)
	}
	f.spend(t, 12, false)
	if f.paused(t) {
		t.Fatal("not paused again for a cap that was already put to the owner")
	}
}

func TestSetCapOverridesTheDefaultAndRaisingItApprovesTheRequest(t *testing.T) {
	f, _ := capFixture(t)
	if _, err := f.svc.SetCap("w1", -1); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("%v", err)
	}
	if _, err := f.svc.SetCap("w1", 3); err != nil {
		t.Fatal(err)
	}
	f.spend(t, 3.5, false)
	if !f.paused(t) {
		t.Fatal("the item's own cap wins over the default")
	}
	w, err := f.svc.SetCap("w1", 8)
	if err != nil || w.Paused {
		t.Fatalf("raising past the request resumes: %+v %v", w, err)
	}
	if _, ok := capRequest(f); ok {
		t.Fatal("the request was approved by raising the cap")
	}
	// 0 removes the item's own cap: the default ($10) applies again.
	if w, err = f.svc.SetCap("w1", 0); err != nil || w.CostCapMicros != 0 {
		t.Fatalf("%+v %v", w, err)
	}
	if got := EffectiveCap(w, f.capDefault); got != MicrosOfUSD(10) {
		t.Fatalf("%d", got)
	}
}

func TestCostCapBeforeHandoffNamesVersionZero(t *testing.T) {
	f, _ := capFixture(t)
	f.spend(t, 10, false)
	req, ok := capRequest(f)
	if !ok || req.Data["version"] != float64(0) {
		t.Fatalf("%+v", req)
	}
	if _, err := f.svc.Approve("w1", 0); err != nil {
		t.Fatalf("approving a request before any plan exists: %v", err)
	}
}

func TestBudgetAndCostCapRequests(t *testing.T) {
	for _, c := range []struct {
		name          string
		e             store.WorkEntry
		budget, capOf bool
	}{
		{"a plan", store.WorkEntry{Kind: KindApprovalRequest, Data: map[string]any{"kind": "handoff", "version": 1.0}}, false, false},
		{"a start over the warning", store.WorkEntry{Kind: KindApprovalRequest, Data: map[string]any{"kind": "budget"}}, true, false},
		{"the cost cap", store.WorkEntry{Kind: KindApprovalRequest, Data: map[string]any{"kind": "budget", costCapMarker: true}}, true, true},
		{"a cap marker on a plan", store.WorkEntry{Kind: KindApprovalRequest, Data: map[string]any{"kind": "handoff", costCapMarker: true}}, false, false},
		{"the cap's answer", store.WorkEntry{Kind: KindApproval, Data: map[string]any{"kind": "budget", costCapMarker: true}}, false, false},
		{"no data", store.WorkEntry{Kind: KindApprovalRequest}, false, false},
	} {
		if got := IsBudgetRequest(c.e); got != c.budget {
			t.Errorf("%s: IsBudgetRequest %v", c.name, got)
		}
		if got := IsCostCapRequest(c.e); got != c.capOf {
			t.Errorf("%s: IsCostCapRequest %v", c.name, got)
		}
	}
}
