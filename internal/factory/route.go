package factory

import (
	"fmt"
	"strings"

	"github.com/nickreck/guild/internal/pricing"
)

// Efforts are the thinking efforts a routing script may name besides empty (the tool's default).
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

// Config is what grading and cost estimates are configured by. Which model builds a piece is not
// configured here: the owner's routing rubrics pick it.
type Config struct {
	Estimates Estimates `json:"estimates"`
	// Grading is the grading rubric (with the category weights) and Sensitive maps path globs to
	// the fact a scope entry reaching them sets.
	Grading   GradingRubric     `json:"grading_rubric"`
	Sensitive map[string]string `json:"sensitive_paths"`
}

// DefaultConfig is the shipped configuration.
func DefaultConfig() Config {
	return Config{Estimates: DefaultEstimates(), Grading: DefaultGrading(), Sensitive: DefaultSensitivePaths()}
}

// Validate checks the whole configuration and returns every problem.
func (c Config) Validate() []string {
	errs := c.Estimates.Validate()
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

// Considered is one candidate routing looked at and what became of it.
type Considered struct {
	Model         string `json:"model"`
	Effort        string `json:"effort,omitempty"`
	Tool          string `json:"tool,omitempty"`
	Eligible      bool   `json:"eligible"`
	Rejected      string `json:"rejected,omitempty"`
	EstLowMicros  int64  `json:"est_low_micros,omitempty"`
	EstHighMicros int64  `json:"est_high_micros,omitempty"`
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
	Reason        string   `json:"reason"`
	Overridden    bool     `json:"overridden,omitempty"`
	// Preferred is the model the piece asked for (Model is what routing used) and PreferredScript
	// the owner's routing script that chose it; empty when the planner did.
	Preferred       string       `json:"preferred,omitempty"`
	PreferredScript string       `json:"preferred_script,omitempty"`
	Considered      []Considered `json:"considered"`
	Escalations     []Escalation `json:"escalations,omitempty"`
}

// Blocked reports whether no candidate could take the piece.
func (a Assignment) Blocked() bool { return a.Status == StatusBlocked }

// Preference is the builder a piece is routed to, and who chose it: one of the owner's routing
// scripts, else the planner. Effort is the thinking effort the script named, empty for the tool's
// own default.
type Preference struct {
	Model  string
	Effort string
	// Script is the routing script that chose Model; empty when the planner did.
	Script string
}

// PreferenceOf is the builder a piece is given: a routing script's choice (ScriptRoute.Builder)
// beats the planner's (Model). The zero Preference chooses nothing.
func PreferenceOf(p Piece) Preference {
	if p.ScriptRoute != nil && p.ScriptRoute.Builder != "" {
		return Preference{Model: p.ScriptRoute.Builder, Effort: p.ScriptRoute.BuilderEffort, Script: p.ScriptRoute.BuilderScript}
	}
	return Preference{Model: p.Model}
}

// who is who chose, as routing reasons name it.
func (p Preference) who() string {
	if p.Script != "" {
		return "routing script " + p.Script
	}
	return "planner"
}

// RouteChosen assigns a request to the model and effort that were chosen for it. The choice is
// final: there is no table to fall back on. It is a pure function. With no choice, or when the
// chosen model's tool is not installed or is rate limited, the model has no price or its low
// estimate is over the remaining budget, the assignment is blocked, with the reason, and the owner
// decides. The tier is still derived, for the estimate and for display.
func RouteChosen(r Request, pick Preference, cfg Config, av Availability, pr Prices, b Budget) Assignment {
	tier, steps := DeriveTier(r)
	a := Assignment{Status: StatusBlocked, Tier: tier, Request: r, TierSteps: steps, Considered: []Considered{}}
	how := tierHow(tier, steps)
	if pick.Model == "" {
		a.Reason = how + ": no routing rubric chose a builder for this piece, so you decide"
		return a
	}
	a.Preferred, a.PreferredScript = pick.Model, pick.Script
	con := Considered{Model: pick.Model, Effort: pick.Effort, Tool: av.Tool(pick.Model)}
	rng, priced := EstimateCost(r, pick.Model, pick.Effort, cfg.Estimates, pr)
	switch {
	case !av.Installed(pick.Model):
		con.Rejected = fmt.Sprintf("%s is not installed", orDefault(con.Tool, "its tool"))
	case av.RateLimited(pick.Model):
		con.Rejected = fmt.Sprintf("%s is rate limited right now", orDefault(con.Tool, "its tool"))
	case !priced:
		con.Rejected = "no price is known for this model"
	case b.Limited && rng.LowMicros > b.RemainingMicros:
		con.EstLowMicros, con.EstHighMicros = rng.LowMicros, rng.HighMicros
		con.Rejected = fmt.Sprintf("the low estimate %s is over the remaining budget %s", usd(rng.LowMicros), usd(b.RemainingMicros))
	default:
		con.Eligible, con.Chosen = true, true
		con.EstLowMicros, con.EstHighMicros = rng.LowMicros, rng.HighMicros
	}
	a.Considered = append(a.Considered, con)
	if !con.Eligible {
		a.Reason = fmt.Sprintf("%s: the %s chose %s/%s but it cannot take the piece (%s), so you decide", how, pick.who(), pick.Model, orDefault(pick.Effort, "default"), con.Rejected)
		return a
	}
	a.Status = StatusAssigned
	a.Model, a.Effort, a.Tool = pick.Model, pick.Effort, con.Tool
	a.EstLowMicros, a.EstHighMicros = rng.LowMicros, rng.HighMicros
	a.Reason = fmt.Sprintf("%s: the %s chose %s/%s, estimated %s to %s", how, pick.who(), pick.Model, orDefault(pick.Effort, "default"), usd(a.EstLowMicros), usd(a.EstHighMicros))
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
		a.EstLowMicros, a.EstHighMicros = rng.LowMicros, rng.HighMicros
	}
	a.Reason = fmt.Sprintf("%s: the owner chose %s/%s", tierHow(tier, steps), model, orDefault(effort, "default"))
	return a
}

// Escalate is what happens when a piece has been sent back too often for its builder. Routing
// rubrics choose a builder once, when the plan is graded, so there is no stronger one to move to:
// the result is always blocked, with the reason, and the owner decides (Override). The previous
// assignment is not changed.
func Escalate(prev Assignment, reason string) Assignment {
	out := prev
	out.Escalations = append(append([]Escalation(nil), prev.Escalations...), Escalation{FromTier: prev.Tier, ToTier: prev.Tier, Reason: reason})
	out.Status, out.Model, out.Effort, out.Tool = StatusBlocked, "", "", ""
	out.EstLowMicros, out.EstHighMicros, out.Overridden = 0, 0, false
	out.Reason = fmt.Sprintf("the builder your routing rubrics chose could not finish it, and they choose only once, so you decide on another builder (reason: %s)", reason)
	return out
}

// Who chose a reviewer model (ReviewerChoice.By).
const (
	ReviewerByScript   = "script"
	ReviewerByMaster   = "master"
	ReviewerBySetting  = "setting"
	ReviewerByFallback = "fallback"
)

// ReviewerChoice is the model a piece's reviewer runs on, who chose it and why, in plain words.
type ReviewerChoice struct {
	Model string `json:"model"`
	By    string `json:"by"`
	// Script is the routing script that chose the model (By script, or the one a fallback refused).
	Script string `json:"script,omitempty"`
	Reason string `json:"reason"`
	// Effort is the effort a routing script chose for the reviewer; empty means the setting's.
	Effort string `json:"effort,omitempty"`
}

// ChooseReviewer is the reviewer model of a piece: a routing script's choice (ScriptRoute.Reviewer),
// else the planner's (ReviewerModel), else the built-in reviewer. A chosen model is used
// only when its tool is installed and it has a price; otherwise the setting is, and the reason
// says why. With av or pr nil (what is installed and priced is not known) a chosen model cannot be
// checked, so the setting is used. The whole change's reviewer is not a piece's: it always uses the
// setting.
func ChooseReviewer(p Piece, setting string, av Availability, pr Prices) ReviewerChoice {
	chosen := ReviewerChoice{Model: p.ReviewerModel, By: ReviewerByMaster, Reason: "the master chose it"}
	if p.ScriptRoute != nil && p.ScriptRoute.Reviewer != "" {
		chosen = ReviewerChoice{Model: p.ScriptRoute.Reviewer, By: ReviewerByScript, Script: p.ScriptRoute.ReviewerScript,
			Reason: fmt.Sprintf("your routing script %s chose it", p.ScriptRoute.ReviewerScript), Effort: p.ScriptRoute.ReviewerEffort}
	}
	if chosen.Model == "" {
		return ReviewerSetting(setting)
	}
	why := ""
	switch {
	case av == nil || pr == nil:
		unchecked := ReviewerUnchecked(setting)
		unchecked.Script = chosen.Script
		return unchecked
	case !av.Installed(chosen.Model):
		why = fmt.Sprintf("%s was not available", chosen.Model)
	case !priced(pr, chosen.Model):
		why = fmt.Sprintf("no price is known for %s", chosen.Model)
	default:
		return chosen
	}
	return ReviewerChoice{Model: setting, By: ReviewerByFallback, Script: chosen.Script, Reason: why + ", so the built-in reviewer was used"}
}

// ReviewerSetting is the choice of the built-in reviewer.
func ReviewerSetting(model string) ReviewerChoice {
	return ReviewerChoice{Model: model, By: ReviewerBySetting, Reason: "the built-in reviewer"}
}

// ReviewerUnchecked is the built-in reviewer used because the model chosen for a piece could not be
// checked (or what was chosen could not be read).
func ReviewerUnchecked(setting string) ReviewerChoice {
	return ReviewerChoice{Model: setting, By: ReviewerByFallback, Reason: "the chosen reviewer model could not be checked, so the built-in reviewer was used"}
}

// ReviewerRecovered is the reviewer model a session already runs on when what chose it was not
// recorded before a restart and cannot be told now.
func ReviewerRecovered(model string) ReviewerChoice {
	return ReviewerChoice{Model: model, By: ReviewerByFallback, Reason: "recorded after a restart"}
}

// priced reports whether a model has a price at all.
func priced(pr Prices, model string) bool {
	_, ok := pr.Cost(model, pricing.UsageBreakdown{Input: 1000}, 1)
	return ok
}

func tierHow(tier int, steps []string) string {
	return fmt.Sprintf("tier %d (%s)", tier, strings.Join(steps, ", "))
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func usd(micros int64) string { return fmt.Sprintf("$%.2f", float64(micros)/1e6) }
