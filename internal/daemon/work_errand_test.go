//go:build integration

package daemon

import (
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// The master asks, the owner approves through the API: a quick errand starts in the commission's
// repo, is no agent of the commission, and is linked to it.
func TestApprovingTheMastersErrandRequestStartsALinkedErrand(t *testing.T) {
	h := newPRHarness(t)
	svc := h.srv.workSvc()
	if _, err := svc.CallSession(h.work, work.RoleManager, h.mgr, "request_errand", map[string]any{"prompt": "Fix the typo in README.", "reason": "Unrelated.", "title": "README typo"}, ""); err != nil {
		t.Fatal(err)
	}
	items, _ := h.srv.store.OwnerItems(h.work)
	var req store.WorkEntry
	for _, it := range items {
		if it.Data["kind"] == "errand" {
			req = it
		}
	}
	if req.ID == 0 {
		t.Fatalf("no errand request among %+v", items)
	}
	path := "/v1/work/" + h.work + "/errand-requests/"
	h.want(400, "POST", path+"x", WorkErrandDecision{Approve: true}, nil)
	h.want(200, "POST", path+itoa(req.ID), WorkErrandDecision{Approve: true}, nil)
	h.want(409, "POST", path+itoa(req.ID), WorkErrandDecision{Approve: true}, nil)

	es, _ := h.srv.store.EntriesOfKind(h.work, work.KindApproval)
	sid, _ := es[len(es)-1].Data["session"].(string)
	row, err := h.srv.sess.Get(sid)
	if err != nil {
		t.Fatalf("the errand session %q: %v", sid, err)
	}
	if row.Role != sessions.RoleQuick || row.WorkID != "" || row.Name != "README typo" || !strings.Contains(row.Prompt, "Fix the typo") {
		t.Fatalf("the errand: %+v", row)
	}
	links, _ := h.srv.store.LinksOf(h.work)
	if len(links) != 1 || links[0].FromID != sid || links[0].Kind != store.LinkRelatedTo || links[0].State != store.LinkConfirmed {
		t.Fatalf("the errand is linked to the commission: %+v", links)
	}
}
