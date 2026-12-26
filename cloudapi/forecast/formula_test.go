package forecast

import (
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"time"
)

// rubricFacts are the facts of factHistory, each true of about half its pieces.
var rubricFacts = []string{"adds_route", "edits_docs", "needs_migration", "touches_db"}

// factHistory is 20 commissions of 6 pieces each with random facts, a random novelty score and a
// random grade, whose builder costs exp(logCost(traits)) dollars with a seeded log-normal miss of
// 0.2, so the same call gives the same history.
func factHistory(logCost func(Traits) float64) []PieceSample {
	rng := rand.New(rand.NewPCG(5, 6))
	var out []PieceSample
	for c := range 20 {
		for i := range 6 {
			var facts []string
			for _, f := range rubricFacts {
				if rng.IntN(2) == 0 {
					facts = append(facts, f)
				}
			}
			tr := Traits{Grade: 1 + rng.IntN(5), Yes: rng.IntN(7), Blast: 1 + rng.IntN(5), Specificity: 0.5,
				Kind: []string{"backend", "ui", "docs"}[(c+i)%3], Categories: map[string]int{"novelty": 1 + rng.IntN(5)}, Facts: facts}
			miss := math.Exp(0.2 * rng.NormFloat64())
			out = append(out, PieceSample{
				Group: fmt.Sprintf("w%02d", c), Traits: tr,
				BuilderRatio: 1, BuilderMicros: int64(1e6 * math.Exp(logCost(tr)) * miss),
				ReviewerRatio: 1, ReviewMicros: int64(3e5 * miss),
				Duration: time.Duration(float64(time.Hour) * miss),
			})
		}
	}
	return out
}

// factDriven costs e^1 more with a route, e^0.7 more with a database change and e^0.3 more per
// point of novelty.
func factDriven(t Traits) float64 {
	return -1 + indicator(slices.Contains(t.Facts, "adds_route")) + 0.7*indicator(slices.Contains(t.Facts, "touches_db")) +
		0.3*float64(t.Categories["novelty"])
}

func noFacts(Traits) float64 { return 0 }

func TestFormulaCheck(t *testing.T) {
	for _, lambda := range []float64{0, 1, MaxLambda} {
		if err := (Formula{Terms: []string{"yes"}, Lambda: lambda}).Check(); err != nil {
			t.Errorf("lambda %v: %v", lambda, err)
		}
	}
	for name, f := range map[string]Formula{
		"a negative lambda":         {Lambda: -0.1},
		"a lambda over MaxLambda":   {Lambda: MaxLambda + 1},
		"a NaN lambda":              {Lambda: math.NaN()},
		"an infinite lambda":        {Lambda: math.Inf(1)},
		"a term CheckTerms refuses": {Terms: []string{"mystery"}},
	} {
		if err := f.Check(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestFitLogRidgeAtTheSmallestRidgeIsFitLog(t *testing.T) {
	h := history(20, 6, byKind)
	o := observe(h, featureSets[1].vector, parts[0])
	a, okA := FitLog(o.x, o.y, o.k)
	b, okB := FitLogRidge(o.x, o.y, o.k, 1e-3)
	if !okA || !okB || !reflect.DeepEqual(a, b) {
		t.Errorf("FitLog %+v, FitLogRidge at 1e-3 %+v", a, b)
	}
}

func TestALargerRidgeShrinksTheSlopesButNotTheIntercept(t *testing.T) {
	h := factHistory(factDriven)
	terms := []string{"fact:adds_route", "fact:touches_db", "category:novelty"}
	slopes := func(lambda float64) (float64, LogModel) {
		m, ok := FitFormula(h, PartBuilder, Formula{Terms: terms, Lambda: lambda})
		if !ok {
			t.Fatalf("lambda %v did not fit", lambda)
		}
		sum := 0.0
		for _, c := range m.Coef[1 : 1+len(terms)] {
			sum += math.Abs(c)
		}
		return sum, m
	}
	small, _ := slopes(0)
	mid, _ := slopes(10)
	large, m := slopes(MaxLambda)
	if !(large < mid && mid < small) {
		t.Errorf("slopes: lambda 0 %v, 10 %v, 1000 %v", small, mid, large)
	}
	// The intercept is free, so with the slopes held near 0 the model still predicts a typical cost.
	var logs []float64
	for _, p := range h {
		logs = append(logs, math.Log(float64(p.BuilderMicros)/1e6))
	}
	if got, want := m.Coef[0], median(logs); math.Abs(got-want) > 0.3 {
		t.Errorf("intercept at a large ridge %v, want about the median log cost %v", got, want)
	}
}

func TestFitFormulaRecoversTheCriteriasEffects(t *testing.T) {
	h := factHistory(factDriven)
	terms := []string{"fact:adds_route", "fact:touches_db", "category:novelty"}
	m, ok := FitFormula(h, PartBuilder, Formula{Terms: terms})
	if !ok {
		t.Fatal("did not fit")
	}
	if m.Features != FeatureTerms || m.Basis != BasisHistory || m.N != len(h) || !slices.Equal(m.Terms, terms) {
		t.Errorf("%+v", m)
	}
	for i, want := range []float64{-1, 1, 0.7, 0.3, 0} { // the last is the builder's log price ratio, always 0 here
		if math.Abs(m.Coef[i]-want) > 0.1 {
			t.Errorf("coef %d = %v, want about %v", i, m.Coef[i], want)
		}
	}
	terms[0] = "changed"
	if m.Terms[0] != "fact:adds_route" {
		t.Error("the model shares the formula's terms")
	}
	if err := Valid(Models{Builder: m, Reviewer: DefaultModels().Reviewer, Duration: DefaultModels().Duration,
		Master: DefaultModels().Master, PlanCost: DefaultModels().PlanCost, PlanTime: DefaultModels().PlanTime}); err != nil {
		t.Errorf("a fitted formula is not valid: %v", err)
	}
	if _, ok := FitFormula(h, "mystery", Formula{}); ok {
		t.Error("an unknown part fitted")
	}
	if _, ok := FitFormula(h, PartBuilder, Formula{Terms: []string{"mystery"}}); ok {
		t.Error("a formula Check refuses fitted")
	}
	if _, ok := FitFormula(h[:3], PartBuilder, Formula{Terms: terms}); ok {
		t.Error("too few pieces fitted")
	}
}

func TestBacktestFormulaOnBaseTermsIsTheBaseBacktest(t *testing.T) {
	h := interleaved(rand.New(rand.NewPCG(7, 8)), history(20, 6, byKind))
	for _, part := range []string{PartBuilder, PartReviewer, PartDuration} {
		want := Backtest(h, FeatureBase, part)
		got, preds := BacktestFormula(h, part, Formula{Terms: []string{"yes", "grade", "blast"}})
		if got.Set != FeatureTerms || got.Part != part || got.N != want.N || got.MedianMiss != want.MedianMiss || got.InRange != want.InRange {
			t.Errorf("%s: formula %+v, base %+v", part, got, want)
		}
		if len(preds) != got.N {
			t.Fatalf("%s: %d predictions for %d pieces", part, len(preds), got.N)
		}
	}
	_, preds := BacktestFormula(h, PartBuilder, Formula{Terms: []string{"yes"}})
	seen := map[int]bool{}
	inRange := 0
	for _, p := range preds {
		if seen[p.Index] {
			t.Fatalf("piece %d forecast twice", p.Index)
		}
		seen[p.Index] = true
		if want := float64(h[p.Index].BuilderMicros) / 1e6; p.Actual != want || p.Predicted <= 0 {
			t.Errorf("prediction %+v does not map back to its piece (cost %v)", p, want)
		}
		if p.InRange {
			inRange++
		}
	}
	if s, _ := BacktestFormula(h, PartBuilder, Formula{Terms: []string{"yes"}}); s.InRange != float64(inRange)/float64(len(preds)) {
		t.Errorf("in range %v, predictions say %d of %d", s.InRange, inRange, len(preds))
	}
	for name, s := range map[string]Score{
		"unknown part": first(BacktestFormula(h, "mystery", Formula{})),
		"bad formula":  first(BacktestFormula(h, PartBuilder, Formula{Lambda: -1})),
	} {
		if s.N != 0 || s.MedianMiss != 0 {
			t.Errorf("%s scores something: %+v", name, s)
		}
	}
	if s, _ := BacktestFormula(h, PartBuilder, Formula{Terms: []string{"yes"}, Lambda: 3}); s.Lambda != 3 {
		t.Errorf("the score carries the lambda: %+v", s)
	}
}

func first(s Score, _ []Prediction) Score { return s }

func TestRubricFormula(t *testing.T) {
	piece := func(cats []string, facts ...string) PieceSample {
		m := map[string]int{}
		for _, c := range cats {
			m[c] = 3
		}
		return PieceSample{Traits: Traits{Categories: m, Facts: facts}}
	}
	var h []PieceSample
	for i := range MinFactSupport {
		h = append(h, piece([]string{"security"}, "common", "Bad_Id"))
		if i < MinFactSupport-1 {
			h = append(h, piece(nil, "rare"))
		}
	}
	h = append(h, piece([]string{"novelty", "Odd-Category"}))
	got := RubricFormula(h, 3)
	want := []string{"category:novelty", "category:security", "fact:common", "kind:backend", "kind:docs", "kind:ui", "log_effort"}
	if !slices.Equal(got.Terms, want) || got.Lambda != 3 {
		t.Errorf("%+v, want %v", got, want)
	}
	if err := got.Check(); err != nil {
		t.Errorf("the rubric formula does not check: %v", err)
	}
	rng := rand.New(rand.NewPCG(9, 10))
	for range 5 {
		shuffled := slices.Clone(h)
		rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		if again := RubricFormula(shuffled, 3); !slices.Equal(again.Terms, want) {
			t.Fatalf("another order gave %v", again.Terms)
		}
	}
	if empty := RubricFormula(nil, 0); !slices.Equal(empty.Terms, []string{"kind:backend", "kind:docs", "kind:ui", "log_effort"}) {
		t.Errorf("no pieces: %v", empty.Terms)
	}
}

func TestRubricFormulaKeepsTheMostCommonCriteriaUnderMaxTerms(t *testing.T) {
	var h []PieceSample
	for i := range MaxTerms + 10 {
		facts := []string{fmt.Sprintf("f%03d", i)}
		if i < 20 {
			facts = append(facts, "everywhere")
		}
		for range MinFactSupport + min(1, i/10) { // the first 10 facts are the rarest
			h = append(h, PieceSample{Traits: Traits{Facts: facts}})
		}
	}
	got := RubricFormula(h, 1)
	if len(got.Terms) != MaxTerms || got.Check() != nil {
		t.Fatalf("%d terms, check %v", len(got.Terms), got.Check())
	}
	if !slices.Contains(got.Terms, "fact:everywhere") || !slices.Contains(got.Terms, "log_effort") {
		t.Errorf("the most common fact and the kind terms are kept: %v", got.Terms)
	}
	for i := range 10 {
		if rare := fmt.Sprintf("fact:f%03d", i); slices.Contains(got.Terms, rare) {
			t.Errorf("%s, of the fewest pieces, was kept over a more common one: %v", rare, got.Terms)
		}
	}
}

func TestSelectPicksTheRubricWhereFactsDriveCost(t *testing.T) {
	h := factHistory(factDriven)
	m, scores := Select(h, nil, DefaultModels())
	if m.Builder.Features != FeatureTerms || !slices.Contains(m.Builder.Terms, "fact:adds_route") || !slices.Contains(m.Builder.Terms, "category:novelty") {
		t.Fatalf("builder %+v, scores %+v", m.Builder, scores)
	}
	if slices.Contains(m.Builder.Terms, "grade") {
		t.Errorf("the rubric formula holds the grade: %v", m.Builder.Terms)
	}
	var rubric Score
	for _, s := range scores {
		if s.Part == PartBuilder && s.Set == SetRubric {
			rubric = s
		}
	}
	if rubric.N != len(h) || !slices.Contains(RubricLambdas(), rubric.Lambda) {
		t.Errorf("the rubric's score: %+v", rubric)
	}
	if err := Valid(m); err != nil {
		t.Errorf("a selected terms model is not valid: %v", err)
	}
	route := Traits{Facts: []string{"adds_route"}, Categories: map[string]int{"novelty": 3}, Specificity: 0.5}
	plain := Traits{Categories: map[string]int{"novelty": 3}, Specificity: 0.5}
	if r := m.Builder.PieceMedian(route, 0) / m.Builder.PieceMedian(plain, 0); r < 2 || r > 3.5 {
		t.Errorf("a route costs %vx, want about e", r)
	}
}

func TestSelectKeepsBaseWhereFactsAreNoise(t *testing.T) {
	m, scores := Select(factHistory(noFacts), nil, DefaultModels())
	for _, lm := range []LogModel{m.Builder, m.Reviewer, m.Duration} {
		if lm.Features != FeatureBase {
			t.Errorf("%+v, scores %+v", lm, scores)
		}
	}
}

func TestSelectWithFitsThePinnedFormula(t *testing.T) {
	h := factHistory(factDriven)
	pin := Formula{Terms: []string{"fact:touches_db", "kind:ui"}, Lambda: 2}
	m, scores := SelectWith(h, nil, DefaultModels(), map[string]Formula{PartReviewer: pin})
	if m.Reviewer.Features != FeatureTerms || !slices.Equal(m.Reviewer.Terms, pin.Terms) || m.Reviewer.Basis != BasisHistory || len(m.Reviewer.Coef) != 3 {
		t.Errorf("reviewer %+v", m.Reviewer)
	}
	want, _ := FitFormula(h, PartReviewer, pin)
	if !reflect.DeepEqual(m.Reviewer, want) {
		t.Errorf("reviewer %+v, FitFormula %+v", m.Reviewer, want)
	}
	var reviewer []Score
	for _, s := range scores {
		if s.Part == PartReviewer {
			reviewer = append(reviewer, s)
		}
	}
	if len(reviewer) != 1 || reviewer[0].Set != SetPinned || reviewer[0].Lambda != 2 || reviewer[0].N != len(h) {
		t.Errorf("a pinned part scores only its formula: %+v", reviewer)
	}
	auto, _ := Select(h, nil, DefaultModels())
	if !reflect.DeepEqual(m.Builder, auto.Builder) || !reflect.DeepEqual(m.Duration, auto.Duration) {
		t.Error("pinning the reviewer changed another part")
	}
	bad, _ := SelectWith(h, nil, DefaultModels(), map[string]Formula{PartReviewer: {Terms: []string{"mystery"}}})
	if !reflect.DeepEqual(bad.Reviewer, auto.Reviewer) {
		t.Errorf("a pin Check refuses is ignored: %+v", bad.Reviewer)
	}
	few, _ := SelectWith(h[:MinForecastPieces-1], nil, DefaultModels(), map[string]Formula{PartReviewer: pin})
	if !reflect.DeepEqual(few.Reviewer, DefaultModels().Reviewer) {
		t.Errorf("a pinned part below the minimums keeps the default: %+v", few.Reviewer)
	}
}

func TestSelectOnFactsIgnoresTheOrderOfTheCommissions(t *testing.T) {
	h := factHistory(factDriven)
	want, wantScores := Select(h, nil, DefaultModels())
	got, gotScores := Select(interleaved(rand.New(rand.NewPCG(11, 12)), h), nil, DefaultModels())
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(gotScores, wantScores) {
		t.Fatalf("another order gave another model:\n%+v\nwant\n%+v", got, want)
	}
}
