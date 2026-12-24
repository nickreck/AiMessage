package factory

import (
	"testing"
	"time"

	"github.com/nickreck/guild/cloudapi/forecast"
)

func mins(n int) time.Duration { return time.Duration(n) * time.Minute }

// gradeTimes are test durations by grade (1 to 5): P50 and P85 minutes.
var gradeTimes = [5][2]int{{10, 25}, {20, 45}, {40, 90}, {75, 180}, {120, 300}}

// timesOf gives each of n pieces the test durations of its grade (grade 1 when missing).
func timesOf(n int, grades []int) (p50, p85 []time.Duration) {
	for i := 0; i < n; i++ {
		g := 1
		if i < len(grades) {
			g = clampGrade(grades[i])
		}
		p50, p85 = append(p50, mins(gradeTimes[g-1][0])), append(p85, mins(gradeTimes[g-1][1]))
	}
	return p50, p85
}

func TestEstimateDuration(t *testing.T) {
	independent := func(n int) Graph {
		deps := map[string][]string{}
		for i := 0; i < n; i++ {
			deps[string(rune('a'+i))] = nil
		}
		return graphOf(deps)
	}
	tests := []struct {
		name     string
		graph    Graph
		grades   []int
		finished []PieceID
		builders int
		p50, p85 int // minutes
		basis    string
	}{
		{name: "empty graph", graph: Graph{}, builders: 3, basis: forecast.BasisDefaults},
		{name: "grade 1", graph: independent(1), grades: []int{1}, builders: 3, p50: 10, p85: 25, basis: forecast.BasisDefaults},
		{name: "grade 2", graph: independent(1), grades: []int{2}, builders: 3, p50: 20, p85: 45, basis: forecast.BasisDefaults},
		{name: "grade 3", graph: independent(1), grades: []int{3}, builders: 3, p50: 40, p85: 90, basis: forecast.BasisDefaults},
		{name: "grade 4", graph: independent(1), grades: []int{4}, builders: 3, p50: 75, p85: 180, basis: forecast.BasisDefaults},
		{name: "grade 5", graph: independent(1), grades: []int{5}, builders: 3, p50: 120, p85: 300, basis: forecast.BasisDefaults},
		{name: "a grade outside 1 to 5 uses the nearest", graph: independent(2), grades: []int{0, 9}, builders: 1, p50: 10 + 120, p85: 25 + 300, basis: forecast.BasisDefaults},
		{name: "a missing grade counts as grade 1", graph: independent(1), grades: nil, builders: 1, p50: 10, p85: 25, basis: forecast.BasisDefaults},
		{
			name:  "a chain adds up whatever the builders",
			graph: graphOf(map[string][]string{"a": nil, "b": {"a"}, "c": {"b"}}), grades: []int{1, 2, 3}, builders: 3,
			p50: 10 + 20 + 40, p85: 25 + 45 + 90, basis: forecast.BasisDefaults,
		},
		{name: "parallel pieces overlap with enough builders", graph: independent(3), grades: []int{1, 1, 1}, builders: 3, p50: 10, p85: 25, basis: forecast.BasisDefaults},
		{name: "one builder runs them one after another", graph: independent(3), grades: []int{1, 1, 1}, builders: 1, p50: 30, p85: 75, basis: forecast.BasisDefaults},
		{name: "no builders counts as one", graph: independent(3), grades: []int{1, 1, 1}, builders: 0, p50: 30, p85: 75, basis: forecast.BasisDefaults},
		{name: "two builders and three pieces", graph: independent(3), grades: []int{1, 1, 1}, builders: 2, p50: 20, p85: 50, basis: forecast.BasisDefaults},
		{
			// With two builders the grade 5 piece starts first and the two small ones follow each other
			// beside it (120). Starting the small ones first would take 130.
			name: "the highest grade starts first", graph: independent(3), grades: []int{1, 1, 5}, builders: 2,
			p50: 120, p85: 300, basis: forecast.BasisDefaults,
		},
		{
			// b and c wait for a; d waits for both: 10, then 20 and 40 side by side, then 75.
			name:  "a diamond",
			graph: graphOf(map[string][]string{"a": nil, "b": {"a"}, "c": {"a"}, "d": {"b", "c"}}), grades: []int{1, 2, 3, 4}, builders: 3,
			p50: 10 + 40 + 75, p85: 25 + 90 + 180, basis: forecast.BasisDefaults,
		},
		{
			name:  "a dependency outside the graph counts as done",
			graph: graphOf(map[string][]string{"a": {"gone"}}), grades: []int{1}, builders: 1, p50: 10, p85: 25, basis: forecast.BasisDefaults,
		},
		{
			name:  "a cycle leaves its pieces out",
			graph: graphOf(map[string][]string{"a": nil, "b": {"c"}, "c": {"b"}}), grades: []int{1, 1, 1}, builders: 3, p50: 10, p85: 25, basis: forecast.BasisDefaults,
		},
		{
			name:  "a finished first piece of a chain takes no time",
			graph: graphOf(map[string][]string{"a": nil, "b": {"a"}, "c": {"b"}}), grades: []int{1, 2, 3}, finished: []PieceID{"a"}, builders: 3,
			p50: 20 + 40, p85: 45 + 90, basis: forecast.BasisDefaults,
		},
		{
			name:  "all but one finished",
			graph: graphOf(map[string][]string{"a": nil, "b": {"a"}, "c": {"b"}}), grades: []int{1, 2, 3}, finished: []PieceID{"a", "b"}, builders: 3,
			p50: 40, p85: 90, basis: forecast.BasisDefaults,
		},
		{
			name:  "everything finished leaves nothing",
			graph: graphOf(map[string][]string{"a": nil, "b": {"a"}}), grades: []int{4, 5}, finished: []PieceID{"a", "b"}, builders: 3, basis: forecast.BasisDefaults,
		},
		{
			name:  "a piece whose dependency finished starts at once beside the others",
			graph: graphOf(map[string][]string{"a": nil, "b": {"a"}, "c": nil}), grades: []int{5, 1, 2}, finished: []PieceID{"a"}, builders: 2,
			p50: 20, p85: 45, basis: forecast.BasisDefaults,
		},
		{
			name:  "an unfinished piece in progress still counts in full",
			graph: graphOf(map[string][]string{"a": nil, "b": nil}), grades: []int{3, 3}, finished: []PieceID{"b"}, builders: 3,
			p50: 40, p85: 90, basis: forecast.BasisDefaults,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			finished := map[PieceID]bool{}
			for _, id := range tt.finished {
				finished[id] = true
			}
			p50, p85 := timesOf(len(tt.graph.Pieces), tt.grades)
			got := EstimateDuration(tt.graph, tt.grades, finished, p50, p85, forecast.BasisDefaults, tt.builders)
			if got.P50 != mins(tt.p50) || got.P85 != mins(tt.p85) || got.Basis != tt.basis {
				t.Errorf("got p50 %v, p85 %v, basis %q; want %d min, %d min, %q", got.P50, got.P85, got.Basis, tt.p50, tt.p85, tt.basis)
			}
		})
	}
}

func TestEstimateDurationDoesNotChangeItsInputs(t *testing.T) {
	g := graphOf(map[string][]string{"a": nil, "b": {"a"}})
	grades := []int{1, 2}
	p50, p85 := []time.Duration{mins(30), mins(10)}, []time.Duration{mins(40), mins(20)}
	got := EstimateDuration(g, grades, nil, p50, p85, forecast.BasisHistory, 2)
	if got.P50 != mins(40) || got.P85 != mins(60) || got.Basis != forecast.BasisHistory {
		t.Errorf("got %+v", got)
	}
	if p50[0] != mins(30) || p50[1] != mins(10) || grades[0] != 1 || grades[1] != 2 {
		t.Errorf("inputs changed: %v %v", p50, grades)
	}
}

func TestEstimateDurationWithTooFewTimesCountsTheRestAsNothing(t *testing.T) {
	g := graphOf(map[string][]string{"a": nil, "b": {"a"}})
	got := EstimateDuration(g, []int{1, 1}, nil, []time.Duration{mins(5)}, nil, forecast.BasisDefaults, 1)
	if got.P50 != mins(5) || got.P85 != 0 {
		t.Errorf("got %+v", got)
	}
}
