// Package forecast is what a commission will cost and how long it will take, learnt from the
// commissions already finished. The Guild cloud fits the models on every signed-in account's
// records and serves them; a Mac forecasts with the models it was served, or the shipped first
// cut. Both sides build the features here, so a model means the same on each.
//
// Every number is a plain function of the plan, the models it runs on and the history, so the
// same inputs always give the same forecast. Each amount is modelled on a log scale (a piece twice
// as big costs about twice as much, not $2 more): log(amount) is a weighted sum of what is known
// when the plan is made, fitted by least squares on the history. The spread of the history around
// that fit sets the range, and the plan's specificity narrows or widens it piece by piece.
//
// The package uses only the standard library, so any implementation of the cloud can import it.
package forecast

import (
	"math"
	"slices"
	"time"
)

// Where a model, and so an estimate, comes from.
const (
	// BasisHistory means the model was fitted on finished commissions.
	BasisHistory = "history"
	// BasisDefaults means there was too little history, so it is the shipped first cut.
	BasisDefaults = "defaults"
)

// MinForecastPieces and MinForecastCommissions are how many finished pieces and commissions the
// history needs before its own fit replaces the shipped one.
const (
	MinForecastPieces      = 20
	MinForecastCommissions = 10
)

// forecastShared is how much of the pieces' misses a commission shares (0 independent, 1 all
// the same way): a planner who underrates one piece tends to underrate the rest. 0.2 made the
// ranges of the first cut hold the actual cost of 20 of 27 past commissions (P15 to P85 aims at 70%).
const forecastShared = 0.2

// forecastZ is the normal quantile of the edges of a range: 15% below the low end, 15% above the
// high end (the same P85 the time estimate has always given).
const forecastZ = 1.0364

// LogModel predicts log(amount) as Coef · features. Sigma is the robust standard deviation of the
// history's log residuals, each divided by its sample's spread factor; N is how many samples it
// was fitted on and Basis whether it came from history or the shipped defaults. Features names the
// feature set of a piece model (empty means FeatureBase); the commission models have none. Terms
// are the terms of a FeatureTerms model, and empty for every other.
type LogModel struct {
	Coef     []float64 `json:"coef"`
	Sigma    float64   `json:"sigma"`
	N        int       `json:"n"`
	Basis    string    `json:"basis"`
	Features string    `json:"features,omitempty"`
	Terms    []string  `json:"terms,omitempty"`
}

// Median is the predicted amount: exp(Coef · x).
func (m LogModel) Median(x []float64) float64 {
	s := 0.0
	for i := 0; i < len(x) && i < len(m.Coef); i++ {
		s += m.Coef[i] * x[i]
	}
	return math.Exp(s)
}

// PieceMedian is the predicted amount of a piece with traits t, on the model's features followed
// by extra (the builder model's log price ratio). A model Valid refuses reads as FeatureBase.
func (m LogModel) PieceMedian(t Traits, extra ...float64) float64 {
	vector, err := vectorOf(m)
	if err != nil {
		vector = featureSets[0].vector
	}
	return m.Median(append(vector(t), extra...))
}

// minRidge is the ridge FitLog puts on the slopes: just enough that a feature that never varies
// does not make the system singular.
const minRidge = 1e-3

// FitLog fits a LogModel to positive amounts y with features x. spread[i] (1 when nil) is how
// spread out sample i is expected to be, so a vague sample's large miss weighs as much as a
// specific one's small miss. ok is false with too few usable samples (at least two more than
// features) or when the features cannot be told apart.
func FitLog(x [][]float64, y, spread []float64) (LogModel, bool) {
	return FitLogRidge(x, y, spread, minRidge)
}

// FitLogRidge is FitLog with lambda added to the normal equations for every coefficient but the
// first (the intercept), which pulls the slopes towards 0 the larger lambda is.
func FitLogRidge(x [][]float64, y, spread []float64, lambda float64) (LogModel, bool) {
	var xs [][]float64
	var ls, ks []float64
	for i := range x {
		if i < len(y) && y[i] > 0 && !math.IsInf(y[i], 0) {
			xs, ls = append(xs, x[i]), append(ls, math.Log(y[i]))
			k := 1.0
			if i < len(spread) && spread[i] > 0 {
				k = spread[i]
			}
			ks = append(ks, k)
		}
	}
	if len(xs) == 0 {
		return LogModel{}, false
	}
	n := len(xs[0])
	if len(xs) < n+2 {
		return LogModel{}, false
	}
	a := make([][]float64, n)
	b := make([]float64, n)
	for i := range a {
		a[i] = make([]float64, n)
		for j := range a[i] {
			for r := range xs {
				a[i][j] += xs[r][i] * xs[r][j]
			}
		}
		if i > 0 {
			a[i][i] += lambda
		}
		for r := range xs {
			b[i] += xs[r][i] * ls[r]
		}
	}
	coef, ok := solve(a, b)
	if !ok {
		return LogModel{}, false
	}
	m := LogModel{Coef: coef, N: len(xs)}
	res := make([]float64, len(xs))
	for r := range xs {
		res[r] = math.Abs(ls[r]-math.Log(m.Median(xs[r]))) / ks[r]
	}
	m.Sigma = max(1.4826*median(res), 0.05)
	return m, true
}

// solve solves a·x = b by Gaussian elimination with partial pivoting.
func solve(a [][]float64, b []float64) ([]float64, bool) {
	n := len(b)
	for c := 0; c < n; c++ {
		p := c
		for r := c + 1; r < n; r++ {
			if math.Abs(a[r][c]) > math.Abs(a[p][c]) {
				p = r
			}
		}
		if math.Abs(a[p][c]) < 1e-12 {
			return nil, false
		}
		a[c], a[p], b[c], b[p] = a[p], a[c], b[p], b[c]
		for r := 0; r < n; r++ {
			if r != c {
				f := a[r][c] / a[c][c]
				for k := c; k < n; k++ {
					a[r][k] -= f * a[c][k]
				}
				b[r] -= f * b[c]
			}
		}
	}
	x := make([]float64, n)
	for i := range x {
		x[i] = b[i] / a[i][i]
	}
	return x, true
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := slices.Clone(v)
	slices.Sort(s)
	if len(s)%2 == 1 {
		return s[len(s)/2]
	}
	return (s[len(s)/2-1] + s[len(s)/2]) / 2
}

// PriceRatio is what a model costs against the reference model for the same work; ok is false
// when either has no known price (a cost is never guessed).
type PriceRatio func(model string) (ratio float64, ok bool)

// Models are the fitted models. Builder predicts a builder's dollars from the piece features and
// the log price ratio of its model; Reviewer a reviewer's dollars (per reference model dollar) and
// Duration a piece's seconds from the piece features; Master the master's dollars (per reference
// dollar) after planning from [1, log pieces]; PlanCost and PlanTime the planning phase's dollars
// (per reference dollar) and seconds from [1, log guessed pieces].
type Models struct {
	Builder  LogModel `json:"builder"`
	Reviewer LogModel `json:"reviewer"`
	Duration LogModel `json:"duration"`
	Master   LogModel `json:"master"`
	PlanCost LogModel `json:"plan_cost"`
	PlanTime LogModel `json:"plan_time"`
}

// DefaultModels is the shipped first cut, fitted on FeatureBase on every commission available
// when it was made (December 2026: 30 commissions, 77 merged pieces, the planning models on the
// cheap model's guesses for all 30). A Mac uses it until the cloud serves it a model.
func DefaultModels() Models {
	d := func(sigma float64, n int, coef ...float64) LogModel {
		return LogModel{Coef: coef, Sigma: sigma, N: n, Basis: BasisDefaults}
	}
	return Models{
		Builder:  d(0.954, 77, -2.314, 0.167, 0.483, -0.065, 0.505),
		Reviewer: d(0.424, 77, -1.416, 0.054, 0.087, -0.066),
		Duration: d(0.771, 77, 4.282, 0.148, 0.427, -0.121),
		Master:   d(0.552, 27, -1.154, 1.292),
		PlanCost: d(0.711, 30, -1.142, 0.753),
		PlanTime: d(0.907, 30, 3.857, 1.312),
	}
}

// PlannedPiece is a piece of a plan to forecast: its traits and the builder and reviewer models
// it runs on.
type PlannedPiece struct {
	Traits
	Builder  string
	Reviewer string
}

// CostForecast is what building a plan is expected to cost, in micro-dollars: likely (P50), and a
// range that misses about 15% of the time on each side. Builders, Reviewers and Master split the
// likely cost. Specificity is the mean specificity of the pieces.
type CostForecast struct {
	P50Micros       int64   `json:"p50_micros"`
	LowMicros       int64   `json:"low_micros"`
	HighMicros      int64   `json:"high_micros"`
	BuildersMicros  int64   `json:"builders_micros"`
	ReviewersMicros int64   `json:"reviewers_micros"`
	MasterMicros    int64   `json:"master_micros"`
	Specificity     float64 `json:"specificity"`
	Basis           string  `json:"basis"`
}

// ForecastCost forecasts the builders of a plan's pieces, their reviewers and the master running
// them after planning. Each part's spread is the model's, scaled by the piece's specificity. The
// parts miss partly independently (see forecastShared), so a plan of many pieces has a relatively
// narrower range than one piece. ok is false when a model a piece runs on has no price.
func ForecastCost(m Models, pieces []PlannedPiece, master string, ratio PriceRatio) (CostForecast, bool) {
	var out CostForecast
	var vari, dev, specSum float64
	for _, p := range pieces {
		b, ok := builderDollars(m.Builder, p.Traits, p.Builder, ratio)
		if !ok {
			return CostForecast{}, false
		}
		rr, ok := ratio(p.Reviewer)
		if !ok {
			return CostForecast{}, false
		}
		k := p.spread()
		r := m.Reviewer.PieceMedian(p.Traits) * rr
		out.BuildersMicros += usdMicros(b)
		out.ReviewersMicros += usdMicros(r)
		vari += sq(b*k*m.Builder.Sigma) + sq(r*k*m.Reviewer.Sigma)
		dev += b*k*m.Builder.Sigma + r*k*m.Reviewer.Sigma
		specSum += min(1, max(0, p.Specificity))
	}
	if len(pieces) == 0 {
		return CostForecast{Basis: m.Builder.Basis, Specificity: 1}, true
	}
	if mr, ok := ratio(master); ok {
		mc := m.Master.Median(sizeFeatures(len(pieces))) * mr
		out.MasterMicros = usdMicros(mc)
		vari += sq(mc * m.Master.Sigma)
		dev += mc * m.Master.Sigma
	}
	total := float64(out.BuildersMicros+out.ReviewersMicros+out.MasterMicros) / 1e6
	sigma := math.Sqrt((1-forecastShared)*vari+forecastShared*sq(dev)) / max(total, 1e-9)
	out.P50Micros = out.BuildersMicros + out.ReviewersMicros + out.MasterMicros
	out.LowMicros = usdMicros(total * math.Exp(-forecastZ*sigma))
	out.HighMicros = usdMicros(total * math.Exp(forecastZ*sigma))
	out.Specificity = specSum / float64(len(pieces))
	out.Basis = m.Builder.Basis
	return out, true
}

// builderDollars is the likely cost of building a piece with traits t on the builder model
// named builder; ok is false when it has no price.
func builderDollars(m LogModel, t Traits, builder string, ratio PriceRatio) (float64, bool) {
	r, ok := ratio(builder)
	if !ok {
		return 0, false
	}
	return m.PieceMedian(t, math.Log(r)), true
}

// BuilderRange is what building one piece with traits t on the builder model named builder is
// expected to cost, in micro-dollars: likely (P50), and a range that misses about 15% of the time
// on each side, the builder model's spread scaled by the piece's specificity. ok is false when the
// builder has no price.
func BuilderRange(m Models, t Traits, builder string, ratio PriceRatio) (p50, low, high int64, ok bool) {
	b, ok := builderDollars(m.Builder, t, builder, ratio)
	if !ok {
		return 0, 0, 0, false
	}
	w := math.Exp(forecastZ * m.Builder.Sigma * t.spread())
	return usdMicros(b), usdMicros(b / w), usdMicros(b * w), true
}

// PieceTimes are the likely (P50) and late (P85) durations of each piece.
func PieceTimes(m LogModel, traits []Traits) (p50, p85 []time.Duration) {
	p50 = make([]time.Duration, len(traits))
	p85 = make([]time.Duration, len(traits))
	for i, t := range traits {
		s := m.PieceMedian(t)
		p50[i] = time.Duration(s * float64(time.Second)).Round(time.Second)
		p85[i] = time.Duration(s * math.Exp(forecastZ*m.Sigma*t.spread()) * float64(time.Second)).Round(time.Second)
	}
	return p50, p85
}

// PlanningForecast is what the planning phase is expected to cost and take before the plan is
// ready for approval, from how many pieces the sizing model guessed.
type PlanningForecast struct {
	Guess      int    `json:"guess_pieces"`
	P50Micros  int64  `json:"p50_micros"`
	LowMicros  int64  `json:"low_micros"`
	HighMicros int64  `json:"high_micros"`
	P50Sec     int64  `json:"p50_sec"`
	P85Sec     int64  `json:"p85_sec"`
	Basis      string `json:"basis"`
}

// ForecastPlanning forecasts the planning phase on the planner model from a guessed number of
// pieces (below 1 counts as 2, the most common plan size so far). ok is false when the planner
// model has no price.
func ForecastPlanning(m Models, guess int, planner string, ratio PriceRatio) (PlanningForecast, bool) {
	r, ok := ratio(planner)
	if !ok {
		return PlanningForecast{}, false
	}
	g := guess
	if g < 1 {
		g = 2
	}
	x := sizeFeatures(g)
	c := m.PlanCost.Median(x) * r
	t := m.PlanTime.Median(x)
	return PlanningForecast{
		Guess: guess, P50Micros: usdMicros(c),
		LowMicros: usdMicros(c * math.Exp(-forecastZ*m.PlanCost.Sigma)), HighMicros: usdMicros(c * math.Exp(forecastZ*m.PlanCost.Sigma)),
		P50Sec: int64(math.Round(t)), P85Sec: int64(math.Round(t * math.Exp(forecastZ*m.PlanTime.Sigma))),
		Basis: m.PlanCost.Basis,
	}, true
}

// sizeFeatures are the features of the commission models: a constant and the log of the number
// of pieces.
func sizeFeatures(pieces int) []float64 { return []float64{1, math.Log(float64(pieces))} }

func usdMicros(usd float64) int64 { return int64(math.Round(usd * 1e6)) }

func sq(x float64) float64 { return x * x }
