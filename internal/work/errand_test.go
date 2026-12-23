//go:build integration

package work

import (
	"errors"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/store"
)

func (f *orchFixture) askErrand(t *testing.T) store.WorkEntry {
	t.Helper()
	f.manager(t, "request_errand", map[string]any{"prompt": "Fix the typo in README.", "reason": "Found while planning; unrelated to this plan.", "title": "README typo"})
	reqs := f.ownerItemsOfKind("errand")
	if len(reqs) == 0 {
		t.Fatalf("no errand request is waiting for the owner")
	}
	return reqs[len(reqs)-1]
}

func TestTheMasterRequestsAnErrandAndNothingStartsUntilTheOwnerApproves(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	started := 0
	f.svc.StartErrand = func(store.Work, string, string) (string, error) { started++; return "s1", nil }
	req := f.askErrand(t)
	if req.Kind != KindApprovalRequest || req.Data["prompt"] != "Fix the typo in README." || req.Data["version"] != float64(-1) && req.Data["version"] != -1 {
		t.Fatalf("the request: %+v", req)
	}
	if started != 0 {
		t.Fatal("an errand started before the owner approved")
	}
	// A plan approval is never mistaken for it.
	if _, err := f.svc.Approve("w1", 1); err != nil && strings.Contains(err.Error(), "errand") {
		t.Fatalf("approve touched the errand request: %v", err)
	}
	if len(f.ownerItemsOfKind("errand")) != 1 {
		t.Fatal("the errand request is still waiting")
	}
}

func TestRequestErrandNeedsAPromptAndAReason(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	if _, err := f.svc.CallSession("w1", RoleManager, "m1", "request_errand", map[string]any{"prompt": "x"}, ""); err == nil {
		t.Fatal("a request without a reason is refused")
	}
}

func TestApprovingAnErrandStartsItAndTellsTheMaster(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	var gotTitle, gotPrompt string
	f.svc.StartErrand = func(w store.Work, title, prompt string) (string, error) {
		gotTitle, gotPrompt = title, prompt
		return "errand-1", nil
	}
	req := f.askErrand(t)
	if _, err := f.svc.DecideErrand("w1", req.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if gotTitle != "README typo" || gotPrompt != "Fix the typo in README." {
		t.Fatalf("started with %q %q", gotTitle, gotPrompt)
	}
	if len(f.ownerItemsOfKind("errand")) != 0 {
		t.Fatal("the request is settled")
	}
	es, _ := f.st.EntriesOfKind("w1", KindApproval)
	last := es[len(es)-1]
	if last.ToRole != RoleManager || last.Data["session"] != "errand-1" || last.Data["approved"] != true || !strings.Contains(last.Body, "errand-1") {
		t.Fatalf("the master is told: %+v", last)
	}
	if _, err := f.svc.DecideErrand("w1", req.ID, true, ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("deciding twice: %v", err)
	}
}

func TestDecliningAnErrandPassesTheReasonOnAndStartsNothing(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.svc.StartErrand = func(store.Work, string, string) (string, error) { t.Fatal("started"); return "", nil }
	req := f.askErrand(t)
	if _, err := f.svc.DecideErrand("w1", req.ID, false, "Not now."); err != nil {
		t.Fatal(err)
	}
	es, _ := f.st.EntriesOfKind("w1", KindApproval)
	last := es[len(es)-1]
	if last.Data["approved"] != false || !strings.Contains(last.Body, "Not now.") {
		t.Fatalf("the master hears why: %+v", last)
	}
}

func TestAnErrandThatCannotStartLeavesTheRequestOpen(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil})
	f.svc.StartErrand = func(store.Work, string, string) (string, error) { return "", errors.New("no room") }
	req := f.askErrand(t)
	if _, err := f.svc.DecideErrand("w1", req.ID, true, ""); err == nil || !strings.Contains(err.Error(), "no room") {
		t.Fatalf("the error is returned: %v", err)
	}
	if len(f.ownerItemsOfKind("errand")) != 1 {
		t.Fatal("the request stays open")
	}
	if _, err := f.svc.DecideErrand("w1", 99999, true, ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("an unknown request: %v", err)
	}
}
