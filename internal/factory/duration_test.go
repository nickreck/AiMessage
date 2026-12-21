package factory

import (
	"testing"
	"time"
)

func mins(n int) time.Duration { return time.Duration(n) * time.Minute }

// hist is n finished pieces of one grade, each taking the given minutes.
func hist(grade int, minutes ...int) []PieceDuration {
	out := make([]PieceDuration, len(minutes))
	for i, m := range minutes {
		out[i] = PieceDuration{Grade: grade, Duration: mins(m)}
	}
	return out
}

func join(parts ...[]PieceDuration) []PieceDuration {
	var out []PieceDuration
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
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
		history  []PieceDuration
		builders int
		p50, p85 int // minutes
		basis    string
	}{
		{name: "empty graph", graph: Graph{}, builders: 3, basis: BasisDefaults},
		{name: "empty graph with history", graph: Graph{}, history: hist(1, 5, 6, 7), builders: 3, basis: BasisHistory},
		{name: "default grade 1", graph: independent(1), grades: []int{1}, builders: 3, p50: 10, p85: 25, basis: BasisDefaults},
		{name: "default grade 2", graph: independent(1), grades: []int{2}, builders: 3, p50: 20, p85: 45, basis: BasisDefaults},
		{name: "default grade 3", graph: independent(1), grades: []int{3}, builders: 3, p50: 40, p85: 90, basis: BasisDefaults},
		{name: "default grade 4", graph: independent(1), grades: []int{4}, builders: 3, p50: 75, p85: 180, basis: BasisDefaults},
		{name: "default grade 5", graph: independent(1), grades: []int{5}, builders: 3, p50: 120, p85: 300, basis: BasisDefaults},
		{name: "a grade outside 1 to 5 uses the nearest", graph: independent(2), grades: []int{0, 9}, builders: 1, p50: 10 + 120, p85: 25 + 300, basis: BasisDefaults},
		{name: "a missing grade counts as grade 1", graph: independent(1), grades: nil, builders: 1, p50: 10, p85: 25, basis: BasisDefaults},
		{
			name:  "a chain adds up whatever the builders",
			graph: graphOf(map[string][]string{"a": nil, "b": {"a"}, "c": {"b"}}), grades: []int{1, 2, 3}, builders: 3,
			p50: 10 + 20 + 40, p85: 25 + 45 + 90, basis: BasisDefaults,
		},
		{name: "parallel pieces overlap with enough builders", graph: independent(3), grades: []int{1, 1, 1}, builders: 3, p50: 10, p85: 25, basis: BasisDefaults},
		{name: "one builder runs them one after another", graph: independent(3), grades: []int{1, 1, 1}, builders: 1, p50: 30, p85: 75, basis: BasisDefaults},
		{name: "no builders counts as one", graph: independent(3), grades: []int{1, 1, 1}, builders: 0, p50: 30, p85: 75, basis: BasisDefaults},
		{name: "two builders and three pieces", graph: independent(3), grades: []int{1, 1, 1}, builders: 2, p50: 20, p85: 50, basis: BasisDefaults},
		{
			// With two builders the grade 5 piece starts first and the two small ones follow each other
			// beside it (120). Starting the small ones first would take 130.
			name: "the highest grade starts first", graph: independent(3), grades: []int{1, 1, 5}, builders: 2,
			p50: 120, p85: 300, basis: BasisDefaults,
		},
		{
			// b and c wait for a; d waits for both: 10, then 20 and 40 side by side, then 75.
			name:  "a diamond",
			graph: graphOf(map[string][]string{"a": nil, "b": {"a"}, "c": {"a"}, "d": {"b", "c"}}), grades: []int{1, 2, 3, 4}, builders: 3,
			p50: 10 + 40 + 75, p85: 25 + 90 + 180, basis: BasisDefaults,
		},
		{
			name:  "a dependency outside the graph counts as done",
			graph: graphOf(map[string][]string{"a": {"gone"}}), grades: []int{1}, builders: 1, p50: 10, p85: 25, basis: BasisDefaults,
		},
		{
			name:  "a cycle leaves its pieces out",
			graph: graphOf(map[string][]string{"a": nil, "b": {"c"}, "c": {"b"}}), grades: []int{1, 1, 1}, builders: 3, p50: 10, p85: 25, basis: BasisDefaults,
		},
		{
			// Three samples of grade 3: p50 is the middle one, p85 the largest (nearest rank).
			name: "history of the grade", graph: independent(1), grades: []int{3}, history: hist(3, 30, 10, 20), builders: 3,
			p50: 20, p85: 30, basis: BasisHistory,
		},
		{
			name: "history of the grade ignores other grades", graph: independent(1), grades: []int{3},
			history: join(hist(3, 10, 20, 30), hist(5, 500, 600)), builders: 3, p50: 20, p85: 30, basis: BasisHistory,
		},
		{
			// Grade 1 has one sample only, so all four samples (10, 20, 30, 60) are used.
			name: "fewer than three of the grade falls back to all grades", graph: independent(1), grades: []int{1},
			history: join(hist(3, 10, 20, 30), hist(1, 60)), builders: 3, p50: 20, p85: 60, basis: BasisHistory,
		},
		{
			name: "two pieces of different grades use their own history", graph: independent(2), grades: []int{1, 3},
			history: join(hist(1, 1, 2, 3), hist(3, 10, 20, 30)), builders: 3, p50: 20, p85: 30, basis: BasisHistory,
		},
		{
			name: "fewer than three samples in all uses the defaults", graph: independent(1), grades: []int{3},
			history: hist(3, 1, 2), builders: 3, p50: 40, p85: 90, basis: BasisDefaults,
		},
		{
			name:  "a finished first piece of a chain takes no time",
			graph: graphOf(map[string][]string{"a": nil, "b": {"a"}, "c": {"b"}}), grades: []int{1, 2, 3}, finished: []PieceID{"a"}, builders: 3,
			p50: 20 + 40, p85: 45 + 90, basis: BasisDefaults,
		},
		{
			name:  "all but one finished",
			graph: graphOf(map[string][]string{"a": nil, "b": {"a"}, "c": {"b"}}), grades: []int{1, 2, 3}, finished: []PieceID{"a", "b"}, builders: 3,
			p50: 40, p85: 90, basis: BasisDefaults,
		},
		{
			name:  "everything finished leaves nothing",
			graph: graphOf(map[string][]string{"a": nil, "b": {"a"}}), grades: []int{4, 5}, finished: []PieceID{"a", "b"}, builders: 3, basis: BasisDefaults,
		},
		{
			name:  "a piece whose dependency finished starts at once beside the others",
			graph: graphOf(map[string][]string{"a": nil, "b": {"a"}, "c": nil}), grades: []int{5, 1, 2}, finished: []PieceID{"a"}, builders: 2,
			p50: 20, p85: 45, basis: BasisDefaults,
		},
		{
			name:  "an unfinished piece in progress still counts in full",
			graph: graphOf(map[string][]string{"a": nil, "b": nil}), grades: []int{3, 3}, finished: []PieceID{"b"}, builders: 3,
			p50: 40, p85: 90, basis: BasisDefaults,
		},
		{
			name:  "history feeds the schedule",
			graph: graphOf(map[string][]string{"a": nil, "b": {"a"}}), grades: []int{2, 2}, history: hist(2, 10, 10, 10), builders: 3,
			p50: 20, p85: 20, basis: BasisHistory,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			finished := map[PieceID]bool{}
			for _, id := range tt.finished {
				finished[id] = true
			}
			got := EstimateDuration(tt.graph, tt.grades, finished, tt.history, tt.builders)
			if got.P50 != mins(tt.p50) || got.P85 != mins(tt.p85) || got.Basis != tt.basis {
				t.Errorf("got p50 %v, p85 %v, basis %q; want %d min, %d min, %q", got.P50, got.P85, got.Basis, tt.p50, tt.p85, tt.basis)
			}
		})
	}
}

func TestEstimateDurationDoesNotChangeItsInputs(t *testing.T) {
	g := graphOf(map[string][]string{"a": nil, "b": {"a"}})
	grades := []int{1, 2}
	history := hist(2, 30, 10, 20)
	EstimateDuration(g, grades, nil, history, 2)
	if history[0].Duration != mins(30) || history[1].Duration != mins(10) || history[2].Duration != mins(20) {
		t.Errorf("history was reordered: %v", history)
	}
	if grades[0] != 1 || grades[1] != 2 {
		t.Errorf("grades changed: %v", grades)
	}
}
