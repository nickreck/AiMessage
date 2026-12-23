//go:build integration

package daemon

import (
	"testing"
)

// A job's own review strictness is stored at create, comes back in the detail and the list, and an
// out-of-range value is refused before anything is created.
func TestWorkCreateRecordsItsReviewLimits(t *testing.T) {
	w := newWorkHarness(t)
	for _, bad := range []WorkCreateRequest{{ReviewRounds: -1}, {ReviewRounds: 11}, {ConsultLimit: -1}, {ConsultLimit: 101}} {
		req := WorkCreateRequest{Title: "Bad", Repo: w.repo, Objective: "o", ReviewRounds: bad.ReviewRounds, ConsultLimit: bad.ConsultLimit}
		w.want(400, "POST", "/v1/work", req, nil)
	}
	var list WorkList
	w.want(200, "GET", "/v1/work", nil, &list)
	if len(list.Work) != 0 {
		t.Fatalf("a refused request creates nothing: %+v", list.Work)
	}

	d := w.createWork(func(r *WorkCreateRequest) { r.ReviewRounds, r.ConsultLimit = 1, 2 })
	if d.Work.ReviewRounds != 1 || d.Work.ConsultLimit != 2 {
		t.Fatalf("create returns the job's limits: %+v", d.Work)
	}
	if got := w.detail(d.Work.ID).Work; got.ReviewRounds != 1 || got.ConsultLimit != 2 {
		t.Fatalf("GET /v1/work/{id}: %+v", got)
	}
	plain := w.createWork(func(r *WorkCreateRequest) { r.Title = "Plain" })
	if got := w.detail(plain.Work.ID).Work; got.ReviewRounds != 0 || got.ConsultLimit != 0 {
		t.Fatalf("omitted limits are stored as 0 (the settings apply): %+v", got)
	}
	edge := w.createWork(func(r *WorkCreateRequest) { r.Title = "Edge"; r.ReviewRounds, r.ConsultLimit = 10, 100 })
	if got := w.detail(edge.Work.ID).Work; got.ReviewRounds != 10 || got.ConsultLimit != 100 {
		t.Fatalf("the largest values are allowed: %+v", got)
	}
	w.want(200, "GET", "/v1/work", nil, &list)
	found := false
	for _, s := range list.Work {
		if s.ID == d.Work.ID {
			found = s.ReviewRounds == 1 && s.ConsultLimit == 2
		}
	}
	if !found {
		t.Fatalf("the list carries the limits: %+v", list.Work)
	}
}
