package factory

import (
	"math"
	"regexp"
	"testing"
)

// mustHash is the hash of a table that can be hashed.
func mustHash(t *testing.T, e Estimates) string {
	t.Helper()
	h, err := e.Hash()
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	return h
}

// defaultEstimatesHash is the hash of the shipped table. Every stored estimates_hash depends on the
// JSON form of Estimates, so a changed json tag or field must fail here and be a deliberate step,
// not silently give every table a new identity.
const defaultEstimatesHash = "7d1142d5ccdeb4215657da0ed4b256854b65950208aace36e45280c818560f25"

func TestEstimatesHashOfTheDefaultTableIsStable(t *testing.T) {
	if got := mustHash(t, DefaultEstimates()); got != defaultEstimatesHash {
		t.Errorf("the default table hashes to %s, want %s: the JSON form of Estimates changed", got, defaultEstimatesHash)
	}
}

func TestEstimatesHashFailsOnAFactorJSONCannotWrite(t *testing.T) {
	for name, bad := range map[string]float64{"NaN": math.NaN(), "+Inf": math.Inf(1), "-Inf": math.Inf(-1)} {
		e := DefaultEstimates()
		e.EffortScale["high"] = bad
		h, err := e.Hash()
		if err == nil || h != "" {
			t.Errorf("%s scale: hash %q, error %v; want an error and no hash", name, h, err)
		}
	}
}

// The hash of a nil map and an empty one differ, as the Hash comment says.
func TestEstimatesHashSeparatesNilFromEmptyMaps(t *testing.T) {
	nilMaps, emptyMaps := Estimates{}, Estimates{Grade: map[string]Tokens{}, KindScale: map[string]float64{}, EffortScale: map[string]float64{}, ContextScale: map[string]float64{}}
	if mustHash(t, nilMaps) == mustHash(t, emptyMaps) {
		t.Error("a table with nil maps and one with empty maps hash the same")
	}
}

func TestEstimatesHashIsLowercaseSHA256Hex(t *testing.T) {
	if h := mustHash(t, DefaultEstimates()); !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(h) {
		t.Errorf("hash %q is not 64 lowercase hex characters", h)
	}
}

// Go randomizes map iteration, so many fresh copies catch a hash that follows map order.
func TestEstimatesHashIgnoresMapOrder(t *testing.T) {
	want := mustHash(t, DefaultEstimates())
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
		if got := mustHash(t, rebuilt); got != want {
			t.Fatalf("hash %s differs from %s for the same values", got, want)
		}
	}
}

func TestEstimatesHashChangesWithAnyValue(t *testing.T) {
	base := mustHash(t, DefaultEstimates())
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
		h := mustHash(t, e)
		if prev, dup := seen[h]; dup {
			t.Errorf("changing %s gives the hash of %s", name, prev)
		}
		seen[h] = name
	}
}

func TestEstimatesHashIsStableAcrossCalls(t *testing.T) {
	e := DefaultEstimates()
	if mustHash(t, e) != mustHash(t, e) || mustHash(t, e) != mustHash(t, DefaultEstimates()) {
		t.Error("the hash of the same table differs between calls")
	}
}
