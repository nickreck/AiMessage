package factory

import (
	"math"
	"sort"
	"time"
)

// Where a DurationEstimate comes from.
const (
	// BasisHistory means the estimate learns from pieces this Mac has already built.
	BasisHistory = "history"
	// BasisDefaults means there was too little history, so it uses the shipped durations: a rough guess.
	BasisDefaults = "defaults"
)

// MinDurationSamples is how many finished pieces a grade (or, failing that, all grades together)
// needs before their durations replace the shipped defaults.
const MinDurationSamples = 3

// PieceDuration is how long one finished piece took, from its builder starting to its merge
// (so it covers building, reviewing and merging, not the owner's waiting time).
type PieceDuration struct {
	Grade    int
	Duration time.Duration
}

// DurationEstimate is how long a graph is likely (P50) and at the latest expected (P85) to take
// once approved.
type DurationEstimate struct {
	P50, P85 time.Duration
	// Basis is BasisHistory or BasisDefaults.
	Basis string
}

// defaultDurations are the shipped P50 and P85 minutes of a piece, by grade (1 to 5).
var defaultDurations = [5][2]time.Duration{
	{10 * time.Minute, 25 * time.Minute},
	{20 * time.Minute, 45 * time.Minute},
	{40 * time.Minute, 90 * time.Minute},
	{75 * time.Minute, 180 * time.Minute},
	{120 * time.Minute, 300 * time.Minute},
}

// EstimateDuration is how long a graph takes to build and review once approved. Every piece takes
// the P50 and P85 of the finished pieces of its grade in history, or of all grades when its grade
// has fewer than MinDurationSamples, or the shipped defaults when history has fewer than that in
// all. The pieces are then scheduled like Next does: dependencies first, at most maxBuilders at
// once (at least one), the highest grade first. grades holds the final grade of each piece of the
// graph, in order. finished are the pieces that are already done (merged or skipped): they take no
// time and the pieces that depend on them can start at once; a piece in progress still counts in
// full, so the estimate errs on the long side. It is pure: the same inputs always give the same
// answer.
func EstimateDuration(g Graph, grades []int, finished map[PieceID]bool, history []PieceDuration, maxBuilders int) DurationEstimate {
	est := DurationEstimate{Basis: BasisDefaults}
	if len(history) >= MinDurationSamples {
		est.Basis = BasisHistory
	}
	p50 := make([]time.Duration, len(g.Pieces))
	p85 := make([]time.Duration, len(g.Pieces))
	for i := range g.Pieces {
		grade := 0
		if i < len(grades) {
			grade = grades[i]
		}
		p50[i], p85[i] = pieceDuration(grade, history)
	}
	est.P50 = scheduleLength(g, grades, finished, p50, maxBuilders)
	est.P85 = scheduleLength(g, grades, finished, p85, maxBuilders)
	return est
}

// pieceDuration is the P50 and P85 of a piece of this grade.
func pieceDuration(grade int, history []PieceDuration) (p50, p85 time.Duration) {
	grade = clampGrade(grade)
	var same, all []time.Duration
	for _, h := range history {
		all = append(all, h.Duration)
		if clampGrade(h.Grade) == grade {
			same = append(same, h.Duration)
		}
	}
	samples := same
	if len(samples) < MinDurationSamples {
		samples = all
	}
	if len(samples) < MinDurationSamples {
		d := defaultDurations[grade-1]
		return d[0], d[1]
	}
	return durationPercentile(samples, 0.5), durationPercentile(samples, 0.85)
}

// durationPercentile is the nearest-rank percentile (p from 0 to 1) of a non-empty list.
func durationPercentile(ds []time.Duration, p float64) time.Duration {
	s := append([]time.Duration(nil), ds...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	rank := int(math.Ceil(p*float64(len(s)))) - 1
	return s[min(max(rank, 0), len(s)-1)]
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
