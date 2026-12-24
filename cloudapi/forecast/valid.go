package forecast

import (
	"fmt"
	"math"
)

// Valid checks models that came over the network before they are used: every piece model on a
// known feature set with one coefficient per feature (and one more, the price ratio's, for the
// builder), every commission model on [1, log pieces], every number finite, every Sigma above 0,
// no N below 0, and every Basis BasisHistory or BasisDefaults.
func Valid(m Models) error {
	for _, p := range parts {
		lm := *p.model(&m)
		fs, ok := lookupFeatureSet(lm.Features)
		if !ok {
			return fmt.Errorf("%s: unknown feature set %q", p.name, lm.Features)
		}
		if err := validModel(lm, fs.size()+p.extra); err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
	}
	for _, c := range []struct {
		name string
		lm   LogModel
	}{{"master", m.Master}, {"plan_cost", m.PlanCost}, {"plan_time", m.PlanTime}} {
		name, lm := c.name, c.lm
		if lm.Features != "" {
			return fmt.Errorf("%s: a commission model has no feature set, got %q", name, lm.Features)
		}
		if err := validModel(lm, len(sizeFeatures(1))); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

// validModel checks one model with want coefficients.
func validModel(m LogModel, want int) error {
	if len(m.Coef) != want {
		return fmt.Errorf("%d coefficients, want %d", len(m.Coef), want)
	}
	for _, c := range m.Coef {
		if math.IsNaN(c) || math.IsInf(c, 0) {
			return fmt.Errorf("coefficient %v is not finite", c)
		}
	}
	if math.IsNaN(m.Sigma) || math.IsInf(m.Sigma, 0) || m.Sigma <= 0 {
		return fmt.Errorf("sigma %v is not a positive number", m.Sigma)
	}
	if m.N < 0 {
		return fmt.Errorf("n %d is negative", m.N)
	}
	if m.Basis != BasisHistory && m.Basis != BasisDefaults {
		return fmt.Errorf("unknown basis %q", m.Basis)
	}
	return nil
}
