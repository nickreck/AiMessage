package factory

import (
	"math/rand"
	"reflect"
	"strings"
	"testing"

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

func TestDefaultTableValidates(t *testing.T) {
	cfg := DefaultConfig()
	if errs := cfg.Validate(CatalogPrices{}); len(errs) != 0 {
		t.Fatalf("default config has errors: %v", errs)
	}
}

func TestDefaultRoutingPicksTheSpecTiers(t *testing.T) {
	cfg := DefaultConfig()
	pr := CatalogPrices{}
	want := map[int]string{1: "haiku/low", 2: "haiku/medium", 3: "sonnet/medium", 4: "sonnet/high", 5: "opus/high"}
	for grade, w := range want {
		a := Route(req(KindBackend, grade, RiskLow, ContextMedium), cfg, allAvail(), pr, Budget{})
		if a.Blocked() || a.Model+"/"+a.Effort != w || a.Tier != grade {
			t.Errorf("grade %d: %+v, want %s", grade, a, w)
		}
		if a.EstLowMicros <= 0 || a.EstHighMicros <= a.EstLowMicros {
			t.Errorf("grade %d: range %d..%d", grade, a.EstLowMicros, a.EstHighMicros)
		}
	}
}

func TestRouteSkipsUnavailableCandidates(t *testing.T) {
	cfg := DefaultConfig()
	r := req(KindBackend, 2, RiskLow, ContextMedium)
	a := Route(r, cfg, fakeAvail{limited: map[string]bool{"haiku": true}}, testPrices, Budget{})
	if a.Model != "sonnet" || a.Effort != "low" {
		t.Fatalf("rate-limited haiku must fall to sonnet: %+v", a)
	}
	if !strings.Contains(a.Considered[0].Rejected, "rate limited") {
		t.Fatalf("reason: %+v", a.Considered)
	}
	a = Route(r, cfg, fakeAvail{missing: map[string]bool{"haiku": true}}, testPrices, Budget{})
	if a.Model != "sonnet" || !strings.Contains(a.Considered[0].Rejected, "not installed") {
		t.Fatalf("missing haiku: %+v", a)
	}
	a = Route(r, cfg, fakeAvail{missing: map[string]bool{"haiku": true, "sonnet": true}}, testPrices, Budget{})
	if !a.Blocked() || a.Model != "" || !strings.Contains(a.Reason, "no candidate can take it") {
		t.Fatalf("nothing available must block: %+v", a)
	}
}

func TestRouteBudget(t *testing.T) {
	cfg := DefaultConfig()
	r := req(KindBackend, 4, RiskLow, ContextMedium)
	free := Route(r, cfg, allAvail(), testPrices, Budget{})
	if free.Blocked() {
		t.Fatal("blocked without a budget")
	}
	enough := Route(r, cfg, allAvail(), testPrices, Budget{Limited: true, RemainingMicros: free.EstLowMicros})
	if enough.Blocked() || enough.Model != free.Model {
		t.Fatalf("budget equal to the low estimate must pass: %+v", enough)
	}
	exhausted := Route(r, cfg, allAvail(), testPrices, Budget{Limited: true, RemainingMicros: free.EstLowMicros - 1})
	if !exhausted.Blocked() || !strings.Contains(exhausted.Reason, "remaining budget") {
		t.Fatalf("budget below the low estimate must block: %+v", exhausted)
	}
	zero := Route(r, cfg, allAvail(), testPrices, Budget{Limited: true})
	if !zero.Blocked() {
		t.Fatalf("zero remaining budget must block: %+v", zero)
	}
}

func TestRouteKindFilterAndTies(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Table = Table{1: {{Model: "sonnet", Effort: "low", Kinds: []Kind{KindUI}}, {Model: "haiku", Effort: "low"}},
		2: {{Model: "b"}, {Model: "a"}}, 3: {{Model: "haiku"}}, 4: {{Model: "haiku"}}, 5: {{Model: "haiku"}}}
	pr := fakePrices{"haiku": 1, "sonnet": 1, "a": 1, "b": 1}
	// Equal prices: the first in table order wins, and a kind filter excludes sonnet for backend.
	if a := Route(req(KindUI, 1, RiskLow, ContextMedium), cfg, allAvail(), pr, Budget{}); a.Model != "sonnet" {
		t.Fatalf("ui tie goes to table order: %+v", a)
	}
	a := Route(req(KindBackend, 1, RiskLow, ContextMedium), cfg, allAvail(), pr, Budget{})
	if a.Model != "haiku" || !strings.Contains(a.Considered[0].Rejected, "applies only to ui") {
		t.Fatalf("backend skips the ui-only candidate: %+v", a)
	}
	if a := Route(req(KindBackend, 2, RiskLow, ContextMedium), cfg, allAvail(), pr, Budget{}); a.Model != "b" {
		t.Fatalf("tie in table order: %+v", a)
	}
}

func TestRouteUnpricedAndEmptyTier(t *testing.T) {
	cfg := DefaultConfig()
	a := Route(req(KindBackend, 3, RiskLow, ContextMedium), cfg, allAvail(), fakePrices{}, Budget{})
	if !a.Blocked() || !strings.Contains(a.Reason, "no price") {
		t.Fatalf("unpriced: %+v", a)
	}
	cfg.Table = Table{}
	a = Route(req(KindBackend, 3, RiskLow, ContextMedium), cfg, allAvail(), testPrices, Budget{})
	if !a.Blocked() || !strings.Contains(a.Reason, "no candidates") {
		t.Fatalf("empty tier: %+v", a)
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

func TestEscalationLadder(t *testing.T) {
	cfg := DefaultConfig()
	r := req(KindBackend, 2, RiskLow, ContextMedium)
	a := Route(r, cfg, allAvail(), testPrices, Budget{})
	if a.Tier != 2 {
		t.Fatalf("start: %+v", a)
	}
	b := Escalate(a, "verification failed", cfg, allAvail(), testPrices, Budget{})
	if b.Tier != 3 || b.Blocked() || b.Model != "sonnet" || len(b.Escalations) != 1 || b.Escalations[0].Reason != "verification failed" {
		t.Fatalf("first escalation: %+v", b)
	}
	if len(a.Escalations) != 0 {
		t.Fatal("Escalate must not change its input")
	}
	c := Escalate(b, "consult limit", cfg, allAvail(), testPrices, Budget{})
	if c.Tier != 4 || len(c.Escalations) != 2 || c.Blocked() {
		t.Fatalf("second escalation: %+v", c)
	}
	d := Escalate(c, "again", cfg, allAvail(), testPrices, Budget{})
	if !d.Blocked() || len(d.Escalations) != 3 || !strings.Contains(d.Reason, "owner decides") {
		t.Fatalf("third escalation must block: %+v", d)
	}
	top := Route(req(KindBackend, 5, RiskLow, ContextMedium), cfg, allAvail(), testPrices, Budget{})
	if e := Escalate(top, "x", cfg, allAvail(), testPrices, Budget{}); !e.Blocked() {
		t.Fatalf("no tier above 5: %+v", e)
	}
	// Nothing eligible in the higher tier blocks too.
	if e := Escalate(a, "x", cfg, fakeAvail{missing: map[string]bool{"sonnet": true}}, testPrices, Budget{}); !e.Blocked() || len(e.Escalations) != 1 {
		t.Fatalf("higher tier unavailable: %+v", e)
	}
}

func TestOverrideKeepsTheChoiceAndEstimates(t *testing.T) {
	cfg := DefaultConfig()
	a := Override(req(KindBackend, 2, RiskLow, ContextMedium), "opus", "high", cfg, allAvail(), CatalogPrices{})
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

func TestPropertyRouteIsDeterministic(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	cfg := DefaultConfig()
	for i := 0; i < 2000; i++ {
		r, av, b := randomRequest(rng), randomAvail(rng), randomBudget(rng)
		x := Route(r, cfg, av, CatalogPrices{}, b)
		y := Route(r, cfg, av, CatalogPrices{}, b)
		if !reflect.DeepEqual(x, y) {
			t.Fatalf("not deterministic for %+v:\n%+v\n%+v", r, x, y)
		}
	}
}

func TestPropertyChosenIsCheapestEligible(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	cfg := DefaultConfig()
	// A wider table so there are several candidates in each tier.
	cfg.Table = Table{
		1: {{Model: "haiku", Effort: "low"}, {Model: "sonnet", Effort: "low"}, {Model: "opus", Effort: "low"}},
		2: {{Model: "opus", Effort: "medium"}, {Model: "haiku", Effort: "medium"}, {Model: "sonnet", Effort: "low"}},
		3: {{Model: "fable", Effort: "low"}, {Model: "sonnet", Effort: "medium"}, {Model: "haiku", Effort: "high"}},
		4: {{Model: "sonnet", Effort: "high"}, {Model: "opus", Effort: "medium"}, {Model: "haiku", Effort: "max"}},
		5: {{Model: "opus", Effort: "high"}, {Model: "fable", Effort: "medium"}, {Model: "sonnet", Effort: "max"}},
	}
	for i := 0; i < 2000; i++ {
		r, av, b := randomRequest(rng), randomAvail(rng), randomBudget(rng)
		a := Route(r, cfg, av, testPrices, b)
		for _, c := range a.Considered {
			if !c.Eligible {
				continue
			}
			rng2, _ := EstimateCost(r, c.Model, c.Effort, cfg.Estimates, testPrices)
			if a.Blocked() {
				t.Fatalf("blocked with an eligible candidate %+v: %+v", c, a)
			}
			chosen, _ := EstimateCost(r, a.Model, a.Effort, cfg.Estimates, testPrices)
			if chosen.BaseMicros > rng2.BaseMicros {
				t.Fatalf("chose %s/%s (%d) over cheaper %s/%s (%d): %+v", a.Model, a.Effort, chosen.BaseMicros, c.Model, c.Effort, rng2.BaseMicros, a)
			}
		}
		if !a.Blocked() {
			if av.missing[a.Model] || av.limited[a.Model] {
				t.Fatalf("chose an unavailable model: %+v", a)
			}
			if b.Limited && a.EstLowMicros > b.RemainingMicros {
				t.Fatalf("chose over budget: %+v %+v", a, b)
			}
			chosen := 0
			for _, c := range a.Considered {
				if c.Chosen {
					chosen++
				}
			}
			if chosen != 1 {
				t.Fatalf("exactly one considered candidate is chosen, got %d: %+v", chosen, a)
			}
		}
	}
}

func TestPropertyTierIsMonotonicInGrade(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	cfg := DefaultConfig()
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
			if a := Route(r, cfg, allAvail(), testPrices, Budget{}); a.Tier != tier {
				t.Fatalf("assignment tier %d != derived %d", a.Tier, tier)
			}
		}
	}
}

func TestPropertyBudgetExhaustionBlocks(t *testing.T) {
	rng := rand.New(rand.NewSource(4))
	cfg := DefaultConfig()
	for i := 0; i < 500; i++ {
		r := randomRequest(rng)
		a := Route(r, cfg, allAvail(), CatalogPrices{}, Budget{Limited: true, RemainingMicros: 0})
		if !a.Blocked() {
			t.Fatalf("no budget left must block: %+v", a)
		}
	}
}

func TestPropertyEscalationNeverExceedsTheLadder(t *testing.T) {
	rng := rand.New(rand.NewSource(5))
	cfg := DefaultConfig()
	for i := 0; i < 500; i++ {
		a := Route(randomRequest(rng), cfg, randomAvail(rng), testPrices, Budget{})
		for step := 0; step < 5; step++ {
			n := Escalate(a, "r", cfg, allAvail(), testPrices, Budget{})
			if len(n.Escalations) > MaxEscalations+1 {
				t.Fatalf("escalations: %+v", n)
			}
			if !n.Blocked() && (n.Tier != a.Tier+1 || len(n.Escalations) > MaxEscalations) {
				t.Fatalf("escalation must move exactly one tier, at most %d times: %+v -> %+v", MaxEscalations, a, n)
			}
			a = n
			if a.Blocked() {
				break
			}
		}
	}
}

func TestTableValidateRejectsBadEntries(t *testing.T) {
	tbl := DefaultTable().Clone()
	tbl[6] = []Candidate{{Model: "haiku"}}
	tbl[2] = []Candidate{{Model: "mystery-9", Effort: "extreme", Kinds: []Kind{"nope"}}}
	delete(tbl, 4)
	errs := strings.Join(tbl.Validate(CatalogPrices{}), "\n")
	for _, want := range []string{"tier 6 does not exist", "unknown model \"mystery-9\"", "effort \"extreme\"", "kind \"nope\"", "tier 4 has no candidates"} {
		if !strings.Contains(errs, want) {
			t.Errorf("missing %q in:\n%s", want, errs)
		}
	}
	if len(DefaultTable()[2]) != 2 {
		t.Fatal("DefaultTable must be a fresh copy each time")
	}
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

func TestRoutePreferredHonoursTheFitAndFallsBack(t *testing.T) {
	cfg := DefaultConfig()
	pr := CatalogPrices{}
	r := req(KindBackend, 4, RiskLow, ContextMedium) // tier 4: sonnet/high, opus/medium

	// opus is offered in tier 4, so the planner's choice wins over the cheaper sonnet.
	a := RoutePreferred(r, "opus", cfg, allAvail(), pr, Budget{})
	if a.Blocked() || a.Model != "opus" || a.Preferred != "opus" || !strings.Contains(a.Reason, "the planner chose opus") {
		t.Fatalf("opus at tier 4: %+v", a)
	}
	// haiku is only offered in tiers 1-2, two steps below tier 4, so the preference is ignored.
	a = RoutePreferred(r, "haiku", cfg, allAvail(), pr, Budget{})
	if a.Model != "sonnet" || !strings.Contains(a.Reason, "the planner asked for haiku but it could not take this piece") {
		t.Fatalf("haiku two tiers down must fall back: %+v", a)
	}
	// One tier cheaper is allowed: sonnet/medium lives in tier 3.
	a = RoutePreferred(req(KindBackend, 5, RiskLow, ContextMedium), "sonnet", cfg, allAvail(), pr, Budget{})
	if a.Model != "sonnet" || a.Tier != 4 {
		t.Fatalf("sonnet one tier down: %+v", a)
	}
	// An unavailable preference falls back to the usual route.
	a = RoutePreferred(r, "opus", cfg, fakeAvail{missing: map[string]bool{"opus": true}}, pr, Budget{})
	if a.Model != "sonnet" || a.Preferred != "opus" {
		t.Fatalf("missing opus: %+v", a)
	}
	// No preference is plain Route.
	if got, want := RoutePreferred(r, "", cfg, allAvail(), pr, Budget{}), Route(r, cfg, allAvail(), pr, Budget{}); got.Model != want.Model || got.Preferred != "" {
		t.Fatalf("empty preference: %+v vs %+v", got, want)
	}
}

func TestValidateRejectsUnknownPreferredModel(t *testing.T) {
	if ValidPlannerModel("gpt") || !ValidPlannerModel("haiku") {
		t.Fatal("ValidPlannerModel")
	}
}

// requireOrderedEstimate checks that an assignment carries a point estimate inside its range.
func requireOrderedEstimate(t *testing.T, what string, a Assignment) {
	t.Helper()
	if a.EstBaseMicros <= 0 || a.EstLowMicros > a.EstBaseMicros || a.EstBaseMicros > a.EstHighMicros {
		t.Errorf("%s: low %d, base %d, high %d", what, a.EstLowMicros, a.EstBaseMicros, a.EstHighMicros)
	}
}

func TestAssignmentsCarryTheBaseEstimate(t *testing.T) {
	cfg := DefaultConfig()
	r := req(KindBackend, 4, RiskLow, ContextMedium)
	pr := CatalogPrices{}

	routed := Route(r, cfg, allAvail(), pr, Budget{})
	requireOrderedEstimate(t, "Route", routed)
	rng, ok := EstimateCost(r, routed.Model, routed.Effort, cfg.Estimates, pr)
	if !ok || routed.EstBaseMicros != rng.BaseMicros {
		t.Errorf("Route base %d, want the estimate's %d", routed.EstBaseMicros, rng.BaseMicros)
	}
	chosen := 0
	for _, c := range routed.Considered {
		if !c.Eligible {
			continue
		}
		if c.EstBaseMicros <= 0 || c.EstLowMicros > c.EstBaseMicros || c.EstBaseMicros > c.EstHighMicros {
			t.Errorf("considered %s: low %d, base %d, high %d", c.Model, c.EstLowMicros, c.EstBaseMicros, c.EstHighMicros)
		}
		if c.Chosen {
			chosen++
			if c.EstBaseMicros != routed.EstBaseMicros {
				t.Errorf("the chosen candidate's base %d differs from the assignment's %d", c.EstBaseMicros, routed.EstBaseMicros)
			}
		}
	}
	if chosen != 1 {
		t.Errorf("%d chosen candidates", chosen)
	}

	preferred := RoutePreferred(r, "opus", cfg, allAvail(), pr, Budget{})
	if preferred.Model != "opus" {
		t.Fatalf("setup: %+v", preferred)
	}
	requireOrderedEstimate(t, "RoutePreferred", preferred)

	overridden := Override(r, "opus", "high", cfg, allAvail(), pr)
	requireOrderedEstimate(t, "Override", overridden)
	if unpriced := Override(r, "unpriced-model", "", cfg, allAvail(), pr); unpriced.EstBaseMicros != 0 || unpriced.EstLowMicros != 0 {
		t.Errorf("Override of a model with no price must carry no estimate: %+v", unpriced)
	}

	escalated := Escalate(routed, "verification failed", cfg, allAvail(), pr, Budget{})
	if escalated.Blocked() {
		t.Fatalf("setup: %+v", escalated)
	}
	requireOrderedEstimate(t, "Escalate", escalated)
	if escalated.EstBaseMicros == routed.EstBaseMicros {
		t.Errorf("the escalated base %d must be the new route's, not the old %d", escalated.EstBaseMicros, routed.EstBaseMicros)
	}
	if routed.EstBaseMicros <= 0 {
		t.Error("Escalate changed its input")
	}
}

func TestBlockedAssignmentsHaveNoBaseEstimate(t *testing.T) {
	cfg := DefaultConfig()
	r := req(KindBackend, 4, RiskLow, ContextMedium)
	pr := CatalogPrices{}

	over := Route(r, cfg, allAvail(), pr, Budget{Limited: true})
	if !over.Blocked() || over.EstBaseMicros != 0 {
		t.Errorf("Route over budget: %+v", over)
	}
	// Candidates rejected for the budget keep their range, and the base with it.
	for _, c := range over.Considered {
		if c.Rejected != "" && c.EstLowMicros > 0 && c.EstBaseMicros <= 0 {
			t.Errorf("considered %s has a range but no base", c.Model)
		}
	}
	none := Route(r, cfg, fakeAvail{missing: map[string]bool{"sonnet": true, "opus": true}}, pr, Budget{})
	if !none.Blocked() || none.EstBaseMicros != 0 {
		t.Errorf("Route with nothing installed: %+v", none)
	}

	// An escalation that blocks drops the estimate of the assignment it started from.
	start := Route(r, cfg, allAvail(), pr, Budget{})
	if start.EstBaseMicros <= 0 {
		t.Fatalf("setup: %+v", start)
	}
	blocked := Escalate(start, "x", cfg, fakeAvail{missing: map[string]bool{"opus": true, "fable": true, "sonnet": true}}, pr, Budget{})
	if !blocked.Blocked() || blocked.EstBaseMicros != 0 || blocked.EstLowMicros != 0 || blocked.EstHighMicros != 0 {
		t.Errorf("Escalate to nothing: %+v", blocked)
	}
	tooMany := start
	tooMany.Escalations = make([]Escalation, MaxEscalations)
	if e := Escalate(tooMany, "x", cfg, allAvail(), pr, Budget{}); !e.Blocked() || e.EstBaseMicros != 0 {
		t.Errorf("Escalate past the limit: %+v", e)
	}
	top := Route(req(KindBackend, 5, RiskLow, ContextMedium), cfg, allAvail(), pr, Budget{})
	if e := Escalate(top, "x", cfg, allAvail(), pr, Budget{}); !e.Blocked() || e.EstBaseMicros != 0 {
		t.Errorf("Escalate from the top tier: %+v", e)
	}
}
