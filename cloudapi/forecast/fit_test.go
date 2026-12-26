package forecast

import (
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"testing"
	"time"
)

// kindCost is how much more a piece of each kind costs in the history that depends on kind.
var kindCost = map[string]float64{"backend": 4, "ui": 2, "docs": 1}

// history is commissions of perCommission pieces each, whose builder costs $1 a grade times
// costOf(kind), with a seeded log-normal miss, so the same call gives the same history.
func history(commissions, perCommission int, costOf func(kind string) float64) []PieceSample {
	rng := rand.New(rand.NewPCG(1, 2))
	kinds := []string{"backend", "ui", "docs"}
	var out []PieceSample
	for c := range commissions {
		for i := range perCommission {
			n := c*perCommission + i
			kind := kinds[(n+c)%3]
			grade := 1 + n%5
			cats := map[string]int{"security": 1 + rng.IntN(5), "novelty": 1 + rng.IntN(5)}
			miss := math.Exp(0.3 * rng.NormFloat64())
			out = append(out, PieceSample{
				Group:        fmt.Sprintf("w%02d", c),
				Traits:       Traits{Grade: grade, Yes: n % 7, Blast: 1 + n%4, Specificity: 0.5, Kind: kind, Categories: cats},
				BuilderRatio: 1, BuilderMicros: int64(1e6 * float64(grade) * costOf(kind) * miss),
				ReviewerRatio: 1, ReviewMicros: int64(3e5 * miss),
				Duration: time.Duration(float64(time.Hour) * miss),
			})
		}
	}
	return out
}

func byKind(kind string) float64 { return kindCost[kind] }
func anyKind(string) float64     { return 1 }

func TestBacktestScoresTheSetThatFitsBetter(t *testing.T) {
	h := history(20, 6, byKind)
	base := Backtest(h, FeatureBase, PartBuilder)
	kind := Backtest(h, FeatureKindEffort, PartBuilder)
	if base.N != len(h) || kind.N != len(h) || base.Set != FeatureBase || kind.Part != PartBuilder {
		t.Fatalf("every piece is forecast once: base %+v, kind %+v", base, kind)
	}
	if !(kind.MedianMiss >= 1 && kind.MedianMiss < base.MedianMiss) {
		t.Errorf("kind misses %v, base %v", kind.MedianMiss, base.MedianMiss)
	}
	if kind.InRange <= 0 || kind.InRange > 1 {
		t.Errorf("in range %v", kind.InRange)
	}
	for _, s := range []Score{Backtest(h, "mystery", PartBuilder), Backtest(h, FeatureBase, "mystery")} {
		if s.N != 0 || s.MedianMiss != 0 {
			t.Errorf("an unknown set or part scores nothing: %+v", s)
		}
	}
}

// One commission alone cannot be left out and fitted on the rest.
func TestBacktestOfOneCommissionScoresNothing(t *testing.T) {
	if s := Backtest(history(1, 30, anyKind), FeatureBase, PartDuration); s.N != 0 || s.MedianMiss != 0 || s.InRange != 0 {
		t.Errorf("%+v", s)
	}
}

func TestSelectPicksKindEffortWhereCostDependsOnKind(t *testing.T) {
	m, scores := Select(history(20, 6, byKind), nil, DefaultModels())
	if m.Builder.Features != FeatureKindEffort || m.Builder.Basis != BasisHistory || m.Builder.N != 120 {
		t.Errorf("builder %+v, scores %+v", m.Builder, scores)
	}
	if len(scores) != len(parts)*(len(featureSets)+1) {
		t.Errorf("%d scores, want every set and the rubric formula of every part", len(scores))
	}
	if err := Valid(m); err != nil {
		t.Errorf("a selected model is not valid: %v", err)
	}
	backend := Traits{Grade: 3, Kind: "backend", Specificity: 0.5}
	docs := Traits{Grade: 3, Kind: "docs", Specificity: 0.5}
	if r := m.Builder.PieceMedian(backend, 0) / m.Builder.PieceMedian(docs, 0); r < 3 || r > 5.5 {
		t.Errorf("backend costs %vx docs, want about 4x", r)
	}
}

func TestSelectKeepsBaseWhereKindDoesNotMatter(t *testing.T) {
	m, scores := Select(history(20, 6, anyKind), nil, DefaultModels())
	for _, lm := range []LogModel{m.Builder, m.Reviewer, m.Duration} {
		if lm.Features != FeatureBase || lm.Basis != BasisHistory {
			t.Errorf("%+v, scores %+v", lm, scores)
		}
	}
}

func TestChooseNeedsTheGain(t *testing.T) {
	score := func(miss ...float64) []Score {
		out := make([]Score, len(miss))
		for i, m := range miss {
			out[i] = Score{N: 10, MedianMiss: m}
		}
		return out
	}
	for _, tt := range []struct {
		name   string
		scores []Score
		want   int
	}{
		{"base is best", score(2, 2.1, 2.2), 0},
		{"1% better is not enough", score(2, 1.98, 1.98), 0},
		{"2% better is", score(2, 1.96, 1.99), 1},
		{"a tie goes to fewer features", score(2, 1.5, 1.5), 1},
		{"each step up needs the gain over the last", score(2, 1.5, 1.48), 1},
		{"the richest when it gains again", score(2, 1.5, 1.4), 2},
		{"a set that scored nothing", []Score{{N: 10, MedianMiss: 2}, {}, {N: 10, MedianMiss: 1.5}}, 2},
		{"base scored nothing", []Score{{}, {N: 10, MedianMiss: 1.5}, {N: 10, MedianMiss: 1.4}}, 0},
	} {
		if got := choose(tt.scores); got != tt.want {
			t.Errorf("%s: %d, want %d", tt.name, got, tt.want)
		}
	}
}

func TestSelectKeepsTheDefaultsBelowTheMinimums(t *testing.T) {
	def := DefaultModels()
	for name, h := range map[string][]PieceSample{
		"too few pieces":      history(MinForecastCommissions, 1, byKind)[:MinForecastCommissions-1],
		"one piece short":     history(MinForecastCommissions, 2, byKind)[:MinForecastPieces-1],
		"too few commissions": history(MinForecastCommissions-1, 4, byKind),
	} {
		m, scores := Select(h, nil, def)
		if !reflect.DeepEqual(m, def) || len(scores) != 0 {
			t.Errorf("%s: %+v, scores %+v", name, m, scores)
		}
	}
	m, _ := Select(history(MinForecastCommissions, 2, byKind), nil, def)
	if m.Builder.Basis != BasisHistory {
		t.Errorf("at the minimums the history is used: %+v", m.Builder)
	}
}

func TestSelectFitsTheCommissionsAsFitDoes(t *testing.T) {
	var comms []CommissionSample
	for i := range MinForecastCommissions {
		g := 1 + i%4
		comms = append(comms, CommissionSample{Pieces: g, Guess: g, PlannerRatio: 2, PlanMicros: int64(2_000_000 * g), PlanTime: time.Duration(g) * 5 * time.Minute, MasterMicros: int64(1_000_000 * g)})
	}
	got, _ := Select(nil, comms, DefaultModels())
	want := Fit(nil, comms, FeatureBase, DefaultModels())
	if !reflect.DeepEqual(got, want) || got.Master.Basis != BasisHistory {
		t.Errorf("select %+v, fit %+v", got, want)
	}
}

// Samples skip the parts they say nothing of: an unknown price ratio, or no cost or duration.
func TestSamplesWithoutARatioAreLeftOut(t *testing.T) {
	h := history(20, 6, byKind)
	for i := range h {
		h[i].ReviewerRatio = 0
		if i%2 == 0 {
			h[i].BuilderRatio = 0
		}
	}
	m := Fit(h, nil, FeatureBase, DefaultModels())
	if m.Builder.N != len(h)/2 || m.Reviewer.Basis != BasisDefaults || m.Duration.N != len(h) {
		t.Errorf("builder %+v, reviewer %+v, duration %+v", m.Builder, m.Reviewer, m.Duration)
	}
}

// The same commissions in another order give the same models and scores.
func TestSelectIgnoresTheOrderOfTheCommissions(t *testing.T) {
	h := history(20, 6, byKind)
	want, wantScores := Select(h, nil, DefaultModels())
	rng := rand.New(rand.NewPCG(3, 4))
	for range 5 {
		got, gotScores := Select(interleaved(rng, h), nil, DefaultModels())
		if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(gotScores, wantScores) {
			t.Fatalf("another order gave another model:\n%+v\nwant\n%+v", got, want)
		}
	}
}

// interleaved is h with the commissions mixed in a random order, each commission's pieces in their
// own order.
func interleaved(rng *rand.Rand, h []PieceSample) []PieceSample {
	slots := make([]string, len(h))
	byGroup := map[string][]PieceSample{}
	for i, p := range h {
		slots[i] = p.Group
		byGroup[p.Group] = append(byGroup[p.Group], p)
	}
	rng.Shuffle(len(slots), func(i, j int) { slots[i], slots[j] = slots[j], slots[i] })
	out := make([]PieceSample, len(h))
	for i, g := range slots {
		out[i], byGroup[g] = byGroup[g][0], byGroup[g][1:]
	}
	return out
}
