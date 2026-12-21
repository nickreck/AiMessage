package work

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// Ledger entry kinds of the piece lifecycle. Every one carries data.piece.
const (
	KindPieceStarted   = "piece_started"
	KindPieceDone      = "piece_done"
	KindPieceAccepted  = "piece_accepted"
	KindPieceMerged    = "piece_merged"
	KindPieceFailed    = "piece_failed"
	KindPieceEscalated = "piece_escalated"
	KindMergeConflict  = "merge_conflict"
	// KindDeliverable is what the work delivered: data.kind "pr", url, number, title, state.
	KindDeliverable = "deliverable"
	// KindDeliverableState is a later state of a deliverable (data.number and data.state: MERGED or
	// CLOSED). The deliverable entry itself is never rewritten.
	KindDeliverableState = "deliverable_state"
)

// pieceArg is the hidden argument the daemon sets on a builder's tool calls: the piece its session
// serves. It is removed from whatever the caller sent, so a builder cannot name another piece.
const pieceArg = "__piece"

// maxMergeAttempts is how many conflicting merges of one piece the builder is asked to resolve
// before the owner is asked.
const maxMergeAttempts = 2

// ExecGraph is the graph a work item executes: the one for its approved plan version, with the
// lifecycle rows of its pieces.
type ExecGraph struct {
	Version int
	Graph   factory.Graph
	Rows    []store.WorkPiece
}

// Row is the lifecycle row of a piece.
func (g *ExecGraph) Row(id string) (store.WorkPiece, bool) {
	for _, r := range g.Rows {
		if r.ID == id {
			return r, true
		}
	}
	return store.WorkPiece{}, false
}

// States is the scheduler's view of the pieces.
func (g *ExecGraph) States() []factory.PieceState {
	out := make([]factory.PieceState, len(g.Rows))
	for i, r := range g.Rows {
		out[i] = factory.PieceState{ID: r.ID, Status: r.Status, Grade: r.Grade, EstLowMicros: r.EstLowMicros}
	}
	return out
}

// AllDone reports whether every piece is merged or skipped and at least one is merged.
func (g *ExecGraph) AllDone() bool {
	merged := 0
	for _, r := range g.Rows {
		switch r.Status {
		case store.PieceStatusMerged:
			merged++
		case store.PieceStatusSkipped:
		default:
			return false
		}
	}
	return merged > 0
}

// ExecGraph loads the graph the work item executes, or nil when it has none (or already runs the
// single worker of V1a, which finishes the way it started).
func (s *Service) ExecGraph(w store.Work) (*ExecGraph, error) {
	if w.ApprovedVersion == 0 || w.WorkerSession != "" {
		return nil, nil
	}
	g, ok, err := s.Store.LatestGraph(w.ID, w.ApprovedVersion)
	if err != nil || !ok {
		return nil, err
	}
	var graph factory.Graph
	if err := json.Unmarshal([]byte(g.GraphJSON), &graph); err != nil {
		return nil, fmt.Errorf("stored graph of %s is damaged: %w", w.ID, err)
	}
	rows, err := s.Store.Pieces(w.ID, g.Version)
	if err != nil {
		return nil, err
	}
	return &ExecGraph{Version: g.Version, Graph: graph, Rows: rows}, nil
}

// PieceCounts is how many pieces are in each status.
type PieceCounts struct {
	Planned   int `json:"planned"`
	Ready     int `json:"ready"`
	Building  int `json:"building"`
	Reviewing int `json:"reviewing"`
	Verifying int `json:"verifying"`
	Merged    int `json:"merged"`
	Blocked   int `json:"blocked"`
	Failed    int `json:"failed"`
	Skipped   int `json:"skipped"`
}

// CountPieces tallies pieces by status.
func CountPieces(rows []store.WorkPiece) PieceCounts {
	var c PieceCounts
	for _, r := range rows {
		switch r.Status {
		case store.PieceStatusPlanned:
			c.Planned++
		case store.PieceStatusReady:
			c.Ready++
		case store.PieceStatusBuilding:
			c.Building++
		case store.PieceStatusReviewing:
			c.Reviewing++
		case store.PieceStatusVerifying:
			c.Verifying++
		case store.PieceStatusMerged:
			c.Merged++
		case store.PieceStatusBlocked:
			c.Blocked++
		case store.PieceStatusFailed:
			c.Failed++
		case store.PieceStatusSkipped:
			c.Skipped++
		}
	}
	return c
}

// Integration is where a work item's merged pieces accumulate.
type Integration struct {
	Branch   string `json:"branch"`
	Tip      string `json:"tip,omitempty"`
	Worktree string `json:"worktree,omitempty"`
}

func (s *Service) pieceOf(w store.Work, id string) (*ExecGraph, store.WorkPiece, error) {
	gx, err := s.ExecGraph(w)
	if err != nil {
		return nil, store.WorkPiece{}, err
	}
	if gx == nil {
		return nil, store.WorkPiece{}, errors.New("this work item has no plan graph to run")
	}
	row, ok := gx.Row(id)
	if !ok {
		var ids []string
		for _, r := range gx.Rows {
			ids = append(ids, r.ID)
		}
		return nil, store.WorkPiece{}, fmt.Errorf("no piece %q; the pieces are %s", id, strings.Join(ids, ", "))
	}
	return gx, row, nil
}

func (s *Service) changePiece(w store.Work, gx *ExecGraph, id string, from []string, fn func(*store.WorkPiece) bool) (store.WorkPiece, bool, error) {
	return s.Store.ChangePiece(w.ID, gx.Version, id, from, fn)
}

// BeginBuilding moves a ready work item to implementing, once: it reports whether this call did it.
func (s *Service) BeginBuilding(workID string) (store.Work, bool, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil || w.Phase != PhaseReady {
		return w, false, err
	}
	if err := s.setPhase(&w, PhaseImplementing, "the builders are being started on the approved plan"); err != nil {
		return w, false, err
	}
	s.changed(workID)
	return w, true, nil
}

// PromoteReady makes every planned piece whose dependencies are all merged (or skipped) ready. It
// returns how many it promoted.
func (s *Service) PromoteReady(workID string) (int, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return 0, err
	}
	gx, err := s.ExecGraph(w)
	if err != nil || gx == nil {
		return 0, err
	}
	done := map[string]bool{}
	for _, r := range gx.Rows {
		done[r.ID] = factory.Done(r.Status)
	}
	n := 0
	for _, r := range gx.Rows {
		if r.Status != store.PieceStatusPlanned {
			continue
		}
		p, _ := gx.Graph.Piece(r.ID)
		ok := true
		for _, d := range p.DependsOn {
			ok = ok && done[d]
		}
		if !ok {
			continue
		}
		if _, changed, err := s.changePiece(w, gx, r.ID, []string{store.PieceStatusPlanned}, func(p *store.WorkPiece) bool { p.Status = store.PieceStatusReady; return true }); err != nil {
			return n, err
		} else if changed {
			n++
		}
	}
	if n > 0 {
		s.changed(workID)
	}
	return n, nil
}

// runningReserve is the low estimates of the pieces that hold a builder, other than skip.
func runningReserve(rows []store.WorkPiece, skip string) int64 {
	var sum int64
	for _, r := range rows {
		if r.ID != skip && factory.Running(r.Status) {
			sum += r.EstLowMicros
		}
	}
	return sum
}

// RouteForStart is the assignment a piece starts with. It is evaluated now, with the live budget:
// what the cost cap leaves, less what the running pieces are expected to cost at least. A piece
// that was escalated keeps the route the escalation chose; one the owner routed by hand keeps the
// owner's choice.
func (s *Service) RouteForStart(w store.Work, gx *ExecGraph, row store.WorkPiece) (factory.Assignment, error) {
	piece, ok := gx.Graph.Piece(row.ID)
	if !ok {
		return factory.Assignment{}, fmt.Errorf("piece %q is not in the graph", row.ID)
	}
	if row.Escalations > 0 && row.Model != "" && row.AssignmentJSON != "" {
		var a factory.Assignment
		if json.Unmarshal([]byte(row.AssignmentJSON), &a) == nil && a.Model != "" {
			return a, nil
		}
	}
	env, err := s.routingEnv(w)
	if err != nil {
		return factory.Assignment{}, err
	}
	b := env.Budget
	if b.Limited {
		b.RemainingMicros = max(b.RemainingMicros-runningReserve(gx.Rows, row.ID), 0)
	}
	req := factory.RequestOf(piece, row.Grade)
	if row.Overridden && row.Model != "" {
		return factory.Override(req, row.Model, row.Effort, env.Config, env.Avail, env.Prices), nil
	}
	return factory.RoutePreferred(req, piece.Model, env.Config, env.Avail, env.Prices, b), nil
}

// ClaimPiece is the one place a builder is decided on: under the work item's lock the piece goes
// from ready to building with its live route, the new session and a new attempt. Of any number of
// callers exactly one gets claimed true, so a piece never starts twice.
func (s *Service) ClaimPiece(workID, pieceID string, a factory.Assignment, sessionID string) (store.WorkPiece, bool, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return store.WorkPiece{}, false, err
	}
	gx, row, err := s.pieceOf(w, pieceID)
	if err != nil {
		return row, false, err
	}
	aj, _ := json.Marshal(a)
	now := s.now()
	got, claimed, err := s.changePiece(w, gx, pieceID, []string{store.PieceStatusReady}, func(p *store.WorkPiece) bool {
		p.Status, p.SessionID, p.Attempts = store.PieceStatusBuilding, sessionID, p.Attempts+1
		p.Tier, p.Model, p.Effort, p.EstLowMicros, p.EstHighMicros, p.AssignmentJSON = a.Tier, a.Model, a.Effort, a.EstLowMicros, a.EstHighMicros, string(aj)
		p.Rejections, p.FinishedAt, p.FailReason, p.BlockedReason = 0, nil, "", ""
		p.StartedAt = &now
		return true
	})
	if err != nil || !claimed {
		return got, false, err
	}
	piece, _ := gx.Graph.Piece(pieceID)
	var gr factory.Grade
	_ = json.Unmarshal([]byte(row.GradeJSON), &gr)
	data := routingEntryData(gx.Version, piece, gr, a)
	// The caller routed a before the claim and its Config is not passed in, so this is the table in
	// force when the entry is written.
	s.addWriteTimeEstimatesHash(w, data)
	data["live"], data["attempt"] = true, got.Attempts
	s.note(w, store.WorkEntry{Kind: KindRouting, FromRole: RoleSystem, ToRole: RoleOwner, Title: routingTitle(piece, a), Body: a.Reason, Data: data,
		IdemKey: fmt.Sprintf("route:%s:%s:%d", workID, pieceID, got.Attempts)})
	s.changed(workID)
	return got, true, nil
}

// ReleasePiece puts a piece whose builder could not be created back to ready (only when it still
// holds that session).
func (s *Service) ReleasePiece(workID, pieceID, sessionID string) error {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return err
	}
	gx, _, err := s.pieceOf(w, pieceID)
	if err != nil {
		return err
	}
	_, _, err = s.changePiece(w, gx, pieceID, []string{store.PieceStatusBuilding}, func(p *store.WorkPiece) bool {
		if p.SessionID != sessionID {
			return false
		}
		p.Status, p.SessionID = store.PieceStatusReady, ""
		return true
	})
	return err
}

// pieceDecision raises an open question for the owner about one piece.
func (s *Service) pieceDecision(w store.Work, kind, piece, title, body string, options []any, idem string) error {
	q := map[string]any{"question": title, "header": "Decision"}
	if len(options) > 0 {
		q["options"] = options
	}
	_, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindOwnerQuestion, FromRole: RoleSystem, ToRole: RoleOwner, Title: store.Excerpt(title, 140), Body: body,
		Data: map[string]any{"kind": kind, "piece": piece, "context": body, "questions": []any{q}}, IdemKey: idem})
	return err
}

// resolvePieceDecisions withdraws the open decisions about a piece.
func (s *Service) resolvePieceDecisions(w store.Work, piece string) {
	items, _ := s.Store.OwnerItems(w.ID)
	for _, it := range items {
		if it.Kind != KindOwnerQuestion || it.Data["piece"] != piece {
			continue
		}
		switch it.Data["kind"] {
		case "piece_blocked", "piece_failed", "merge_conflict":
			_, _ = s.Store.ResolveEntry(it.ID, s.now())
		}
	}
}

var retryOptions = []any{
	map[string]any{"label": "Retry the piece", "description": "Run it again (POST /v1/work/{id}/pieces/{piece}/retry)."},
	map[string]any{"label": "Skip the piece", "description": "Drop it; the pieces that depend on it go ahead without it."},
}

// BlockPiece marks a ready piece blocked because routing found no builder for it now, and asks
// the owner. Nothing is skipped silently.
func (s *Service) BlockPiece(workID, pieceID string, a factory.Assignment) error {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return err
	}
	gx, row, err := s.pieceOf(w, pieceID)
	if err != nil {
		return err
	}
	aj, _ := json.Marshal(a)
	_, changed, err := s.changePiece(w, gx, pieceID, []string{store.PieceStatusReady}, func(p *store.WorkPiece) bool {
		p.Status, p.BlockedReason, p.AssignmentJSON, p.Tier = store.PieceStatusBlocked, a.Reason, string(aj), a.Tier
		return true
	})
	if err != nil || !changed {
		return err
	}
	piece, _ := gx.Graph.Piece(pieceID)
	q := fmt.Sprintf("Piece %q (%s) cannot be given a builder right now: %s", pieceID, piece.Title, a.Reason)
	s.pieceDecision(w, "piece_blocked", pieceID, q, q+"\nRaise the budget or pick a model for it, then retry the piece.", retryOptions,
		fmt.Sprintf("blocked:start:%s:%s:%d:%s", w.ID, pieceID, row.Attempts, shortHash([]byte(a.Reason))))
	s.changed(workID)
	return nil
}

// PieceStarted records that a builder session exists for the piece: its worktree and branch, the
// ledger entry the piece's cost is attributed through, and a note to the manager.
func (s *Service) PieceStarted(workID, pieceID, sessionID, worktree, branch string) error {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return err
	}
	gx, _, err := s.pieceOf(w, pieceID)
	if err != nil {
		return err
	}
	row, _, err := s.changePiece(w, gx, pieceID, nil, func(p *store.WorkPiece) bool {
		if p.SessionID != sessionID {
			return false
		}
		p.Worktree, p.Branch = worktree, branch
		return true
	})
	if err != nil {
		return err
	}
	piece, _ := gx.Graph.Piece(pieceID)
	data := map[string]any{"piece": pieceID, "session": sessionID, "worktree": worktree, "branch": branch, "model": row.Model, "effort": row.Effort,
		"tier": row.Tier, "attempt": row.Attempts, "plan_version": w.ApprovedVersion}
	var claimed factory.Assignment
	if err := json.Unmarshal([]byte(row.AssignmentJSON), &claimed); err != nil {
		slog.Warn("work: the claimed assignment of a piece could not be read, so its estimate has no base", "work", w.ID, "piece", pieceID, "err", err)
		claimed = factory.Assignment{EstLowMicros: row.EstLowMicros, EstHighMicros: row.EstHighMicros}
	}
	addEstimate(data, claimed.EstLowMicros, claimed.EstHighMicros, claimed.EstBaseMicros)
	// The assignment was made at the claim, whose Config is not kept: this is the table in force
	// when the entry is written, which is the one the claim used unless it was saved in between.
	s.addWriteTimeEstimatesHash(w, data)
	// The ledger entries are what the piece's cost is attributed through; a failure is returned so the
	// next reconcile (which repairs a builder with no piece_started entry) writes them again.
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindPieceStarted, FromRole: RoleSystem, ToRole: RoleOwner, Title: fmt.Sprintf("Builder started: %s", piece.Title),
		Body: fmt.Sprintf("A builder (%s) started on piece %s on branch %s.", row.Model, pieceID, branch), Data: data, IdemKey: "piecestarted:" + sessionID}); err != nil {
		return err
	}
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindDirective, FromRole: RoleSystem, ToRole: RoleManager, Title: "Builder started: " + pieceID,
		Body: BuilderStartedText(pieceID, piece.Title, worktree, branch, row.Model), Data: map[string]any{"piece": pieceID, "session": sessionID, "worktree": worktree, "branch": branch},
		IdemKey: "builderstarted:" + sessionID}); err != nil {
		return err
	}
	s.changed(workID)
	return nil
}

// addEstimate puts a piece's cost estimate, in micro-dollars, into a ledger entry's data so the
// ledger holds every estimate the system made, with the point the range is built around. A base of
// zero means it is not known (the assignment predates it or could not be read), so the key is left
// out rather than written as a point estimate of nothing.
func addEstimate(data map[string]any, low, high, base int64) {
	data["est_low_micros"], data["est_high_micros"] = low, high
	if base > 0 {
		data["est_base_micros"] = base
	}
}

// addEstimatesHash puts the hash of the token table an estimate was made with into a ledger entry's
// data, so a forecast read back from the ledger names the table that produced it. When the table
// cannot be hashed the key is left out (the table is unknown) and the reason is logged, as for a
// missing base estimate in addEstimate.
func addEstimatesHash(data map[string]any, e factory.Estimates) {
	h, err := e.Hash()
	if err != nil {
		slog.Warn("work: a ledger entry's token estimates could not be hashed, so it names no table", "err", err)
		return
	}
	data["estimates_hash"] = h
}

// addWriteTimeEstimatesHash is addEstimatesHash for the table routing holds for the work now. Without
// routing the key is left out.
func (s *Service) addWriteTimeEstimatesHash(w store.Work, data map[string]any) {
	if env, err := s.routingEnv(w); err == nil {
		addEstimatesHash(data, env.Config.Estimates)
	}
}

// DependencySummaries are what a piece's dependencies' builders reported.
func (s *Service) DependencySummaries(w store.Work, gx *ExecGraph, pieceID string) []DepSummary {
	p, ok := gx.Graph.Piece(pieceID)
	if !ok || len(p.DependsOn) == 0 {
		return nil
	}
	done, _ := s.Store.EntriesOfKind(w.ID, KindPieceDone)
	last := map[string]string{}
	for _, e := range done {
		if id, _ := e.Data["piece"].(string); id != "" {
			if sum, _ := e.Data["summary"].(string); sum != "" {
				last[id] = sum
			}
		}
	}
	var out []DepSummary
	for _, d := range p.DependsOn {
		dp, _ := gx.Graph.Piece(d)
		out = append(out, DepSummary{ID: d, Title: dp.Title, Summary: store.Excerpt(last[d], 1200)})
	}
	return out
}

// BuilderPieceFor is the prompt view of a piece of a work item.
func (s *Service) BuilderPieceFor(w store.Work, gx *ExecGraph, row store.WorkPiece) BuilderPiece {
	p, _ := gx.Graph.Piece(row.ID)
	bp := BuilderPieceOf(p, s.DependencySummaries(w, gx, row.ID), row.Branch, w.IntegrationBranch)
	bp.Skills = s.builderSkillLines(w, s.BuilderSkills(w, gx, row.ID))
	return bp
}

// PieceNotes is what the planner said to a piece's builders and what they consulted about, oldest
// first: the manager notes of a bootstrap.
func (s *Service) PieceNotes(workID, pieceID string) string {
	var es []store.WorkEntry
	for _, kind := range []string{KindDirective, KindConsult, KindMergeConflict} {
		list, _ := s.Store.EntriesOfKind(workID, kind)
		es = append(es, list...)
	}
	sort.Slice(es, func(i, j int) bool { return es[i].ID < es[j].ID })
	var lines []string
	for _, e := range es {
		if p, _ := e.Data["piece"].(string); p != pieceID {
			continue
		}
		switch e.Kind {
		case KindDirective:
			if e.FromRole == RoleManager {
				lines = append(lines, "- planner instructed: "+store.Excerpt(e.Body, 500))
			}
		case KindConsult:
			if isReviewerConsult(e) {
				continue
			}
			lines = append(lines, "- builder consulted: "+store.Excerpt(e.Body, 300))
		case KindMergeConflict:
			lines = append(lines, "- merge conflict with the integration branch in: "+strings.Join(stringsOf(e.Data["files"]), ", "))
		}
	}
	answers, _ := s.Store.EntriesOfKind(workID, KindConsultAnswer)
	for _, e := range answers {
		if e.ReplyTo == 0 {
			continue
		}
		if c, err := s.Store.GetEntry(e.ReplyTo); err == nil && !isReviewerConsult(c) {
			if p, _ := c.Data["piece"].(string); p == pieceID {
				lines = append(lines, "- planner answered: "+store.Excerpt(e.Body, 500))
			}
		}
	}
	if len(lines) > 14 {
		lines = lines[len(lines)-14:]
	}
	return strings.Join(lines, "\n")
}

func stringsOf(v any) []string {
	var out []string
	switch t := v.(type) {
	case []string:
		return t
	case []any:
		for _, x := range t {
			out = append(out, fmt.Sprint(x))
		}
	}
	return out
}

// pieceConsults counts the consults one piece's current builder has sent: those after its newest
// piece_started entry.
func (s *Service) PieceConsults(workID, pieceID string) int {
	started, _ := s.Store.EntriesOfKind(workID, KindPieceStarted)
	var since int64
	for _, e := range started {
		if p, _ := e.Data["piece"].(string); p == pieceID && e.ID > since {
			since = e.ID
		}
	}
	cs, _ := s.Store.EntriesOfKind(workID, KindConsult)
	n := 0
	for _, c := range cs {
		if p, _ := c.Data["piece"].(string); p == pieceID && c.ID > since && !isReviewerConsult(c) {
			n++
		}
	}
	return n
}

// --- the builder's tools ---

func (s *Service) pieceBrief(w store.Work, gx *ExecGraph, row store.WorkPiece) map[string]any {
	p, _ := gx.Graph.Piece(row.ID)
	deps := []map[string]any{}
	for _, d := range s.DependencySummaries(w, gx, row.ID) {
		deps = append(deps, map[string]any{"id": d.ID, "title": d.Title, "summary": d.Summary})
	}
	return map[string]any{"id": p.ID, "title": p.Title, "kind": string(p.Kind), "scope": nonNil(p.Scope), "acceptance": nonNil(p.Acceptance),
		"depends_on": nonNil(p.DependsOn), "dependencies": deps, "branch": row.Branch, "integration_branch": w.IntegrationBranch, "status": row.Status}
}

func (s *Service) reportDonePiece(w store.Work, pieceID string, args map[string]any, idem string) (any, error) {
	summary, verification := str(args, "summary"), str(args, "verification")
	if summary == "" {
		return nil, errors.New("summary is required")
	}
	gx, row, err := s.pieceOf(w, pieceID)
	if err != nil {
		return nil, err
	}
	switch row.Status {
	case store.PieceStatusReviewing:
		return map[string]any{"status": "reported", "note": "Already reported; an independent reviewer is checking it. End your turn: if it needs more the planner sends instructions as a message."}, nil
	case store.PieceStatusVerifying:
		return map[string]any{"status": "reported", "note": "Already reported; the planner is deciding. End your turn: if it needs more it sends instructions as a message."}, nil
	case store.PieceStatusBuilding:
	default:
		return nil, errors.New("this piece is not being built")
	}
	resolved := row.Accepted // the planner accepted it before; this is the answer to a merge conflict
	to, round := store.PieceStatusReviewing, row.ReviewRound+1
	if resolved {
		to, round = store.PieceStatusVerifying, row.ReviewRound // a merge conflict re-report keeps today's path and skips review
	}
	if _, _, err := s.changePiece(w, gx, pieceID, []string{store.PieceStatusBuilding}, func(p *store.WorkPiece) bool {
		p.Status, p.ReviewRound = to, round
		return true
	}); err != nil {
		return nil, err
	}
	bp := s.BuilderPieceFor(w, gx, row)
	e := store.WorkEntry{Kind: KindPieceDone, FromRole: RoleWorker, ToRole: RoleManager, Title: "Piece " + pieceID + " reported done", Body: PieceDoneText(bp, summary, verification, round),
		Data: map[string]any{"piece": pieceID, "done": true, "summary": summary, "verification": verification, "after_conflict": resolved, "round": round}, IdemKey: key(w.ID, idem, "")}
	if resolved {
		e.ToRole = RoleOwner // nothing for the planner to do: the daemon merges again
		e.Body = "The builder of piece " + pieceID + " resolved the merge conflict and reported done again."
	}
	if _, _, err := s.appendEntry(w, e); err != nil {
		return nil, err
	}
	if !resolved {
		row.ReviewRound = round
		if len(RubricsOf(w).Checks()) == 0 {
			s.requestPieceReview(w, gx, row, round, summary, verification, nil)
		} // else the orchestrator's EnsureReviewRequest runs the checks, then writes the request
	}
	s.changed(w.ID)
	s.wake(w.ID)
	if resolved {
		return map[string]any{"status": "reported", "note": "The daemon merges your piece again. End your turn; if it needs more the planner sends instructions as a message."}, nil
	}
	return map[string]any{"status": "reported", "note": "An independent reviewer now checks your piece; the planner then decides whether it needs more. End your turn: any fixes arrive from the planner as a message, and you keep working in this same session."}, nil
}

func (s *Service) acceptPiece(workID string, args map[string]any, idem string) (any, error) {
	w, err := s.open(workID)
	if err != nil {
		return nil, err
	}
	id, note := str(args, "piece"), str(args, "note")
	if id == "" {
		return nil, errors.New("piece is required: the id of the piece you verified")
	}
	gx, row, err := s.pieceOf(w, id)
	if err != nil {
		return nil, err
	}
	switch row.Status {
	case store.PieceStatusMerged:
		return map[string]any{"status": "merged", "sha": row.MergedSHA, "note": "Already merged."}, nil
	case store.PieceStatusVerifying:
	case store.PieceStatusReviewing:
		return nil, fmt.Errorf("piece %q is under review (round %d): wait for the reviewer's verdict, which arrives as a message", id, row.ReviewRound)
	default:
		return nil, fmt.Errorf("piece %q is %s: it can be accepted once its builder reports it done", id, row.Status)
	}
	if row.Accepted {
		return map[string]any{"status": "accepted", "note": "Already accepted; the daemon merges it into the integration branch."}, nil
	}
	data := map[string]any{"piece": id, "note": note}
	title := "Piece " + id + " accepted"
	if row.ReviewRound > 0 { // a piece that was mid-flight before reviews existed has none to wait for
		rv, ok := s.reviewOfRound(w.ID, id, row.ReviewRound)
		if !ok {
			return nil, fmt.Errorf("piece %q has no review for round %d yet: the reviewer's verdict arrives as a message, then you decide", id, row.ReviewRound)
		}
		data["review_round"], data["verdict"] = rv.Round, rv.Verdict
		if len(rv.UnverifiedRequired) > 0 {
			if strings.TrimSpace(note) == "" {
				return nil, fmt.Errorf("the reviewer could not check required items of piece %q (%s): accept with note=<how you covered them>; it may say you rely on the builder's reported output", id, strings.Join(rv.UnverifiedRequired, ", "))
			}
			data["unverified"], data["unverified_note"] = rv.UnverifiedRequired, note
		} else if len(rv.Unverified) > 0 {
			data["unverified"] = rv.Unverified
		}
		if rv.Verdict == factory.VerdictChangesRequested {
			waive := str(args, "waive")
			if waive == "" {
				return nil, fmt.Errorf("the review of piece %q asked for changes: send the builder back with instruct_worker(piece, message), or accept with waive=<why you accept it anyway>", id)
			}
			data["waived"], data["waive_reason"] = true, waive
			data["notify"] = true
			title = "Piece " + id + " accepted although the review asked for changes"
			if note == "" {
				note = waive
			}
		}
	}
	if _, _, err := s.changePiece(w, gx, id, []string{store.PieceStatusVerifying}, func(p *store.WorkPiece) bool { p.Accepted = true; return true }); err != nil {
		return nil, err
	}
	s.note(w, store.WorkEntry{Kind: KindPieceAccepted, FromRole: RoleManager, ToRole: RoleOwner, Title: title, Body: note,
		Data: data, IdemKey: key(w.ID, idem, "") + "accept:" + id})
	s.changed(w.ID)
	s.wake(w.ID)
	return map[string]any{"status": "accepted", "note": "The daemon merges the piece into the integration branch now; you are told if that conflicts. When every piece is merged you verify the integrated result and call complete_work."}, nil
}

func (s *Service) instructPiece(w store.Work, args map[string]any, idem string) (any, error) {
	msg, id := str(args, "message"), str(args, "piece")
	if msg == "" {
		return nil, errors.New("message is required")
	}
	if id == "" {
		return nil, errors.New("piece is required: the id of the piece whose builder you are instructing")
	}
	gx, row, err := s.pieceOf(w, id)
	if err != nil {
		return nil, err
	}
	if row.Status == store.PieceStatusReviewing {
		return nil, fmt.Errorf("piece %q is under review (round %d): wait for the reviewer's verdict, then send the builder back with the fixes you agree with", id, row.ReviewRound)
	}
	if row.Status != store.PieceStatusBuilding && row.Status != store.PieceStatusVerifying {
		return nil, fmt.Errorf("piece %q is %s: it has no running builder to instruct", id, row.Status)
	}
	if _, _, err := s.changePiece(w, gx, id, []string{store.PieceStatusBuilding, store.PieceStatusVerifying}, func(p *store.WorkPiece) bool {
		if p.Status == store.PieceStatusVerifying { // sent back after it reported done
			p.Status = store.PieceStatusBuilding
			p.Rejections++
			p.Accepted = false
		}
		return true
	}); err != nil {
		return nil, err
	}
	e, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindDirective, FromRole: RoleManager, ToRole: RoleWorker, Title: store.Excerpt(msg, 80), Body: msg,
		Data: map[string]any{"piece": id}, IdemKey: key(w.ID, idem, "")})
	if err != nil {
		return nil, err
	}
	s.changed(w.ID)
	s.wake(w.ID)
	return map[string]any{"status": "sent", "entry": e.ID, "piece": id}, nil
}

// --- merge, failure and escalation ---

// MergeConflict records a conflicting merge of an accepted piece. The first time the builder is
// told to merge the integration branch into its own and resolve; after maxMergeAttempts the piece
// is blocked and the owner is asked. It reports whether the owner was asked.
func (s *Service) MergeConflict(workID, pieceID string, files []string) (asked bool, err error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return false, err
	}
	gx, row, err := s.pieceOf(w, pieceID)
	if err != nil {
		return false, err
	}
	if row.Status != store.PieceStatusVerifying {
		return false, nil
	}
	// What the builder and the owner are told is written first, under keys that name the attempt, and
	// the piece moves second: a failure in between leaves the piece where it was, and the next merge
	// attempt tells again without telling twice. The other order sends a builder back without a word.
	attempt := row.MergeAttempts + 1
	piece, _ := gx.Graph.Piece(pieceID)
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindMergeConflict, FromRole: RoleSystem, ToRole: RoleOwner, Title: fmt.Sprintf("Piece %s conflicts with the integration branch", pieceID),
		Body:    fmt.Sprintf("Merging piece %s (%s) into %s conflicted in: %s (attempt %d of %d).", pieceID, piece.Title, w.IntegrationBranch, strings.Join(files, ", "), attempt, maxMergeAttempts),
		Data:    map[string]any{"piece": pieceID, "files": files, "attempt": attempt, "integration_branch": w.IntegrationBranch, "branch": row.Branch},
		IdemKey: fmt.Sprintf("mergeconflict:%s:%s:%d", w.ID, pieceID, attempt)}); err != nil {
		return false, err
	}
	asked = attempt >= maxMergeAttempts
	if asked {
		q := fmt.Sprintf("Piece %q (%s) could not be merged: it conflicts with the work already merged, twice.", pieceID, piece.Title)
		if err := s.pieceDecision(w, "merge_conflict", pieceID, q, q+"\nConflicting files: "+strings.Join(files, ", ")+".\nResolve it in the piece's branch yourself and retry, or retry to have a builder try again, or skip the piece.", retryOptions,
			fmt.Sprintf("decision:mergeconflict:%s:%s:%d", w.ID, pieceID, attempt)); err != nil {
			return false, err
		}
	} else if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindDirective, FromRole: RoleSystem, ToRole: RoleWorker, Title: "Merge conflict with the integration branch",
		Body: fmt.Sprintf("Your piece was accepted, but merging it into the integration branch %s conflicts in: %s. Merge %s into your branch (git merge %s), resolve the conflicts keeping both sides' intent, run the tests, commit, and call report_done again. Do not push.",
			w.IntegrationBranch, strings.Join(files, ", "), w.IntegrationBranch, w.IntegrationBranch),
		Data: map[string]any{"piece": pieceID, "files": files}, IdemKey: fmt.Sprintf("mergeconflict:instruct:%s:%s:%d", w.ID, pieceID, attempt)}); err != nil {
		return false, err
	}
	_, changed, err := s.changePiece(w, gx, pieceID, []string{store.PieceStatusVerifying}, func(p *store.WorkPiece) bool {
		p.MergeAttempts = attempt
		if asked {
			p.Status, p.BlockedReason = store.PieceStatusBlocked, "the merge into the integration branch conflicts in "+strings.Join(files, ", ")
		} else {
			p.Status = store.PieceStatusBuilding // the builder resolves it; Accepted stays set
		}
		return true
	})
	if err != nil || !changed {
		return false, err
	}
	s.changed(workID)
	if !asked {
		s.wake(workID)
	}
	return asked, nil
}

// PieceMerged records that the piece's branch is part of the integration branch.
func (s *Service) PieceMerged(workID, pieceID, sha string) error {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return err
	}
	gx, _, err := s.pieceOf(w, pieceID)
	if err != nil {
		return err
	}
	now := s.now()
	row, changed, err := s.changePiece(w, gx, pieceID, []string{store.PieceStatusVerifying, store.PieceStatusBuilding}, func(p *store.WorkPiece) bool {
		p.Status, p.MergedSHA, p.FinishedAt, p.Accepted = store.PieceStatusMerged, sha, &now, true
		return true
	})
	if err != nil || !changed {
		return err
	}
	piece, _ := gx.Graph.Piece(pieceID)
	s.note(w, store.WorkEntry{Kind: KindPieceMerged, FromRole: RoleSystem, ToRole: RoleOwner, Title: "Piece merged: " + piece.Title,
		Body:    fmt.Sprintf("Piece %s was merged into %s (%s).", pieceID, w.IntegrationBranch, shortSHA(sha)),
		Data:    map[string]any{"piece": pieceID, "sha": sha, "session": row.SessionID, "branch": row.Branch, "integration_branch": w.IntegrationBranch},
		IdemKey: fmt.Sprintf("piecemerged:%s:%s", w.ID, pieceID)})
	s.changed(workID)
	s.wake(workID)
	s.overlapScanSoon(workID)
	return nil
}

func shortSHA(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

// FailPiece marks a piece failed and asks the owner what to do.
func (s *Service) FailPiece(workID, pieceID, reason string) error {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return err
	}
	gx, _, err := s.pieceOf(w, pieceID)
	if err != nil {
		return err
	}
	return s.failPieceLocked(w, gx, pieceID, reason)
}

func (s *Service) failPieceLocked(w store.Work, gx *ExecGraph, pieceID, reason string) error {
	now := s.now()
	row, changed, err := s.changePiece(w, gx, pieceID, []string{store.PieceStatusBuilding, store.PieceStatusReviewing, store.PieceStatusVerifying, store.PieceStatusReady}, func(p *store.WorkPiece) bool {
		p.Status, p.FailReason, p.FinishedAt, p.SessionID, p.Accepted = store.PieceStatusFailed, reason, &now, "", false
		return true
	})
	if err != nil || !changed {
		return err
	}
	piece, _ := gx.Graph.Piece(pieceID)
	s.note(w, store.WorkEntry{Kind: KindPieceFailed, FromRole: RoleSystem, ToRole: RoleOwner, Title: "Piece failed: " + piece.Title, Body: reason,
		Data: map[string]any{"piece": pieceID, "reason": reason, "escalations": row.Escalations, "branch": row.Branch}, IdemKey: fmt.Sprintf("piecefailed:%s:%s:%d", w.ID, pieceID, row.Attempts)})
	q := fmt.Sprintf("Piece %q (%s) failed: %s", pieceID, piece.Title, reason)
	s.pieceDecision(w, "piece_failed", pieceID, q, q+"\nIts branch "+row.Branch+" keeps what was done. Retry it to run it again, or skip it.", retryOptions,
		fmt.Sprintf("decision:piecefailed:%s:%s:%d", w.ID, pieceID, row.Attempts))
	s.changed(w.ID)
	s.wake(w.ID)
	return nil
}

// EscalateResult says what an escalation did.
type EscalateResult struct {
	// Failed is true when the piece could not go higher and failed; the owner was asked.
	Failed bool
	// OldSession is the builder that was replaced (to close).
	OldSession string
	Assignment factory.Assignment
}

// EscalatePiece moves a piece one tier up the ladder (factory.Escalate, at most two times): the
// piece goes back to ready with the higher route, and the scheduler starts a new builder on the
// same branch. The old builder is closed by the orchestrator. Past the limit the piece fails.
func (s *Service) EscalatePiece(workID, pieceID, reason string) (EscalateResult, error) {
	defer s.lock(workID)()
	var res EscalateResult
	w, err := s.open(workID)
	if err != nil {
		return res, err
	}
	gx, row, err := s.pieceOf(w, pieceID)
	if err != nil {
		return res, err
	}
	if (row.Status != store.PieceStatusBuilding && row.Status != store.PieceStatusVerifying) || row.Accepted {
		return res, nil
	}
	env, err := s.routingEnv(w)
	if err != nil {
		return res, err
	}
	var prev factory.Assignment
	if row.AssignmentJSON == "" || json.Unmarshal([]byte(row.AssignmentJSON), &prev) != nil {
		piece, _ := gx.Graph.Piece(pieceID)
		prev = factory.Assignment{Status: factory.StatusAssigned, Model: row.Model, Effort: row.Effort, Tier: row.Tier, Request: factory.RequestOf(piece, row.Grade)}
	}
	prev.Escalations = make([]factory.Escalation, row.Escalations) // the stored count is the truth
	b := env.Budget
	if b.Limited {
		b.RemainingMicros = max(b.RemainingMicros-runningReserve(gx.Rows, pieceID), 0)
	}
	next := factory.Escalate(prev, reason, env.Config, env.Avail, env.Prices, b)
	res.OldSession, res.Assignment = row.SessionID, next
	if next.Blocked() {
		res.Failed = true
		return res, s.failPieceLocked(w, gx, pieceID, "escalated as far as it can go: "+next.Reason)
	}
	aj, _ := json.Marshal(next)
	_, changed, err := s.changePiece(w, gx, pieceID, []string{store.PieceStatusBuilding, store.PieceStatusVerifying}, func(p *store.WorkPiece) bool {
		p.Status, p.SessionID, p.Worktree = store.PieceStatusReady, "", ""
		p.Escalations++
		p.Rejections, p.Accepted, p.Overridden = 0, false, false
		p.Tier, p.Model, p.Effort, p.EstLowMicros, p.EstHighMicros, p.AssignmentJSON = next.Tier, next.Model, next.Effort, next.EstLowMicros, next.EstHighMicros, string(aj)
		return true
	})
	if err != nil || !changed {
		return res, err
	}
	// What was still on its way to the old builder is in the bootstrap of the new one.
	if pend, _ := s.Store.PendingDelivery(w.ID, RoleWorker); len(pend) > 0 {
		for _, e := range pend {
			if p, _ := e.Data["piece"].(string); p == pieceID {
				_, _ = s.Store.ClaimDelivery(e.ID, s.now())
			}
		}
	}
	piece, _ := gx.Graph.Piece(pieceID)
	escalatedData := map[string]any{"piece": pieceID, "reason": reason, "from_tier": prev.Tier, "to_tier": next.Tier, "model": next.Model, "effort": next.Effort,
		"old_session": res.OldSession, "escalations": row.Escalations + 1}
	addEstimate(escalatedData, next.EstLowMicros, next.EstHighMicros, next.EstBaseMicros)
	addEstimatesHash(escalatedData, env.Config.Estimates) // Escalate priced next with this Config
	s.note(w, store.WorkEntry{Kind: KindPieceEscalated, FromRole: RoleSystem, ToRole: RoleOwner, Title: fmt.Sprintf("Piece %s moves to a stronger builder", pieceID),
		Body:    fmt.Sprintf("%s (%s): %s. It continues on tier %d with %s/%s.", pieceID, piece.Title, reason, next.Tier, next.Model, orDefault(next.Effort, "default")),
		Data:    escalatedData,
		IdemKey: fmt.Sprintf("pieceescalated:%s:%s:%d", w.ID, pieceID, row.Escalations+1)})
	s.changed(workID)
	s.wake(workID)
	return res, nil
}

// --- the whole: integration and phases ---

// CheckIntegrationReady moves the work to its verifying phase, the verification of the integrated
// branch, once every piece is merged (or skipped), and tells the planner. Only a work item whose
// pieces are all done can complete.
func (s *Service) CheckIntegrationReady(workID string) error {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return err
	}
	gx, err := s.ExecGraph(w)
	if err != nil || gx == nil || w.Phase != PhaseImplementing || !gx.AllDone() {
		return err
	}
	body := fmt.Sprintf("Every piece is merged into the integration branch %s. Verify the integrated result against the plan's acceptance criteria: call refresh_workspace (with no arguments it checks the integration branch out into your scratch folder), run the tests and builds there, "+
		"read the integrated diff with read-only git, then call complete_work(report). Your report goes into the pull request the daemon opens for the whole request. If something is wrong, put it to the owner with ask_owner: the pieces are already merged.", w.IntegrationBranch)
	if needsIntegrationReview(gx) {
		body += "\n\nAn independent reviewer is also checking the whole integrated change. complete_work is refused until its review arrives (a message); if it asks for changes you complete only with waive=<why>, which the owner sees."
	}
	// The planner is told first and the phase moves second (the entry is idempotent): moving first and
	// failing to tell would leave a work item in verifying whose planner never hears it can verify.
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindDirective, FromRole: RoleSystem, ToRole: RoleManager, Title: "All pieces merged", Body: body,
		Data: map[string]any{"integration_branch": w.IntegrationBranch}, IdemKey: fmt.Sprintf("integrationready:%s:%d", w.ID, gx.Version)}); err != nil {
		return err
	}
	if err := s.setPhase(&w, PhaseVerifying, "every piece is merged into the integration branch"); err != nil {
		return err
	}
	s.changed(workID)
	s.wake(workID)
	return nil
}

// PieceSnapshot is every piece of the executed graph, for the API.
func (s *Service) PieceRows(w store.Work) ([]store.WorkPiece, error) {
	gx, err := s.ExecGraph(w)
	if err != nil || gx == nil {
		return nil, err
	}
	return gx.Rows, nil
}

// --- the owner's actions on pieces ---

// RetryPiece runs a failed or blocked piece again: its counters are cleared, its route is decided
// afresh when it starts, and its branch is kept so the work already done is not lost.
func (s *Service) RetryPiece(workID, pieceID string) (store.WorkPiece, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return store.WorkPiece{}, err
	}
	gx, _, err := s.pieceOf(w, pieceID)
	if err != nil {
		return store.WorkPiece{}, fmt.Errorf("%w: %v", ErrBadRequest, err)
	}
	row, changed, err := s.changePiece(w, gx, pieceID, []string{store.PieceStatusFailed, store.PieceStatusBlocked}, func(p *store.WorkPiece) bool {
		p.Status, p.SessionID, p.Escalations, p.Rejections, p.MergeAttempts, p.Accepted = store.PieceStatusPlanned, "", 0, 0, 0, false
		p.ReviewRound, p.ReviewerSession = 0, ""
		p.BlockedReason, p.FailReason, p.FinishedAt, p.Worktree = "", "", nil, ""
		return true
	})
	if err != nil {
		return row, err
	}
	if !changed {
		return row, conflict("piece %q is %s: only a failed or blocked piece can be retried", pieceID, row.Status)
	}
	s.resolvePieceDecisions(w, pieceID)
	s.note(w, store.WorkEntry{Kind: KindProgress, FromRole: RoleOwner, ToRole: RoleOwner, Title: "Piece retried: " + pieceID, Body: "The owner asked for piece " + pieceID + " to run again.",
		Data: map[string]any{"piece": pieceID, "retry": true}})
	if w.Phase == PhaseVerifying {
		_ = s.setPhase(&w, PhaseImplementing, "a piece was retried")
	}
	s.changed(workID)
	s.wake(workID)
	return row, nil
}

// Dependents are the pieces that depend on pieceID, directly or not, and are not done.
func (g *ExecGraph) Dependents(pieceID string) []string {
	set := map[string]bool{pieceID: true}
	for changed := true; changed; {
		changed = false
		for _, p := range g.Graph.Pieces {
			if set[p.ID] {
				continue
			}
			for _, d := range p.DependsOn {
				if set[d] {
					set[p.ID], changed = true, true
					break
				}
			}
		}
	}
	var out []string
	for id := range set {
		if id == pieceID {
			continue
		}
		if r, ok := g.Row(id); ok && !factory.Done(r.Status) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// SkipPiece drops a piece: it counts as done for the pieces that depend on it, which go ahead
// without it. The owner must confirm.
func (s *Service) SkipPiece(workID, pieceID string, confirm bool) (store.WorkPiece, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return store.WorkPiece{}, err
	}
	gx, row, err := s.pieceOf(w, pieceID)
	if err != nil {
		return row, fmt.Errorf("%w: %v", ErrBadRequest, err)
	}
	if row.Status == store.PieceStatusMerged || row.Status == store.PieceStatusSkipped {
		return row, conflict("piece %q is already %s", pieceID, row.Status)
	}
	deps := gx.Dependents(pieceID)
	if !confirm {
		msg := "skipping piece " + pieceID + " drops its work for good; pass confirm to do it"
		if len(deps) > 0 {
			msg += ". These pieces depend on it and will go ahead without it: " + strings.Join(deps, ", ")
		}
		return row, conflict("%s", msg)
	}
	now := s.now()
	row, _, err = s.changePiece(w, gx, pieceID, nil, func(p *store.WorkPiece) bool {
		p.Status, p.FinishedAt, p.Accepted, p.BlockedReason = store.PieceStatusSkipped, &now, false, ""
		return true
	})
	if err != nil {
		return row, err
	}
	s.resolvePieceDecisions(w, pieceID)
	s.note(w, store.WorkEntry{Kind: KindProgress, FromRole: RoleOwner, ToRole: RoleManager, Title: "Piece skipped: " + pieceID,
		Body:    fmt.Sprintf("The owner dropped piece %s. It is no longer required; the pieces that depended on it (%s) go ahead without it.", pieceID, strings.Join(deps, ", ")),
		Data:    map[string]any{"piece": pieceID, "skipped": true, "dependents": deps},
		IdemKey: fmt.Sprintf("pieceskipped:%s:%s:%d", workID, pieceID, row.Attempts)})
	s.changed(workID)
	s.wake(workID)
	return row, nil
}

// --- the pull request ---

// Deliverable is something the work delivered.
type Deliverable struct {
	Kind   string `json:"kind"`
	URL    string `json:"url"`
	Number int    `json:"number,omitempty"`
	Title  string `json:"title,omitempty"`
	State  string `json:"state,omitempty"`
}

// Deliverables lists what the work delivered, from its ledger, each in its latest state.
func (s *Service) Deliverables(workID string) []Deliverable {
	es, _ := s.Store.EntriesOfKind(workID, KindDeliverable)
	states, _ := s.Store.EntriesOfKind(workID, KindDeliverableState)
	latest := map[int]string{}
	for _, e := range states {
		if n, ok := e.Data["number"].(float64); ok {
			latest[int(n)], _ = e.Data["state"].(string)
		}
	}
	out := []Deliverable{}
	for _, e := range es {
		d := Deliverable{Kind: "pr"}
		if k, _ := e.Data["kind"].(string); k != "" {
			d.Kind = k
		}
		d.URL, _ = e.Data["url"].(string)
		if n, ok := e.Data["number"].(float64); ok {
			d.Number = int(n)
		}
		d.Title, _ = e.Data["title"].(string)
		d.State, _ = e.Data["state"].(string)
		if st, ok := latest[d.Number]; ok && d.Number > 0 {
			d.State = st
		}
		out = append(out, d)
	}
	return out
}

// PRFailedKey is the idempotency prefix of the decisions raised when the pull request failed.
func prFailedKey(workID string, n int) string {
	return fmt.Sprintf("decision:prfailed:%s:%d", workID, n)
}

// openPRDecision is the unresolved "the pull request could not be opened" question, if any.
func (s *Service) openPRDecision(workID string) (store.WorkEntry, bool) {
	items, _ := s.Store.OwnerItems(workID)
	for _, it := range items {
		if it.Kind == KindOwnerQuestion && it.Data["kind"] == "pr_failed" {
			return it, true
		}
	}
	return store.WorkEntry{}, false
}

// PRPending reports whether the pull request is still to be opened: the work is done, has no
// deliverable and no open decision about a failure.
func (s *Service) PRPending(w store.Work) bool {
	if w.Phase != PhaseDone {
		return false
	}
	if len(s.Deliverables(w.ID)) > 0 {
		return false
	}
	_, open := s.openPRDecision(w.ID)
	return !open
}

// PRFailed records that the push or the pull request of branch failed (branch is "" when it could not
// even be told which): the owner is asked, the branch is not touched, and the next attempt waits for
// them (RetryPR).
func (s *Service) PRFailed(workID, branch string, cause error) {
	defer s.lock(workID)()
	w, err := s.Store.GetWork(workID)
	if err != nil {
		return
	}
	n := 0
	for {
		if _, ok, _ := s.Store.EntryByIdem(prFailedKey(workID, n)); !ok {
			break
		}
		n++
	}
	q := "The pull request for this request could not be opened. Retry?"
	what := "the branch"
	if branch != "" {
		what = branch
	}
	body := fmt.Sprintf("Pushing %s or opening its pull request failed: %s\nThe branch is safe: nothing was lost or rewritten. Fix the cause (for example gh login, or network) and retry.", what, store.Excerpt(cause.Error(), 400))
	s.pieceDecision(w, "pr_failed", "", q, body, []any{map[string]any{"label": "Retry", "description": "Push the branch and open the pull request again."}}, prFailedKey(workID, n))
	s.changed(workID)
}

// RetryPR withdraws the pull request failure so the orchestrator tries again.
func (s *Service) RetryPR(workID string) (store.Work, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return w, err
	}
	if w.Phase != PhaseDone {
		return w, conflict("the pull request is opened once the work is complete (phase done); the phase is %s", w.Phase)
	}
	if len(s.Deliverables(workID)) > 0 {
		return w, conflict("the pull request was opened already")
	}
	if it, ok := s.openPRDecision(workID); ok {
		_, _ = s.Store.ResolveEntry(it.ID, s.now())
	}
	s.changed(workID)
	s.wake(workID)
	return w, nil
}

// RecordDeliverable records the opened pull request of branch, with the labels asked for. Labels
// that could not be added (pr.LabelError) are a note for the owner: the pull request stays.
func (s *Service) RecordDeliverable(workID, branch string, pr PR, labels []string) error {
	defer s.lock(workID)()
	w, err := s.Store.GetWork(workID)
	if err != nil {
		return err
	}
	data := map[string]any{"kind": "pr", "url": pr.URL, "pr_url": pr.URL, "number": pr.Number, "title": pr.Title, "state": pr.State, "branch": branch, "notify": true}
	if len(labels) > 0 {
		data["labels"] = labels
	}
	if _, _, err = s.appendEntry(w, store.WorkEntry{Kind: KindDeliverable, FromRole: RoleSystem, ToRole: RoleOwner, Title: "Pull request opened: " + pr.Title,
		Body: pr.URL, Data: data, IdemKey: "deliverable:pr:" + workID}); err != nil {
		return err
	}
	if pr.LabelError != "" {
		s.note(w, store.WorkEntry{Kind: KindProgress, FromRole: RoleSystem, ToRole: RoleOwner, Title: "Labels could not be added to the pull request",
			Body: fmt.Sprintf("Adding %s to pull request #%d failed: %s. The pull request is open; add them on GitHub if they matter.", strings.Join(labels, ", "), pr.Number, store.Excerpt(pr.LabelError, 300)),
			Data: map[string]any{"pr_labels_failed": true, "labels": labels, "number": pr.Number, "error": store.Excerpt(pr.LabelError, 300)}, IdemKey: "prlabels:" + workID})
	}
	s.changed(workID)
	return nil
}

// PRText is the title and body of the pull request: the objective, the pieces with their builders
// and costs, the acceptance checklist and the planner's report.
func PRText(w store.Work, plan *store.WorkPlan, gx *ExecGraph, costs map[string]int64, report string) (title, body string) {
	title = strings.TrimSpace(w.Title)
	if title == "" {
		title = "Work " + w.ID
	}
	var b strings.Builder
	b.WriteString("## Objective\n\n" + strings.TrimSpace(w.Objective) + "\n")
	if gx != nil && len(gx.Rows) > 0 {
		b.WriteString("\n## Pieces\n\n| Piece | Builder | Status | Cost |\n|---|---|---|---|\n")
		var total int64
		for _, r := range gx.Rows {
			p, _ := gx.Graph.Piece(r.ID)
			cost := "n/a"
			if c, ok := costs[r.ID]; ok {
				cost = USDText(c)
				total += c
			}
			builder := r.Model
			if r.Effort != "" {
				builder += "/" + r.Effort
			}
			if r.Escalations > 0 {
				builder += fmt.Sprintf(" (escalated %dx)", r.Escalations)
			}
			fmt.Fprintf(&b, "| %s: %s | %s | %s | %s |\n", r.ID, strings.ReplaceAll(p.Title, "|", "/"), orDefault(builder, "-"), r.Status, cost)
		}
		if total > 0 {
			fmt.Fprintf(&b, "\nBuilders cost %s in total.\n", USDText(total))
		}
		b.WriteString("\n## Acceptance checklist\n\n")
		for _, p := range gx.Graph.Pieces {
			fmt.Fprintf(&b, "**%s: %s**\n\n", p.ID, p.Title)
			for _, a := range p.Acceptance {
				fmt.Fprintf(&b, "- [x] %s\n", a)
			}
			b.WriteString("\n")
		}
	}
	if strings.TrimSpace(report) != "" {
		b.WriteString("## Planner's report\n\n" + strings.TrimSpace(report) + "\n")
	}
	if plan != nil {
		fmt.Fprintf(&b, "\n_Built from plan version %d of work item %s._\n", plan.Version, w.ID)
	}
	return title, b.String()
}

// CompletionReport is the planner's report from complete_work.
func (s *Service) CompletionReport(workID string) string {
	e, _ := s.completion(workID)
	return e.Body
}

// CompletionLabels are the pull request labels the planner chose in complete_work.
func (s *Service) CompletionLabels(workID string) []string {
	e, _ := s.completion(workID)
	return stringsOf(e.Data["labels"])
}

// completion is the newest completion checkpoint.
func (s *Service) completion(workID string) (store.WorkEntry, bool) {
	es, _ := s.Store.EntriesOfKind(workID, KindCheckpoint)
	for i := len(es) - 1; i >= 0; i-- {
		if c, _ := es[i].Data["completion"].(bool); c {
			return es[i], true
		}
	}
	return store.WorkEntry{}, false
}
