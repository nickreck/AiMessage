package factory

import (
	"fmt"
	"sort"
	"strings"

	"github.com/nickreck/guild/internal/pricing"
)

// Candidate is one model and effort a tier may use. With Kinds set it applies only to those kinds.
type Candidate struct {
	Model  string `json:"model"`
	Effort string `json:"effort,omitempty"`
	Kinds  []Kind `json:"kinds,omitempty"`
}

// Table maps each tier (1..5) to its candidates in preference order.
type Table map[int][]Candidate

// DefaultTable is the shipped routing table.
func DefaultTable() Table {
	return Table{
		1: {{Model: "haiku", Effort: "low"}},
		2: {{Model: "haiku", Effort: "medium"}, {Model: "sonnet", Effort: "low"}},
		3: {{Model: "sonnet", Effort: "medium"}},
		4: {{Model: "sonnet", Effort: "high"}, {Model: "opus", Effort: "medium"}},
		5: {{Model: "opus", Effort: "high"}, {Model: "fable", Effort: "medium"}},
	}
}

// Clone copies a table so a caller can change it freely.
func (t Table) Clone() Table {
	out := Table{}
	for k, v := range t {
		cs := make([]Candidate, len(v))
		for i, c := range v {
			c.Kinds = append([]Kind(nil), c.Kinds...)
			cs[i] = c
		}
		out[k] = cs
	}
	return out
}

// Efforts are the thinking efforts a table entry may name besides empty (the tool's default).
var Efforts = []string{"low", "medium", "high", "xhigh", "max"}

// ValidEffort reports whether e is empty or a known effort.
func ValidEffort(e string) bool {
	if e == "" {
		return true
	}
	for _, x := range Efforts {
		if x == e {
			return true
		}
	}
	return false
}

// Validate checks every tier is 1..5 and has at least one candidate, every candidate names a model
// with a known price and a valid effort, and every kind filter is a real kind.
func (t Table) Validate(pr Prices) []string {
	var errs []string
	tiers := make([]int, 0, len(t))
	for k := range t {
		tiers = append(tiers, k)
	}
	sort.Ints(tiers)
	for _, k := range tiers {
		if k < 1 || k > 5 {
			errs = append(errs, fmt.Sprintf("tier %d does not exist (use 1 to 5)", k))
		}
	}
	for tier := 1; tier <= 5; tier++ {
		cs := t[tier]
		if len(cs) == 0 {
			errs = append(errs, fmt.Sprintf("tier %d has no candidates", tier))
			continue
		}
		for i, c := range cs {
			where := fmt.Sprintf("tier %d candidate %d", tier, i+1)
			if strings.TrimSpace(c.Model) == "" {
				errs = append(errs, where+": model is empty")
			} else if pr != nil {
				if _, ok := pr.Cost(c.Model, pricing.UsageBreakdown{Input: 1000}, 1); !ok {
					errs = append(errs, fmt.Sprintf("%s: unknown model %q (no price is known for it)", where, c.Model))
				}
			}
			if !ValidEffort(c.Effort) {
				errs = append(errs, fmt.Sprintf("%s: effort %q is not one of %s", where, c.Effort, strings.Join(Efforts, ", ")))
			}
			for _, k := range c.Kinds {
				if !ValidKind(k) {
					errs = append(errs, fmt.Sprintf("%s: kind %q is not one of %s", where, k, joinKinds()))
				}
			}
		}
	}
	return errs
}

// Config is everything routing is configured by.
type Config struct {
	Table     Table     `json:"table"`
	Estimates Estimates `json:"estimates"`
	// Grading is the grading rubric (with the category weights) and Sensitive maps path globs to
	// the fact a scope entry reaching them sets.
	Grading   GradingRubric     `json:"grading_rubric"`
	Sensitive map[string]string `json:"sensitive_paths"`
}

// DefaultConfig is the shipped configuration.
func DefaultConfig() Config {
	return Config{Table: DefaultTable(), Estimates: DefaultEstimates(), Grading: DefaultGrading(), Sensitive: DefaultSensitivePaths()}
}

// Validate checks the whole configuration and returns every problem.
func (c Config) Validate(pr Prices) []string {
	errs := c.Table.Validate(pr)
	errs = append(errs, c.Estimates.Validate()...)
	errs = append(errs, c.Grading.Validate()...)
	errs = append(errs, ValidateSensitivePaths(c.Sensitive, c.Grading)...)
	return errs
}

// Request is what routing needs to know about a piece: its kind, its final grade, its risk and
// the size of the context it has to read.
type Request struct {
	Kind    Kind    `json:"kind"`
	Grade   int     `json:"grade"`
	Risk    Risk    `json:"risk"`
	Context Context `json:"context"`
}

// RequestOf is the routing request of a graded piece.
func RequestOf(p Piece, finalGrade int) Request {
	return Request{Kind: p.Kind, Grade: finalGrade, Risk: p.Risk, Context: p.EstContext}
}

// DeriveTier turns a request into a tier 1..5 and says how: the grade, +1 for investigation or
// infra, -1 for docs (never below 1), +1 for high risk, +1 for a large context, clamped.
func DeriveTier(r Request) (int, []string) {
	tier := clampGrade(r.Grade)
	steps := []string{fmt.Sprintf("grade %d", tier)}
	switch r.Kind {
	case KindInvestigation, KindInfra:
		tier++
		steps = append(steps, fmt.Sprintf("+1 %s", r.Kind))
	case KindDocs:
		if tier > 1 {
			tier--
			steps = append(steps, "-1 docs")
		} else {
			steps = append(steps, "docs (already at tier 1)")
		}
	}
	if r.Risk == RiskHigh {
		tier++
		steps = append(steps, "+1 high risk")
	}
	if r.Context == ContextLarge {
		tier++
		steps = append(steps, "+1 large context")
	}
	return clampGrade(tier), steps
}

// Availability says what can run now. The daemon implements it from agents.Find and the rate
// limits the agents reported; tests inject their own.
type Availability interface {
	// Tool is the agent tool that runs the model ("claude", "grok", ...).
	Tool(model string) string
	// Installed reports whether the model's tool is installed.
	Installed(model string) bool
	// RateLimited reports whether the model's tool is rate limited right now.
	RateLimited(model string) bool
}

// Budget is what a request may still spend. The zero value is unlimited.
type Budget struct {
	Limited         bool  `json:"limited"`
	RemainingMicros int64 `json:"remaining_micros"`
}

// Assignment statuses.
const (
	StatusAssigned = "assigned"
	StatusBlocked  = "blocked"
)

// MaxEscalations is how many tiers a piece may be moved up before the owner decides.
const MaxEscalations = 2

// Considered is one candidate routing looked at and what became of it.
type Considered struct {
	Model         string `json:"model"`
	Effort        string `json:"effort,omitempty"`
	Tool          string `json:"tool,omitempty"`
	Eligible      bool   `json:"eligible"`
	Rejected      string `json:"rejected,omitempty"`
	EstLowMicros  int64  `json:"est_low_micros,omitempty"`
	EstHighMicros int64  `json:"est_high_micros,omitempty"`
	EstBaseMicros int64  `json:"est_base_micros,omitempty"`
	Chosen        bool   `json:"chosen,omitempty"`
}

// Escalation records one move up the ladder.
type Escalation struct {
	FromTier int    `json:"from_tier"`
	ToTier   int    `json:"to_tier"`
	Reason   string `json:"reason"`
}

// Assignment is the result of routing a piece.
type Assignment struct {
	Status        string   `json:"status"`
	Model         string   `json:"model,omitempty"`
	Effort        string   `json:"effort,omitempty"`
	Tool          string   `json:"tool,omitempty"`
	Tier          int      `json:"tier"`
	Request       Request  `json:"request"`
	TierSteps     []string `json:"tier_steps"`
	EstLowMicros  int64    `json:"est_low_micros"`
	EstHighMicros int64    `json:"est_high_micros"`
	EstBaseMicros int64    `json:"est_base_micros,omitempty"`
	Reason        string   `json:"reason"`
	Overridden    bool     `json:"overridden,omitempty"`
	// Preferred is the model the planner asked for; Honoured says whether routing used it.
	Preferred   string       `json:"preferred,omitempty"`
	Considered  []Considered `json:"considered"`
	Escalations []Escalation `json:"escalations,omitempty"`
}

// Blocked reports whether no candidate could take the piece.
func (a Assignment) Blocked() bool { return a.Status == StatusBlocked }

// Route assigns a request to a model and effort. It is a pure function: the same arguments always
// give the same assignment. Candidates of the request's tier are eligible when their tool is
// installed, not rate limited, the model has a price and the low estimate fits the remaining
// budget; the cheapest eligible one wins, ties going to table order and then model id. When none
// is eligible the assignment is blocked, with the reason, and the owner decides.
func Route(r Request, cfg Config, av Availability, pr Prices, b Budget) Assignment {
	tier, steps := DeriveTier(r)
	return routeAt(r, tier, steps, cfg, av, pr, b)
}

// RoutePreferred is Route for a piece whose planner prefers a model. The preference is tried in the
// derived tier first, then one tier cheaper, then one tier stronger, using only that model's
// candidates there (so availability, price and budget still decide). When none can take the piece
// the piece is routed as usual and the reason says why the preference was not used. An empty
// preference is Route.
func RoutePreferred(r Request, prefer string, cfg Config, av Availability, pr Prices, b Budget) Assignment {
	if prefer == "" {
		return Route(r, cfg, av, pr, b)
	}
	tier, steps := DeriveTier(r)
	for _, t := range []int{tier, tier - 1, tier + 1} {
		if t < 1 || t > 5 {
			continue
		}
		var only []Candidate
		for _, c := range cfg.Table[t] {
			if c.Model == prefer {
				only = append(only, c)
			}
		}
		if len(only) == 0 {
			continue
		}
		sub := cfg
		sub.Table = Table{t: only}
		st := append(append([]string(nil), steps...), fmt.Sprintf("planner chose %s", prefer))
		if t != tier {
			st = append(st, fmt.Sprintf("tier %d is where %s is offered", t, prefer))
		}
		if a := routeAt(r, t, st, sub, av, pr, b); !a.Blocked() {
			a.Preferred = prefer
			a.Reason = fmt.Sprintf("the planner chose %s; %s", prefer, a.Reason)
			return a
		}
	}
	a := Route(r, cfg, av, pr, b)
	a.Preferred = prefer
	a.Reason = fmt.Sprintf("the planner asked for %s but it could not take this piece, so %s", prefer, a.Reason)
	return a
}

func routeAt(r Request, tier int, steps []string, cfg Config, av Availability, pr Prices, b Budget) Assignment {
	a := Assignment{Status: StatusBlocked, Tier: tier, Request: r, TierSteps: steps, Considered: []Considered{}}
	type pick struct {
		idx  int
		cand Candidate
		rng  Range
	}
	var eligible []pick
	for i, c := range cfg.Table[tier] {
		con := Considered{Model: c.Model, Effort: c.Effort, Tool: av.Tool(c.Model)}
		switch {
		case len(c.Kinds) > 0 && !hasKind(c.Kinds, r.Kind):
			con.Rejected = "applies only to " + kindList(c.Kinds)
		case !av.Installed(c.Model):
			con.Rejected = fmt.Sprintf("%s is not installed", orDefault(con.Tool, "its tool"))
		case av.RateLimited(c.Model):
			con.Rejected = fmt.Sprintf("%s is rate limited right now", orDefault(con.Tool, "its tool"))
		default:
			rng, ok := EstimateCost(r, c.Model, c.Effort, cfg.Estimates, pr)
			switch {
			case !ok:
				con.Rejected = "no price is known for this model"
			case b.Limited && rng.LowMicros > b.RemainingMicros:
				con.EstLowMicros, con.EstHighMicros, con.EstBaseMicros = rng.LowMicros, rng.HighMicros, rng.BaseMicros
				con.Rejected = fmt.Sprintf("the low estimate %s is over the remaining budget %s", usd(rng.LowMicros), usd(b.RemainingMicros))
			default:
				con.Eligible = true
				con.EstLowMicros, con.EstHighMicros, con.EstBaseMicros = rng.LowMicros, rng.HighMicros, rng.BaseMicros
				eligible = append(eligible, pick{i, c, rng})
			}
		}
		a.Considered = append(a.Considered, con)
	}
	how := tierHow(tier, steps)
	if len(eligible) == 0 {
		if len(cfg.Table[tier]) == 0 {
			a.Reason = fmt.Sprintf("%s: the routing table has no candidates for this tier", how)
		} else {
			var why []string
			for _, c := range a.Considered {
				why = append(why, fmt.Sprintf("%s/%s: %s", c.Model, orDefault(c.Effort, "default"), c.Rejected))
			}
			a.Reason = fmt.Sprintf("%s: no candidate can take it (%s)", how, strings.Join(why, "; "))
		}
		return a
	}
	sort.SliceStable(eligible, func(i, j int) bool {
		x, y := eligible[i], eligible[j]
		if x.rng.BaseMicros != y.rng.BaseMicros {
			return x.rng.BaseMicros < y.rng.BaseMicros
		}
		if x.idx != y.idx {
			return x.idx < y.idx
		}
		return x.cand.Model < y.cand.Model
	})
	win := eligible[0]
	a.Considered[win.idx].Chosen = true
	a.Status = StatusAssigned
	a.Model, a.Effort, a.Tool = win.cand.Model, win.cand.Effort, av.Tool(win.cand.Model)
	a.EstLowMicros, a.EstHighMicros, a.EstBaseMicros = win.rng.LowMicros, win.rng.HighMicros, win.rng.BaseMicros
	a.Reason = fmt.Sprintf("%s: %s/%s is the cheapest of %d eligible candidate(s), estimated %s to %s",
		how, win.cand.Model, orDefault(win.cand.Effort, "default"), len(eligible), usd(a.EstLowMicros), usd(a.EstHighMicros))
	return a
}

// Override is the assignment of a model and effort the owner chose. The tier and estimate are
// still derived, so the owner sees what the choice costs; availability is not checked, since the
// owner's choice stands.
func Override(r Request, model, effort string, cfg Config, av Availability, pr Prices) Assignment {
	tier, steps := DeriveTier(r)
	a := Assignment{Status: StatusAssigned, Model: model, Effort: effort, Tool: av.Tool(model), Tier: tier, Request: r, TierSteps: steps,
		Overridden: true, Considered: []Considered{}}
	if rng, ok := EstimateCost(r, model, effort, cfg.Estimates, pr); ok {
		a.EstLowMicros, a.EstHighMicros, a.EstBaseMicros = rng.LowMicros, rng.HighMicros, rng.BaseMicros
	}
	a.Reason = fmt.Sprintf("%s: the owner chose %s/%s", tierHow(tier, steps), model, orDefault(effort, "default"))
	return a
}

// Escalate re-routes an assignment one tier up with the reason recorded. After MaxEscalations
// moves, or at the top tier, or when nothing in the higher tier is eligible, the result is
// blocked and becomes a decision for the owner. The previous assignment is not changed.
func Escalate(prev Assignment, reason string, cfg Config, av Availability, pr Prices, b Budget) Assignment {
	out := prev
	out.Escalations = append(append([]Escalation(nil), prev.Escalations...), Escalation{FromTier: prev.Tier, ToTier: prev.Tier + 1, Reason: reason})
	block := func(why string) Assignment {
		out.Status, out.Model, out.Effort, out.Tool = StatusBlocked, "", "", ""
		out.EstLowMicros, out.EstHighMicros, out.EstBaseMicros, out.Overridden = 0, 0, 0, false
		out.Escalations[len(out.Escalations)-1].ToTier = prev.Tier
		out.Reason = why
		return out
	}
	if len(prev.Escalations) >= MaxEscalations {
		return block(fmt.Sprintf("escalated %d times already, so the owner decides (last reason: %s)", MaxEscalations, reason))
	}
	if prev.Tier >= 5 {
		return block(fmt.Sprintf("already at the top tier, so the owner decides (reason: %s)", reason))
	}
	steps := append(append([]string(nil), prev.TierSteps...), fmt.Sprintf("+1 escalation (%s)", reason))
	next := routeAt(prev.Request, prev.Tier+1, steps, cfg, av, pr, b)
	next.Escalations = out.Escalations
	return next
}

func tierHow(tier int, steps []string) string {
	return fmt.Sprintf("tier %d (%s)", tier, strings.Join(steps, ", "))
}

func hasKind(list []Kind, k Kind) bool {
	for _, x := range list {
		if x == k {
			return true
		}
	}
	return false
}

func kindList(list []Kind) string {
	s := make([]string, len(list))
	for i, k := range list {
		s[i] = string(k)
	}
	return strings.Join(s, ", ")
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func usd(micros int64) string { return fmt.Sprintf("$%.2f", float64(micros)/1e6) }
