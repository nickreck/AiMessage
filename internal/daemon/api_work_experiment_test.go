//go:build integration

package daemon

import (
	"fmt"
	"testing"

	"github.com/nickreck/guild/internal/work"
)

// With the dial experiment off, which is the default, a commission is in no arm.
func TestWorkCreateIsInNoDialArmByDefault(t *testing.T) {
	w := newWorkHarness(t)
	d := w.createWork()
	if got := w.detail(d.Work.ID).Policy; got.Experiment != "" || got.Dials != work.PresetDials(5) {
		t.Fatalf("%+v", got)
	}
}

// With every new commission randomised, the arms balance, the max arm runs Discovery and Plan
// detail at 5 and the preset arm at the slider's values, and an owner who set a dial is left alone.
func TestWorkCreateRandomisesTheDialExperimentInBalance(t *testing.T) {
	w := newWorkHarness(t)
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "work_dial_experiment", Value: "1"}, nil)
	counts := map[string]int{}
	for i := range 6 {
		d := w.createWork(func(r *WorkCreateRequest) { r.Title = fmt.Sprint("Arm ", i) })
		got := w.detail(d.Work.ID).Policy
		counts[got.Experiment]++
		switch got.Experiment {
		case work.ArmMax:
			if got.Dials.Discovery != 5 || got.Dials.PlanDetail != 5 {
				t.Errorf("max arm: %+v", got.Dials)
			}
		case work.ArmPreset:
			if got.Dials != work.PresetDials(5) {
				t.Errorf("preset arm: %+v", got.Dials)
			}
		default:
			t.Errorf("arm %q", got.Experiment)
		}
	}
	if counts[work.ArmMax] != 3 || counts[work.ArmPreset] != 3 {
		t.Fatalf("six commissions at one slider position are split 3 and 3: %v", counts)
	}
	owner := w.createWork(func(r *WorkCreateRequest) { r.Title = "Owner"; r.Dials = &work.Dials{Discovery: 2} })
	if got := w.detail(owner.Work.ID).Policy; got.Experiment != work.ArmOwner || got.Dials.Discovery != 2 {
		t.Fatalf("an owner-set dial: %+v", got)
	}
	other := w.createWork(func(r *WorkCreateRequest) { r.Title = "Other level"; r.Autonomy = 7 })
	if got := w.detail(other.Work.ID).Policy; got.Experiment != work.ArmMax && got.Experiment != work.ArmPreset {
		t.Fatalf("a new slider position starts its own balance: %+v", got)
	}
	var detail WorkDetail
	w.want(200, "GET", "/v1/work/"+owner.Work.ID, nil, &detail)
	if detail.Policy.Experiment != work.ArmOwner {
		t.Fatalf("GET /v1/work/{id}: %+v", detail.Policy)
	}
}

// A share outside 0 to 1 is refused and changes nothing.
func TestDialExperimentSettingIsValidated(t *testing.T) {
	w := newWorkHarness(t)
	w.want(400, "POST", "/v1/settings", SettingRequest{Key: "work_dial_experiment", Value: "2"}, nil)
	w.want(400, "POST", "/v1/settings", SettingRequest{Key: "work_dial_experiment", Value: "-0.5"}, nil)
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "work_dial_experiment", Value: "0.5"}, nil)
}
