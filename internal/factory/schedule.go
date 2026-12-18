package factory

import "sort"

// PieceID names a piece of a graph.
type PieceID = string

// Lifecycle statuses of a piece, as the scheduler sees them (the same strings as the store's).
const (
	StatePlanned   = "planned"
	StateReady     = "ready"
	StateBuilding  = "building"
	StateReviewing = "reviewing"
	StateVerifying = "verifying"
	StateMerged    = "merged"
	StateFailed    = "failed"
	StateBlocked   = "blocked"
	StateSkipped   = "skipped"
)

// PieceState is what the scheduler needs to know of one piece: where it is in its lifecycle, its
// final grade and its low cost estimate.
type PieceState struct {
	ID           PieceID
	Status       string
	Grade        int
	EstLowMicros int64
}

// Limits bound what may run at once.
type Limits struct {
	// MaxBuilders is how many builder sessions may exist at the same time (building, reviewing and verifying
	// pieces all hold one). Zero or less means none may start.
	MaxBuilders int
	// Budget is what the work may still spend. Reserved low estimates of the running pieces are
	// taken off it here; the router checks the live figure again when a piece starts.
	Budget Budget
}

// Done reports whether a status counts as finished for the pieces that depend on it.
func Done(status string) bool { return status == StateMerged || status == StateSkipped }

// Running reports whether a piece holds a builder.
func Running(status string) bool {
	return status == StateBuilding || status == StateReviewing || status == StateVerifying
}

// Next is the pieces to start now: those in status ready whose dependencies are all done, at most
// as many as there are free builder slots, and (when the budget is limited) as many as fit the
// remaining budget once the running pieces' low estimates are reserved. Candidates go in grade
// order, highest first, then id, so the same inputs always give the same answer. A candidate that
// does not fit the budget is passed over for a cheaper one; but when nothing runs and nothing fits,
// the first candidate is returned anyway so that routing at its start blocks it with a decision for
// the owner, instead of the work stalling in silence.
func Next(g Graph, pieces []PieceState, lim Limits) []PieceID {
	byID := make(map[PieceID]PieceState, len(pieces))
	running := 0
	var reserved int64
	for _, p := range pieces {
		byID[p.ID] = p
		if Running(p.Status) {
			running++
			reserved += p.EstLowMicros
		}
	}
	free := lim.MaxBuilders - running
	if free <= 0 {
		return nil
	}
	var cands []PieceState
	for _, p := range pieces {
		if p.Status != StateReady {
			continue
		}
		deps, _ := g.Piece(p.ID)
		ok := true
		for _, d := range deps.DependsOn {
			if dp, found := byID[d]; !found || !Done(dp.Status) {
				ok = false
				break
			}
		}
		if ok {
			cands = append(cands, p)
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].Grade != cands[j].Grade {
			return cands[i].Grade > cands[j].Grade
		}
		return cands[i].ID < cands[j].ID
	})
	remaining := lim.Budget.RemainingMicros - reserved
	var out []PieceID
	for _, c := range cands {
		if len(out) >= free {
			break
		}
		if lim.Budget.Limited && c.EstLowMicros > remaining {
			continue
		}
		out = append(out, c.ID)
		remaining -= c.EstLowMicros
	}
	if len(out) == 0 && running == 0 && len(cands) > 0 {
		out = append(out, cands[0].ID)
	}
	return out
}
