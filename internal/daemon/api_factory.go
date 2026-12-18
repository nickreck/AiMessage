package daemon

import (
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/nickreck/aimessage/internal/agents"
	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/factory"
	"github.com/nickreck/aimessage/internal/pricing"
	"github.com/nickreck/aimessage/internal/store"
	"github.com/nickreck/aimessage/internal/usage"
	"github.com/nickreck/aimessage/internal/work"
)

// routeAvailability is factory.Availability over what the daemon knows: which agent runs a model
// (the same lookup sessions use), whether its CLI is installed and whether its plan limits are full.
type routeAvailability struct {
	cfg config.Config
	lim usage.Limits
	now time.Time
}

func (a routeAvailability) Tool(model string) string {
	if t := agents.OwnerOf(a.cfg.AgentPaths(), model); t != "" {
		return t
	}
	return agents.Claude
}

func (a routeAvailability) Installed(model string) bool {
	tool := a.Tool(model)
	path := a.cfg.ClaudePath
	if tool == agents.Grok {
		path = a.cfg.GrokPath
	}
	_, err := agents.FindCached(tool, path)
	return err == nil
}

func (a routeAvailability) RateLimited(model string) bool {
	return a.lim.Exhausted(a.Tool(model), a.now)
}

// routingAvailability is the availability right now.
func (s *Server) routingAvailability(cfg config.Config) factory.Availability {
	return routeAvailability{cfg: cfg, lim: s.limits.get(), now: time.Now()}
}

// routingEnv is what routing needs for a work item: the configuration, availability, prices and
// what the item may still spend under its cost cap (unlimited without one).
func (s *Server) routingEnv(w store.Work) work.RoutingEnv {
	cfg := configOf(s.store)
	env := work.RoutingEnv{Config: cfg.RoutingConfig(), Avail: s.routingAvailability(cfg), Prices: factory.CatalogPrices{}}
	if w.ID != "" {
		if limit := work.EffectiveCap(w, work.MicrosOfUSD(cfg.WorkCostCapUSD)); limit > 0 {
			spent := int64(0)
			if c := s.workCost(s.workSessions(w.ID)); c.CostMicros != nil {
				spent = *c.CostMicros
			}
			env.Budget = factory.Budget{Limited: true, RemainingMicros: max(limit-spent, 0)}
		}
	}
	return env
}

// RoutingModel is one model a routing table can name.
type RoutingModel struct {
	Model string `json:"model"`
	Tool  string `json:"tool"`
	// Resolved is the priced model an alias stands for.
	Resolved    string  `json:"resolved"`
	Installed   bool    `json:"installed"`
	RateLimited bool    `json:"rate_limited"`
	InputPerM   float64 `json:"input_per_mtok"`
	OutputPerM  float64 `json:"output_per_mtok"`
}

// RoutingCustomized says which parts of the routing configuration the settings override.
type RoutingCustomized struct {
	Table     bool `json:"table"`
	Weights   bool `json:"weights"`
	Estimates bool `json:"estimates"`
	// SensitivePaths is true when work_sensitive_paths is set.
	SensitivePaths bool `json:"sensitive_paths"`
	// ReviewRubric is true when work_review_rubric is set.
	ReviewRubric bool `json:"review_rubric"`
	// GradingRubric is true when work_grading_rubric is set; QuestionRubric when
	// work_question_rubric is. Weights is also true when a grading rubric's category weights
	// differ from the shipped ones.
	GradingRubric  bool `json:"grading_rubric"`
	QuestionRubric bool `json:"question_rubric"`
}

// RoutingDefaults are the shipped values of the routing settings, for "Reset to defaults".
type RoutingDefaults struct {
	Table          factory.Table         `json:"table"`
	Weights        factory.Weights       `json:"weights"`
	Estimates      factory.Estimates     `json:"estimates"`
	SensitivePaths map[string]string     `json:"sensitive_paths"`
	GradingRubric  factory.GradingRubric `json:"grading_rubric"`
}

// RoutingPlanner is the default planner for new requests.
type RoutingPlanner struct {
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

// RoutingReply is GET and POST /v1/work/routing.
type RoutingReply struct {
	// Table, Weights and Estimates are what is in force: the settings, or the defaults.
	Table factory.Table `json:"table"`
	// Weights are the category weights of the grading rubric in force, by category id (a view of
	// grading_rubric.categories[].weight).
	Weights   factory.Weights   `json:"weights"`
	Estimates factory.Estimates `json:"estimates"`
	// Defaults are the shipped values, for "Reset to defaults".
	Defaults RoutingDefaults `json:"defaults"`
	// Rubric is the categories of the grading rubric in force, and SensitivePaths the glob to fact
	// map in force: a scope entry that reaches a glob sets its fact.
	Rubric         []factory.Category `json:"rubric"`
	RubricVersion  int                `json:"rubric_version"`
	SensitivePaths map[string]string  `json:"sensitive_paths"`
	// ReviewRubric is the list the independent reviewers check in force (work_review_rubric or the
	// shipped items) and ReviewRubricDefault the shipped items, for "Reset".
	ReviewRubric        []factory.ReviewItem `json:"review_rubric"`
	ReviewRubricDefault []factory.ReviewItem `json:"review_rubric_default"`
	// GradingRubric is the grading rubric in force (categories with facts and weights, floors,
	// risk and context rules, code facts) and GradingRubricDefault the shipped one.
	GradingRubric        factory.GradingRubric `json:"grading_rubric"`
	GradingRubricDefault factory.GradingRubric `json:"grading_rubric_default"`
	// QuestionRubric is the facts answer_worker requires and the gate rule in force, and
	// QuestionRubricDefault the shipped one. DecisionClasses are the classes a fact may force,
	// weakest first.
	QuestionRubric        factory.QuestionRubric `json:"question_rubric"`
	QuestionRubricDefault factory.QuestionRubric `json:"question_rubric_default"`
	DecisionClasses       []string               `json:"decision_classes"`
	// Customized says which parts the settings override.
	Customized RoutingCustomized `json:"customized"`
	Planner    RoutingPlanner    `json:"planner"`
	// Models are the models the table can name, with their price and whether they can run now.
	Models []RoutingModel `json:"models"`
	// Kinds, Risks, Contexts and Efforts list the values the fields take.
	Kinds    []string `json:"kinds"`
	Risks    []string `json:"risks"`
	Contexts []string `json:"contexts"`
	Efforts  []string `json:"efforts"`
}

// RoutingSaveRequest is POST /v1/work/routing. Each field present replaces that part of the
// configuration; Reset lists parts to return to the defaults ("table", "weights", "estimates",
// "sensitive_paths", "grading_rubric", "review_rubric", "question_rubric" or "all"). The whole
// result is validated together and a 400 lists every problem.
type RoutingSaveRequest struct {
	Table factory.Table `json:"table,omitempty"`
	// Weights sets the category weights: into the grading rubric when one is customized, else as
	// work_routing_weights (which the shipped rubric takes over).
	Weights   *factory.Weights   `json:"weights,omitempty"`
	Estimates *factory.Estimates `json:"estimates,omitempty"`
	// GradingRubric, ReviewRubric and QuestionRubric replace that rubric when present.
	GradingRubric  *factory.GradingRubric  `json:"grading_rubric,omitempty"`
	ReviewRubric   *[]factory.ReviewItem   `json:"review_rubric,omitempty"`
	QuestionRubric *factory.QuestionRubric `json:"question_rubric,omitempty"`
	// SensitivePaths replaces the glob to fact map when present (an empty map means none).
	SensitivePaths map[string]string `json:"sensitive_paths,omitempty"`
	Reset          []string          `json:"reset,omitempty"`
}

// RoutingSimulateRequest is POST /v1/work/routing/simulate: give a grade or the rubric facts that are true.
type RoutingSimulateRequest struct {
	// Kind defaults to backend, Risk to low and Context to medium.
	Kind    string `json:"kind,omitempty"`
	Grade   int    `json:"grade,omitempty"`
	Risk    string `json:"risk,omitempty"`
	Context string `json:"context,omitempty"`
	// Facts grades the piece from rubric facts instead (fact id to its answer; unlisted facts
	// are no), and then derives its risk and context from the result.
	Facts map[string]bool `json:"facts,omitempty"`
	// BudgetUSD, when set, is the remaining budget to route within (0 and absent: unlimited).
	BudgetUSD float64 `json:"budget_usd,omitempty"`
}

// RoutingSimulateReply is the routing of a hypothetical piece.
type RoutingSimulateReply struct {
	Request factory.Request `json:"request"`
	// Grade is how the grade was reached when a rubric was given.
	Grade     *factory.Grade `json:"grade,omitempty"`
	Tier      int            `json:"tier"`
	TierSteps []string       `json:"tier_steps"`
	Status    string         `json:"status"`
	Model     string         `json:"model,omitempty"`
	Effort    string         `json:"effort,omitempty"`
	Tool      string         `json:"tool,omitempty"`
	Reason    string         `json:"reason"`
	// Candidates are every candidate of the tier with why it was rejected, if it was.
	Candidates []factory.Considered `json:"candidates"`
	EstLowUSD  float64              `json:"est_low_usd"`
	EstHighUSD float64              `json:"est_high_usd"`
	Assignment factory.Assignment   `json:"assignment"`
}

// WorkGraphReply is GET /v1/work/{id}/graph.
type WorkGraphReply struct {
	// Graph is absent (null) until the planner submits one.
	Graph *work.GraphView `json:"graph"`
}

// WorkPieceRouteRequest is POST /v1/work/{id}/pieces/{piece}/route: the owner's choice of model and
// effort for a piece. Routing respects it from then on.
type WorkPieceRouteRequest struct {
	Model  string `json:"model"`
	Effort string `json:"effort,omitempty"`
}

func (s *Server) routingReply(cfg config.Config) RoutingReply {
	eff := cfg.RoutingConfig()
	avail := s.routingAvailability(cfg)
	cat := pricing.MustDefault()
	seen := map[string]bool{}
	var names []string
	add := func(m string) {
		if m != "" && !seen[m] {
			seen[m] = true
			names = append(names, m)
		}
	}
	for _, m := range []string{"haiku", "sonnet", "opus", "fable"} {
		add(m)
	}
	for _, cands := range eff.Table {
		for _, c := range cands {
			add(c.Model)
		}
	}
	for _, r := range cat.Claude {
		add(r.ID)
	}
	models := []RoutingModel{}
	for _, m := range names {
		id := cat.ResolveAlias(m)
		rm := RoutingModel{Model: m, Tool: avail.Tool(m), Resolved: id, Installed: avail.Installed(m), RateLimited: avail.RateLimited(m)}
		if r, ok := cat.ClaudeRate(id); ok {
			rm.InputPerM, rm.OutputPerM = r.Input, r.Output
		}
		models = append(models, rm)
	}
	kinds := make([]string, len(factory.Kinds))
	for i, k := range factory.Kinds {
		kinds[i] = string(k)
	}
	risks := make([]string, len(factory.Risks))
	for i, r := range factory.Risks {
		risks[i] = string(r)
	}
	ctxs := make([]string, len(factory.Contexts))
	for i, c := range factory.Contexts {
		ctxs[i] = string(c)
	}
	def := factory.DefaultConfig()
	weights := eff.Grading.Weights()
	return RoutingReply{
		Table: eff.Table, Weights: weights, Estimates: eff.Estimates,
		Defaults: RoutingDefaults{Table: def.Table, Weights: def.Grading.Weights(), Estimates: def.Estimates, SensitivePaths: def.Sensitive, GradingRubric: def.Grading},
		Rubric:   eff.Grading.Categories, RubricVersion: factory.RubricVersion, SensitivePaths: eff.Sensitive,
		ReviewRubric: cfg.ReviewItems(), ReviewRubricDefault: factory.ShippedReviewItems(),
		GradingRubric: eff.Grading, GradingRubricDefault: def.Grading,
		QuestionRubric: cfg.QuestionRubric(), QuestionRubricDefault: factory.DefaultQuestionRubric(), DecisionClasses: append([]string(nil), factory.DecisionClasses...),
		Customized: RoutingCustomized{Table: len(cfg.WorkRouting) > 0, Weights: cfg.WorkRoutingWeights != nil || !reflect.DeepEqual(weights, def.Grading.Weights()),
			Estimates: cfg.WorkTokenEstimates != nil, SensitivePaths: cfg.WorkSensitivePaths != nil, ReviewRubric: len(cfg.WorkReviewRubric) > 0,
			GradingRubric: cfg.WorkGradingRubric != nil, QuestionRubric: cfg.WorkQuestionRubric != nil},
		Planner: RoutingPlanner{Model: cfg.PlannerModel(), Effort: cfg.PlannerEffort()},
		Models:  models, Kinds: kinds, Risks: risks, Contexts: ctxs, Efforts: append([]string(nil), factory.Efforts...),
	}
}

func (s *Server) getRouting(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.routingReply(configOf(s.store)))
}

func (s *Server) saveRouting(w http.ResponseWriter, r *http.Request) {
	var req RoutingSaveRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	for _, part := range req.Reset {
		switch part {
		case "all", "table", "weights", "estimates", "sensitive_paths", "grading_rubric", "review_rubric", "question_rubric":
		default:
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("reset: %q is not table, weights, estimates, sensitive_paths, grading_rubric, review_rubric, question_rubric or all", part))
			return
		}
	}
	cfg, ok := s.saveConfigWith(w, func(c *config.Config) error {
		for _, part := range req.Reset {
			if part == "all" || part == "table" {
				c.WorkRouting = nil
			}
			if part == "all" || part == "weights" {
				c.WorkRoutingWeights = nil
				if c.WorkGradingRubric != nil { // the shipped weight of every category the rubric still has
					def := factory.DefaultGrading().Weights()
					r := c.WorkGradingRubric.Clone()
					for i := range r.Categories {
						if v, ok := def[r.Categories[i].ID]; ok {
							r.Categories[i].Weight = v
						}
					}
					c.WorkGradingRubric = &r
				}
			}
			if part == "all" || part == "estimates" {
				c.WorkTokenEstimates = nil
			}
			if part == "all" || part == "sensitive_paths" {
				c.WorkSensitivePaths = nil
			}
			if part == "all" || part == "grading_rubric" {
				c.WorkGradingRubric, c.WorkRoutingWeights = nil, nil
			}
			if part == "all" || part == "review_rubric" {
				c.WorkReviewRubric = nil
			}
			if part == "all" || part == "question_rubric" {
				c.WorkQuestionRubric = nil
			}
		}
		if len(req.Table) > 0 {
			c.WorkRouting = req.Table
		}
		if req.GradingRubric != nil {
			r := req.GradingRubric.Clone()
			c.WorkGradingRubric, c.WorkRoutingWeights = &r, nil
		}
		if req.Weights != nil {
			if c.WorkGradingRubric != nil {
				r, unknown := c.WorkGradingRubric.WithWeights(*req.Weights)
				if len(unknown) > 0 {
					return fmt.Errorf("weights: %s is not a category of the grading rubric", strings.Join(unknown, ", "))
				}
				c.WorkGradingRubric = &r
			} else {
				c.WorkRoutingWeights = req.Weights
			}
		}
		if req.Estimates != nil {
			c.WorkTokenEstimates = req.Estimates
		}
		if req.SensitivePaths != nil {
			c.WorkSensitivePaths = req.SensitivePaths
		}
		if req.ReviewRubric != nil {
			c.WorkReviewRubric = append([]factory.ReviewItem{}, *req.ReviewRubric...)
		}
		if req.QuestionRubric != nil {
			q := req.QuestionRubric.Clone()
			c.WorkQuestionRubric = &q
		}
		return nil
	})
	if ok {
		writeJSON(w, http.StatusOK, s.routingReply(cfg))
	}
}

func (s *Server) simulateRouting(w http.ResponseWriter, r *http.Request) {
	var req RoutingSimulateRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	kind, risk, ctx := factory.Kind(strings.TrimSpace(req.Kind)), factory.Risk(strings.TrimSpace(req.Risk)), factory.Context(strings.TrimSpace(req.Context))
	if kind == "" {
		kind = factory.KindBackend
	}
	if risk == "" {
		risk = factory.RiskLow
	}
	if ctx == "" {
		ctx = factory.ContextMedium
	}
	switch {
	case !factory.ValidKind(kind):
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("kind %q is not one of %s", kind, strings.Join(kindNames(), ", ")))
		return
	case !factory.ValidRisk(risk):
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("risk %q is not one of low, medium, high", risk))
		return
	case !factory.ValidContext(ctx):
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("context %q is not one of small, medium, large", ctx))
		return
	case req.Facts == nil && (req.Grade < 1 || req.Grade > 5):
		writeErr(w, http.StatusBadRequest, "give a grade of 1 to 5, or facts (rubric fact ids that are true)")
		return
	case req.BudgetUSD < 0:
		writeErr(w, http.StatusBadRequest, "budget_usd must be 0 or more")
		return
	}
	cfg := configOf(s.store)
	rc := cfg.RoutingConfig()
	out := RoutingSimulateReply{}
	grade := req.Grade
	if req.Facts != nil {
		piece := factory.Piece{Facts: rc.Grading.NoFacts()}
		for id, yes := range req.Facts {
			if _, _, ok := rc.Grading.Fact(id); !ok {
				writeErr(w, http.StatusBadRequest, fmt.Sprintf("%q is not a fact of the rubric", id))
				return
			}
			piece.Facts[id] = factory.FactAnswer{Yes: yes, Evidence: "simulated"}
		}
		g := factory.GradePiece(piece, 0, rc.Grading, rc.Sensitive)
		out.Grade, grade, risk, ctx = &g, g.Final, g.Risk, g.Context
	}
	var budget factory.Budget
	if req.BudgetUSD > 0 {
		budget = factory.Budget{Limited: true, RemainingMicros: work.MicrosOfUSD(req.BudgetUSD)}
	}
	fr := factory.Request{Kind: kind, Grade: grade, Risk: risk, Context: ctx}
	a := factory.Route(fr, rc, s.routingAvailability(cfg), factory.CatalogPrices{}, budget)
	out.Request, out.Tier, out.TierSteps, out.Status = fr, a.Tier, a.TierSteps, a.Status
	out.Model, out.Effort, out.Tool, out.Reason = a.Model, a.Effort, a.Tool, a.Reason
	out.Candidates, out.Assignment = a.Considered, a
	out.EstLowUSD, out.EstHighUSD = float64(a.EstLowMicros)/1e6, float64(a.EstHighMicros)/1e6
	writeJSON(w, http.StatusOK, out)
}

func kindNames() []string {
	out := make([]string, len(factory.Kinds))
	for i, k := range factory.Kinds {
		out[i] = string(k)
	}
	sort.Strings(out)
	return out
}

func (s *Server) workGraph(w http.ResponseWriter, r *http.Request) {
	wk, ok := s.getWorkOr404(w, r)
	if !ok {
		return
	}
	g, err := s.workSvc().Graph(wk.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if g != nil {
		s.decorateGraph(wk.ID, g)
	}
	writeJSON(w, http.StatusOK, WorkGraphReply{Graph: g})
}

// WorkPieceReviewsReply is GET /v1/work/{id}/pieces/{piece}/reviews.
type WorkPieceReviewsReply struct {
	Piece string `json:"piece"`
	// Reviews are every submitted review of the piece, oldest first: round, verdict computed by
	// code, the result and evidence of every item, the findings and the reviewer's summary.
	Reviews []work.ReviewView `json:"reviews"`
}

func (s *Server) workPieceReviews(w http.ResponseWriter, r *http.Request) {
	wk, ok := s.getWorkOr404(w, r)
	if !ok {
		return
	}
	piece := r.PathValue("piece")
	rows, err := s.workSvc().PieceRows(wk)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	found := false
	for _, row := range rows {
		found = found || row.ID == piece
	}
	if !found {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("no piece %q in this work item", piece))
		return
	}
	writeJSON(w, http.StatusOK, WorkPieceReviewsReply{Piece: piece, Reviews: s.workSvc().Reviews(wk.ID, piece)})
}

// WorkPieceSkipRequest is POST /v1/work/{id}/pieces/{piece}/skip.
type WorkPieceSkipRequest struct {
	// Confirm must be true: skipping drops the piece's work for good.
	Confirm bool `json:"confirm"`
}

func (s *Server) workPieceRetry(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, err := s.workSvc().RetryPiece(id, r.PathValue("piece"))
	if err == nil {
		s.wakeWork(id)
	}
	s.replyWork(w, id, err)
}

func (s *Server) workPieceSkip(w http.ResponseWriter, r *http.Request) {
	var req WorkPieceSkipRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	_, err := s.workSvc().SkipPiece(id, r.PathValue("piece"), req.Confirm)
	s.replyWork(w, id, err)
}

func (s *Server) workPRRetry(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, err := s.workSvc().RetryPR(id)
	s.replyWork(w, id, err)
}

func (s *Server) workPieceRoute(w http.ResponseWriter, r *http.Request) {
	var req WorkPieceRouteRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	_, err := s.workSvc().RoutePiece(id, r.PathValue("piece"), req.Model, req.Effort)
	s.replyWork(w, id, err)
}
