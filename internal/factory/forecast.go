package factory

import (
	"math"
	"slices"
	"strings"
	"time"
)

// The forecast: what a commission will cost and how long it will take, learnt from the
// commissions this Mac has already finished. Every number is a plain function of the plan, the
// models it runs on and the history, so the same inputs always give the same forecast. Each
// amount is modelled on a log scale (a piece twice as big costs about twice as much, not $2 more):
// log(amount) is a weighted sum of what is known when the plan is made, fitted by least squares on
// the history. The spread of the history around that fit sets the range, and the plan's
// specificity narrows or widens it piece by piece.

// ForecastReference is the model price ratios are measured against.
const ForecastReference = "sonnet"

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
// was fitted on and Basis whether it came from this Mac's history or the shipped defaults.
type LogModel struct {
	Coef  []float64 `json:"coef"`
	Sigma float64   `json:"sigma"`
	N     int       `json:"n"`
	Basis string    `json:"basis"`
}

// Median is the predicted amount: exp(Coef · x).
func (m LogModel) Median(x []float64) float64 {
	s := 0.0
	for i := 0; i < len(x) && i < len(m.Coef); i++ {
		s += m.Coef[i] * x[i]
	}
	return math.Exp(s)
}

// FitLog fits a LogModel to positive amounts y with features x. spread[i] (1 when nil) is how
// spread out sample i is expected to be, so a vague sample's large miss weighs as much as a
// specific one's small miss. ok is false with too few usable samples (at least two more than
// features) or when the features cannot be told apart.
func FitLog(x [][]float64, y, spread []float64) (LogModel, bool) {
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
	// Normal equations with a tiny ridge on the slopes, so a feature that never varies does not
	// make the system singular.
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
			a[i][i] += 1e-3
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

// PieceTraits is what the forecast knows of a piece once it is planned: its final grade, how
// many of the rubric's facts the planner answered yes, its blast radius score (1 to 5) and how
// specific it is (0 to 1, see Specificity).
type PieceTraits struct {
	Grade       int     `json:"grade"`
	Yes         int     `json:"yes"`
	Blast       int     `json:"blast"`
	Specificity float64 `json:"specificity"`
}

// TraitsOf reads the traits of a planned piece from the piece and its grade.
func TraitsOf(p Piece, g Grade) PieceTraits {
	yes := 0
	for _, a := range p.Facts {
		if a.Yes {
			yes++
		}
	}
	grade := g.Final
	if grade == 0 {
		grade = p.Grade
	}
	return PieceTraits{Grade: clampGrade(grade), Yes: yes, Blast: g.Score("blast_radius"), Specificity: Specificity(p, g)}
}

// features are the piece features every piece model uses: a constant, the yes answers, the grade
// and the blast radius.
func (t PieceTraits) features() []float64 {
	return []float64{1, float64(t.Yes), float64(clampGrade(t.Grade)), float64(min(5, max(1, t.Blast)))}
}

// spread is how wide the piece's range is against the history's typical spread: 0.6 for a fully
// specific piece, 1 for a half-specific one, 1.4 for a vague one.
func (t PieceTraits) spread() float64 {
	return 0.6 + 0.8*(1-min(1, max(0, t.Specificity)))
}

// Specificity says how pinned down a piece is, from 0 (vague) to 1 (exact): the mean of the share
// of its scope that names exact files rather than folders or globs, the share of its acceptance
// criteria that name something checkable (a path, a command, a test, code in backticks), and how
// settled the rubric's ambiguity category scores it (1 settled, 5 open).
func Specificity(p Piece, g Grade) float64 {
	exact := 0
	for _, s := range p.Scope {
		if exactPath(s) {
			exact++
		}
	}
	checkable := 0
	for _, a := range p.Acceptance {
		if checkableCriterion(a) {
			checkable++
		}
	}
	share := func(n, of int) float64 {
		if of == 0 {
			return 0
		}
		return float64(n) / float64(of)
	}
	settled := float64(5-min(5, max(1, g.Score("ambiguity")))) / 4
	return (share(exact, len(p.Scope)) + share(checkable, len(p.Acceptance)) + settled) / 3
}

func exactPath(s string) bool {
	s = strings.TrimPrefix(s, "./")
	if s == "" || strings.HasSuffix(s, "/") || strings.ContainsAny(s, "*?[") {
		return false
	}
	return strings.Contains(s[strings.LastIndex(s, "/")+1:], ".")
}

func checkableCriterion(a string) bool {
	if strings.Contains(a, "`") || strings.Contains(a, "/") {
		return true
	}
	l := strings.ToLower(a)
	for _, w := range []string{"go test", "swift test", "test", ".go", ".swift", ".md", "()"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

// PriceRatio is what a model costs against ForecastReference for the same work; ok is false when
// either has no known price (a cost is never guessed).
type PriceRatio func(model string) (ratio float64, ok bool)

// RatioFrom measures price ratios with pr on the token mix of a typical grade 3 piece.
func RatioFrom(pr Prices) PriceRatio {
	u, reqs := DefaultEstimates().TokensFor(Request{Grade: 3, Kind: KindBackend, Context: ContextMedium}, "medium")
	ref, refOK := pr.Cost(ForecastReference, u, reqs)
	return func(model string) (float64, bool) {
		if model == "" {
			model = ForecastReference
		}
		c, ok := pr.Cost(model, u, reqs)
		if !ok || !refOK || ref <= 0 || c <= 0 {
			return 0, false
		}
		return float64(c) / float64(ref), true
	}
}

// PieceSample is one finished piece of the history: its traits, the builder and reviewer models
// and what they cost, and how long it took from its builder starting to its merge.
type PieceSample struct {
	PieceTraits
	Builder       string
	BuilderMicros int64
	Reviewer      string
	ReviewMicros  int64
	Duration      time.Duration
}

// CommissionSample is one commission of the history: how many pieces its plan had, how many the
// sizing model guessed before planning (0 when it made no guess), what the planner cost and how
// long it took until the plan was ready for approval, and what the master cost after that.
type CommissionSample struct {
	Pieces       int
	Guess        int
	Planner      string
	PlanMicros   int64
	PlanTime     time.Duration
	MasterMicros int64
}

// ForecastModels are the fitted models. Builder predicts a builder's dollars from the piece
// features and the log price ratio of its model; Reviewer a reviewer's dollars (per reference
// model dollar) and Duration a piece's seconds from the piece features; Master the master's
// dollars (per reference dollar) after planning from [1, log pieces]; PlanCost and PlanTime the
// planning phase's dollars (per reference dollar) and seconds from [1, log guessed pieces].
type ForecastModels struct {
	Builder  LogModel `json:"builder"`
	Reviewer LogModel `json:"reviewer"`
	Duration LogModel `json:"duration"`
	Master   LogModel `json:"master"`
	PlanCost LogModel `json:"plan_cost"`
	PlanTime LogModel `json:"plan_time"`
}

// DefaultForecast is the shipped first cut, fitted with FitForecast on every commission available
// when it was made (December 2026: 30 commissions, 77 merged pieces, the planning models on the
// cheap model's guesses for all 30). A Mac with enough history of its own fits its own instead.
func DefaultForecast() ForecastModels {
	d := func(sigma float64, n int, coef ...float64) LogModel {
		return LogModel{Coef: coef, Sigma: sigma, N: n, Basis: BasisDefaults}
	}
	return ForecastModels{
		Builder:  d(0.954, 77, -2.314, 0.167, 0.483, -0.065, 0.505),
		Reviewer: d(0.424, 77, -1.416, 0.054, 0.087, -0.066),
		Duration: d(0.771, 77, 4.282, 0.148, 0.427, -0.121),
		Master:   d(0.552, 27, -1.154, 1.292),
		PlanCost: d(0.711, 30, -1.142, 0.753),
		PlanTime: d(0.907, 30, 3.857, 1.312),
	}
}

// FitForecast fits every model it has enough history for and keeps the default for the rest.
// It is pure: the same samples give the same models.
func FitForecast(pieces []PieceSample, comms []CommissionSample, ratio PriceRatio, def ForecastModels) ForecastModels {
	out := def
	var bx, rx, dx [][]float64
	var by, ry, dy, bk, rk, dk []float64
	for _, p := range pieces {
		f := p.features()
		if r, ok := ratio(p.Builder); ok && p.BuilderMicros > 0 {
			bx, by, bk = append(bx, append(slices.Clone(f), math.Log(r))), append(by, float64(p.BuilderMicros)/1e6), append(bk, p.spread())
		}
		if r, ok := ratio(p.Reviewer); ok && p.ReviewMicros > 0 {
			rx, ry, rk = append(rx, f), append(ry, float64(p.ReviewMicros)/1e6/r), append(rk, p.spread())
		}
		if p.Duration > 0 {
			dx, dy, dk = append(dx, f), append(dy, p.Duration.Seconds()), append(dk, p.spread())
		}
	}
	fit := func(dst *LogModel, x [][]float64, y, k []float64, need int) {
		if len(x) < need {
			return
		}
		if m, ok := FitLog(x, y, k); ok {
			m.Basis = BasisHistory
			*dst = m
		}
	}
	fit(&out.Builder, bx, by, bk, MinForecastPieces)
	fit(&out.Reviewer, rx, ry, rk, MinForecastPieces)
	fit(&out.Duration, dx, dy, dk, MinForecastPieces)
	var mx, px [][]float64
	var my, pc, pt []float64
	for _, c := range comms {
		r, ok := ratio(c.Planner)
		if !ok || c.Pieces < 1 {
			continue
		}
		if c.MasterMicros > 0 {
			mx, my = append(mx, []float64{1, math.Log(float64(c.Pieces))}), append(my, float64(c.MasterMicros)/1e6/r)
		}
		if c.Guess > 0 && c.PlanMicros > 0 && c.PlanTime > 0 {
			px = append(px, []float64{1, math.Log(float64(c.Guess))})
			pc, pt = append(pc, float64(c.PlanMicros)/1e6/r), append(pt, c.PlanTime.Seconds())
		}
	}
	fit(&out.Master, mx, my, nil, MinForecastCommissions)
	fit(&out.PlanCost, px, pc, nil, MinForecastCommissions)
	fit(&out.PlanTime, px, pt, nil, MinForecastCommissions)
	return out
}

// PlannedPiece is a piece of a plan to forecast: its traits and the builder and reviewer models
// it runs on.
type PlannedPiece struct {
	PieceTraits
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
func ForecastCost(m ForecastModels, pieces []PlannedPiece, master string, ratio PriceRatio) (CostForecast, bool) {
	var out CostForecast
	var vari, dev, specSum float64
	for _, p := range pieces {
		br, ok := ratio(p.Builder)
		if !ok {
			return CostForecast{}, false
		}
		rr, ok := ratio(p.Reviewer)
		if !ok {
			return CostForecast{}, false
		}
		f, k := p.features(), p.spread()
		b := m.Builder.Median(append(slices.Clone(f), math.Log(br)))
		r := m.Reviewer.Median(f) * rr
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
		mc := m.Master.Median([]float64{1, math.Log(float64(len(pieces)))}) * mr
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

// PieceTimes are the likely (P50) and late (P85) durations of each piece, for EstimateDuration.
func PieceTimes(m LogModel, traits []PieceTraits) (p50, p85 []time.Duration) {
	p50 = make([]time.Duration, len(traits))
	p85 = make([]time.Duration, len(traits))
	for i, t := range traits {
		s := m.Median(t.features())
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
func ForecastPlanning(m ForecastModels, guess int, planner string, ratio PriceRatio) (PlanningForecast, bool) {
	r, ok := ratio(planner)
	if !ok {
		return PlanningForecast{}, false
	}
	g := guess
	if g < 1 {
		g = 2
	}
	x := []float64{1, math.Log(float64(g))}
	c := m.PlanCost.Median(x) * r
	t := m.PlanTime.Median(x)
	return PlanningForecast{
		Guess: guess, P50Micros: usdMicros(c),
		LowMicros: usdMicros(c * math.Exp(-forecastZ*m.PlanCost.Sigma)), HighMicros: usdMicros(c * math.Exp(forecastZ*m.PlanCost.Sigma)),
		P50Sec: int64(math.Round(t)), P85Sec: int64(math.Round(t * math.Exp(forecastZ*m.PlanTime.Sigma))),
		Basis: m.PlanCost.Basis,
	}, true
}

func usdMicros(usd float64) int64 { return int64(math.Round(usd * 1e6)) }

func sq(x float64) float64 { return x * x }
