//go:build integration

package daemon

import (
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

func TestCostCapPausesAtTheCapAndTheOwnerRaisesIt(t *testing.T) {
	w := newWorkHarness(t)
	w.srv.workCostEvery.Store(int64(time.Millisecond))
	d := w.createWork(func(r *WorkCreateRequest) { r.CostCapUSD = 5 })
	id, mgr := d.Work.ID, d.Work.ManagerSession
	if d.Work.CostCapMicros != 5_000_000 || d.Cost.Cap != "$5.00" {
		t.Fatalf("the cap given at create is the item's own: %+v %+v", d.Work, d.Cost)
	}
	spend := func(key string, micros int64) {
		if err := w.srv.store.AddUsage(store.Usage{Tool: "claude", SessionID: mgr, Model: "opus", CostMicros: &micros, Classification: "estimated", At: time.Now(), DedupeKey: key}); err != nil {
			t.Fatal(err)
		}
	}
	spend("u1", 2_000_000)
	if d = w.detail(id); d.Cost.Percent != 40 || d.Cost.Cap != "$5.00" {
		t.Fatalf("the detail shows the cap and the share spent: %+v", d.Cost)
	}
	// 100%: paused, the budget approval request with the contract fields.
	spend("u2", 3_500_000)
	w.pump("paused at the cap", func() bool { return w.detail(id).Work.Paused })
	req, ok := w.openItem(id, "budget")
	if !ok || req.Kind != work.KindApprovalRequest || req.Data["cost_cap"] != true || req.Data["warning"] == nil || req.Data["version"] == nil {
		t.Fatalf("%+v", req)
	}
	var out WorkDetail
	// Not above the cap: refused.
	w.want(400, "POST", "/v1/work/"+id+"/approve", WorkApproveRequest{Version: 0, RaiseTo: 5}, nil)
	w.want(200, "POST", "/v1/work/"+id+"/approve", WorkApproveRequest{Version: 0, RaiseTo: 20}, &out)
	if out.Work.Paused || out.Work.CostCapMicros != 20_000_000 || out.Cost.Cap != "$20.00" || out.NeedsYou != 0 {
		t.Fatalf("%+v %+v", out.Work, out.Cost)
	}
	// The cap route: its own cap, and 0 falls back to the setting (none here).
	w.want(200, "POST", "/v1/work/"+id+"/cap", WorkCapRequest{USD: 6}, &out)
	if out.Work.CostCapMicros != 6_000_000 {
		t.Fatalf("%+v", out.Work)
	}
	w.want(400, "POST", "/v1/work/"+id+"/cap", WorkCapRequest{USD: -1}, nil)
	out = WorkDetail{}
	w.want(200, "POST", "/v1/work/"+id+"/cap", WorkCapRequest{USD: 0}, &out)
	if out.Cost.Cap != "" {
		t.Fatalf("no cap: %+v", out.Cost)
	}
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "work_cost_cap_usd", Value: "50"}, nil)
	if out = w.detail(id); out.Cost.Cap != "$50.00" {
		t.Fatalf("the setting is the default cap: %+v", out.Cost)
	}
	w.want(400, "POST", "/v1/settings", SettingRequest{Key: "work_cost_cap_usd", Value: "-3"}, nil)
	w.want(400, "POST", "/v1/settings", SettingRequest{Key: "work_loop_rounds", Value: "-1"}, nil)
	w.want(409, "POST", "/v1/work/"+id+"/approve", WorkApproveRequest{Version: 0, RaiseTo: 99}, nil) // nothing is waiting any more
}
