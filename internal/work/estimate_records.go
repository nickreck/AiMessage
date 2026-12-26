package work

import (
	"cmp"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nickreck/guild/cloudapi/forecast"
	"github.com/nickreck/guild/cloudapi/wire"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// maxPieceRecords is how many finished pieces EstimateRecords returns (the newest ones), and
// maxCommissionRecords how many commissions.
const (
	maxPieceRecords      = 1000
	maxCommissionRecords = 500
)

// KindPlanningEstimate is the ledger entry with the forecast of the planning phase, written once
// when a commission starts.
const KindPlanningEstimate = "planning_estimate"

// kindPRSize is the size of a commission's pull request when it was merged; the daemon writes it.
const kindPRSize = "pr_size"

var recordKinds = []string{KindPieceStarted, KindPieceDone, KindPieceMerged, KindPieceFailed, KindReviewStarted, KindConsult,
	KindApprovalRequest, KindApproval, KindPhase, KindOwnerQuestion, KindTweakStarted, kindPRSize}

// recordCheckMachine stands in for the machine id when records are checked before they are sent.
const recordCheckMachine = "record-check"

// forecastModels are the forecast models the Guild cloud last served (Forecast), else the shipped
// first cut, with list prices from the pricing catalog. Nothing is fitted on this Mac.
func (s *Service) forecastModels() (forecast.Models, forecast.PriceRatio) {
	if s.Forecast != nil {
		if m, ok := s.Forecast(); ok {
			return m, catalogRatio()
		}
	}
	return forecast.DefaultModels(), catalogRatio()
}

func catalogRatio() forecast.PriceRatio { return factory.RatioFrom(factory.CatalogPrices{}) }

// ratioOf is what model costs against the reference model, or 0 when it is unknown or has no
// price. The catalog prices the empty name as the default model, which a record must not claim.
func ratioOf(ratio forecast.PriceRatio, model string) float64 {
	if model == "" {
		return 0
	}
	r, _ := ratio(model)
	return r
}

// EstimateRecords are the cost records of this Mac's history, for the Guild cloud to fit the
// shared estimate on: the newest maxPieceRecords finished (merged, failed or skipped) pieces and
// the newest maxCommissionRecords commissions whose planning ended, newest first. They hold
// numbers, ids and fixed words only. A work item that cannot be read adds nothing, and a record
// the cloud would refuse is left out; both are logged.
func (s *Service) EstimateRecords() ([]wire.PieceRecord, []wire.CommissionRecord, error) {
	works, err := s.Store.ListWork(true)
	if err != nil {
		return nil, nil, fmt.Errorf("listing the work items: %w", err)
	}
	var pieces []wire.PieceRecord
	var comms []wire.CommissionRecord
	for _, w := range works {
		if len(pieces) >= maxPieceRecords && len(comms) >= maxCommissionRecords {
			break
		}
		l, err := s.readLedger(w)
		if err != nil {
			slog.Warn("estimate records: leaving the work item out until it can be read", "work", w.ID, "error", err)
			continue
		}
		if len(pieces) < maxPieceRecords {
			pieces = append(pieces, l.pieceRecords()...)
		}
		if c, ok := s.commissionRecord(l); ok && len(comms) < maxCommissionRecords {
			comms = append(comms, c)
		}
	}
	slices.SortStableFunc(pieces, func(a, b wire.PieceRecord) int { return b.FinishedAt.Compare(a.FinishedAt) })
	return pieces[:min(len(pieces), maxPieceRecords)], comms, nil
}

// workLedger is what one work item's cost records are built from, read once.
type workLedger struct {
	w        store.Work
	entries  map[string][]store.WorkEntry
	pieces   []factory.Piece
	rows     map[string]store.WorkPiece
	builders map[string][]string
	reviews  map[string][]string
	managers []store.RoleSession
	cost     sessionCost
	usage    map[string]store.SessionTotals
	// commits is what each builder session committed, first the pieces as the first plan that
	// held each graded them.
	commits map[string]store.CommitTotals
	first   map[string]store.WorkPiece
}

// readLedger reads a work item's ledger, sessions and what they cost and used. Any read that
// fails is an error: records with costs or usage missing would read as free and skew the fit.
func (s *Service) readLedger(w store.Work) (workLedger, error) {
	l := workLedger{w: w, entries: map[string][]store.WorkEntry{}}
	for _, kind := range recordKinds {
		es, err := s.Store.EntriesOfKind(w.ID, kind)
		if err != nil {
			return l, fmt.Errorf("reading the %s entries: %w", kind, err)
		}
		l.entries[kind] = es
	}
	l.pieces, l.rows = s.latestPieces(w)
	var err error
	if l.builders, err = s.Store.PieceSessionMap(w.ID); err != nil {
		return l, fmt.Errorf("reading the builders' sessions: %w", err)
	}
	if l.reviews, err = s.Store.ReviewSessionMap(w.ID); err != nil {
		return l, fmt.Errorf("reading the reviewers' sessions: %w", err)
	}
	if l.managers, err = s.Store.WorkSessionsOfRole(w.ID, "manager"); err != nil {
		return l, fmt.Errorf("reading the master's sessions: %w", err)
	}
	ids := l.sessionIDs()
	if l.cost, err = s.Store.CostBySession(ids); err != nil {
		return l, fmt.Errorf("reading what the sessions cost: %w", err)
	}
	if l.usage, err = s.Store.SessionTotals(ids); err != nil {
		return l, fmt.Errorf("reading what the sessions used: %w", err)
	}
	if l.commits, err = s.Store.CommitTotals(l.builderIDs()); err != nil {
		return l, fmt.Errorf("reading what the builders committed: %w", err)
	}
	if l.first, err = s.Store.FirstPieces(w.ID); err != nil {
		return l, fmt.Errorf("reading the pieces as first planned: %w", err)
	}
	return l, nil
}

func (l workLedger) builderIDs() []string {
	var ids []string
	for _, sess := range l.builders {
		ids = append(ids, sess...)
	}
	return ids
}

func (l workLedger) sessionIDs() []string {
	ids := l.managerIDs()
	for _, m := range []map[string][]string{l.builders, l.reviews} {
		for _, sess := range m {
			ids = append(ids, sess...)
		}
	}
	return ids
}

func (l workLedger) managerIDs() []string {
	ids := make([]string, len(l.managers))
	for i, m := range l.managers {
		ids[i] = m.ID
	}
	return ids
}

// latestPieces are the pieces of the newest graph of a work item with their stored rows. Pieces
// that started carry over to every newer graph, so the newest one has all finished pieces.
func (s *Service) latestPieces(w store.Work) ([]factory.Piece, map[string]store.WorkPiece) {
	g, ok, err := s.Store.LatestGraph(w.ID, 0)
	if err != nil || !ok {
		return nil, nil
	}
	var graph factory.Graph
	if err := json.Unmarshal([]byte(g.GraphJSON), &graph); err != nil {
		slog.Warn("estimate records: a stored graph is damaged", "work", w.ID, "error", err)
		return nil, nil
	}
	rows, err := s.Store.Pieces(w.ID, g.Version)
	if err != nil {
		slog.Warn("estimate records: could not read the pieces", "work", w.ID, "error", err)
		return nil, nil
	}
	byID := make(map[string]store.WorkPiece, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}
	return graph.Pieces, byID
}

// storedGrade is the grade breakdown on a piece's row. Rows from before breakdowns were stored
// carry only the final grade.
func storedGrade(row store.WorkPiece) factory.Grade {
	var g factory.Grade
	if row.GradeJSON != "" {
		if err := json.Unmarshal([]byte(row.GradeJSON), &g); err != nil {
			slog.Warn("estimate records: a stored grade is damaged", "work", row.WorkID, "piece", row.ID, "error", err)
		}
	}
	if g.Final == 0 {
		g.Final = row.Grade
	}
	return g
}

func traitsOf(p factory.Piece, row store.WorkPiece) forecast.Traits {
	return factory.TraitsOf(p, storedGrade(row), row.Effort)
}

var finishedStatus = map[string]string{
	store.PieceStatusMerged:  wire.PieceMerged,
	store.PieceStatusFailed:  wire.PieceFailed,
	store.PieceStatusSkipped: wire.PieceSkipped,
}

// pieceIndex is a work item's piece entries by piece id.
type pieceIndex struct {
	firstStart, firstDone, merged, review map[string]store.WorkEntry
	consults, failures                    map[string]int
}

func (l workLedger) pieceIndex() pieceIndex {
	return pieceIndex{firstStart: firstByPiece(l.entries[KindPieceStarted]), firstDone: firstByPiece(l.entries[KindPieceDone]), merged: lastByPiece(l.entries[KindPieceMerged]),
		review: lastByPiece(l.entries[KindReviewStarted]), consults: countByPiece(l.entries[KindConsult]),
		failures: countByPiece(l.entries[KindPieceFailed])}
}

func (l workLedger) pieceRecords() []wire.PieceRecord {
	ix := l.pieceIndex()
	var out []wire.PieceRecord
	for _, p := range l.pieces {
		row := l.rows[p.ID]
		status, ok := finishedStatus[row.Status]
		if !ok {
			continue
		}
		r := l.pieceRecord(ix, p, row, status)
		if cloudTakes(wire.EstimateRecords{Pieces: []wire.PieceRecord{r}}, "work", r.WorkID, "piece", r.PieceID) {
			out = append(out, r)
		}
	}
	return out
}

func (l workLedger) pieceRecord(ix pieceIndex, p factory.Piece, row store.WorkPiece, status string) wire.PieceRecord {
	ratio := catalogRatio()
	g := storedGrade(row)
	t := factory.TraitsOf(p, g, row.Effort)
	reviewer, reviewerEffort := dataStr(ix.review[p.ID].Data, "model"), dataStr(ix.review[p.ID].Data, "effort")
	r := wire.PieceRecord{WorkID: l.w.ID, PieceID: p.ID, Status: status, Kind: clipText(t.Kind),
		Grade: recordGrade(g.Final), ComputedGrade: recordGrade(g.Computed), FloorGrade: recordGrade(g.Floor), GradeMean: finite(g.Mean), Tier: recordGrade(row.Tier),
		Risk: clipText(string(cmp.Or(g.Risk, p.Risk))), Context: clipText(string(cmp.Or(g.Context, p.EstContext))),
		Categories: categoriesOf(t.Categories), TrueFacts: trueFacts(g), Yes: t.Yes, Blast: t.Blast, Specificity: min(finite(t.Specificity), 1),
		ScopeEntries: len(p.Scope), Acceptance: len(p.Acceptance), DependsOn: len(p.DependsOn),
		Builder: clipText(row.Model), BuilderEffort: clipText(row.Effort), Reviewer: clipText(reviewer), ReviewerEffort: clipText(reviewerEffort),
		BuilderRatio: ratioOf(ratio, row.Model), ReviewerRatio: ratioOf(ratio, reviewer),
		EstLowMicros: max(row.EstLowMicros, 0), EstHighMicros: max(row.EstHighMicros, 0),
		BuilderMicros: l.cost.of(l.builders[p.ID]), ReviewerMicros: l.cost.of(l.reviews[p.ID]),
		Attempts: max(row.Attempts, 0), Rejections: max(row.Rejections, 0), ReviewRounds: max(row.ReviewRound, 0),
		MergeAttempts: max(row.MergeAttempts, 0), Consults: ix.consults[p.ID], Failures: ix.failures[p.ID],
		BuilderUsage: l.usageOf(l.builders[p.ID]), ReviewerUsage: l.usageOf(l.reviews[p.ID])}
	r.DurationSec, r.FinishedAt = ix.timing(p.ID, row, status)
	r.BuildSec, r.ReviewSec = ix.phases(p.ID, status)
	c := l.commitsOf(l.builders[p.ID])
	r.DiffAdditions, r.DiffDeletions, r.DiffFiles = c.Additions, c.Deletions, c.Files
	if first, ok := l.first[p.ID]; ok {
		fg := storedGrade(first)
		r.FirstGrade, r.FirstGradeMean = recordGrade(fg.Final), finite(fg.Mean)
	}
	return r
}

// timing is how long a merged piece took from its first start to its merge, and when the piece
// finished: the time on its row, else its merge.
func (ix pieceIndex) timing(id string, row store.WorkPiece, status string) (sec int64, finished time.Time) {
	if m, ok := ix.merged[id]; ok && status == wire.PieceMerged {
		finished = m.At
		if start, ok := ix.firstStart[id]; ok && m.At.After(start.At) {
			sec = int64(m.At.Sub(start.At) / time.Second)
		}
	}
	if row.FinishedAt != nil {
		finished = *row.FinishedAt
	}
	return sec, finished
}

// phases splits a merged piece's time at the first time its builder reported done: build time
// before it, review, merge and waiting after. Both are 0 when a time is missing or out of order.
func (ix pieceIndex) phases(id, status string) (buildSec, reviewSec int64) {
	start, okStart := ix.firstStart[id]
	done, okDone := ix.firstDone[id]
	if okStart && okDone && done.At.After(start.At) {
		buildSec = int64(done.At.Sub(start.At) / time.Second)
	}
	if m, ok := ix.merged[id]; ok && status == wire.PieceMerged && okDone && m.At.After(done.At) {
		reviewSec = int64(m.At.Sub(done.At) / time.Second)
	}
	return buildSec, reviewSec
}

// commitsOf is what the sessions committed together.
func (l workLedger) commitsOf(ids []string) store.CommitTotals {
	var t store.CommitTotals
	for _, id := range uniq(ids) {
		c := l.commits[id]
		t.Additions, t.Deletions, t.Files = t.Additions+c.Additions, t.Deletions+c.Deletions, t.Files+c.Files
	}
	return t
}

// cloudTakes says whether the cloud would take the records, logging what is refused. The agent
// that sends them adds the real machine id.
func cloudTakes(body wire.EstimateRecords, what ...any) bool {
	body.MachineID = recordCheckMachine
	err := wire.CheckEstimateRecords(body)
	if err != nil {
		slog.Warn("estimate records: leaving out a record the cloud would refuse", append(what, "error", err)...)
	}
	return err == nil
}

func (l workLedger) usageOf(ids []string) wire.SessionUsage {
	var t store.SessionTotals
	for _, id := range uniq(ids) {
		t = t.Plus(l.usage[id])
	}
	return wire.SessionUsage{Input: t.Input, Output: t.Output, CacheRead: t.CacheRead, CacheWrite: t.CacheWrite, Requests: t.Requests,
		Turns: t.Turns, ToolCalls: t.ToolCalls, ToolErrors: t.ToolErrors, LinesAdded: t.LinesAdded, LinesRemoved: t.LinesRemoved,
		Compactions: t.Compactions}
}

// categoriesOf keeps the first wire.MaxRecordCategories scores by id that are 1 to 5: the cloud
// refuses any others.
func categoriesOf(cats map[string]int) map[string]int {
	var ids []string
	for id, score := range cats {
		if score >= 1 && score <= 5 {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	out := make(map[string]int, min(len(ids), wire.MaxRecordCategories))
	for _, id := range ids[:min(len(ids), wire.MaxRecordCategories)] {
		out[clipText(id)] = cats[id]
	}
	return out
}

func trueFacts(g factory.Grade) []string {
	out := make([]string, 0, min(len(g.Facts), wire.MaxRecordFacts))
	for _, f := range g.Facts[:min(len(g.Facts), wire.MaxRecordFacts)] {
		out = append(out, clipText(f.ID))
	}
	return out
}

// commissionRecord is false for a work item still planning, one without a graph or a master, and
// one whose planning cost cannot be read.
func (s *Service) commissionRecord(l workLedger) (wire.CommissionRecord, bool) {
	end, ok := l.planningEnd()
	if !ok || len(l.managers) == 0 || len(l.pieces) == 0 {
		return wire.CommissionRecord{}, false
	}
	w, planner := l.w, l.managers[0].Model
	c := wire.CommissionRecord{WorkID: w.ID, Phase: clipText(w.Phase), Finished: finishedPhase(w.Phase),
		Pieces: len(l.pieces), Repos: 1 + len(w.ExtraRepos), Planner: clipText(planner), PlannerRatio: ratioOf(catalogRatio(), planner),
		Autonomy: strconv.Itoa(w.Autonomy), TotalMicros: l.cost.of(l.sessionIDs()), PlanSec: max(int64(end.Sub(w.CreatedAt)/time.Second), 0),
		Consults: len(l.entries[KindConsult]), OwnerQuestions: len(l.entries[KindOwnerQuestion]), TweakRounds: len(l.entries[KindTweakStarted]),
		CreatedAt: w.CreatedAt}
	var err error
	if c.PlanMicros, err = s.Store.SessionsCostMicros(l.managerIDs(), end); err != nil {
		slog.Warn("estimate records: leaving the commission out until what planning cost can be read", "work", w.ID, "error", err)
		return c, false
	}
	for _, row := range l.rows {
		c.ReviewRounds += max(row.ReviewRound, 0)
	}
	pol := ParsePolicy(w.PolicyJSON, w.Autonomy)
	c.DiscoveryDial, c.PlanDetailDial, c.DialArm = pol.Dials.Discovery, pol.Dials.PlanDetail, pol.Experiment
	l.approvedForecast(&c)
	if e := s.PlanningEstimateOf(w.ID); e != nil {
		c.GuessPieces, c.PlanningP50Micros, c.PlanningLowMicros, c.PlanningHighMicros = max(e.Guess, 0), e.P50Micros, e.LowMicros, e.HighMicros
		c.PlanningP50Sec, c.PlanningP85Sec = e.P50Sec, e.P85Sec
	}
	if size := newest(l.entries[kindPRSize]); size != nil {
		c.Additions, c.Deletions, c.ChangedFiles = dataCount(size.Data, "additions"), dataCount(size.Data, "deletions"), dataCount(size.Data, "changed_files")
	}
	if c.Finished {
		c.MasterMicros = max(l.cost.of(l.managerIDs())-c.PlanMicros, 0)
		c.BuildSec = l.buildSec()
		if last := newest(l.entries[KindPhase]); last != nil {
			c.FinishedAt = last.At
		}
	}
	return c, cloudTakes(wire.EstimateRecords{Commissions: []wire.CommissionRecord{c}}, "work", c.WorkID)
}

func finishedPhase(phase string) bool {
	return phase == PhaseDone || phase == PhaseMerged || phase == PhaseNotMerged
}

// approvedForecast reads the newest handoff request: older ones were for plan versions the owner
// did not approve.
func (l workLedger) approvedForecast(c *wire.CommissionRecord) {
	req := newest(handoffs(l.entries[KindApprovalRequest]))
	if req == nil {
		return
	}
	d := req.Data
	c.PlanGrade = recordGrade(dataCount(d, "plan_grade"))
	c.ForecastP50Micros = int64(math.Round(finite(dataNum(d, "estimate_usd")) * 1e6))
	c.ForecastLowMicros, c.ForecastHighMicros = int64(dataCount(d, "estimate_low_micros")), int64(dataCount(d, "estimate_high_micros"))
	c.ForecastP50Sec, c.ForecastP85Sec = int64(dataCount(d, "estimate_p50_sec")), int64(dataCount(d, "estimate_p85_sec"))
	c.ForecastBasis = clipText(dataStr(d, "estimate_time_basis"))
}

// buildSec is from the first approved handoff to the last piece merged, in seconds; 0 when
// either is unknown.
func (l workLedger) buildSec() int64 {
	last := newest(l.entries[KindPieceMerged])
	for _, e := range l.entries[KindApproval] {
		if approved, _ := e.Data["approved"].(bool); approved && e.Data["kind"] == "handoff" && last != nil {
			return max(int64(last.At.Sub(e.At)/time.Second), 0)
		}
	}
	return 0
}

// planningEnd is the first handoff request, else the first move out of planning; ok is false
// while it is still planning.
func (l workLedger) planningEnd() (time.Time, bool) {
	if hs := handoffs(l.entries[KindApprovalRequest]); len(hs) > 0 {
		return hs[0].At, true
	}
	for _, e := range l.entries[KindPhase] {
		if e.Data["from"] == PhasePlanning {
			return e.At, true
		}
	}
	return time.Time{}, false
}

func handoffs(es []store.WorkEntry) []store.WorkEntry {
	var out []store.WorkEntry
	for _, e := range es {
		if e.Data["kind"] == "handoff" {
			out = append(out, e)
		}
	}
	return out
}

// sessionCost is in micro-dollars, by session id.
type sessionCost map[string]int64

func (c sessionCost) of(ids []string) int64 {
	var total int64
	for _, id := range uniq(ids) {
		total += c[id]
	}
	return total
}

func uniq(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// firstByPiece relies on the ledger listing entries oldest first.
func firstByPiece(es []store.WorkEntry) map[string]store.WorkEntry {
	out := map[string]store.WorkEntry{}
	for _, e := range es {
		id := dataStr(e.Data, "piece")
		if _, seen := out[id]; !seen {
			out[id] = e
		}
	}
	return out
}

func lastByPiece(es []store.WorkEntry) map[string]store.WorkEntry {
	out := map[string]store.WorkEntry{}
	for _, e := range es {
		out[dataStr(e.Data, "piece")] = e
	}
	return out
}

func countByPiece(es []store.WorkEntry) map[string]int {
	out := map[string]int{}
	for _, e := range es {
		out[dataStr(e.Data, "piece")]++
	}
	return out
}

func newest(es []store.WorkEntry) *store.WorkEntry {
	if len(es) == 0 {
		return nil
	}
	return &es[len(es)-1]
}

func dataStr(d map[string]any, k string) string {
	v, _ := d[k].(string)
	return v
}

// dataNum takes ints too: entries built in memory have not been through JSON.
func dataNum(d map[string]any, k string) float64 {
	switch v := d[k].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	}
	return 0
}

func dataCount(d map[string]any, k string) int {
	return max(int(finite(dataNum(d, k))), 0)
}

// recordGrade keeps 0 for unknown.
func recordGrade(n int) int { return min(max(n, 0), 5) }

func finite(f float64) float64 {
	if math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return 0
	}
	return f
}

func clipText(s string) string {
	if len(s) <= wire.MaxTelemetryText {
		return s
	}
	return strings.ToValidUTF8(s[:wire.MaxTelemetryText], "")
}

// maxBuilders is work_max_builders with its default, as the orchestrator applies it.
func (s *Service) maxBuilders() int {
	cfg, err := s.Store.LoadConfig()
	if err != nil {
		return config.Default().MaxBuilders()
	}
	return cfg.MaxBuilders()
}
