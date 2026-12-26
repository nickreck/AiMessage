package forecast

import (
	"fmt"
	"math"
	"testing"
	"time"
)

// fixedRatio prices sonnet at 1, opus at 2 and nothing else.
func fixedRatio(model string) (float64, bool) {
	switch model {
	case "", "sonnet":
		return 1, true
	case "opus":
		return 2, true
	}
	return 0, false
}

func TestFitLogRecoversAnExactModel(t *testing.T) {
	var x [][]float64
	var y []float64
	for a := 0; a < 5; a++ {
		for b := 1; b <= 4; b++ {
			x = append(x, []float64{1, float64(a), float64(b)})
			y = append(y, math.Exp(-1+0.3*float64(a)+0.5*float64(b)))
		}
	}
	m, ok := FitLog(x, y, nil)
	if !ok || m.N != 20 {
		t.Fatalf("%v %+v", ok, m)
	}
	for i, want := range []float64{-1, 0.3, 0.5} {
		if math.Abs(m.Coef[i]-want) > 0.01 {
			t.Errorf("coef %d = %v, want %v", i, m.Coef[i], want)
		}
	}
	if m.Sigma != 0.05 {
		t.Errorf("an exact fit has the smallest spread, got %v", m.Sigma)
	}
	again, _ := FitLog(x, y, nil)
	for i := range m.Coef {
		if again.Coef[i] != m.Coef[i] {
			t.Fatal("the same samples gave another fit")
		}
	}
}

func TestFitLogNeedsEnoughUsableSamples(t *testing.T) {
	x := [][]float64{{1, 1}, {1, 2}, {1, 3}, {1, 4}}
	if _, ok := FitLog(x[:3], []float64{1, 2, 3}, nil); ok {
		t.Error("three samples for two features should not fit")
	}
	if _, ok := FitLog(x, []float64{1, 0, -1, 2}, nil); ok {
		t.Error("amounts that are not positive are left out, leaving too few")
	}
	if _, ok := FitLog(x, []float64{1, 2, 3, 4}, nil); !ok {
		t.Error("four samples for two features should fit")
	}
}

func plan(n int, spec float64, builder string) []PlannedPiece {
	out := make([]PlannedPiece, n)
	for i := range out {
		out[i] = PlannedPiece{Traits: Traits{Grade: 3, Yes: 6, Blast: 3, Specificity: spec}, Builder: builder, Reviewer: "sonnet"}
	}
	return out
}

func TestForecastCostSplitsTheLikelyCostAndBracketsIt(t *testing.T) {
	fc, ok := ForecastCost(DefaultModels(), plan(3, 0.5, "opus"), "opus", fixedRatio)
	if !ok {
		t.Fatal("not priced")
	}
	if fc.BuildersMicros <= 0 || fc.ReviewersMicros <= 0 || fc.MasterMicros <= 0 || fc.BuildersMicros+fc.ReviewersMicros+fc.MasterMicros != fc.P50Micros {
		t.Errorf("split %+v", fc)
	}
	if !(fc.LowMicros < fc.P50Micros && fc.P50Micros < fc.HighMicros) {
		t.Errorf("range %+v", fc)
	}
	if fc.Basis != BasisDefaults || fc.Specificity != 0.5 {
		t.Errorf("%+v", fc)
	}
}

func TestAMoreSpecificPlanHasANarrowerRange(t *testing.T) {
	width := func(spec float64) float64 {
		fc, _ := ForecastCost(DefaultModels(), plan(3, spec, "opus"), "opus", fixedRatio)
		return float64(fc.HighMicros) / float64(fc.LowMicros)
	}
	vague, half, exact := width(0), width(0.5), width(1)
	if !(exact < half && half < vague) {
		t.Errorf("widths: exact %v, half %v, vague %v", exact, half, vague)
	}
	a, _ := ForecastCost(DefaultModels(), plan(3, 0, "opus"), "opus", fixedRatio)
	b, _ := ForecastCost(DefaultModels(), plan(3, 1, "opus"), "opus", fixedRatio)
	if a.P50Micros != b.P50Micros {
		t.Errorf("specificity moves the range, not the likely cost: %d %d", a.P50Micros, b.P50Micros)
	}
}

func TestMorePiecesCostMoreWithARelativelyNarrowerRange(t *testing.T) {
	one, _ := ForecastCost(DefaultModels(), plan(1, 0.5, "sonnet"), "opus", fixedRatio)
	six, _ := ForecastCost(DefaultModels(), plan(6, 0.5, "sonnet"), "opus", fixedRatio)
	if six.P50Micros <= one.P50Micros {
		t.Errorf("six pieces %d, one %d", six.P50Micros, one.P50Micros)
	}
	if float64(six.HighMicros)/float64(six.LowMicros) >= float64(one.HighMicros)/float64(one.LowMicros) {
		t.Errorf("six pieces should miss relatively less than one: %+v %+v", six, one)
	}
}

func TestAPricierBuilderCostsMore(t *testing.T) {
	s, _ := ForecastCost(DefaultModels(), plan(2, 0.5, "sonnet"), "opus", fixedRatio)
	o, _ := ForecastCost(DefaultModels(), plan(2, 0.5, "opus"), "opus", fixedRatio)
	if o.BuildersMicros <= s.BuildersMicros || o.ReviewersMicros != s.ReviewersMicros {
		t.Errorf("opus %+v, sonnet %+v", o, s)
	}
}

func TestForecastCostWithoutAPriceIsNotMade(t *testing.T) {
	if _, ok := ForecastCost(DefaultModels(), plan(2, 0.5, "mystery"), "opus", fixedRatio); ok {
		t.Error("a builder without a price")
	}
	p := plan(1, 0.5, "opus")
	p[0].Reviewer = "mystery"
	if _, ok := ForecastCost(DefaultModels(), p, "opus", fixedRatio); ok {
		t.Error("a reviewer without a price")
	}
	fc, ok := ForecastCost(DefaultModels(), plan(1, 0.5, "opus"), "mystery", fixedRatio)
	if !ok || fc.MasterMicros != 0 {
		t.Errorf("a master without a price leaves its part out: %v %+v", ok, fc)
	}
}

func TestPieceTimesNarrowWithSpecificity(t *testing.T) {
	p50, p85 := PieceTimes(DefaultModels().Duration, []Traits{{Grade: 3, Yes: 5, Blast: 2, Specificity: 0}, {Grade: 3, Yes: 5, Blast: 2, Specificity: 1}})
	if p50[0] != p50[1] || p50[0] <= 0 {
		t.Fatalf("p50 %v", p50)
	}
	if !(p85[1] > p50[1] && p85[1] < p85[0]) {
		t.Errorf("p85 %v (vague, exact) around p50 %v", p85, p50)
	}
}

func samplePieces(n int, d time.Duration) []PieceSample {
	out := make([]PieceSample, n)
	for i := range out {
		out[i] = PieceSample{Traits: Traits{Grade: 1 + i%5, Yes: i % 9, Blast: 1 + i%4, Specificity: 0.5},
			Group: fmt.Sprint("w", i%MinForecastCommissions), BuilderRatio: 1, BuilderMicros: int64(1_000_000 * (1 + i%5)), ReviewerRatio: 1, ReviewMicros: 300_000, Duration: d}
	}
	return out
}

func TestFitUsesHistoryOnlyWhenThereIsEnough(t *testing.T) {
	few := Fit(samplePieces(MinForecastPieces-1, time.Hour), nil, FeatureBase, DefaultModels())
	if few.Builder.Basis != BasisDefaults || few.Duration.Basis != BasisDefaults || few.Master.Basis != BasisDefaults {
		t.Errorf("too few: %+v", few)
	}
	enough := Fit(samplePieces(MinForecastPieces, time.Hour), nil, FeatureBase, DefaultModels())
	if enough.Builder.Basis != BasisHistory || enough.Reviewer.Basis != BasisHistory || enough.Duration.Basis != BasisHistory {
		t.Errorf("enough: %+v", enough)
	}
	if enough.PlanCost.Basis != BasisDefaults {
		t.Error("no commissions: planning keeps the default")
	}
	// Every piece took an hour: the fit says an hour.
	if d := enough.Duration.PieceMedian(Traits{Grade: 3, Yes: 2, Blast: 2}); math.Abs(d-3600) > 36 {
		t.Errorf("duration %v s", d)
	}
}

func TestFitLearnsPlanningFromGuessedCommissions(t *testing.T) {
	var comms []CommissionSample
	for i := 0; i < MinForecastCommissions; i++ {
		g := 1 + i%4
		comms = append(comms, CommissionSample{Pieces: g, Guess: g, PlannerRatio: 2, PlanMicros: int64(2_000_000 * g), PlanTime: time.Duration(g) * 5 * time.Minute, MasterMicros: int64(1_000_000 * g)})
	}
	unguessed := append([]CommissionSample(nil), comms...)
	for i := range unguessed {
		unguessed[i].Guess = 0
	}
	if m := Fit(nil, unguessed, FeatureBase, DefaultModels()); m.PlanCost.Basis != BasisDefaults || m.Master.Basis != BasisHistory {
		t.Errorf("without guesses: %+v", m)
	}
	m := Fit(nil, comms, FeatureBase, DefaultModels())
	if m.PlanCost.Basis != BasisHistory || m.PlanTime.Basis != BasisHistory {
		t.Fatalf("%+v", m)
	}
	// $2 per guessed piece on opus, which costs twice the reference.
	pf, ok := ForecastPlanning(m, 3, "opus", fixedRatio)
	if !ok || math.Abs(float64(pf.P50Micros)-6_000_000) > 60_000 || math.Abs(float64(pf.P50Sec)-900) > 9 {
		t.Errorf("%+v", pf)
	}
}

func TestForecastPlanning(t *testing.T) {
	m := DefaultModels()
	small, _ := ForecastPlanning(m, 1, "opus", fixedRatio)
	big, _ := ForecastPlanning(m, 8, "opus", fixedRatio)
	if big.P50Micros <= small.P50Micros || big.P50Sec <= small.P50Sec {
		t.Errorf("small %+v, big %+v", small, big)
	}
	if !(small.LowMicros < small.P50Micros && small.P50Micros < small.HighMicros && small.P50Sec < small.P85Sec) {
		t.Errorf("%+v", small)
	}
	none, _ := ForecastPlanning(m, 0, "opus", fixedRatio)
	two, _ := ForecastPlanning(m, 2, "opus", fixedRatio)
	if none.Guess != 0 || none.P50Micros != two.P50Micros {
		t.Errorf("no guess forecasts two pieces: %+v %+v", none, two)
	}
	cheap, _ := ForecastPlanning(m, 2, "sonnet", fixedRatio)
	if cheap.P50Micros >= two.P50Micros || cheap.P50Sec != two.P50Sec {
		t.Errorf("a cheaper planner costs less in the same time: %+v %+v", cheap, two)
	}
	if _, ok := ForecastPlanning(m, 2, "mystery", fixedRatio); ok {
		t.Error("a planner without a price")
	}
}

func TestDefaultModelsAreComplete(t *testing.T) {
	m := DefaultModels()
	for name, lm := range map[string]LogModel{"builder": m.Builder, "reviewer": m.Reviewer, "duration": m.Duration, "master": m.Master, "plan_cost": m.PlanCost, "plan_time": m.PlanTime} {
		want := 4
		switch name {
		case "builder":
			want = 5
		case "master", "plan_cost", "plan_time":
			want = 2
		}
		if len(lm.Coef) != want || lm.Sigma <= 0 || lm.Basis != BasisDefaults {
			t.Errorf("%s: %+v", name, lm)
		}
	}
}

func TestBuilderRange(t *testing.T) {
	m := DefaultModels()
	tr := Traits{Grade: 3, Yes: 6, Blast: 3, Specificity: 0.5}
	p50, low, high, ok := BuilderRange(m, tr, "opus", fixedRatio)
	if !ok || !(0 < low && low < p50 && p50 < high) {
		t.Fatalf("%v %d %d %d", ok, low, p50, high)
	}
	fc, _ := ForecastCost(m, []PlannedPiece{{Traits: tr, Builder: "opus", Reviewer: "sonnet"}}, "opus", fixedRatio)
	if p50 != fc.BuildersMicros {
		t.Errorf("likely %d, the plan forecast's builder %d", p50, fc.BuildersMicros)
	}
	if w := math.Log(float64(high) / float64(p50)); math.Abs(w-forecastZ*m.Builder.Sigma) > 1e-3 {
		t.Errorf("half-width %v, want the builder's sigma at a half-specific piece", w)
	}
	exact := tr
	exact.Specificity = 1
	_, el, eh, _ := BuilderRange(m, exact, "opus", fixedRatio)
	if float64(eh)/float64(el) >= float64(high)/float64(low) {
		t.Errorf("an exact piece's range %d..%d is not narrower than %d..%d", el, eh, low, high)
	}
	if _, _, _, ok := BuilderRange(m, tr, "mystery", fixedRatio); ok {
		t.Error("a builder without a price")
	}
}
