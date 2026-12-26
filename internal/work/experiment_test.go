package work

import (
	"testing"

	"github.com/nickreck/guild/internal/store"
)

func always(v bool) func() bool     { return func() bool { return v } }
func roll(v float64) func() float64 { return func() float64 { return v } }

// With the setting at 0 nothing changes: no arm, and the request's dials come back as given.
func TestDialExperimentIsOffByDefault(t *testing.T) {
	asked := &Dials{Supervision: 2}
	got, arm := AssignDialArm(asked, 0, ArmCounts{}, roll(0), always(true))
	if arm != "" || got != asked {
		t.Fatalf("arm %q, dials %+v", arm, got)
	}
	if got, arm := AssignDialArm(nil, 0, ArmCounts{}, roll(0), always(true)); arm != "" || got != nil {
		t.Fatalf("arm %q, dials %+v", arm, got)
	}
}

// An owner who set either dial chose it: the commission is marked and left alone, never randomised.
func TestDialExperimentLeavesTheOwnersDialsAlone(t *testing.T) {
	for _, asked := range []*Dials{{Discovery: 2}, {PlanDetail: 1}, {Discovery: 5, PlanDetail: 5}} {
		got, arm := AssignDialArm(asked, 1, ArmCounts{}, roll(0), always(true))
		if arm != ArmOwner || got != asked {
			t.Errorf("%+v: arm %q, dials %+v", asked, arm, got)
		}
	}
	// Other dials are not the experiment's: they are fine-tuning, and the commission still joins.
	if _, arm := AssignDialArm(&Dials{Supervision: 2}, 1, ArmCounts{}, roll(0), always(true)); arm != ArmMax {
		t.Errorf("arm %q for a commission that only set supervision", arm)
	}
}

// The share is the probability of joining, the roll being in [0, 1).
func TestDialExperimentJoinsByTheShare(t *testing.T) {
	for _, tc := range []struct {
		share, roll float64
		joins       bool
	}{{0.5, 0.49, true}, {0.5, 0.5, false}, {0.5, 0.99, false}, {1, 0.99, true}, {0.1, 0, true}} {
		_, arm := AssignDialArm(nil, tc.share, ArmCounts{}, roll(tc.roll), always(true))
		if (arm != "") != tc.joins {
			t.Errorf("share %v roll %v: arm %q, joins want %v", tc.share, tc.roll, arm, tc.joins)
		}
	}
}

// The arm with fewer commissions of the slider position gets the next one; a tie goes by coin.
func TestDialExperimentBalancesTheArms(t *testing.T) {
	for _, tc := range []struct {
		counts ArmCounts
		coin   bool
		want   string
	}{
		{ArmCounts{Max: 3, Preset: 4}, false, ArmMax},
		{ArmCounts{Max: 4, Preset: 3}, true, ArmPreset},
		{ArmCounts{Max: 2, Preset: 2}, true, ArmMax},
		{ArmCounts{Max: 2, Preset: 2}, false, ArmPreset},
	} {
		if _, arm := AssignDialArm(nil, 1, tc.counts, roll(0), always(tc.coin)); arm != tc.want {
			t.Errorf("%+v coin %v: arm %q, want %q", tc.counts, tc.coin, arm, tc.want)
		}
	}
}

// The max arm raises Discovery and Plan detail to the strictest and keeps every other dial the
// request fine-tuned, without changing the request; the preset arm changes nothing.
func TestDialExperimentMaxArmSetsOnlyTheTwoDials(t *testing.T) {
	asked := &Dials{Supervision: 2, ConsultRights: 4}
	got, arm := AssignDialArm(asked, 1, ArmCounts{}, roll(0), always(true))
	if arm != ArmMax || got.Discovery != MaxDial || got.PlanDetail != MaxDial || got.Supervision != 2 || got.ConsultRights != 4 {
		t.Fatalf("arm %q, dials %+v", arm, got)
	}
	if asked.Discovery != 0 || asked.PlanDetail != 0 {
		t.Fatalf("the request was changed: %+v", asked)
	}
	pol := PolicyFor(3, got)
	if pol.Dials.Discovery != 5 || pol.Dials.PlanDetail != 5 || pol.Dials.Supervision != 2 {
		t.Fatalf("the policy it gives: %+v", pol.Dials)
	}
	same, arm := AssignDialArm(asked, 1, ArmCounts{Max: 1}, roll(0), always(true))
	if arm != ArmPreset || same != asked {
		t.Fatalf("preset arm: %q %+v", arm, same)
	}
}

// The arm is stored with the policy and survives reading it back.
func TestDialExperimentArmSurvivesTheStoredPolicy(t *testing.T) {
	for _, arm := range []string{ArmMax, ArmPreset, ArmOwner, ""} {
		pol := PolicyFor(4, nil)
		pol.Experiment = arm
		if got := ParsePolicy(pol.Marshal(), 4).Experiment; got != arm {
			t.Errorf("arm %q came back as %q", arm, got)
		}
	}
}

// CountArms counts only the randomised arms of the same slider position.
func TestCountArmsCountsTheSliderPositionsRandomisedArms(t *testing.T) {
	works := []store.Work{
		{Autonomy: 4, PolicyJSON: experimentPolicy(4, ArmMax)},
		{Autonomy: 4, PolicyJSON: experimentPolicy(4, ArmMax)},
		{Autonomy: 4, PolicyJSON: experimentPolicy(4, ArmPreset)},
		{Autonomy: 4, PolicyJSON: experimentPolicy(4, ArmOwner)},
		{Autonomy: 4, PolicyJSON: Resolve(4).Marshal()},
		{Autonomy: 5, PolicyJSON: experimentPolicy(5, ArmPreset)},
	}
	if got := CountArms(works, 4); got != (ArmCounts{Max: 2, Preset: 1}) {
		t.Fatalf("got %+v", got)
	}
}
