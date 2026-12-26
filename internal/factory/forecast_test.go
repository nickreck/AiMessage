package factory

import (
	"maps"
	"math"
	"reflect"
	"testing"

	"github.com/nickreck/guild/cloudapi/forecast"
)

func TestSpecificity(t *testing.T) {
	settled := Grade{Categories: []CategoryScore{{ID: "ambiguity", Score: 1}}}
	open := Grade{Categories: []CategoryScore{{ID: "ambiguity", Score: 5}}}
	exact := Piece{Scope: []string{"internal/factory/forecast.go", "./apps/mac/Sources/Guild/WorkParts.swift"},
		Acceptance: []string{"go test ./internal/factory passes", "The board shows `Planning`"}}
	vague := Piece{Scope: []string{"internal/", "apps/mac/**"}, Acceptance: []string{"It feels faster"}}
	if got := Specificity(exact, settled); got != 1 {
		t.Errorf("exact and settled: %v, want 1", got)
	}
	if got := Specificity(vague, open); got != 0 {
		t.Errorf("vague and open: %v, want 0", got)
	}
	if got := Specificity(Piece{}, Grade{}); math.Abs(got-1.0/3) > 1e-9 {
		t.Errorf("no scope, no criteria, no ambiguity score: %v, want 1/3", got)
	}
}

func TestRatioFromMeasuresAgainstTheReferenceModel(t *testing.T) {
	ratio := RatioFrom(CatalogPrices{})
	if r, ok := ratio(ForecastReference); !ok || r != 1 {
		t.Errorf("reference: %v %v", r, ok)
	}
	if r, ok := ratio(""); !ok || r != 1 {
		t.Errorf("an empty model is the reference: %v %v", r, ok)
	}
	opus, ok1 := ratio("opus")
	haiku, ok2 := ratio("haiku")
	if !ok1 || !ok2 || opus <= 1 || haiku >= 1 {
		t.Errorf("opus %v, haiku %v", opus, haiku)
	}
	if _, ok := ratio("no-such-model"); ok {
		t.Error("a model without a price has no ratio")
	}
}

func TestTraitsOf(t *testing.T) {
	p := Piece{Kind: KindUI, Grade: 2, Facts: map[string]FactAnswer{"a": {Yes: true}, "b": {}, "c": {Yes: true}}}
	g := Grade{Final: 4, Categories: []CategoryScore{{ID: "blast_radius", Score: 3}, {ID: "security", Score: 5}},
		Facts: []FactResult{{ID: "touches_ui", SetBy: "planner"}, {ID: "adds_route", SetBy: "code"}, {ID: "touches_ui", SetBy: "code"}}}
	got := TraitsOf(p, g, "high")
	want := forecast.Traits{Grade: 4, Yes: 2, Blast: 3, Specificity: Specificity(p, g), Kind: "ui", Effort: "high",
		Categories: map[string]int{"blast_radius": 3, "security": 5}, Facts: []string{"adds_route", "touches_ui"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if ungraded := TraitsOf(p, Grade{}, ""); ungraded.Grade != 2 || ungraded.Blast != 1 || ungraded.Categories != nil || ungraded.Facts != nil {
		t.Errorf("without a grade the piece's own grade counts and there are no categories or facts: %+v", ungraded)
	}
}

// The forecast's effort feature scales effort as the routing estimate does.
func TestForecastEffortScalesMatchTheEstimate(t *testing.T) {
	if got, want := forecast.EffortScales(), DefaultEstimates().EffortScale; !maps.Equal(got, want) {
		t.Errorf("forecast %v, estimate %v", got, want)
	}
}
