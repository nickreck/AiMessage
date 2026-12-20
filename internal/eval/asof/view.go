package asof

import (
	"sort"
	"time"

	"github.com/nickreck/guild/internal/store"
)

// View is Guild's history as it stood at one moment. Everything it returns was known then.
type View struct {
	src *Source
	t   time.Time
}

// Time is the moment the view stands at.
func (v View) Time() time.Time { return v.t }

// known is the request when it existed at the view's time.
func (v View) known(id string) (*request, bool) {
	r := v.src.byID[id]
	if r == nil || r.CreatedAt.After(v.t) {
		return nil, false
	}
	return r, true
}

// Request is a request that existed at the view's time.
func (v View) Request(id string) (Request, bool) {
	r, ok := v.known(id)
	if !ok {
		return Request{}, false
	}
	return r.Request, true
}

// Entries are the request's ledger entries written by the view's time, in time order, as they
// stood then. The slice and each entry's top-level data are copies.
func (v View) Entries(id string) []store.WorkEntry {
	r, ok := v.known(id)
	if !ok {
		return []store.WorkEntry{}
	}
	return r.entriesUntil(v.t)
}

// State is StateOpen, StateDelivered or StateCancelled at the view's time ("" for a request that
// did not exist yet).
func (v View) State(id string) string {
	if _, ok := v.known(id); !ok {
		return ""
	}
	state, _ := ending(v.Entries(id))
	return state
}

// Pieces are the request's pieces as the ledger knew them at the view's time.
func (v View) Pieces(id string) []Piece { return piecesOf(v.Entries(id)) }

// GuessedType is the request type guessed from the kinds of the pieces known at the view's time.
func (v View) GuessedType(id string) string { return guessType(v.Pieces(id)) }

func guessType(pieces []Piece) string {
	kinds := make([]string, 0, len(pieces))
	for _, p := range pieces {
		kinds = append(kinds, p.Kind)
	}
	return store.GuessWorkType(kinds)
}

// PlanGrade is the grade (1 to 5) of the latest plan graded by the view's time; 0 for none.
func (v View) PlanGrade(id string) int { return planGrade(v.Entries(id)) }

func planGrade(entries []store.WorkEntry) int {
	g := 0
	for _, e := range entries {
		if e.Kind == KindPlanGraded {
			g = dataInt(e, "plan_grade")
		}
	}
	return g
}

// Milestones is when the request reached each milestone, as far as the view's time.
func (v View) Milestones(id string) Milestones {
	r, ok := v.known(id)
	if !ok {
		return Milestones{}
	}
	return MilestoneTimes(r.CreatedAt, v.Entries(id))
}

// Delivered is a request delivered by the view's time.
type Delivered struct {
	ID          string
	CreatedAt   time.Time
	DeliveredAt time.Time
	// Milestones holds only the milestones reached by delivery.
	Milestones Milestones
}

// LeadTime is creation to delivery.
func (d Delivered) LeadTime() time.Duration { return d.DeliveredAt.Sub(d.CreatedAt) }

// History is every request delivered at or before the view's time, in delivery order (then id).
// Cancelled requests are never part of it.
func (v View) History() []Delivered {
	out := []Delivered{}
	for _, r := range v.src.requests {
		if r.CreatedAt.After(v.t) {
			continue
		}
		entries := r.entriesUntil(v.t)
		state, at := ending(entries)
		if state != StateDelivered {
			continue
		}
		ms := MilestoneTimes(r.CreatedAt, entries)
		for i := range ms {
			if ms[i].After(at) {
				ms[i] = time.Time{}
			}
		}
		out = append(out, Delivered{ID: r.ID, CreatedAt: r.CreatedAt, DeliveredAt: at, Milestones: ms})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].DeliveredAt.Equal(out[j].DeliveredAt) {
			return out[i].DeliveredAt.Before(out[j].DeliveredAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}
