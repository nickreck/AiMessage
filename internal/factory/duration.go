package factory

import "time"

// Where an estimate comes from.
const (
	// BasisHistory means the estimate learns from commissions this Mac has already finished.
	BasisHistory = "history"
	// BasisDefaults means there was too little history, so it uses the shipped first cut.
	BasisDefaults = "defaults"
)

// DurationEstimate is how long a graph is likely (P50) and at the latest expected (P85) to take
// once approved.
type DurationEstimate struct {
	P50, P85 time.Duration
	// Basis is BasisHistory or BasisDefaults.
	Basis string
}

// EstimateDuration is how long a graph takes to build and review once approved. Piece i takes
// p50[i] (and p85[i] at the late end; see PieceTimes). The pieces are scheduled like Next does:
// dependencies first, at most maxBuilders at once (at least one), the highest grade first. grades
// holds the final grade of each piece of the graph, in order. finished are the pieces that are
// already done (merged or skipped): they take no time and the pieces that depend on them can start
// at once; a piece in progress still counts in full, so the estimate errs on the long side. basis
// says where the durations came from. It is pure: the same inputs always give the same answer.
func EstimateDuration(g Graph, grades []int, finished map[PieceID]bool, p50, p85 []time.Duration, basis string, maxBuilders int) DurationEstimate {
	fill := func(d []time.Duration) []time.Duration {
		out := make([]time.Duration, len(g.Pieces))
		copy(out, d)
		return out
	}
	return DurationEstimate{
		P50:   scheduleLength(g, grades, finished, fill(p50), maxBuilders),
		P85:   scheduleLength(g, grades, finished, fill(p85), maxBuilders),
		Basis: basis,
	}
}

// scheduleLength is when the last piece finishes when every piece i takes d[i], a piece starts only
// after its dependencies finished, and at most maxBuilders run at once. A free builder takes the
// ready piece of the highest grade, then the lowest id, as Next does. A dependency that is not in
// the graph counts as done, and so does a finished piece from the start; pieces that can never
// start (a cycle) are left out.
func scheduleLength(g Graph, grades []int, finished map[PieceID]bool, d []time.Duration, maxBuilders int) time.Duration {
	maxBuilders = max(maxBuilders, 1)
	index := make(map[PieceID]int, len(g.Pieces))
	for i, p := range g.Pieces {
		index[p.ID] = i
	}
	grade := func(i int) int {
		if i < len(grades) {
			return grades[i]
		}
		return 0
	}
	finish := make([]time.Duration, len(g.Pieces)) // valid once done[i]
	done := make([]bool, len(g.Pieces))
	started := make([]bool, len(g.Pieces))
	for i, p := range g.Pieces {
		started[i], done[i] = finished[p.ID], finished[p.ID]
	}
	var running []int
	var now, last time.Duration
	for {
		// Start the ready pieces, best candidate first, while a builder is free.
		for len(running) < maxBuilders {
			best := -1
			for i, p := range g.Pieces {
				if started[i] || !dependenciesDone(p, index, done) {
					continue
				}
				if best < 0 || grade(i) > grade(best) || (grade(i) == grade(best) && p.ID < g.Pieces[best].ID) {
					best = i
				}
			}
			if best < 0 {
				break
			}
			started[best] = true
			finish[best] = now + d[best]
			running = append(running, best)
		}
		if len(running) == 0 {
			return last
		}
		// Advance to the first piece to finish.
		next := 0
		for k, i := range running {
			if finish[i] < finish[running[next]] {
				next = k
			}
		}
		i := running[next]
		now, last, done[i] = finish[i], max(last, finish[i]), true
		running = append(running[:next], running[next+1:]...)
	}
}

func dependenciesDone(p Piece, index map[PieceID]int, done []bool) bool {
	for _, dep := range p.DependsOn {
		if i, ok := index[dep]; ok && !done[i] {
			return false
		}
	}
	return true
}
