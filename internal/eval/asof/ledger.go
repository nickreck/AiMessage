package asof

import (
	"time"

	"github.com/nickreck/guild/internal/store"
)

// Ledger entry kinds and phases the views read. They are the work package's strings, repeated
// here because the work package is not a dependency of evaluation.
const (
	KindRouting         = "routing"
	KindPlanGraded      = "plan_graded"
	KindPhase           = "phase"
	KindApprovalRequest = "approval_request"
	KindApproval        = "approval"
	KindOwnerQuestion   = "owner_question"
	KindOwnerAnswer     = "owner_answer"
	KindPieceStarted    = "piece_started"
	KindPieceMerged     = "piece_merged"
	KindPieceFailed     = "piece_failed"
	KindPieceEscalated  = "piece_escalated"
	KindReview          = "review"
	KindReviewStarted   = "review_started"
	KindReviewRequested = "review_requested"
	KindDeliverable     = "deliverable"

	phaseImplementing = "implementing"
	phaseVerifying    = "verifying"
	phaseDone         = "done"
	phaseCancelled    = "cancelled"

	// approvalHandoff is the data.kind of the approval request (and approval) that hands a plan
	// off to the builders.
	approvalHandoff = "handoff"
)

// lateKeys are the data keys the work package merges into an entry after it was written, by
// entry kind. A view leaves them out, because when they were merged is not recorded.
var lateKeys = map[string][]string{
	KindApprovalRequest: {"estimate_low_usd", "estimate_high_usd", "estimate_low_micros", "estimate_high_micros", "plan_grade", "pieces",
		"blocked_pieces", "skills"},
	KindReviewRequested: {"sha"},
}

// States of a request.
const (
	StateOpen      = "open"
	StateDelivered = "delivered"
	StateCancelled = "cancelled"
	// StateNoLedger is a request without a single ledger entry: nothing is known about it.
	StateNoLedger = "no_ledger"
)

// Piece is a piece of a request's plan as the ledger knew it.
type Piece struct {
	ID      string
	Kind    string
	Version int
	Grade   int
	Model   string
	Effort  string
	Started bool
	Merged  bool
	Failed  bool
}

// dataString and dataInt read a string and a whole number out of entry data.
func dataString(e store.WorkEntry, key string) string {
	s, _ := e.Data[key].(string)
	return s
}

func dataInt(e store.WorkEntry, key string) int {
	f, _ := e.Data[key].(float64)
	return int(f)
}

func phaseTo(e store.WorkEntry) string {
	if e.Kind != KindPhase {
		return ""
	}
	return dataString(e, "to")
}

// ending is how a request's ledger says it ended: cancelled (a phase to cancelled) wins over
// delivered (the first deliverable entry, else the first phase to done), as in the business report.
// state is StateOpen, with a zero time, when it has not ended.
func ending(entries []store.WorkEntry) (state string, at time.Time) {
	var deliverable, done, cancelled time.Time
	for _, e := range entries {
		switch {
		case e.Kind == KindDeliverable && deliverable.IsZero():
			deliverable = e.At
		case phaseTo(e) == phaseDone && done.IsZero():
			done = e.At
		case phaseTo(e) == phaseCancelled && cancelled.IsZero():
			cancelled = e.At
		}
	}
	switch {
	case !cancelled.IsZero():
		return StateCancelled, cancelled
	case !deliverable.IsZero():
		return StateDelivered, deliverable
	case !done.IsZero():
		return StateDelivered, done
	}
	return StateOpen, time.Time{}
}

// pieceTracker follows the plan's pieces through the ledger: the pieces of the highest plan
// version routed so far, and which were started, merged or failed.
type pieceTracker struct {
	version int
	order   []string
	pieces  map[string]*Piece
	started map[string]bool
	merged  map[string]bool
	failed  map[string]bool
}

func newPieceTracker() *pieceTracker {
	return &pieceTracker{pieces: map[string]*Piece{}, started: map[string]bool{}, merged: map[string]bool{}, failed: map[string]bool{}}
}

func (p *pieceTracker) add(e store.WorkEntry) {
	id := dataString(e, "piece")
	switch e.Kind {
	case KindRouting:
		v := dataInt(e, "version")
		if id == "" || v < p.version {
			return
		}
		if v > p.version {
			p.version, p.order, p.pieces = v, nil, map[string]*Piece{}
		}
		if _, seen := p.pieces[id]; !seen {
			p.order = append(p.order, id)
		}
		p.pieces[id] = &Piece{ID: id, Kind: dataString(e, "kind"), Version: v, Grade: dataInt(e, "grade"), Model: dataString(e, "model"),
			Effort: dataString(e, "effort")}
	case KindPieceStarted:
		p.started[id] = true
	case KindPieceMerged:
		p.merged[id] = true
	case KindPieceFailed:
		p.failed[id] = true
	}
}

// list is the known pieces in the order they were first routed.
func (p *pieceTracker) list() []Piece {
	out := make([]Piece, 0, len(p.order))
	for _, id := range p.order {
		pc := *p.pieces[id]
		pc.Started, pc.Merged, pc.Failed = p.started[id], p.merged[id], p.failed[id]
		out = append(out, pc)
	}
	return out
}

// mergedCount is how many known pieces are merged.
func (p *pieceTracker) mergedCount() int {
	n := 0
	for _, id := range p.order {
		if p.merged[id] {
			n++
		}
	}
	return n
}

func piecesOf(entries []store.WorkEntry) []Piece {
	p := newPieceTracker()
	for _, e := range entries {
		p.add(e)
	}
	return p.list()
}

func isHandoffRequest(e store.WorkEntry) bool {
	return e.Kind == KindApprovalRequest && dataString(e, "kind") == approvalHandoff
}

// isHandoffApproval reports whether e approves a plan's handoff: it replies to one of the handoff
// requests seen so far, or says it is one (the automatic approval replies to none).
func isHandoffApproval(e store.WorkEntry, handoffs map[int64]bool) bool {
	return e.Kind == KindApproval && (handoffs[e.ReplyTo] || dataString(e, "kind") == approvalHandoff)
}

// FirstHandoffApproval is when a plan was first approved for building, from ledger entries in
// time order; zero when it never was.
func FirstHandoffApproval(entries []store.WorkEntry) time.Time {
	handoffs := map[int64]bool{}
	for _, e := range entries {
		if isHandoffRequest(e) {
			handoffs[e.ID] = true
		}
		if isHandoffApproval(e, handoffs) {
			return e.At
		}
	}
	return time.Time{}
}

// Milestone is how far a request has come. Later milestones are larger.
type Milestone int

// The milestones, in order.
const (
	// Planning is from creation until the plan is put to the owner.
	Planning Milestone = iota
	// AwaitingApproval starts with the first handoff approval request.
	AwaitingApproval
	// Building starts with the first approval of a handoff, or the first phase to implementing.
	Building
	// BuildingLate starts when at least half of the pieces known then are merged.
	BuildingLate
	// Integrating starts when every known piece is merged, or with the first phase to verifying.
	Integrating
)

var milestoneNames = [...]string{"planning", "awaiting_approval", "building", "building_late", "integrating"}

func (m Milestone) String() string { return milestoneNames[m] }

// Milestones is when a request first reached each milestone; zero for one not reached. A
// milestone reached is never later than the next one reached: a request that skips one reaches it
// with the next.
type Milestones [len(milestoneNames)]time.Time

// Furthest is the furthest milestone reached and when it was reached.
func (m Milestones) Furthest() (Milestone, time.Time) {
	for i := len(m) - 1; i > 0; i-- {
		if !m[i].IsZero() {
			return Milestone(i), m[i]
		}
	}
	return Planning, m[Planning]
}

// MilestoneTimes reads when a request created at created reached each milestone from its ledger
// entries, in time order.
func MilestoneTimes(created time.Time, entries []store.WorkEntry) Milestones {
	var out Milestones
	out[Planning] = created
	reach := func(m Milestone, at time.Time) {
		if out[m].IsZero() {
			out[m] = at
		}
	}
	handoffs := map[int64]bool{}
	pieces := newPieceTracker()
	for _, e := range entries {
		pieces.add(e)
		switch {
		case isHandoffRequest(e):
			handoffs[e.ID] = true
			reach(AwaitingApproval, e.At)
		case isHandoffApproval(e, handoffs):
			reach(Building, e.At)
		case phaseTo(e) == phaseImplementing:
			reach(Building, e.At)
		case phaseTo(e) == phaseVerifying:
			reach(Integrating, e.At)
		}
		if known, merged := len(pieces.order), pieces.mergedCount(); known > 0 {
			if 2*merged >= known {
				reach(BuildingLate, e.At)
			}
			if merged == known {
				reach(Integrating, e.At)
			}
		}
	}
	for i := len(out) - 1; i > 0; i-- {
		if !out[i].IsZero() && (out[i-1].IsZero() || out[i-1].After(out[i])) {
			out[i-1] = out[i]
		}
	}
	return out
}
