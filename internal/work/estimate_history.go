package work

import (
	"encoding/json"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/nickreck/guild/cloudapi/forecast"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// maxDurationHistory is how many merged pieces the forecast learns from (the newest ones), and
// maxCommissionHistory how many commissions.
const (
	maxDurationHistory   = 200
	maxCommissionHistory = 100
)

// KindPlanningEstimate is the ledger entry with the forecast of the planning phase, written once
// when a commission starts.
const KindPlanningEstimate = "planning_estimate"

// historyTTL is how long the history is reused before the ledger is read again. A merge
// invalidates it at once, so only history written by another process waits this long.
const historyTTL = 5 * time.Minute

// forecastHistory is what the forecast learns from: the merged pieces and the commissions of this
// Mac, newest first.
type forecastHistory struct {
	pieces []forecast.PieceSample
	comms  []forecast.CommissionSample
}

// historyCache holds the history between reads of the ledger. The zero value is an empty cache
// that is ready to use. The slices it hands out are shared, so callers must not change them.
type historyCache struct {
	mu     sync.Mutex
	h      forecastHistory
	readAt time.Time
	valid  bool
}

// get is the cached history, or what load reads when there is none or it is older than historyTTL
// at now. Concurrent callers wait for the one that loads.
func (c *historyCache) get(now time.Time, load func() forecastHistory) forecastHistory {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.valid || now.Sub(c.readAt) >= historyTTL || now.Before(c.readAt) {
		c.h, c.readAt, c.valid = load(), now, true
	}
	return c.h
}

// invalidate makes the next get read the ledger again.
func (c *historyCache) invalidate() {
	c.mu.Lock()
	c.valid = false
	c.mu.Unlock()
}

// pieceSample is one merged piece and when it was merged.
type pieceSample struct {
	forecast.PieceSample
	mergedAt time.Time
}

// history is the history of the last historyUncached, read again after historyTTL or a piece
// merging.
func (s *Service) history() forecastHistory {
	return s.hist.get(s.now(), s.historyUncached)
}

// forecastModels are the forecast models fitted on this Mac's history (the shipped first cut for
// what it has too little history for), with list prices from the pricing catalog.
func (s *Service) forecastModels() (forecast.Models, forecast.PriceRatio) {
	h := s.history()
	return forecast.Fit(h.pieces, h.comms, forecast.FeatureBase, forecast.DefaultModels()), catalogRatio()
}

// catalogRatio measures price ratios on the list prices of the pricing catalog.
func catalogRatio() forecast.PriceRatio { return factory.RatioFrom(factory.CatalogPrices{}) }

// ratioOf is what model costs against the reference model, or 0 when it has no price.
func ratioOf(ratio forecast.PriceRatio, model string) float64 {
	r, _ := ratio(model)
	return r
}

// historyUncached reads work items newest first and keeps the newest maxDurationHistory merged
// pieces and the newest maxCommissionHistory commissions whose planning ended. A work item that
// cannot be read adds nothing (and is logged): the forecast then leans on the rest.
func (s *Service) historyUncached() forecastHistory {
	works, err := s.Store.ListWork(true)
	if err != nil {
		slog.Warn("forecast: could not list the work items, using the shipped first cut", "error", err)
		return forecastHistory{}
	}
	var samples []pieceSample
	var out forecastHistory
	for _, w := range works {
		if len(samples) < maxDurationHistory {
			samples = append(samples, s.mergedSamples(w)...)
		}
		if len(out.comms) < maxCommissionHistory {
			if c, ok := s.commissionSample(w); ok {
				out.comms = append(out.comms, c)
			}
		}
		if len(samples) >= maxDurationHistory && len(out.comms) >= maxCommissionHistory {
			break
		}
	}
	sort.SliceStable(samples, func(i, j int) bool { return samples[i].mergedAt.After(samples[j].mergedAt) })
	samples = samples[:min(len(samples), maxDurationHistory)]
	for _, sm := range samples {
		out.pieces = append(out.pieces, sm.PieceSample)
	}
	return out
}

// latestPieces are the pieces of the newest graph of a work item with their stored rows. Pieces
// that started carry over to every newer graph, so the newest one has all merged pieces.
func (s *Service) latestPieces(w store.Work) ([]factory.Piece, map[string]store.WorkPiece) {
	g, ok, err := s.Store.LatestGraph(w.ID, 0)
	if err != nil || !ok {
		return nil, nil
	}
	var graph factory.Graph
	if err := json.Unmarshal([]byte(g.GraphJSON), &graph); err != nil {
		slog.Warn("forecast: a stored graph is damaged", "work", w.ID, "error", err)
		return nil, nil
	}
	rows, err := s.Store.Pieces(w.ID, g.Version)
	if err != nil {
		slog.Warn("forecast: could not read the pieces", "work", w.ID, "error", err)
		return nil, nil
	}
	byID := make(map[string]store.WorkPiece, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}
	return graph.Pieces, byID
}

// traitsOf are the traits of a stored piece: its graph piece with the grade and effort stored on
// its row.
func traitsOf(p factory.Piece, row store.WorkPiece) forecast.Traits {
	var g factory.Grade
	_ = json.Unmarshal([]byte(row.GradeJSON), &g)
	if g.Final == 0 {
		g.Final = row.Grade
	}
	return factory.TraitsOf(p, g, row.Effort)
}

// mergedSamples are the merged pieces of one work item: how long each took from its builder
// starting (its first piece_started entry) to its merge (piece_merged), what its builders and
// reviewers cost together, and its traits. A piece whose start or grade is unknown, or whose
// duration is not positive, is left out.
func (s *Service) mergedSamples(w store.Work) []pieceSample {
	merged, err := s.Store.EntriesOfKind(w.ID, KindPieceMerged)
	if err != nil || len(merged) == 0 {
		if err != nil {
			slog.Warn("forecast: could not read merged pieces", "work", w.ID, "error", err)
		}
		return nil
	}
	started, err := s.Store.EntriesOfKind(w.ID, KindPieceStarted)
	if err != nil {
		slog.Warn("forecast: could not read started pieces", "work", w.ID, "error", err)
		return nil
	}
	firstStart := map[string]time.Time{} // oldest first, so the first entry of a piece is its start
	for _, e := range started {
		if id, _ := e.Data["piece"].(string); id != "" {
			if _, seen := firstStart[id]; !seen {
				firstStart[id] = e.At
			}
		}
	}
	pieces, rows := s.latestPieces(w)
	graph := make(map[string]factory.Piece, len(pieces))
	for _, p := range pieces {
		graph[p.ID] = p
	}
	builders, _ := s.Store.PieceSessionMap(w.ID)
	reviews, _ := s.Store.ReviewSessionMap(w.ID)
	reviewerModel := map[string]string{}
	if rs, err := s.Store.WorkSessionsOfRole(w.ID, "reviewer"); err == nil {
		for _, r := range rs {
			reviewerModel[r.ID] = r.Model
		}
	}
	cost := s.sessionCosts(w, builders, reviews)
	ratio := catalogRatio()
	var out []pieceSample
	for _, e := range merged {
		id, _ := e.Data["piece"].(string)
		start, ok := firstStart[id]
		row := rows[id]
		d := e.At.Sub(start)
		if !ok || d <= 0 || row.Grade <= 0 {
			continue
		}
		sm := forecast.PieceSample{Group: w.ID, Traits: traitsOf(graph[id], row), BuilderRatio: ratioOf(ratio, row.Model), Duration: d}
		sm.BuilderMicros, sm.ReviewMicros = cost.of(builders[id]), cost.of(reviews[id])
		if r := reviews[id]; len(r) > 0 {
			sm.ReviewerRatio = ratioOf(ratio, reviewerModel[r[0]])
		}
		out = append(out, pieceSample{PieceSample: sm, mergedAt: e.At})
	}
	return out
}

// sessionCosts reads, in one query, what every builder and reviewer session of a work item cost.
// When they cannot be read every piece costs nothing (and it is logged).
func (s *Service) sessionCosts(w store.Work, sessionMaps ...map[string][]string) sessionCost {
	var ids []string
	for _, m := range sessionMaps {
		for _, sess := range m {
			ids = append(ids, sess...)
		}
	}
	cost, err := s.Store.CostBySession(ids)
	if err != nil {
		slog.Warn("forecast: could not read what the pieces cost", "work", w.ID, "error", err)
	}
	return cost
}

// sessionCost is what each session cost, in micro-dollars, by session id.
type sessionCost map[string]int64

// of is what the sessions cost together, each counted once.
func (c sessionCost) of(ids []string) int64 {
	var total int64
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			total += c[id]
		}
	}
	return total
}

// planningEnd is when a work item's planning ended: its first handoff approval request, else its
// first move out of planning. ok is false while it is still planning.
func (s *Service) planningEnd(w store.Work) (time.Time, bool) {
	reqs, _ := s.Store.EntriesOfKind(w.ID, KindApprovalRequest)
	for _, e := range reqs {
		if e.Data["kind"] == "handoff" {
			return e.At, true
		}
	}
	phases, _ := s.Store.EntriesOfKind(w.ID, KindPhase)
	for _, e := range phases {
		if e.Data["from"] == PhasePlanning {
			return e.At, true
		}
	}
	return time.Time{}, false
}

// commissionSample is the planning and master history of one work item: the planner's cost and
// time until planning ended, and (once building is over) what the master cost after that. ok is
// false for a work item still planning, or one without a graph or a master.
func (s *Service) commissionSample(w store.Work) (forecast.CommissionSample, bool) {
	end, ok := s.planningEnd(w)
	if !ok {
		return forecast.CommissionSample{}, false
	}
	pieces, _ := s.latestPieces(w)
	mgrs, err := s.Store.WorkSessionsOfRole(w.ID, "manager")
	if err != nil || len(mgrs) == 0 || len(pieces) == 0 {
		return forecast.CommissionSample{}, false
	}
	ids := make([]string, len(mgrs))
	for i, m := range mgrs {
		ids[i] = m.ID
	}
	c := forecast.CommissionSample{Pieces: len(pieces), PlannerRatio: ratioOf(catalogRatio(), mgrs[0].Model), PlanTime: end.Sub(w.CreatedAt)}
	c.PlanMicros, _ = s.Store.SessionsCostMicros(ids, end)
	if est, _ := s.Store.EntriesOfKind(w.ID, KindPlanningEstimate); len(est) > 0 {
		if g, ok := est[0].Data["guess_pieces"].(float64); ok {
			c.Guess = int(g)
		}
	}
	switch w.Phase {
	case PhaseDone, PhaseMerged, PhaseNotMerged:
		if all, err := s.Store.SessionsCostMicros(ids, time.Time{}); err == nil {
			c.MasterMicros = max(all-c.PlanMicros, 0)
		}
	}
	return c, true
}

// maxBuilders is work_max_builders with its default, as the orchestrator applies it.
func (s *Service) maxBuilders() int {
	cfg, err := s.Store.LoadConfig()
	if err != nil {
		return config.Default().MaxBuilders()
	}
	return cfg.MaxBuilders()
}
