//go:build integration

package daemon

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// A new commission gets a planning estimate from the cheap model's guess of its size.
func TestANewCommissionGetsAPlanningEstimate(t *testing.T) {
	w := newWorkHarness(t)
	var mu sync.Mutex
	var asked []string
	w.srv.sizer = func(_ context.Context, title, objective string) (int, error) {
		mu.Lock()
		asked = append(asked, title+"|"+objective)
		mu.Unlock()
		return 4, nil
	}
	d := w.createWork()
	waitFor(t, "the planning estimate", func() bool { return w.detail(d.Work.ID).PlanningEstimate != nil })
	pe := w.detail(d.Work.ID).PlanningEstimate
	if pe.Guess != 4 || pe.SizedBy != "haiku" || pe.USD <= 0 || pe.LowUSD >= pe.HighUSD || pe.P50Sec <= 0 || pe.P85Sec < pe.P50Sec {
		t.Fatalf("%+v", pe)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 1 || asked[0] != d.Work.Title+"|"+d.Work.Objective {
		t.Fatalf("sizer asked %q", asked)
	}
}

// When the cheap model cannot size it, the estimate assumes two pieces and names no model.
func TestAFailedSizingStillGivesAPlanningEstimate(t *testing.T) {
	w := newWorkHarness(t)
	w.srv.sizer = func(context.Context, string, string) (int, error) { return 0, errors.New("no claude") }
	d := w.createWork()
	waitFor(t, "the planning estimate", func() bool { return w.detail(d.Work.ID).PlanningEstimate != nil })
	if pe := w.detail(d.Work.ID).PlanningEstimate; pe.Guess != 0 || pe.SizedBy != "" || pe.USD <= 0 {
		t.Fatalf("%+v", pe)
	}
}
