package work

import (
	"github.com/nickreck/guild/cloudapi/wire"
	"github.com/nickreck/guild/internal/store"
)

// The arms of the dial experiment, which asks whether running Discovery and Plan detail at their
// strictest pays for itself in cheaper, faster building and review.
const (
	// ArmMax runs Discovery and Plan detail at MaxDial.
	ArmMax = wire.DialArmMax
	// ArmPreset leaves them at the values of the autonomy slider.
	ArmPreset = wire.DialArmPreset
	// ArmOwner marks a commission whose owner set Discovery or Plan detail themselves, so it is
	// not randomised and not a clean sample of either arm.
	ArmOwner = wire.DialArmOwner
)

// ArmCounts is how many commissions of one slider position each randomised arm already has.
type ArmCounts struct{ Max, Preset int }

// CountArms counts the randomised arms of the commissions in works at slider position level.
func CountArms(works []store.Work, level int) ArmCounts {
	var c ArmCounts
	for _, w := range works {
		if w.Autonomy != level {
			continue
		}
		switch ParsePolicy(w.PolicyJSON, w.Autonomy).Experiment {
		case ArmMax:
			c.Max++
		case ArmPreset:
			c.Preset++
		}
	}
	return c
}

// AssignDialArm decides whether a new commission joins the dial experiment and in which arm. share
// is work_dial_experiment: 0 never joins and so returns d untouched with no arm. A commission whose
// request already sets Discovery or Plan detail is the owner's choice (ArmOwner) and is left as
// asked. Otherwise it joins with probability share (roll gives a number in [0, 1)), in the arm that
// has fewer commissions of its slider position so far, a tie broken by coin, and the arm ArmMax
// returns dials with Discovery and Plan detail at MaxDial and every other dial as requested.
func AssignDialArm(d *Dials, share float64, counts ArmCounts, roll func() float64, coin func() bool) (*Dials, string) {
	if share <= 0 {
		return d, ""
	}
	if d != nil && (d.Discovery != 0 || d.PlanDetail != 0) {
		return d, ArmOwner
	}
	if roll() >= share {
		return d, ""
	}
	maxArm := counts.Max < counts.Preset || (counts.Max == counts.Preset && coin())
	if !maxArm {
		return d, ArmPreset
	}
	out := Dials{}
	if d != nil {
		out = *d
	}
	out.Discovery, out.PlanDetail = MaxDial, MaxDial
	return &out, ArmMax
}
