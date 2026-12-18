package analytics

import (
	"sort"
	"time"

	"github.com/nickreck/aimessage/internal/store"
)

// Ledger entry kinds and phases the stage timeline reads. They are the work package's strings,
// repeated here because the work package is not a dependency of analytics.
const (
	kindOwnerQuestion   = "owner_question"
	kindApprovalRequest = "approval_request"
	kindApproval        = "approval"
	kindPhase           = "phase"
	kindReviewRequested = "review_requested"
	kindReview          = "review"
	kindPieceStarted    = "piece_started"
	kindPieceDone       = "piece_done"
	kindPieceMerged     = "piece_merged"
	kindPieceFailed     = "piece_failed"
	kindDeliverable     = "deliverable"

	phaseImplementing = "implementing"
	phaseVerifying    = "verifying"
	phaseDone         = "done"
	phaseCancelled    = "cancelled"
)

// Stages is where a request's wall-clock time went. Every moment between creation and the end is
// in exactly one stage, so the five parts add up to the whole.
type Stages struct {
	// WaitingOnYou is time an owner question was open.
	WaitingOnYou time.Duration
	// AwaitingApproval is time an approval request was open (and no question was).
	AwaitingApproval time.Duration
	// Checking is time a review was running, or the request was being verified.
	Checking time.Duration
	// Building is time spent implementing (or any piece being built).
	Building time.Duration
	// Planning is everything else: the planner working before and between the above.
	Planning time.Duration
}

// Total is the sum of all stages: the lead time (or the time so far).
func (s Stages) Total() time.Duration {
	return s.WaitingOnYou + s.AwaitingApproval + s.Checking + s.Building + s.Planning
}

// Add returns the stage-wise sum.
func (s Stages) Add(o Stages) Stages {
	return Stages{s.WaitingOnYou + o.WaitingOnYou, s.AwaitingApproval + o.AwaitingApproval, s.Checking + o.Checking, s.Building + o.Building, s.Planning + o.Planning}
}

type span struct{ from, to time.Time }

// StageTimeline splits [created, end] into stages from a request's ledger entries. At any moment
// the stage is, in priority order: waiting on you (an open owner question), awaiting approval (an
// approval request not yet answered), checking (a review running, or the verifying phase),
// building (the implementing phase, or a piece being built) and otherwise planning. The result
// always sums to end - created. An end before created gives the zero value.
func StageTimeline(entries []store.WorkEntry, created, end time.Time) Stages {
	if !end.After(created) {
		return Stages{}
	}
	es := append([]store.WorkEntry(nil), entries...)
	sort.SliceStable(es, func(i, j int) bool {
		if !es[i].At.Equal(es[j].At) {
			return es[i].At.Before(es[j].At)
		}
		return es[i].ID < es[j].ID
	})
	var questions, approvals, checking, building []span
	clip := func(from, to time.Time) span {
		if from.Before(created) {
			from = created
		}
		if to.After(end) {
			to = end
		}
		return span{from, to}
	}
	// Approvals are answered by an approval entry that replies to the request.
	approvedAt := map[int64]time.Time{}
	for _, e := range es {
		if e.Kind == kindApproval && e.ReplyTo != 0 {
			if _, ok := approvedAt[e.ReplyTo]; !ok {
				approvedAt[e.ReplyTo] = e.At
			}
		}
	}
	// Reviews: a request opens at review_requested and closes at the review of the same piece
	// (or of the whole change) and round.
	openReview := map[reviewID]time.Time{}
	// Pieces being built: from piece_started until the builder reports done (or the piece ends).
	openPiece := map[string]time.Time{}
	phase, phaseAt := "", created
	closePhase := func(to time.Time) {
		switch phase {
		case phaseImplementing:
			building = append(building, clip(phaseAt, to))
		case phaseVerifying:
			checking = append(checking, clip(phaseAt, to))
		}
	}
	for _, e := range es {
		switch e.Kind {
		case kindOwnerQuestion:
			to := end
			if e.ResolvedAt != nil {
				to = *e.ResolvedAt
			}
			questions = append(questions, clip(e.At, to))
		case kindApprovalRequest:
			to := end
			if at, ok := approvedAt[e.ID]; ok {
				to = at
			} else if e.ResolvedAt != nil {
				to = *e.ResolvedAt
			}
			approvals = append(approvals, clip(e.At, to))
		case kindReviewRequested:
			openReview[reviewKey(e)] = e.At
		case kindReview:
			k := reviewKey(e)
			if at, ok := openReview[k]; ok {
				checking = append(checking, clip(at, e.At))
				delete(openReview, k)
			}
		case kindPieceStarted:
			p, _ := e.Data["piece"].(string)
			if _, ok := openPiece[p]; !ok {
				openPiece[p] = e.At
			}
		case kindPieceDone, kindPieceMerged, kindPieceFailed:
			p, _ := e.Data["piece"].(string)
			if at, ok := openPiece[p]; ok {
				building = append(building, clip(at, e.At))
				delete(openPiece, p)
			}
		case kindPhase:
			if to, _ := e.Data["to"].(string); to != "" {
				closePhase(e.At)
				phase, phaseAt = to, e.At
			}
		}
	}
	closePhase(end)
	for _, at := range openReview {
		checking = append(checking, clip(at, end))
	}
	for _, at := range openPiece {
		building = append(building, clip(at, end))
	}

	// Sweep the boundaries; each segment is in one stage.
	cuts := []time.Time{created, end}
	for _, l := range [][]span{questions, approvals, checking, building} {
		for _, s := range l {
			cuts = append(cuts, s.from, s.to)
		}
	}
	sort.Slice(cuts, func(i, j int) bool { return cuts[i].Before(cuts[j]) })
	in := func(l []span, t time.Time) bool {
		for _, s := range l {
			if !t.Before(s.from) && t.Before(s.to) {
				return true
			}
		}
		return false
	}
	var out Stages
	for i := 0; i+1 < len(cuts); i++ {
		a, b := cuts[i], cuts[i+1]
		if !b.After(a) {
			continue
		}
		d := b.Sub(a)
		switch {
		case in(questions, a):
			out.WaitingOnYou += d
		case in(approvals, a):
			out.AwaitingApproval += d
		case in(checking, a):
			out.Checking += d
		case in(building, a):
			out.Building += d
		default:
			out.Planning += d
		}
	}
	return out
}

// reviewID identifies a review round: a piece (empty for the whole change) and the round.
type reviewID struct {
	piece string
	round int
}

func reviewKey(e store.WorkEntry) (k reviewID) {
	k.piece, _ = e.Data["piece"].(string)
	if integ, _ := e.Data["integration"].(bool); integ {
		k.piece = ""
	}
	switch n := e.Data["round"].(type) {
	case float64:
		k.round = int(n)
	case int:
		k.round = n
	}
	return k
}
