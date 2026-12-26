package work

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nickreck/guild/cloudapi/forecast"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/pricing"
	"github.com/nickreck/guild/internal/store"
)

// Ledger entry kinds the plan graph adds.
const (
	// KindRouting records how one piece was routed: the inputs, the reason and the assignment.
	KindRouting = "routing"
	// KindPlanGraded records the graded plan: its grade and the total estimated cost range.
	KindPlanGraded = "plan_graded"
)

// RoutingEnv is what routing needs from the world, supplied by the daemon: the configuration in
// force, what is installed and rate limited, the prices and what the work may still spend.
type RoutingEnv struct {
	Config factory.Config
	Avail  factory.Availability
	Prices factory.Prices
	Budget factory.Budget
}

// PieceView is a piece of the stored graph with its grade and routing, as the API shows it.
type PieceView struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Kind  string `json:"kind"`
	// Repo is the project the piece changes: "" for the work item's main one.
	Repo       string   `json:"repo,omitempty"`
	Scope      []string `json:"scope"`
	Acceptance []string `json:"acceptance"`
	DependsOn  []string `json:"depends_on"`
	// Skills are the ids of the skills the piece's builder is given; always an array.
	Skills     []string `json:"skills"`
	Risk       string   `json:"risk"`
	EstContext string   `json:"est_context"`
	// Facts are the planner's answers to the rubric and ReviewRequirements its requirements for the reviewer.
	// Both are empty on a graph from before the fact rubric, which instead carries the old
	// sub-scores and holistic grade it was given (LegacyScores, PlannerGrade).
	Facts              map[string]factory.FactAnswer `json:"facts,omitempty"`
	ReviewRequirements []string                      `json:"review_requirements,omitempty"`
	factory.LegacyScores
	PlannerGrade int    `json:"planner_grade,omitempty"`
	Rationale    string `json:"rationale,omitempty"`
	// Grade is the final grade; GradeDetail shows how it was reached, as stored.
	Grade       int           `json:"grade"`
	GradeDetail factory.Grade `json:"grade_detail"`
	Tier        int           `json:"tier"`
	// Status is planned or blocked (V1b adds the running states).
	Status        string              `json:"status"`
	BlockedReason string              `json:"blocked_reason,omitempty"`
	Model         string              `json:"model,omitempty"`
	Effort        string              `json:"effort,omitempty"`
	EstLowMicros  int64               `json:"est_low_micros"`
	EstHighMicros int64               `json:"est_high_micros"`
	EstLowUSD     float64             `json:"est_low_usd"`
	EstHighUSD    float64             `json:"est_high_usd"`
	Overridden    bool                `json:"overridden,omitempty"`
	Assignment    *factory.Assignment `json:"assignment,omitempty"`
	// Lifecycle (V1b): the builder session, its branch and worktree, the attempts and escalations
	// so far, what the builders cost (filled in by the daemon from usage) and the merge.
	Session       string `json:"session,omitempty"`
	Branch        string `json:"branch,omitempty"`
	Worktree      string `json:"worktree,omitempty"`
	Attempts      int    `json:"attempts"`
	Escalations   int    `json:"escalations"`
	Rejections    int    `json:"rejections"`
	MergeAttempts int    `json:"merge_attempts"`
	// ReviewRound is how many reviews were asked for; ReviewerSession is the piece's reviewer and
	// Review its newest submitted review.
	ReviewRound     int          `json:"review_round"`
	ReviewerSession string       `json:"reviewer_session,omitempty"`
	Review          *ReviewBrief `json:"review,omitempty"`
	// Reviewer is the model the piece's reviewer runs on, who chose it and why, from when it
	// started; nil before then. A reviewer from before the choice was recorded has only the model.
	Reviewer   *factory.ReviewerChoice `json:"reviewer,omitempty"`
	CostMicros int64                   `json:"cost_micros"`
	CostUSD    float64                 `json:"cost_usd"`
	MergedSHA  string                  `json:"merged_sha,omitempty"`
	FailReason string                  `json:"fail_reason,omitempty"`
	StartedAt  *time.Time              `json:"started_at,omitempty"`
	FinishedAt *time.Time              `json:"finished_at,omitempty"`
}

// ReviewBrief is a piece's newest review: GET /v1/work/{id}/pieces/{piece}/reviews has them all.
type ReviewBrief struct {
	Round    int               `json:"round"`
	Verdict  string            `json:"verdict"`
	Findings []factory.Finding `json:"findings"`
	Summary  string            `json:"summary,omitempty"`
}

// GraphView is a stored plan graph with its routing: GET /v1/work/{id}/graph and the graph of
// GET /v1/work/{id}.
type GraphView struct {
	// Version is the plan version the graph belongs to; PlanVersion is the newest plan version.
	Version     int `json:"version"`
	PlanVersion int `json:"plan_version"`
	// RubricVersion is the rubric the graph was graded with; 0 is the old five sub-scores.
	// RubricHash identifies the rubrics of the work item it was graded with (empty on a graph
	// from before rubrics were recorded).
	RubricVersion int    `json:"rubric_version"`
	RubricHash    string `json:"rubric_hash,omitempty"`
	// Stale is true when the plan has been revised since the graph was submitted.
	Stale            bool     `json:"stale,omitempty"`
	PlanGrade        int      `json:"plan_grade"`
	PlanGradeReasons []string `json:"plan_grade_reasons,omitempty"`
	MaxPieceGrade    int      `json:"max_piece_grade"`
	// EstLowMicros and EstHighMicros are the range of what building the graph costs: its builders,
	// their reviewers and the master after planning (Forecast). Without a forecast (a model with no
	// price) they are the sums of the pieces' routing estimates, which count builders only.
	EstLowMicros  int64   `json:"est_low_micros"`
	EstHighMicros int64   `json:"est_high_micros"`
	EstLowUSD     float64 `json:"est_low_usd"`
	EstHighUSD    float64 `json:"est_high_usd"`
	// EstUSD is the likely cost (p50) of the forecast; 0 without one.
	EstUSD float64 `json:"est_usd,omitempty"`
	// Forecast is the cost forecast with its split and the plan's specificity; absent without one.
	Forecast *forecast.CostForecast `json:"forecast,omitempty"`
	// EstP50Sec and EstP85Sec are how long building and reviewing what is left of the graph is
	// likely (p50) and at the latest expected (p85) to take, in seconds, counting from approval
	// (or from now once building has started); EstTimeBasis is "history" (fitted in the Guild cloud
	// on recorded pieces) or "defaults" (the shipped first cut). All are zero or empty once every piece
	// is finished.
	EstP50Sec    int64       `json:"estimate_p50_sec"`
	EstP85Sec    int64       `json:"estimate_p85_sec"`
	EstTimeBasis string      `json:"estimate_time_basis,omitempty"`
	Blocked      int         `json:"blocked"`
	CreatedAt    time.Time   `json:"created_at"`
	Pieces       []PieceView `json:"pieces"`
}

// pricingProbe is the usage a model is priced with to find out whether it has a price at all.
var pricingProbe = pricing.UsageBreakdown{Input: 1000}

func usdOf(micros int64) float64 { return float64(micros) / 1e6 }

// Graph is the newest stored graph of a work item with its pieces, or nil when the planner has
// not submitted one.
func (s *Service) Graph(workID string) (*GraphView, error) {
	w, err := s.Store.GetWork(workID)
	if err != nil {
		return nil, err
	}
	return s.graphView(w, 0)
}

// GraphReads is a work item's newest stored graph and the graph it executes (see ExecGraph), read
// together so that a stored graph that is both is loaded once. Each keeps its own error, as when
// the two are read apart.
type GraphReads struct {
	work      store.Work
	latest    store.WorkGraph
	hasLatest bool
	latestErr error
	exec      *ExecGraph
	execErr   error
}

// ReadGraphs reads the newest and the executed graph of w.
func (s *Service) ReadGraphs(w store.Work) GraphReads {
	r := GraphReads{work: w}
	r.latest, r.hasLatest, r.latestErr = s.Store.LatestGraph(w.ID, 0)
	switch {
	case !executesGraph(w):
	case r.latestErr != nil:
		r.exec, r.execErr = s.ExecGraph(w)
	case !r.hasLatest: // no graph is stored, so none is executed
	case r.latest.Version <= w.ApprovedVersion:
		r.exec, r.execErr = s.execGraphOf(w, r.latest)
	default:
		r.exec, r.execErr = s.ExecGraph(w)
	}
	return r
}

// PieceRows is what Service.PieceRows returns: every piece of the executed graph.
func (r GraphReads) PieceRows() ([]store.WorkPiece, error) {
	if r.exec == nil {
		return nil, r.execErr
	}
	return r.exec.Rows, nil
}

// PlanGrade is the newest graph's plan grade, 0 when there is none or it cannot be read.
func (r GraphReads) PlanGrade() int {
	if r.latestErr != nil || !r.hasLatest {
		return 0
	}
	return r.latest.PlanGrade
}

// GraphOf is what Graph returns for the work item r was read for, without reading its newest
// graph again.
func (s *Service) GraphOf(r GraphReads) (*GraphView, error) {
	if r.latestErr != nil || !r.hasLatest {
		return nil, r.latestErr
	}
	if r.exec != nil && r.exec.Version == r.latest.Version {
		return s.viewOf(r.work, r.latest, r.exec.Graph, r.exec.Rows), nil
	}
	graph, rows, err := s.loadGraph(r.work, r.latest)
	if err != nil {
		return nil, err
	}
	return s.viewOf(r.work, r.latest, graph, rows), nil
}

// graphView builds the view of the newest graph at or below maxVersion (0 means any).
func (s *Service) graphView(w store.Work, maxVersion int) (*GraphView, error) {
	g, ok, err := s.Store.LatestGraph(w.ID, maxVersion)
	if err != nil || !ok {
		return nil, err
	}
	graph, rows, err := s.loadGraph(w, g)
	if err != nil {
		return nil, err
	}
	return s.viewOf(w, g, graph, rows), nil
}

// viewOf builds the view of the stored graph g, decoded as graph, whose pieces are rows.
func (s *Service) viewOf(w store.Work, g store.WorkGraph, graph factory.Graph, rows []store.WorkPiece) *GraphView {
	byID := map[string]store.WorkPiece{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	v := &GraphView{RubricVersion: graph.RubricVersion, RubricHash: graph.RubricHash, Version: g.Version, PlanVersion: w.PlanVersion, Stale: g.Version < w.PlanVersion, PlanGrade: g.PlanGrade, CreatedAt: g.CreatedAt, Pieces: []PieceView{}}
	final := make([]int, 0, len(graph.Pieces))
	unfinished := false
	finished := map[string]bool{}
	latest := s.latestReviews(w.ID)
	reviewers := s.reviewerChoices(w.ID)
	for _, p := range graph.Pieces {
		row := byID[p.ID]
		pv := PieceView{ID: p.ID, Title: p.Title, Kind: string(p.Kind), Repo: p.Repo, Scope: nonNil(p.Scope), Acceptance: nonNil(p.Acceptance), DependsOn: nonNil(p.DependsOn), Skills: nonNil(p.Skills),
			Risk: string(p.Risk), EstContext: string(p.EstContext), Facts: p.Facts, ReviewRequirements: nonNil(p.Review), LegacyScores: p.LegacyScores, PlannerGrade: p.Grade, Rationale: p.Rationale,
			Grade: row.Grade, Tier: row.Tier, Status: row.Status, BlockedReason: row.BlockedReason, Model: row.Model, Effort: row.Effort,
			EstLowMicros: row.EstLowMicros, EstHighMicros: row.EstHighMicros, EstLowUSD: usdOf(row.EstLowMicros), EstHighUSD: usdOf(row.EstHighMicros),
			Overridden: row.Overridden, Session: row.SessionID, Branch: row.Branch, Worktree: row.Worktree, Attempts: row.Attempts, Escalations: row.Escalations,
			Rejections: row.Rejections, MergeAttempts: row.MergeAttempts, MergedSHA: row.MergedSHA, FailReason: row.FailReason, StartedAt: row.StartedAt, FinishedAt: row.FinishedAt}
		_ = json.Unmarshal([]byte(row.GradeJSON), &pv.GradeDetail)
		pv.ReviewRound, pv.ReviewerSession = row.ReviewRound, row.ReviewerSession
		if c, ok := reviewers[row.ReviewerSession]; ok && row.ReviewerSession != "" {
			pv.Reviewer = &c
		}
		if rv, ok := latest[p.ID]; ok {
			pv.Review = &ReviewBrief{Round: rv.Round, Verdict: rv.Verdict, Findings: rv.Findings, Summary: rv.Summary}
		}
		if row.AssignmentJSON != "" {
			var a factory.Assignment
			if json.Unmarshal([]byte(row.AssignmentJSON), &a) == nil {
				pv.Assignment = &a
			}
		}
		final = append(final, row.Grade)
		v.EstLowMicros += row.EstLowMicros
		v.EstHighMicros += row.EstHighMicros
		if row.Status == store.PieceStatusBlocked {
			v.Blocked++
		}
		unfinished = unfinished || !factory.Done(row.Status) && row.Status != store.PieceStatusFailed
		finished[p.ID] = factory.Done(row.Status)
		v.Pieces = append(v.Pieces, pv)
	}
	plan := factory.GradePlan(graph, final)
	v.PlanGradeReasons, v.MaxPieceGrade = plan.Reasons, plan.Max
	if unfinished { // reading the history costs a pass over the ledger, so a finished graph skips it
		s.forecast(w, graph, byID, final, finished, v)
	}
	v.EstLowUSD, v.EstHighUSD = usdOf(v.EstLowMicros), usdOf(v.EstHighMicros)
	return v
}

// forecast puts the cost and time forecast of a graph into its view: the cost of building all its
// pieces, and the time what is left of it takes.
func (s *Service) forecast(w store.Work, graph factory.Graph, rows map[string]store.WorkPiece, final []int, finished map[string]bool, v *GraphView) {
	models, ratio := s.forecastModels()
	reviewer, master := config.DefaultReviewerModel, ""
	if cfg, err := s.Store.LoadConfig(); err == nil {
		master = cfg.PlannerModel()
	}
	if mgrs, err := s.Store.WorkSessionsOfRole(w.ID, "manager"); err == nil && len(mgrs) > 0 && mgrs[0].Model != "" {
		master = mgrs[0].Model
	}
	traits := make([]forecast.Traits, len(graph.Pieces))
	planned := make([]forecast.PlannedPiece, len(graph.Pieces))
	for i, p := range graph.Pieces {
		row := rows[p.ID]
		traits[i] = traitsOf(p, row)
		planned[i] = forecast.PlannedPiece{Traits: traits[i], Builder: row.Model, Reviewer: cmp.Or(p.ReviewerModel, reviewer)}
	}
	if fc, ok := forecast.ForecastCost(models, planned, master, ratio); ok {
		v.Forecast = &fc
		v.EstLowMicros, v.EstHighMicros, v.EstUSD = fc.LowMicros, fc.HighMicros, usdOf(fc.P50Micros)
	}
	p50, p85 := forecast.PieceTimes(models.Duration, traits)
	d := factory.EstimateDuration(graph, final, finished, p50, p85, models.Duration.Basis, s.maxBuilders())
	v.EstP50Sec, v.EstP85Sec, v.EstTimeBasis = int64(d.P50/time.Second), int64(d.P85/time.Second), d.Basis
}

// reviewerChoices are the models the work item's reviewers run on, by reviewer session, from their
// review_started entries.
func (s *Service) reviewerChoices(workID string) map[string]factory.ReviewerChoice {
	es, _ := s.Store.EntriesOfKind(workID, KindReviewStarted)
	out := map[string]factory.ReviewerChoice{}
	for _, e := range es {
		sess, _ := e.Data["session"].(string)
		c := factory.ReviewerChoice{}
		c.Model, _ = e.Data["model"].(string)
		c.By, _ = e.Data["model_by"].(string)
		c.Reason, _ = e.Data["model_reason"].(string)
		out[sess] = c
	}
	return out
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// estimateData is what an approval request carries so the owner sees the cost before approving.
func estimateData(v *GraphView) map[string]any {
	return map[string]any{
		"estimate_low_usd": v.EstLowUSD, "estimate_high_usd": v.EstHighUSD,
		"estimate_low_micros": v.EstLowMicros, "estimate_high_micros": v.EstHighMicros, "estimate_usd": v.EstUSD,
		"estimate_p50_sec": v.EstP50Sec, "estimate_p85_sec": v.EstP85Sec, "estimate_time_basis": v.EstTimeBasis,
		"plan_grade": v.PlanGrade, "pieces": len(v.Pieces), "blocked_pieces": v.Blocked,
	}
}

// graphEstimate is the estimate data of the graph stored for exactly this plan version, or nil.
func (s *Service) graphEstimate(w store.Work, version int) map[string]any {
	g, ok, _ := s.Store.GetGraph(w.ID, version)
	if !ok {
		return nil
	}
	v, err := s.graphView(w, g.Version)
	if err != nil || v == nil || v.Version != version {
		return nil
	}
	return estimateData(v)
}

// refreshApprovalEstimate puts the current estimate into the open handoff approval request of a
// plan version, so a graph submitted after submit_plan (or an override) still shows its cost.
func (s *Service) refreshApprovalEstimate(w store.Work, version int) {
	est := s.graphEstimate(w, version)
	if est == nil {
		return
	}
	items, _ := s.Store.OwnerItems(w.ID)
	refs, _ := s.planSkills(w, version)
	if refs == nil {
		refs = []SkillRef{}
	}
	for _, it := range items {
		if it.Kind != KindApprovalRequest || it.Data["kind"] != "handoff" {
			continue
		}
		if v, _ := it.Data["version"].(float64); int(v) == version {
			_ = s.Store.MergeEntryData(it.ID, est)
			if had, _ := it.Data["skills"].([]any); len(had) > 0 || len(refs) > 0 {
				_ = s.Store.MergeEntryData(it.ID, map[string]any{"skills": refs})
			}
		}
	}
}

func (s *Service) routingEnv(w store.Work) (RoutingEnv, error) {
	if s.Routing == nil {
		return RoutingEnv{}, errors.New("routing is not available on this daemon")
	}
	return s.Routing(w), nil
}

// graphPlanVersion is the plan version a graph submitted now belongs to: the proposed revision if
// one waits, else the current plan.
func (s *Service) graphPlanVersion(workID string) (int, error) {
	if p, ok, _ := s.Store.PlanInState(workID, store.PlanProposed); ok {
		return p.Version, nil
	}
	if p, ok, _ := s.Store.PlanInState(workID, store.PlanCurrent); ok {
		return p.Version, nil
	}
	return 0, errors.New("there is no plan yet: write it with update_plan first, then slice it")
}

func shortHash(parts ...[]byte) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write(p)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// routePieces grades and routes every piece of a valid graph, respecting the owner's overrides.
func (s *Service) routePieces(w store.Work, g *factory.Graph, env RoutingEnv) ([]factory.Grade, factory.PlanGradeResult, []factory.Assignment, error) {
	workID := w.ID
	// Grading uses the rubrics recorded on the work item, never the settings of now.
	rub := RubricsOf(w)
	skills := s.allowedSkills(w)
	used := map[string]bool{}
	for _, p := range g.Pieces {
		for _, id := range p.Skills {
			used[id] = true
		}
	}
	warnIgnoredRisk(w.ID, skills, used, rub.Grading)
	grades, plan := factory.GradeGraphWith(*g, rub.Grading, sensitiveByRepo(w), skillRiskOf(skills))
	// Risk and context are derived from the graded facts; they are stored with the graph, with the
	// version and hash of the rubrics they were graded with.
	g.RubricVersion, g.RubricHash = factory.RubricVersion, RubricHashOf(w)
	for i := range g.Pieces {
		g.Pieces[i].Risk, g.Pieces[i].EstContext = grades[i].Risk, grades[i].Context
	}
	overrides, err := s.Store.PieceOverrides(workID)
	if err != nil {
		return nil, plan, nil, err
	}
	out := make([]factory.Assignment, len(g.Pieces))
	for i, p := range g.Pieces {
		req, est := factory.RequestOf(p, grades[i].Final), s.PieceEstimator(p, grades[i], env)
		if o, ok := overrides[p.ID]; ok {
			out[i] = factory.Override(req, o.Model, o.Effort, est, env.Avail)
			continue
		}
		out[i] = factory.RouteChosen(req, factory.PreferenceOf(p), est, env.Avail, env.Budget)
	}
	return grades, plan, out, nil
}

// PieceEstimator prices building piece p of grade g: the forecast builder model on the piece's
// traits, with the token table as the fallback for a builder the forecast has no price for.
func (s *Service) PieceEstimator(p factory.Piece, g factory.Grade, env RoutingEnv) factory.CostEstimator {
	models, ratio := s.forecastModels()
	return factory.ForecastEstimator{Models: models, Traits: factory.TraitsOf(p, g, ""), Ratio: ratio,
		Fallback: factory.TableEstimator{Request: factory.RequestOf(p, g.Final), Estimates: env.Config.Estimates, Prices: env.Prices}}
}

func pieceRow(workID string, version int, p factory.Piece, gr factory.Grade, a factory.Assignment) (store.WorkPiece, error) {
	aj, err := json.Marshal(a)
	if err != nil {
		return store.WorkPiece{}, err
	}
	gj, err := json.Marshal(gr)
	if err != nil {
		return store.WorkPiece{}, err
	}
	row := store.WorkPiece{WorkID: workID, ID: p.ID, Version: version, Repo: p.Repo, Kind: string(p.Kind), Grade: gr.Final, Tier: a.Tier, Model: a.Model, Effort: a.Effort,
		EstLowMicros: a.EstLowMicros, EstHighMicros: a.EstHighMicros, Status: store.PieceStatusPlanned, Overridden: a.Overridden,
		AssignmentJSON: string(aj), GradeJSON: string(gj)}
	if a.Blocked() {
		row.Status, row.BlockedReason = store.PieceStatusBlocked, a.Reason
	}
	return row, nil
}

func routingEntryData(version int, p factory.Piece, gr factory.Grade, a factory.Assignment) map[string]any {
	return map[string]any{
		"piece": p.ID, "title": p.Title, "version": version, "kind": string(p.Kind),
		"inputs": map[string]any{"kind": string(a.Request.Kind), "grade": a.Request.Grade, "risk": string(a.Request.Risk), "context": string(a.Request.Context),
			"computed_grade": gr.Computed, "floor": gr.Floor, "mean": gr.Mean},
		"grade": gr.Final, "tier": a.Tier, "tier_steps": a.TierSteps, "status": a.Status,
		"model": a.Model, "effort": a.Effort, "tool": a.Tool, "overridden": a.Overridden,
		"est_low_micros": a.EstLowMicros, "est_high_micros": a.EstHighMicros,
		"est_low_usd": usdOf(a.EstLowMicros), "est_high_usd": usdOf(a.EstHighMicros),
		"reason": a.Reason, "considered": a.Considered, "assignment": a, "grade_detail": gr,
	}
}

func routingTitle(p factory.Piece, a factory.Assignment) string {
	if a.Blocked() {
		return fmt.Sprintf("Piece %s blocked at tier %d", p.ID, a.Tier)
	}
	return fmt.Sprintf("Piece %s: %s/%s (tier %d)", p.ID, a.Model, orDefault(a.Effort, "default"), a.Tier)
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// submitPlanGraph validates, grades and routes a graph and stores it against the plan version. The
// owner's estimating and routing scripts run first, without the work item's lock (they may take
// minutes); the graph is then graded, routed and stored under the lock.
func (s *Service) submitPlanGraph(workID string, args map[string]any) (any, error) {
	if err := s.prPhaseGuard(workID, "submit_plan_graph"); err != nil {
		return nil, err
	}
	graph, w, err := s.parseGraphArgs(workID, args)
	if err != nil {
		return nil, err
	}
	failed := s.runGraphScripts(w, &graph)
	defer s.lock(workID)()
	if err := s.prPhaseGuard(workID, "submit_plan_graph"); err != nil { // the work moved on while they ran
		return nil, err
	}
	return s.storePlanGraph(workID, graph, failed)
}

// parseGraphArgs reads the graph of a submit_plan_graph call and validates it against the work
// item's rubrics and skills. It changes nothing.
func (s *Service) parseGraphArgs(workID string, args map[string]any) (factory.Graph, store.Work, error) {
	w, err := s.open(workID)
	if err != nil {
		return factory.Graph{}, w, err
	}
	if _, err := s.routingEnv(w); err != nil { // without routing nothing can be stored: say so first
		return factory.Graph{}, w, err
	}
	raw := args["graph"]
	if raw == nil {
		if _, ok := args["pieces"]; ok {
			raw = map[string]any{"pieces": args["pieces"]}
		}
	}
	if raw == nil {
		return factory.Graph{}, w, errors.New("graph is required: {\"pieces\": [...]}")
	}
	if text, ok := raw.(string); ok { // some clients send the object as a JSON string
		var decoded any
		if json.Unmarshal([]byte(text), &decoded) == nil {
			raw = decoded
		}
	}
	rawJSON, err := json.Marshal(raw)
	if err != nil {
		return factory.Graph{}, w, fmt.Errorf("graph is not valid JSON: %w", err)
	}
	graph, errs := factory.ParseGraph(rawJSON)
	if len(errs) == 0 {
		mainRepoAsEmpty(&graph, w)
		errs = factory.Validate(graph, RubricsOf(w).Grading)
		errs = append(errs, factory.ValidateRepos(graph, w.Repo, extraRepoNames(w))...)
		errs = append(errs, factory.ValidateSkills(graph, skillIDs(s.allowedSkills(w)))...)
	}
	if len(errs) > 0 {
		return factory.Graph{}, w, fmt.Errorf("the graph was not stored; fix these %d problem(s) and submit it again:\n- %s", len(errs), strings.Join(errs, "\n- "))
	}
	return graph, w, nil
}

// mainRepoAsEmpty clears the repo of every piece that names the work item's main project, so a
// piece of the main project always reads "" as the store records it.
func mainRepoAsEmpty(g *factory.Graph, w store.Work) {
	for i := range g.Pieces {
		if g.Pieces[i].Repo == w.Repo {
			g.Pieces[i].Repo = ""
		}
	}
}

// extraRepoNames are the work item's projects other than its main one, as pieces name them.
// PieceRepoNames are every project of a work item as pieces name them: "" for the primary one, then
// each extra project's name, in the work item's order.
func PieceRepoNames(w store.Work) []string {
	return append([]string{""}, extraRepoNames(w)...)
}

func extraRepoNames(w store.Work) []string {
	names := make([]string, len(w.ExtraRepos))
	for i, r := range w.ExtraRepos {
		names[i] = r.Repo
	}
	return names
}

// storePlanGraph grades, routes and stores a valid graph whose scripts ran (failed are those that
// failed). The caller holds the work item's lock.
func (s *Service) storePlanGraph(workID string, graph factory.Graph, failed []scriptFailure) (any, error) {
	w, err := s.open(workID)
	if err != nil {
		return nil, err
	}
	env, err := s.routingEnv(w)
	if err != nil {
		return nil, err
	}
	allowed := s.allowedSkills(w)
	version, err := s.graphPlanVersion(workID)
	if err != nil {
		return nil, err
	}
	// After handoff a graph for the approved plan changes what is built: it follows the same
	// gate as a plan revision, so one the policy makes the owner approve needs a new plan version.
	if w.ApprovedVersion > 0 && version <= w.ApprovedVersion {
		if _, has, _ := s.Store.GetGraph(workID, version); has && ParsePolicy(w.PolicyJSON, w.Autonomy).Disposition(ClassPlanRevision) == Ask {
			return nil, conflict("the plan was handed off with its graph and the policy makes the owner approve plan revisions: revise the plan with update_plan (the owner approves it), then submit the graph for the new version")
		}
	}
	// A graph that adds access after the plan was handed off must not slip past the owner.
	if w.ApprovedVersion > 0 && version <= w.ApprovedVersion && ParsePolicy(w.PolicyJSON, w.Autonomy).Disposition(ClassRisky) == Ask {
		had := map[string]bool{}
		oldRefs, _ := s.planSkills(w, version)
		for _, r := range oldRefs {
			had[r.ID] = true
		}
		var added []string
		for _, r := range graphSkillRefs(graph, skillByID(allowed)) {
			if !r.ReadOnly && !had[r.ID] {
				added = append(added, r.Name)
			}
		}
		if len(added) > 0 {
			return nil, conflict("the plan was already handed off and this graph gives builders access to more than the approved one (%s): revise the plan with update_plan (the owner approves it), then submit the graph for the new version", strings.Join(added, ", "))
		}
	}
	grades, plan, assignments, err := s.routePieces(w, &graph, env)
	if err != nil {
		return nil, err
	}
	graphJSON, _ := json.Marshal(graph)
	rows := make([]store.WorkPiece, len(graph.Pieces))
	for i, p := range graph.Pieces {
		if rows[i], err = pieceRow(workID, version, p, grades[i], assignments[i]); err != nil {
			return nil, err
		}
	}
	// A new graph version replaces the one that executes. Pieces that already started carry over to
	// it (see activateGraphLocked), so the new graph must still contain them: a revision cannot make
	// started work disappear.
	if gx, _ := s.ExecGraph(w); gx != nil && version > gx.Version {
		repoOf := map[string]string{}
		for _, p := range graph.Pieces {
			repoOf[p.ID] = p.Repo
		}
		var dropped, moved []string
		for _, r := range gx.Rows {
			if !store.HasLifecycle(r) {
				continue
			}
			repo, kept := repoOf[r.ID]
			switch {
			case !kept:
				dropped = append(dropped, fmt.Sprintf("%s (%s)", r.ID, r.Status))
			case repo != r.Repo:
				moved = append(moved, r.ID)
			}
		}
		if len(dropped) > 0 {
			return nil, conflict("the graph leaves out pieces that already started: %s. Keep them in the graph under the same id; only pieces that have not started can be removed", strings.Join(dropped, ", "))
		}
		if len(moved) > 0 {
			return nil, conflict("the graph moves pieces that already started to another project: %s. A started piece keeps its repo; add a new piece for the other project", strings.Join(moved, ", "))
		}
	}
	routed, _ := json.Marshal(rows)
	hash := shortHash(graphJSON, routed)
	same := s.sameAsStored(workID, version, string(graphJSON), rows)
	if !same {
		if have, _ := s.Store.Pieces(workID, version); len(have) > 0 {
			for _, h := range have {
				switch h.Status {
				case store.PieceStatusBuilding, store.PieceStatusReviewing, store.PieceStatusVerifying, store.PieceStatusMerged, store.PieceStatusFailed, store.PieceStatusSkipped:
					return nil, conflict("piece %q of this graph is already %s: a graph that is being built is not replaced; revise the plan and slice it again for the new version", h.ID, h.Status)
				}
			}
		}
		if err := s.Store.SaveGraph(store.WorkGraph{WorkID: workID, Version: version, GraphJSON: string(graphJSON), PlanGrade: plan.Grade}, rows); err != nil {
			return nil, err
		}
		if version <= w.ApprovedVersion { // this graph runs from now on: it takes over what the earlier one did
			if err := s.activateGraphLocked(w, version); err != nil {
				return nil, err
			}
		}
	}
	view, err := s.graphView(w, version)
	if err != nil || view == nil {
		return nil, fmt.Errorf("the graph was stored but could not be read back: %v", err)
	}
	// The ledger: one routing entry per piece and the graded plan. Keys include a hash of the graph
	// and its routing, so a graph that is routed the same again writes nothing new.
	created := false
	if !same {
		for i, p := range graph.Pieces {
			a := assignments[i]
			_, c, err := s.appendEntry(w, store.WorkEntry{Kind: KindRouting, FromRole: RoleSystem, ToRole: RoleOwner, Title: routingTitle(p, a), Body: a.Reason,
				Data: routingEntryData(version, p, grades[i], a), IdemKey: key(workID, "graph:"+hash+":"+p.ID, "")})
			if err != nil {
				return nil, err
			}
			created = created || c
		}
		gradedData := estimateData(view)
		gradedData["version"], gradedData["max_piece_grade"], gradedData["reasons"] = version, plan.Max, plan.Reasons
		gradedData["hash"] = hash
		_, c, err := s.appendEntry(w, store.WorkEntry{Kind: KindPlanGraded, FromRole: RoleSystem, ToRole: RoleOwner,
			Title: fmt.Sprintf("Plan graded %d of 5", plan.Grade),
			Body:  fmt.Sprintf("%d piece(s), estimated %s to %s.", len(view.Pieces), USDText(view.EstLowMicros), USDText(view.EstHighMicros)),
			Data:  gradedData, IdemKey: key(workID, "graded:"+hash, "")})
		if err != nil {
			return nil, err
		}
		created = created || c
	}
	s.recordScriptFailures(w, version, hash, failed)
	s.syncBlockedQuestions(w, version, graph, assignments)
	s.refreshApprovalEstimate(w, version)
	if !same {
		s.changed(workID)
		s.overlapScanSoon(workID)
	}
	reply := map[string]any{"status": "stored", "version": version, "plan_grade": plan.Grade, "max_piece_grade": plan.Max,
		"estimate_low_usd": view.EstLowUSD, "estimate_high_usd": view.EstHighUSD, "estimate_usd": view.EstUSD,
		"estimate_p50_sec": view.EstP50Sec, "estimate_p85_sec": view.EstP85Sec, "estimate_time_basis": view.EstTimeBasis, "blocked": view.Blocked, "unchanged": same}
	if len(plan.Reasons) > 0 {
		reply["plan_grade_reasons"] = plan.Reasons
	}
	pieces := make([]map[string]any, 0, len(view.Pieces))
	for _, pv := range view.Pieces {
		pieces = append(pieces, map[string]any{"id": pv.ID, "grade": pv.Grade, "tier": pv.Tier, "status": pv.Status, "model": pv.Model, "effort": pv.Effort,
			"est_low_usd": pv.EstLowUSD, "est_high_usd": pv.EstHighUSD})
	}
	reply["pieces"] = pieces
	switch {
	case view.Blocked > 0:
		reply["note"] = "Some pieces could not be routed (see blocked_reason in get_work_state); the owner was asked. Code chooses models, never you."
	case same:
		reply["note"] = "This graph was already stored; nothing changed."
	default:
		reply["note"] = "Stored and routed. If the plan is ready, call submit_plan: the owner sees the estimated cost and time when they approve."
	}
	if len(failed) > 0 {
		reply["note"] = reply["note"].(string) + scriptFailureNote(failed)
		names := make([]string, len(failed))
		for i, f := range failed {
			names[i] = f.use + "/" + f.script
		}
		reply["failed_scripts"] = names
	}
	return reply, nil
}

// sameAsStored reports whether the graph and its routing are what is stored for the version.
func (s *Service) sameAsStored(workID string, version int, graphJSON string, rows []store.WorkPiece) bool {
	old, ok, _ := s.Store.GetGraph(workID, version)
	if !ok || old.GraphJSON != graphJSON {
		return false
	}
	have, err := s.Store.Pieces(workID, version)
	if err != nil || len(have) != len(rows) {
		return false
	}
	for i, r := range rows {
		h := have[i]
		if h.ID != r.ID || h.AssignmentJSON != r.AssignmentJSON || h.GradeJSON != r.GradeJSON || h.Overridden != r.Overridden {
			return false
		}
	}
	return true
}

// syncBlockedQuestions asks the owner about each blocked piece (once) and withdraws the questions
// of pieces that route now.
func (s *Service) syncBlockedQuestions(w store.Work, version int, g factory.Graph, as []factory.Assignment) {
	blocked := map[string]factory.Assignment{}
	for i, p := range g.Pieces {
		if as[i].Blocked() {
			blocked[p.ID] = as[i]
		}
	}
	items, _ := s.Store.OwnerItems(w.ID)
	for _, it := range items {
		if it.Kind == KindOwnerQuestion && it.Data["kind"] == "piece_blocked" {
			if id, _ := it.Data["piece"].(string); blocked[id].Status == "" {
				_, _ = s.Store.ResolveEntry(it.ID, s.now())
			}
		}
	}
	for _, p := range g.Pieces {
		a, ok := blocked[p.ID]
		if !ok {
			continue
		}
		q := fmt.Sprintf("Piece %q (%s) cannot be given a builder: %s", p.ID, p.Title, a.Reason)
		s.note(w, store.WorkEntry{Kind: KindOwnerQuestion, FromRole: RoleSystem, ToRole: RoleOwner, Title: store.Excerpt(q, 140), Body: q,
			Data: map[string]any{"kind": "piece_blocked", "piece": p.ID, "version": version, "reason": a.Reason, "context": q,
				"questions": []any{map[string]any{"question": fmt.Sprintf("How should piece %q proceed?", p.ID), "header": "Decision",
					"options": []any{map[string]any{"label": "I will choose a model for it", "description": "Pick one on the piece; routing respects your choice."},
						map[string]any{"label": "Wait until a model is available"}}}}},
			IdemKey: key(w.ID, fmt.Sprintf("blocked:v%d:%s:%s", version, p.ID, shortHash([]byte(a.Reason))), "")})
	}
}

// RoutePiece records the owner's choice of model and effort for a piece of the newest graph. The
// choice stands whenever the graph is routed again.
func (s *Service) RoutePiece(workID, pieceID, model, effort string) (*GraphView, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return nil, err
	}
	env, err := s.routingEnv(w)
	if err != nil {
		return nil, err
	}
	model, effort = strings.TrimSpace(model), strings.TrimSpace(effort)
	switch {
	case model == "":
		return nil, fmt.Errorf("%w: model is required", ErrBadRequest)
	case !factory.ValidEffort(effort):
		return nil, fmt.Errorf("%w: effort %q is not one of %s", ErrBadRequest, effort, strings.Join(factory.Efforts, ", "))
	}
	if _, ok := env.Prices.Cost(model, pricingProbe, 1); !ok {
		return nil, fmt.Errorf("%w: unknown model %q (no price is known for it)", ErrBadRequest, model)
	}
	g, ok, err := s.Store.LatestGraph(workID, 0)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, conflict("this work has no plan graph yet")
	}
	var graph factory.Graph
	if err := json.Unmarshal([]byte(g.GraphJSON), &graph); err != nil {
		return nil, err
	}
	piece, found := graph.Piece(pieceID)
	if !found {
		return nil, fmt.Errorf("%w: no piece %q in the plan graph", ErrBadRequest, pieceID)
	}
	row, ok, err := s.Store.GetPiece(workID, g.Version, pieceID)
	if err != nil || !ok {
		return nil, fmt.Errorf("piece %q has no routing row", pieceID)
	}
	switch row.Status {
	case store.PieceStatusBuilding, store.PieceStatusReviewing, store.PieceStatusVerifying, store.PieceStatusMerged, store.PieceStatusSkipped:
		return nil, conflict("piece %q is %s: its route can no longer be changed (once it fails or is blocked you can choose another builder)", pieceID, row.Status)
	}
	gr := storedGrade(row)
	a := factory.Override(factory.RequestOf(piece, row.Grade), model, effort, s.PieceEstimator(piece, gr, env), env.Avail)
	updated, err := pieceRow(workID, g.Version, piece, gr, a)
	if err != nil {
		return nil, err
	}
	if row.Status == store.PieceStatusReady && updated.Status == store.PieceStatusPlanned {
		updated.Status = store.PieceStatusReady
	}
	if err := s.Store.UpdatePiece(updated); err != nil {
		return nil, err
	}
	data := routingEntryData(g.Version, piece, gr, a)
	data["previous"] = map[string]any{"model": row.Model, "effort": row.Effort, "overridden": row.Overridden}
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindRouting, FromRole: RoleOwner, ToRole: RoleOwner, Title: routingTitle(piece, a), Body: a.Reason, Data: data}); err != nil {
		return nil, err
	}
	s.syncBlockedQuestionsAfterOverride(w, pieceID)
	s.refreshApprovalEstimate(w, g.Version)
	s.changed(workID)
	return s.graphView(w, g.Version)
}

// syncBlockedQuestionsAfterOverride withdraws the blocked-piece and failed-piece questions of a
// piece the owner has now routed by hand.
func (s *Service) syncBlockedQuestionsAfterOverride(w store.Work, pieceID string) {
	items, _ := s.Store.OwnerItems(w.ID)
	for _, it := range items {
		if it.Kind == KindOwnerQuestion && (it.Data["kind"] == "piece_blocked" || it.Data["kind"] == "piece_failed") && it.Data["piece"] == pieceID {
			_, _ = s.Store.ResolveEntry(it.ID, s.now())
		}
	}
}

// InterimRoute is the model and effort for the single worker of V1a: the route of the piece with
// the highest grade (then tier) of the graph that was approved. ok is false when there is no graph
// or its top piece is blocked, and the worker keeps the work_worker_* settings.
func (s *Service) InterimRoute(w store.Work) (model, effort string, ok bool) {
	v, err := s.graphView(w, w.ApprovedVersion)
	if err != nil || v == nil {
		return "", "", false
	}
	best := -1
	for i, p := range v.Pieces {
		if best < 0 || p.Grade > v.Pieces[best].Grade || (p.Grade == v.Pieces[best].Grade && p.Tier > v.Pieces[best].Tier) {
			best = i
		}
	}
	if best < 0 || v.Pieces[best].Status == store.PieceStatusBlocked || v.Pieces[best].Model == "" {
		return "", "", false
	}
	return v.Pieces[best].Model, v.Pieces[best].Effort, true
}

// ActivateGraph is activateGraphLocked for the orchestrator: it makes sure the graph that executes
// has taken over the state of the one before it (a crash between saving a graph and carrying over,
// or an owner's approval of a revision after pieces moved on).
func (s *Service) ActivateGraph(workID string, version int) error {
	if version <= 1 {
		return nil
	}
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return err
	}
	return s.activateGraphLocked(w, version)
}

// activateGraphLocked makes graph version `version`, which now executes, take over the lifecycle of
// the pieces of the graph before it: merged pieces stay merged, running builders keep their sessions.
// A started piece the new graph does not have is added to it again. Builders whose piece changed are
// told. A commission that was verifying goes back to implementing when the graph has pieces that are
// not built yet. Idempotent; the caller holds the work item's lock.
func (s *Service) activateGraphLocked(w store.Work, version int) error {
	if err := s.carryGraphLocked(w, version); err != nil {
		return err
	}
	return s.reopenForNewPieces(w.ID, version)
}

// reopenForNewPieces moves a verifying commission back to implementing when the executing graph has
// a piece that is not done: the plan grew after every earlier piece merged, and builders only start
// while implementing or tweaking. The whole-change reviewer of the finished round is let go, as a
// tweak round does, so the new review starts only once the new pieces are merged and its verdict
// is of the new tip. The caller holds the work item's lock.
func (s *Service) reopenForNewPieces(workID string, version int) error {
	w, err := s.Store.GetWork(workID)
	if err != nil || w.Phase != PhaseVerifying {
		return err
	}
	rows, err := s.Store.Pieces(workID, version)
	if err != nil {
		return err
	}
	open := false
	for _, r := range rows {
		if !factory.Done(r.Status) {
			open = true
			break
		}
	}
	if !open {
		return nil
	}
	if err := s.setPhaseWith(&w, PhaseImplementing, "the approved plan adds pieces that are not built yet", func(x *store.Work) { x.IntegrationReviewer = "" }); err != nil {
		return err
	}
	s.changed(workID)
	s.wake(workID)
	return nil
}

// carryGraphLocked is the carrying over of activateGraphLocked.
func (s *Service) carryGraphLocked(w store.Work, version int) error {
	prev, ok, err := s.Store.LatestGraph(w.ID, version-1)
	if err != nil || !ok {
		return err
	}
	cur, ok, err := s.Store.GetGraph(w.ID, version)
	if err != nil || !ok {
		return err
	}
	var oldG, newG factory.Graph
	if json.Unmarshal([]byte(prev.GraphJSON), &oldG) != nil || json.Unmarshal([]byte(cur.GraphJSON), &newG) != nil {
		return fmt.Errorf("the stored graphs of %s are damaged", w.ID)
	}
	oldRows, err := s.Store.Pieces(w.ID, prev.Version)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, p := range newG.Pieces {
		have[p.ID] = true
	}
	var grafted []string
	for _, r := range oldRows {
		if !store.HasLifecycle(r) || have[r.ID] {
			continue
		}
		if p, ok := oldG.Piece(r.ID); ok {
			newG.Pieces = append(newG.Pieces, p)
			grafted = append(grafted, r.ID)
		}
	}
	if len(grafted) > 0 { // the graph was saved before these pieces started: they come back
		raw, _ := json.Marshal(newG)
		if err := s.Store.SetGraphJSON(w.ID, version, string(raw)); err != nil {
			return err
		}
		s.note(w, store.WorkEntry{Kind: KindProgress, FromRole: RoleSystem, ToRole: RoleOwner, Title: "Pieces that had started were kept",
			Body:    "The revised plan's graph left out " + strings.Join(grafted, ", ") + ", which had started. They stay in the graph.",
			Data:    map[string]any{"pieces": grafted, "version": version},
			IdemKey: fmt.Sprintf("graftedpieces:%s:%d", w.ID, version)})
	}
	carried, err := s.Store.CarryPieces(w.ID, version)
	if err != nil || len(carried) == 0 {
		return err
	}
	for _, p := range carried {
		if p.SessionID == "" || (p.Status != store.PieceStatusBuilding && p.Status != store.PieceStatusReviewing && p.Status != store.PieceStatusVerifying) {
			continue
		}
		before, _ := oldG.Piece(p.ID)
		after, ok := newG.Piece(p.ID)
		if !ok || pieceDefinition(before) == pieceDefinition(after) {
			continue
		}
		s.note(w, store.WorkEntry{Kind: KindDirective, FromRole: RoleSystem, ToRole: RoleWorker, Title: "Your piece changed",
			Body:    "The plan was revised and the definition of your piece (its scope, acceptance criteria or dependencies) changed with it. Call get_plan for the current definition before you carry on.",
			Data:    map[string]any{"piece": p.ID, "plan_version": version},
			IdemKey: fmt.Sprintf("piecechanged:%s:%s:%d", w.ID, p.ID, version)})
	}
	s.changed(w.ID)
	s.wake(w.ID)
	return nil
}

// pieceDefinition is what a builder is told to build, for noticing that a revision changed it.
func pieceDefinition(p factory.Piece) string {
	raw, _ := json.Marshal(struct {
		Title      string
		Kind       string
		Scope      []string
		Acceptance []string
		DependsOn  []string
	}{p.Title, string(p.Kind), p.Scope, p.Acceptance, p.DependsOn})
	return string(raw)
}
