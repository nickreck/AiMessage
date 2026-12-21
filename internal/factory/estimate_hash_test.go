package factory

import (
	"regexp"
	"testing"
)

func TestEstimatesHashIsLowercaseSHA256Hex(t *testing.T) {
	if h := DefaultEstimates().Hash(); !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(h) {
		t.Errorf("hash %q is not 64 lowercase hex characters", h)
	}
}

// Go randomizes map iteration, so many fresh copies catch a hash that follows map order.
func TestEstimatesHashIgnoresMapOrder(t *testing.T) {
	want := DefaultEstimates().Hash()
	for i := 0; i < 50; i++ {
		e := DefaultEstimates()
		rebuilt := Estimates{Grade: map[string]Tokens{}, KindScale: map[string]float64{}, EffortScale: map[string]float64{}, ContextScale: map[string]float64{},
			LowFactor: e.LowFactor, HighFactor: e.HighFactor}
		for k, v := range e.Grade {
			rebuilt.Grade[k] = v
		}
		for k, v := range e.KindScale {
			rebuilt.KindScale[k] = v
		}
		for k, v := range e.EffortScale {
			rebuilt.EffortScale[k] = v
		}
		for k, v := range e.ContextScale {
			rebuilt.ContextScale[k] = v
		}
		if got := rebuilt.Hash(); got != want {
			t.Fatalf("hash %s differs from %s for the same values", got, want)
		}
	}
}

func TestEstimatesHashChangesWithAnyValue(t *testing.T) {
	base := DefaultEstimates().Hash()
	changes := map[string]func(e *Estimates){
		"grade input":     func(e *Estimates) { t := e.Grade["3"]; t.Input++; e.Grade["3"] = t },
		"grade output":    func(e *Estimates) { t := e.Grade["3"]; t.Output++; e.Grade["3"] = t },
		"grade cache":     func(e *Estimates) { t := e.Grade["3"]; t.CacheRead++; e.Grade["3"] = t },
		"grade requests":  func(e *Estimates) { t := e.Grade["3"]; t.Requests++; e.Grade["3"] = t },
		"kind scale":      func(e *Estimates) { e.KindScale["docs"] = 0.6 },
		"new kind":        func(e *Estimates) { e.KindScale["extra"] = 1 },
		"effort scale":    func(e *Estimates) { e.EffortScale["high"] = 1.5 },
		"context scale":   func(e *Estimates) { e.ContextScale["large"] = 2.6 },
		"low factor":      func(e *Estimates) { e.LowFactor = 0.5 },
		"high factor":     func(e *Estimates) { e.HighFactor = 2.1 },
		"removed context": func(e *Estimates) { delete(e.ContextScale, "small") },
	}
	seen := map[string]string{base: "the default"}
	for name, change := range changes {
		e := DefaultEstimates()
		change(&e)
		h := e.Hash()
		if prev, dup := seen[h]; dup {
			t.Errorf("changing %s gives the hash of %s", name, prev)
		}
		seen[h] = name
	}
}

func TestEstimatesHashIsStableAcrossCalls(t *testing.T) {
	e := DefaultEstimates()
	if e.Hash() != e.Hash() || e.Hash() != DefaultEstimates().Hash() {
		t.Error("the hash of the same table differs between calls")
	}
}
