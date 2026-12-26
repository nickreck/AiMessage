package analytics

import (
	"sort"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/store"
)

// Request states of the business report.
const (
	StateDelivered  = "delivered"
	StateCancelled  = "cancelled"
	StateInProgress = "in_progress"
)

// Spend stages.
const (
	stagePlanning = "planning"
	stageBuilding = "building"
	stageChecking = "checking"
	stageRework   = "rework"
)

// The pull request's end, as the work package writes it once the request's pull request was merged:
// the merged phase, the deliverable's final state (data.state) and the note to the master.
const (
	kindDeliverableState = "deliverable_state"
	kindPRMerged         = "pr_merged"
	phaseMerged          = "merged"
)

// spendEvent is one priced usage row of a request, already placed in a stage.
type spendEvent struct {
	at    time.Time
	usd   float64
	stage string
}

// minuteAct is the owner's and the agents' time in one minute of a request.
type minuteAct struct{ typed, viewed, agent int }

// reqFact is everything the business report knows about one request (work item).
type reqFact struct {
	w store.Work
	// project is the primary project's display title, which groups the request; projects names
	// every project it changes, primary first ("Guild + Mobile"), for the request's own rows.
	project, projects string
	// typ is the request type (a guess for ended, untagged work); typeSource is planner, guessed or "".
	typ, typeSource string
	state           string
	created         time.Time
	deliveredAt     time.Time
	cancelledAt     time.Time
	// end is when the request stopped (delivery or cancellation), or now while it is open.
	end     time.Time
	entries []store.WorkEntry
	// hasStageLog is whether the ledger recorded phases, so time by stage is meaningful.
	hasStageLog bool
	estLow      float64
	estHigh     float64
	hasEst      bool
	prURL       string
	prNumber    int
	prMerged    bool
	pieces      []store.WorkPiece
	// approvedPieces are the tasks of the plan version the owner first approved (nil when unknown).
	approvedPieces []store.WorkPiece
	events         []spendEvent
	unpriced       bool
	acts           map[int64]*minuteAct
}

// loadFacts reads every request with its spend, time and delivery. now bounds open requests.
func loadFacts(st store.API, cfg config.Config, now time.Time) ([]*reqFact, error) {
	works, err := st.ListWork(true)
	if err != nil {
		return nil, err
	}
	sessions, err := st.AllSessions()
	if err != nil {
		return nil, err
	}
	byWork := map[string][]store.Session{}
	for _, s := range sessions {
		if s.WorkID != "" {
			byWork[s.WorkID] = append(byWork[s.WorkID], s)
		}
	}
	usageRows, err := st.ListUsage("", time.Unix(0, 0))
	if err != nil {
		return nil, err
	}
	usageBy := map[string][]store.Usage{}
	for _, u := range usageRows {
		usageBy[u.SessionID] = append(usageBy[u.SessionID], u)
	}
	acts, err := st.ListActivity(time.Unix(0, 0), now.Add(72*time.Hour))
	if err != nil {
		return nil, err
	}
	actBy := map[string][]store.Activity{}
	for _, a := range acts {
		actBy[a.SessionID] = append(actBy[a.SessionID], a)
	}
	titles := map[string]string{}
	for _, r := range cfg.Repos {
		if r.Title != "" {
			titles[r.Name] = r.Title
		}
	}
	out := make([]*reqFact, 0, len(works))
	for _, w := range works {
		entries, err := st.ListEntries(w.ID, 0, 0)
		if err != nil {
			return nil, err
		}
		var sess []store.Session
		sess = append(sess, byWork[w.ID]...)
		f, err := newReqFact(st, w, entries, sess, usageBy, now, storedCost)
		if err != nil {
			return nil, err
		}
		f.nameProjects(titles)
		// Activity of the request's sessions, plus time its request page was on screen.
		ids := []string{"work:" + w.ID}
		for _, s := range sess {
			ids = append(ids, s.ID)
		}
		for _, id := range ids {
			for _, a := range actBy[id] {
				m := f.acts[a.Bucket]
				if m == nil {
					m = &minuteAct{}
					f.acts[a.Bucket] = m
				}
				m.typed += a.TypedSec
				m.viewed += a.ViewedSec
				m.agent += a.AgentSec
			}
		}
		out = append(out, f)
	}
	return out, nil
}

// storedCost is a usage row's cost as the store recorded it; rows without one are not spend.
func storedCost(u store.Usage) (int64, bool) {
	if u.CostMicros == nil {
		return 0, false
	}
	return *u.CostMicros, true
}

// newReqFact reads what the business report and the job summaries know about one request from its
// ledger, its pieces and its sessions' usage. sess are the request's sessions and usageBy their usage
// rows by session id; price says what a usage row cost (false when it is not known). The projects go
// by their names until the caller names them by title (nameProjects); the activity is the caller's
// to fill in.
func newReqFact(st store.API, w store.Work, entries []store.WorkEntry, sess []store.Session, usageBy map[string][]store.Usage, now time.Time, price func(store.Usage) (int64, bool)) (*reqFact, error) {
	f := &reqFact{w: w, created: w.CreatedAt, acts: map[int64]*minuteAct{}, entries: entries}
	f.nameProjects(nil)
	if g, ok, err := st.LatestGraph(w.ID, 0); err == nil && ok {
		f.pieces, _ = st.Pieces(w.ID, g.Version)
	}
	f.readLedger(now)
	if v := f.firstApprovedVersion(); v > 0 {
		if g, ok, err := st.LatestGraph(w.ID, v); err == nil && ok {
			f.approvedPieces, _ = st.Pieces(w.ID, g.Version)
		}
	}
	f.readEstimate()
	f.classifyAndPrice(st, sess, usageBy, price)
	f.readPR(st, sess)
	f.resolveType()
	return f, nil
}

// nameProjects labels the request with the display titles of its projects; a project without a
// title goes by its name.
func (f *reqFact) nameProjects(titles map[string]string) {
	names := f.w.RepoNames()
	for i, n := range names {
		if t, ok := titles[n]; ok {
			names[i] = t
		}
	}
	f.project, f.projects = names[0], store.JoinProjects(names)
}

// readLedger finds when the request was delivered or cancelled, whether phases were logged and whether
// its pull request was merged.
func (f *reqFact) readLedger(now time.Time) {
	var doneAt, cancelAt, deliverable time.Time
	for _, e := range f.entries {
		switch e.Kind {
		case kindPhase:
			to, _ := e.Data["to"].(string)
			if to != "" {
				f.hasStageLog = true
			}
			switch to {
			case phaseMerged:
				f.prMerged = true
			case phaseDone:
				if doneAt.IsZero() {
					doneAt = e.At
				}
			case phaseCancelled:
				if cancelAt.IsZero() {
					cancelAt = e.At
				}
			}
		case kindDeliverable:
			if deliverable.IsZero() {
				deliverable = e.At
			}
			if f.prURL == "" {
				f.prURL, _ = e.Data["url"].(string)
				if n, ok := e.Data["number"].(float64); ok {
					f.prNumber = int(n)
				}
				if s, _ := e.Data["state"].(string); strings.EqualFold(s, "merged") {
					f.prMerged = true
				}
			}
		case kindDeliverableState, kindPRMerged:
			state, _ := e.Data["state"].(string)
			if f.isOwnPR(e) && (e.Kind == kindPRMerged || strings.EqualFold(state, "merged")) {
				f.prMerged = true
			}
		}
	}
	switch {
	case f.w.Phase == phaseCancelled:
		f.state = StateCancelled
		f.cancelledAt = firstNonZero(cancelAt, f.w.UpdatedAt)
		f.end = f.cancelledAt
	case !deliverable.IsZero() || f.w.Phase == phaseDone:
		f.state = StateDelivered
		f.deliveredAt = firstNonZero(deliverable, doneAt, f.w.UpdatedAt)
		f.end = f.deliveredAt
	default:
		f.state = StateInProgress
		f.end = now
	}
	if f.end.Before(f.created) {
		f.end = f.created
	}
}

// isOwnPR reports whether a pull request entry is about the request's pull request: it names the
// recorded number, or there is no number to compare.
func (f *reqFact) isOwnPR(e store.WorkEntry) bool {
	n, ok := e.Data["number"].(float64)
	return !ok || f.prNumber == 0 || int(n) == f.prNumber
}

func firstNonZero(ts ...time.Time) time.Time {
	for _, t := range ts {
		if !t.IsZero() {
			return t
		}
	}
	return time.Time{}
}

// readEstimate sums the estimate of the latest plan's pieces that were not skipped.
func (f *reqFact) readEstimate() {
	var low, high int64
	for _, p := range f.pieces {
		if p.Status == "skipped" {
			continue
		}
		low += p.EstLowMicros
		high += p.EstHighMicros
	}
	if high > 0 {
		f.hasEst = true
		f.estLow, f.estHigh = float64(low)/1e6, float64(high)/1e6
	}
}

// readPR notes whether the request's pull request was merged, from the pull requests tracked
// against its sessions.
func (f *reqFact) readPR(st store.API, sess []store.Session) {
	for _, s := range sess {
		prs, err := st.ListPRs(s.ID)
		if err != nil {
			continue
		}
		for _, p := range prs {
			if f.prURL == "" && s.Role != "manager" && p.URL != "" {
				f.prURL, f.prNumber = p.URL, p.Number
			}
			same := (f.prNumber != 0 && p.Number == f.prNumber) || (f.prURL != "" && p.URL == f.prURL)
			if same && strings.EqualFold(p.State, "merged") {
				f.prMerged = true
			}
		}
	}
}

// resolveType settles the request's type: the planner's tag, else (for work that ended) a guess
// from its piece kinds. Open untagged work stays untagged.
func (f *reqFact) resolveType() {
	if f.w.Type != "" {
		f.typ, f.typeSource = f.w.Type, f.w.TypeSource
		if f.typeSource == "" {
			f.typeSource = store.TypeSourcePlanner
		}
		return
	}
	if f.state == StateInProgress {
		return
	}
	kinds := make([]string, 0, len(f.pieces))
	for _, p := range f.pieces {
		kinds = append(kinds, p.Kind)
	}
	f.typ, f.typeSource = store.GuessWorkType(kinds), store.TypeSourceGuessed
}

// classifyAndPrice places every usage row of the request's sessions in a stage. The planner's
// own session is planning, builders are building, reviewers are checking. Rework is what the
// builders and reviewers spent after a piece's first attempt (a retry or an escalation) and what
// they spent on fix rounds after a review asked for changes.
func (f *reqFact) classifyAndPrice(st store.API, sess []store.Session, usageBy map[string][]store.Usage, price func(store.Usage) (int64, bool)) {
	pieceOf := map[string]string{} // builder session -> piece
	firstBuilder := map[string]bool{}
	if m, err := st.PieceSessionMap(f.w.ID); err == nil {
		for piece, list := range m {
			for i, s := range list {
				pieceOf[s] = piece
				if i == 0 {
					firstBuilder[s] = true
				}
			}
		}
	}
	reviewerOf := map[string]string{} // reviewer session -> piece ("" for the whole change)
	firstReviewer := map[string]bool{}
	if m, err := st.ReviewSessionMap(f.w.ID); err == nil {
		for piece, list := range m {
			for i, s := range list {
				reviewerOf[s] = piece
				if i == 0 {
					firstReviewer[s] = true
				}
			}
		}
	}
	// The first review of a piece that asked for changes: from then on, the piece is in a fix round.
	rejectedAt := map[string]time.Time{}
	for _, e := range f.entries {
		if e.Kind != kindReview {
			continue
		}
		if v, _ := e.Data["verdict"].(string); v != "changes_requested" {
			continue
		}
		p, _ := e.Data["piece"].(string)
		if integ, _ := e.Data["integration"].(bool); integ {
			p = ""
		}
		if _, ok := rejectedAt[p]; !ok {
			rejectedAt[p] = e.At
		}
	}
	for _, s := range sess {
		stage := stageBuilding
		piece, isBuilder := pieceOf[s.ID]
		rpiece, isReviewer := reviewerOf[s.ID]
		first := firstBuilder[s.ID]
		switch {
		case s.ID == f.w.ManagerSession || s.Role == "manager":
			stage = stagePlanning
		case isReviewer || s.Role == "reviewer":
			stage, piece, first = stageChecking, rpiece, firstReviewer[s.ID]
		case isBuilder:
		default:
			first = true
		}
		for _, u := range usageBy[s.ID] {
			micros, ok := price(u)
			if !ok {
				if u.InputTokens != nil || u.OutputTokens != nil {
					f.unpriced = true
				}
				continue
			}
			ev := spendEvent{at: u.At, usd: float64(micros) / 1e6, stage: stage}
			if stage != stagePlanning {
				if !first {
					ev.stage = stageRework
				} else if at, ok := rejectedAt[piece]; ok && !u.At.Before(at) && (isBuilder || stage == stageChecking) {
					ev.stage = stageRework
				}
			}
			f.events = append(f.events, ev)
		}
	}
	sort.Slice(f.events, func(i, j int) bool { return f.events[i].at.Before(f.events[j].at) })
}

// inWindow reports whether the request was created, delivered or cancelled in the window, or was
// in progress during it.
func (f *reqFact) inWindow(from, to time.Time) bool {
	return f.created.Before(to) && !f.end.Before(from) && (f.end.After(from) || f.created.After(from) || f.created.Equal(from) || f.end.Equal(from))
}

// spend totals the request's spend by stage inside [from, to).
func (f *reqFact) spend(from, to time.Time) map[string]float64 {
	m := map[string]float64{}
	for _, e := range f.events {
		if !e.at.Before(from) && e.at.Before(to) {
			m[e.stage] += e.usd
		}
	}
	return m
}

func sumStages(m map[string]float64) float64 {
	var t float64
	for _, v := range m {
		t += v
	}
	return t
}

// owner returns the owner's seconds on the request and the agents' seconds inside [from, to).
// The owner's time in a minute is the larger of what they typed and what they viewed across the
// request's sessions and request page, never more than the minute.
func (f *reqFact) owner(from, to time.Time) (ownerSec, agentSec int) {
	lo, hi := from.Unix()/60, (to.Unix()+59)/60
	for b, m := range f.acts {
		if b < lo || b >= hi {
			continue
		}
		ownerSec += min(60, max(m.typed, m.viewed))
		agentSec += m.agent
	}
	return ownerSec, agentSec
}

// stages is the stage timeline of the request clipped to [from, to) and to its own life.
func (f *reqFact) stages(from, to time.Time) Stages {
	a, b := f.created, f.end
	if from.After(a) {
		a = from
	}
	if to.Before(b) {
		b = to
	}
	return StageTimeline(f.entries, a, b)
}

// leadTime is created to delivered; zero for a request that was not delivered.
func (f *reqFact) leadTime() time.Duration {
	if f.state != StateDelivered {
		return 0
	}
	return f.deliveredAt.Sub(f.created)
}
