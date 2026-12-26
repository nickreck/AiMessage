package factory

import (
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"github.com/nickreck/guild/cloudapi/forecast"
	"github.com/nickreck/guild/internal/pricing"
)

// fakeAvail is an injectable Availability: models in missing are not installed, in limited are
// rate limited.
type fakeAvail struct {
	missing, limited map[string]bool
}

func (f fakeAvail) Tool(model string) string      { return "claude" }
func (f fakeAvail) Installed(model string) bool   { return !f.missing[model] }
func (f fakeAvail) RateLimited(model string) bool { return f.limited[model] }

func allAvail() fakeAvail { return fakeAvail{} }

// fakePrices prices every model at a fixed dollar rate per million tokens of any kind; models not
// listed are unpriced.
type fakePrices map[string]float64

func (p fakePrices) Cost(model string, u pricing.UsageBreakdown, requests int64) (int64, bool) {
	rate, ok := p[model]
	if !ok {
		return 0, false
	}
	return int64(rate * float64(u.Total())), true // $/Mtok == micro-dollars per token
}

var testPrices = fakePrices{"haiku": 1, "sonnet": 3, "opus": 5, "fable": 10}

func req(kind Kind, grade int, risk Risk, ctx Context) Request {
	return Request{Kind: kind, Grade: grade, Risk: risk, Context: ctx}
}

func TestDeriveTier(t *testing.T) {
	cases := []struct {
		r    Request
		want int
	}{
		{req(KindBackend, 3, RiskLow, ContextMedium), 3},
		{req(KindBackend, 1, RiskLow, ContextSmall), 1},
		{req(KindInvestigation, 2, RiskLow, ContextMedium), 3},
		{req(KindInfra, 3, RiskLow, ContextMedium), 4},
		{req(KindDocs, 3, RiskLow, ContextMedium), 2},
		{req(KindDocs, 1, RiskLow, ContextMedium), 1}, // floor
		{req(KindBackend, 3, RiskHigh, ContextMedium), 4},
		{req(KindBackend, 3, RiskMedium, ContextLarge), 4},
		{req(KindBackend, 3, RiskHigh, ContextLarge), 5},
		{req(KindInfra, 5, RiskHigh, ContextLarge), 5}, // clamp
		{req(KindDocs, 2, RiskHigh, ContextLarge), 3},  // -1 +1 +1
		{req(KindUI, 9, RiskLow, ContextMedium), 5},    // out-of-range grade clamps
		{req(KindUI, 0, RiskLow, ContextMedium), 1},
	}
	for _, c := range cases {
		if got, _ := DeriveTier(c.r); got != c.want {
			t.Errorf("%+v: tier %d, want %d", c.r, got, c.want)
		}
	}
}

func TestEstimateScalesAndRange(t *testing.T) {
	e := DefaultEstimates()
	r := req(KindBackend, 3, RiskLow, ContextMedium)
	rng, ok := EstimateCost(r, "sonnet", "medium", e, CatalogPrices{})
	if !ok || rng.BaseMicros <= 0 {
		t.Fatalf("estimate: %+v", rng)
	}
	if want := int64(float64(rng.BaseMicros)*0.6 + 0.5); rng.LowMicros != want {
		t.Fatalf("low = %d, want %d", rng.LowMicros, want)
	}
	if want := rng.BaseMicros * 2; rng.HighMicros != want {
		t.Fatalf("high = %d, want %d", rng.HighMicros, want)
	}
	docs, _ := EstimateCost(req(KindDocs, 3, RiskLow, ContextMedium), "sonnet", "medium", e, CatalogPrices{})
	if docs.BaseMicros >= rng.BaseMicros {
		t.Fatalf("docs must cost less than backend: %d vs %d", docs.BaseMicros, rng.BaseMicros)
	}
	hi, _ := EstimateCost(r, "sonnet", "high", e, CatalogPrices{})
	if hi.BaseMicros <= rng.BaseMicros {
		t.Fatalf("higher effort must cost more")
	}
	g5, _ := EstimateCost(req(KindBackend, 5, RiskLow, ContextMedium), "sonnet", "medium", e, CatalogPrices{})
	if g5.BaseMicros <= rng.BaseMicros {
		t.Fatalf("higher grade must cost more")
	}
	if _, ok := EstimateCost(r, "no-such-model", "", e, CatalogPrices{}); ok {
		t.Fatal("an unknown model has no estimate")
	}
}

func TestCatalogPricesAliasesAndLongContext(t *testing.T) {
	cat := pricing.MustDefault()
	for _, alias := range []string{"haiku", "sonnet", "opus", "fable"} {
		if id := cat.ResolveAlias(alias); id == alias || !strings.HasPrefix(id, "claude-"+alias) {
			t.Errorf("alias %s resolved to %q", alias, id)
		}
		if _, ok := (CatalogPrices{}).Cost(alias, pricing.UsageBreakdown{Input: 1000, Output: 1000}, 1); !ok {
			t.Errorf("alias %s has no price", alias)
		}
	}
	if got := cat.ResolveAlias("claude-opus-4-8"); got != "claude-opus-4-8" {
		t.Errorf("full ids pass through: %q", got)
	}
	// Haiku 5.5 has a long-context rate above 100k prompt tokens per request: the same total tokens
	// in one request cost more than spread over many.
	u := pricing.UsageBreakdown{Input: 400_000, Output: 10_000}
	one, ok1 := (CatalogPrices{}).Cost("haiku", u, 1)
	many, ok2 := (CatalogPrices{}).Cost("haiku", u, 20)
	if !ok1 || !ok2 || one <= many {
		t.Fatalf("long-context tier must apply per request: one=%d many=%d", one, many)
	}
}

func TestOverrideKeepsTheChoiceAndEstimates(t *testing.T) {
	r := req(KindBackend, 2, RiskLow, ContextMedium)
	a := Override(r, "opus", "high", table(r, CatalogPrices{}), allAvail())
	if !a.Overridden || a.Model != "opus" || a.Effort != "high" || a.Tier != 2 || a.EstHighMicros <= 0 || a.Blocked() {
		t.Fatalf("override: %+v", a)
	}
}

func randomRequest(rng *rand.Rand) Request {
	return Request{
		Kind: Kinds[rng.Intn(len(Kinds))], Grade: 1 + rng.Intn(5),
		Risk: Risks[rng.Intn(len(Risks))], Context: Contexts[rng.Intn(len(Contexts))],
	}
}

func randomAvail(rng *rand.Rand) fakeAvail {
	f := fakeAvail{missing: map[string]bool{}, limited: map[string]bool{}}
	for _, m := range []string{"haiku", "sonnet", "opus", "fable"} {
		if rng.Intn(5) == 0 {
			f.missing[m] = true
		}
		if rng.Intn(5) == 0 {
			f.limited[m] = true
		}
	}
	return f
}

func randomBudget(rng *rand.Rand) Budget {
	if rng.Intn(3) == 0 {
		return Budget{Limited: true, RemainingMicros: int64(rng.Intn(3_000_000))}
	}
	return Budget{}
}

func TestEstimatesValidate(t *testing.T) {
	e := DefaultEstimates()
	delete(e.Grade, "3")
	e.Grade["9"] = Tokens{Input: 1, Requests: 1}
	e.KindScale["wat"] = 1
	e.EffortScale["low"] = -1
	errs := strings.Join(e.Validate(), "\n")
	for _, want := range []string{"no entry for grade 3", "\"9\" is not a grade", "kind_scale: unknown key \"wat\"", "effort_scale.low"} {
		if !strings.Contains(errs, want) {
			t.Errorf("missing %q in:\n%s", want, errs)
		}
	}
}

func TestValidateRejectsUnknownPreferredModel(t *testing.T) {
	if ValidPlannerModel("gpt") || !ValidPlannerModel("haiku") {
		t.Fatal("ValidPlannerModel")
	}
}

func TestChooseReviewer(t *testing.T) {
	priced := fakePrices{"haiku": 1, "sonnet": 3, "opus": 15}
	script := &ScriptRoute{Reviewer: "opus", ReviewerScript: "pick", ReviewerEffort: "high"}
	cases := []struct {
		name  string
		p     Piece
		avail fakeAvail
		want  ReviewerChoice
	}{
		{"nothing chosen", Piece{}, allAvail(), ReviewerChoice{Model: "sonnet", By: ReviewerBySetting, Reason: "the built-in reviewer"}},
		{"the master", Piece{ReviewerModel: "haiku"}, allAvail(), ReviewerChoice{Model: "haiku", By: ReviewerByMaster, Reason: "the master chose it"}},
		{"the script beats the master", Piece{ReviewerModel: "haiku", ScriptRoute: script}, allAvail(),
			ReviewerChoice{Model: "opus", By: ReviewerByScript, Script: "pick", Reason: "your routing script pick chose it", Effort: "high"}},
		{"a builder-only script leaves the master", Piece{ReviewerModel: "haiku", ScriptRoute: &ScriptRoute{Builder: "opus", BuilderScript: "pick"}}, allAvail(),
			ReviewerChoice{Model: "haiku", By: ReviewerByMaster, Reason: "the master chose it"}},
		{"not installed", Piece{ReviewerModel: "opus"}, fakeAvail{missing: map[string]bool{"opus": true}},
			ReviewerChoice{Model: "sonnet", By: ReviewerByFallback, Reason: "opus was not available, so the built-in reviewer was used"}},
		{"a script's choice not installed", Piece{ReviewerModel: "haiku", ScriptRoute: script}, fakeAvail{missing: map[string]bool{"opus": true}},
			ReviewerChoice{Model: "sonnet", By: ReviewerByFallback, Script: "pick", Reason: "opus was not available, so the built-in reviewer was used"}},
		{"not priced", Piece{ReviewerModel: "fable"}, allAvail(),
			ReviewerChoice{Model: "sonnet", By: ReviewerByFallback, Reason: "no price is known for fable, so the built-in reviewer was used"}},
	}
	for _, c := range cases {
		if got := ChooseReviewer(c.p, "sonnet", c.avail, priced); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	// What is installed and priced is not known: a chosen model cannot be checked.
	unchecked := ReviewerChoice{Model: "sonnet", By: ReviewerByFallback, Script: "pick", Reason: "the chosen reviewer model could not be checked, so the built-in reviewer was used"}
	if got := ChooseReviewer(Piece{ScriptRoute: script}, "sonnet", nil, nil); got != unchecked {
		t.Errorf("unchecked: %+v", got)
	}
	if got := ChooseReviewer(Piece{}, "sonnet", nil, nil); got != ReviewerSetting("sonnet") {
		t.Errorf("nothing chosen needs no check: %+v", got)
	}
}

func TestDefaultConfigValidates(t *testing.T) {
	if errs := DefaultConfig().Validate(); len(errs) != 0 {
		t.Fatalf("default config has errors: %v", errs)
	}
}

// table is the token-table estimator of a request with the default estimates.
func table(r Request, pr Prices) TableEstimator {
	return TableEstimator{Request: r, Estimates: DefaultEstimates(), Prices: pr}
}

// forecastOf is the forecast estimator of a request on the shipped models, priced with pr, with
// the table as its fallback.
func forecastOf(r Request, pr Prices) ForecastEstimator {
	return ForecastEstimator{Models: forecast.DefaultModels(), Traits: forecast.Traits{Grade: r.Grade, Kind: string(r.Kind)},
		Ratio: RatioFrom(pr), Fallback: table(r, pr)}
}

func chosen(model, effort string) Preference {
	return Preference{Model: model, Effort: effort, Script: "pick"}
}

func TestRouteChosenAssignsTheChoiceAsItIs(t *testing.T) {
	r := req(KindBackend, 3, RiskLow, ContextMedium)
	a := RouteChosen(r, chosen("opus", "high"), table(r, CatalogPrices{}), allAvail(), Budget{})
	if a.Blocked() || a.Model != "opus" || a.Effort != "high" || a.Tier != 3 || a.Tool != "claude" || a.Preferred != "opus" || a.PreferredScript != "pick" {
		t.Fatalf("a choice far from the tier still stands: %+v", a)
	}
	if a.EstLowMicros <= 0 || a.EstHighMicros <= a.EstLowMicros || len(a.Considered) != 1 || !a.Considered[0].Chosen {
		t.Fatalf("estimate and record: %+v", a)
	}
	if !strings.Contains(a.Reason, "the routing script pick chose opus/high") {
		t.Fatalf("reason: %s", a.Reason)
	}
	// No effort is the tool's default.
	if a := RouteChosen(r, Preference{Model: "haiku"}, table(r, CatalogPrices{}), allAvail(), Budget{}); a.Blocked() || a.Effort != "" || !strings.Contains(a.Reason, "the planner chose haiku/default") {
		t.Fatalf("planner's choice: %+v", a)
	}
}

func TestRouteChosenBlocksWhenNothingWasChosen(t *testing.T) {
	r := req(KindBackend, 3, RiskLow, ContextMedium)
	a := RouteChosen(r, Preference{}, table(r, testPrices), allAvail(), Budget{})
	if !a.Blocked() || a.Model != "" || !strings.Contains(a.Reason, "no routing rubric chose a builder") || len(a.Considered) != 0 || a.Tier != 3 {
		t.Fatalf("%+v", a)
	}
}

func TestRouteChosenBlocksWhenTheChoiceCannotRun(t *testing.T) {
	r := req(KindBackend, 4, RiskLow, ContextMedium)
	cases := []struct {
		name   string
		av     fakeAvail
		pr     Prices
		b      Budget
		reason string
	}{
		{"not installed", fakeAvail{missing: map[string]bool{"opus": true}}, testPrices, Budget{}, "not installed"},
		{"rate limited", fakeAvail{limited: map[string]bool{"opus": true}}, testPrices, Budget{}, "rate limited"},
		{"no price", allAvail(), fakePrices{}, Budget{}, "no price"},
		{"over budget", allAvail(), testPrices, Budget{Limited: true}, "remaining budget"},
	}
	for _, c := range cases {
		a := RouteChosen(r, chosen("opus", ""), table(r, c.pr), c.av, c.b)
		if !a.Blocked() || a.Model != "" || !strings.Contains(a.Reason, c.reason) || !strings.Contains(a.Reason, "so you decide") || len(a.Considered) != 1 || a.Considered[0].Eligible {
			t.Errorf("%s: %+v", c.name, a)
		}
	}
	// A budget equal to the low estimate passes.
	free := RouteChosen(r, chosen("opus", ""), table(r, testPrices), allAvail(), Budget{})
	if a := RouteChosen(r, chosen("opus", ""), table(r, testPrices), allAvail(), Budget{Limited: true, RemainingMicros: free.EstLowMicros}); a.Blocked() {
		t.Fatalf("budget equal to the low estimate must pass: %+v", a)
	}
}

func TestPropertyRouteChosenIsDeterministicAndRespectsLimits(t *testing.T) {
	estimators := map[string]func(Request) CostEstimator{
		"table":    func(r Request) CostEstimator { return table(r, testPrices) },
		"forecast": func(r Request) CostEstimator { return forecastOf(r, testPrices) },
	}
	for name, estimatorOf := range estimators {
		t.Run(name, func(t *testing.T) { checkRouteChosenProperties(t, estimatorOf) })
	}
}

func checkRouteChosenProperties(t *testing.T, estimatorOf func(Request) CostEstimator) {
	rng := rand.New(rand.NewSource(1))
	models := []string{"", "haiku", "sonnet", "opus", "fable"}
	for i := 0; i < 2000; i++ {
		r, av, b := randomRequest(rng), randomAvail(rng), randomBudget(rng)
		pick := Preference{Model: models[rng.Intn(len(models))], Effort: Efforts[rng.Intn(len(Efforts))]}
		x := RouteChosen(r, pick, estimatorOf(r), av, b)
		if y := RouteChosen(r, pick, estimatorOf(r), av, b); !reflect.DeepEqual(x, y) {
			t.Fatalf("not deterministic for %+v:\n%+v\n%+v", r, x, y)
		}
		if tier, _ := DeriveTier(r); x.Tier != tier {
			t.Fatalf("tier %d != derived %d", x.Tier, tier)
		}
		if x.Blocked() {
			if x.Model != "" {
				t.Fatalf("a blocked piece names no model: %+v", x)
			}
			continue
		}
		if pick.Model == "" || x.Model != pick.Model || x.Effort != pick.Effort {
			t.Fatalf("assigned something other than the choice: %+v for %+v", x, pick)
		}
		if av.missing[x.Model] || av.limited[x.Model] || (b.Limited && x.EstLowMicros > b.RemainingMicros) {
			t.Fatalf("assigned a model that cannot run: %+v", x)
		}
	}
}

func TestPropertyTierIsMonotonicInGrade(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	for i := 0; i < 500; i++ {
		r := randomRequest(rng)
		prev := 0
		for grade := 1; grade <= 5; grade++ {
			r.Grade = grade
			tier, _ := DeriveTier(r)
			if tier < prev {
				t.Fatalf("raising the grade to %d lowered the tier (%d < %d) for %+v", grade, tier, prev, r)
			}
			prev = tier
		}
	}
}

// A piece that was sent back too often is never moved by code: the owner decides.
func TestEscalateAlwaysBlocksAndKeepsTheRecord(t *testing.T) {
	r := req(KindBackend, 2, RiskLow, ContextMedium)
	a := RouteChosen(r, chosen("sonnet", "low"), table(r, testPrices), allAvail(), Budget{})
	b := Escalate(a, "verification failed")
	if !b.Blocked() || b.Model != "" || len(b.Escalations) != 1 || b.Escalations[0].Reason != "verification failed" || !strings.Contains(b.Reason, "you decide") {
		t.Fatalf("%+v", b)
	}
	if a.Blocked() || len(a.Escalations) != 0 {
		t.Fatal("Escalate must not change its input")
	}
	if c := Escalate(b, "again"); len(c.Escalations) != 2 || !c.Blocked() {
		t.Fatalf("%+v", c)
	}
}

func TestPreferenceOfPutsTheScriptFirst(t *testing.T) {
	p := Piece{Model: "sonnet"}
	if got := PreferenceOf(p); got != (Preference{Model: "sonnet"}) {
		t.Fatalf("planner: %+v", got)
	}
	p.ScriptRoute = &ScriptRoute{Reviewer: "haiku", ReviewerScript: "r"}
	if got := PreferenceOf(p); got != (Preference{Model: "sonnet"}) {
		t.Fatalf("a script that chose only the reviewer leaves the planner's builder: %+v", got)
	}
	p.ScriptRoute.Builder, p.ScriptRoute.BuilderEffort, p.ScriptRoute.BuilderScript = "opus", "high", "pick"
	if got := PreferenceOf(p); got != (Preference{Model: "opus", Effort: "high", Script: "pick"}) {
		t.Fatalf("script: %+v", got)
	}
	if got := PreferenceOf(Piece{}); got != (Preference{}) {
		t.Fatalf("none: %+v", got)
	}
}
