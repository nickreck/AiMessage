package asof

import "time"

// Outcome statuses.
const (
	// OutcomeFinal: the actual is known (Value).
	OutcomeFinal = "final"
	// OutcomePending: not known yet; the actual is at least LowerBound.
	OutcomePending = "pending"
	// OutcomeExcluded: never to be scored (Reason).
	OutcomeExcluded = "excluded"
)

// Reasons an outcome is excluded.
const (
	ReasonCancelled      = "cancelled"
	ReasonNoLedger       = "no_ledger"
	ReasonUnpriced       = "unpriced"
	ReasonPieceNotMerged = "piece_not_merged"
	// ReasonUnknown is a request that did not exist at the outcome's time.
	ReasonUnknown = "unknown_request"
)

// CostSplit is where a request's actual spend went, in US dollars, by the business report's
// stages. AfterDeliveryUSD was spent after delivery and is not part of the actual.
type CostSplit struct {
	PlanningUSD      float64
	BuildingUSD      float64
	ReworkUSD        float64
	CheckingUSD      float64
	AfterDeliveryUSD float64
}

// Outcome is what actually happened to a forecast's target, as known at the outcome's time.
type Outcome struct {
	Status     string
	Value      float64
	LowerBound float64
	Reason     string
	// Split is set on a final request cost.
	Split *CostSplit
}

// Outcomes settles forecasts with what was known at asOf: nothing written after it is read.
type Outcomes struct {
	src  *Source
	asOf time.Time
}

// Outcomes reads what actually happened, as known at asOf.
func (s *Source) Outcomes(asOf time.Time) Outcomes { return Outcomes{src: s, asOf: asOf} }

// AsOf is the moment the outcomes are known at.
func (o Outcomes) AsOf() time.Time { return o.asOf }

// View is the history at the outcomes' time.
func (o Outcomes) View() View { return o.src.At(o.asOf) }

// State is how the request stood at the outcomes' time and, when it ended, when: one of the
// view states, StateNoLedger for a request without a ledger entry yet, or "" for a request that
// did not exist.
func (o Outcomes) State(id string) (string, time.Time) {
	v := o.View()
	if _, ok := v.Request(id); !ok {
		return "", time.Time{}
	}
	entries := v.Entries(id)
	if len(entries) == 0 {
		return StateNoLedger, time.Time{}
	}
	return ending(entries)
}

// Type is the request's type at the outcomes' time: the planner's tag when the request was
// delivered by then (complete_work tags it as it delivers), else a guess from its pieces then. A tag
// written after the outcomes' time is never used.
func (o Outcomes) Type(id string) string {
	if r, ok := o.View().known(id); ok && r.finalType != "" {
		if state, _ := o.State(id); state == StateDelivered {
			return r.finalType
		}
	}
	return o.View().GuessedType(id)
}

// notEnded is the outcome of a request that did not end in delivery; ok is false for a
// delivered one.
func (o Outcomes) notEnded(state string) (Outcome, bool) {
	switch state {
	case StateDelivered, StateOpen:
		return Outcome{}, false
	case StateCancelled:
		return excluded(ReasonCancelled), true
	case StateNoLedger:
		return excluded(ReasonNoLedger), true
	}
	return excluded(ReasonUnknown), true
}

func excluded(reason string) Outcome { return Outcome{Status: OutcomeExcluded, Reason: reason} }

func pending(lower float64) Outcome { return Outcome{Status: OutcomePending, LowerBound: lower} }

// Remaining settles a remaining-time forecast made at madeAt: the seconds from then to delivery.
func (o Outcomes) Remaining(id string, madeAt time.Time) Outcome {
	state, at := o.State(id)
	if out, done := o.notEnded(state); done {
		return out
	}
	if state == StateOpen {
		return pending(o.asOf.Sub(madeAt).Seconds())
	}
	return Outcome{Status: OutcomeFinal, Value: at.Sub(madeAt).Seconds()}
}

// RequestCost settles a request cost forecast: the priced spend of the request's sessions up to
// delivery, split by stage. Any usage before delivery without a price excludes it.
func (o Outcomes) RequestCost(id string) Outcome {
	state, at := o.State(id)
	if out, done := o.notEnded(state); done {
		return out
	}
	sp := o.spend(id)
	if state == StateOpen {
		return pending(usd(sp.total(o.asOf, nil)))
	}
	if sp.unpricedBy(at, nil) {
		return excluded(ReasonUnpriced)
	}
	byStage := map[string]int64{}
	var after int64
	for _, e := range sp.events {
		if e.at.After(at) {
			after += e.micros
			continue
		}
		byStage[e.stage] += e.micros
	}
	split := CostSplit{PlanningUSD: usd(byStage[stagePlanning]), BuildingUSD: usd(byStage[stageBuilding]), ReworkUSD: usd(byStage[stageRework]),
		CheckingUSD: usd(byStage[stageChecking]), AfterDeliveryUSD: usd(after)}
	return Outcome{Status: OutcomeFinal, Value: usd(sp.total(at, nil)), Split: &split}
}

// PieceCost settles a piece cost forecast: the priced spend of the piece's builder sessions up to
// its merge. A piece of a request that ended without merging it is excluded.
func (o Outcomes) PieceCost(id, piece string) Outcome {
	state, _ := o.State(id)
	if out, done := o.notEnded(state); done {
		return out
	}
	sp := o.spend(id)
	builders := sp.buildersOf[piece]
	if builders == nil {
		builders = map[string]bool{} // no builder yet: nothing spent on it, not the whole request's spend
	}
	var merged time.Time
	for _, e := range o.View().Entries(id) {
		if e.Kind == KindPieceMerged && dataString(e, "piece") == piece {
			merged = e.At
			break
		}
	}
	switch {
	case merged.IsZero() && state == StateOpen:
		return pending(usd(sp.total(o.asOf, builders)))
	case merged.IsZero():
		return excluded(ReasonPieceNotMerged)
	case sp.unpricedBy(merged, builders):
		return excluded(ReasonUnpriced)
	}
	return Outcome{Status: OutcomeFinal, Value: usd(sp.total(merged, builders))}
}

func usd(micros int64) float64 { return float64(micros) / 1e6 }

// Spend stages, as the business report names them.
const (
	stagePlanning = "planning"
	stageBuilding = "building"
	stageRework   = "rework"
	stageChecking = "checking"
)

type spendEvent struct {
	at      time.Time
	micros  int64
	stage   string
	session string
}

// requestSpend is a request's usage up to the outcomes' time, placed in stages.
type requestSpend struct {
	events []spendEvent
	// unpriced are the times and sessions of usage rows with tokens but no price.
	unpriced []spendEvent
	// buildersOf maps a piece to its builder sessions.
	buildersOf map[string]map[string]bool
}

// total is the priced spend up to and including until, of the given sessions (nil: all).
func (s requestSpend) total(until time.Time, sessions map[string]bool) int64 {
	var t int64
	for _, e := range s.events {
		if !e.at.After(until) && (sessions == nil || sessions[e.session]) {
			t += e.micros
		}
	}
	return t
}

// unpricedBy reports whether any of the sessions (nil: all) used tokens without a price by until.
func (s requestSpend) unpricedBy(until time.Time, sessions map[string]bool) bool {
	for _, e := range s.unpriced {
		if !e.at.After(until) && (sessions == nil || sessions[e.session]) {
			return true
		}
	}
	return false
}

// spend places every usage row of the request's sessions, up to the outcomes' time, in a stage by
// the business report's rules (analytics' classifyAndPrice): the planner's session is planning,
// reviewers are checking, builders are building; rework is what builders and reviewers spent after
// a piece's first attempt (a later builder or reviewer) and on fix rounds after a review asked for
// changes.
func (o Outcomes) spend(id string) requestSpend {
	r := o.src.byID[id]
	entries := o.View().Entries(id)
	out := requestSpend{buildersOf: map[string]map[string]bool{}}
	pieceOf, firstBuilder := map[string]string{}, map[string]bool{}
	reviewerOf, firstReviewer, reviewed := map[string]string{}, map[string]bool{}, map[string]bool{}
	rejectedAt := map[string]time.Time{}
	for _, e := range entries {
		piece, session := dataString(e, "piece"), dataString(e, "session")
		switch e.Kind {
		case KindPieceStarted:
			if piece == "" || session == "" {
				continue
			}
			if out.buildersOf[piece] == nil {
				out.buildersOf[piece] = map[string]bool{}
				firstBuilder[session] = true
			}
			out.buildersOf[piece][session] = true
			pieceOf[session] = piece
		case KindReviewStarted:
			if session == "" {
				continue
			}
			if !reviewed[piece] {
				reviewed[piece], firstReviewer[session] = true, true
			}
			reviewerOf[session] = piece
		case KindReview:
			if dataString(e, "verdict") != "changes_requested" {
				continue
			}
			if integ, _ := e.Data["integration"].(bool); integ {
				piece = ""
			}
			if _, ok := rejectedAt[piece]; !ok {
				rejectedAt[piece] = e.At
			}
		}
	}
	for _, s := range r.sessions {
		stage := stageBuilding
		piece, isBuilder := pieceOf[s.ID]
		rpiece, isReviewer := reviewerOf[s.ID]
		first := firstBuilder[s.ID]
		switch {
		case s.ID == r.managerSession || s.Role == "manager":
			stage = stagePlanning
		case isReviewer || s.Role == "reviewer":
			stage, piece, first = stageChecking, rpiece, firstReviewer[s.ID]
		case isBuilder:
		default:
			first = true
		}
		for _, u := range r.usage {
			if u.SessionID != s.ID || u.At.After(o.asOf) {
				continue
			}
			if u.CostMicros == nil {
				if u.InputTokens != nil || u.OutputTokens != nil {
					out.unpriced = append(out.unpriced, spendEvent{at: u.At, session: s.ID})
				}
				continue
			}
			ev := spendEvent{at: u.At, micros: *u.CostMicros, stage: stage, session: s.ID}
			if stage != stagePlanning {
				if at, rejected := rejectedAt[piece]; !first || (rejected && !u.At.Before(at) && (isBuilder || stage == stageChecking)) {
					ev.stage = stageRework
				}
			}
			out.events = append(out.events, ev)
		}
	}
	return out
}
