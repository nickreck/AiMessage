package forecast

import (
	"cmp"
	"math"
	"slices"
	"time"
)

// PieceSample is one finished piece of the history: the commission it belongs to (Group), its
// traits, what its builder and reviewer models cost against the reference model (0 when unknown,
// which leaves the sample out of that part), what they cost, and how long it took from its
// builder starting to its merge.
type PieceSample struct {
	Group string
	Traits
	BuilderRatio  float64
	ReviewerRatio float64
	BuilderMicros int64
	ReviewMicros  int64
	Duration      time.Duration
}

// CommissionSample is one commission of the history: how many pieces its plan had, how many the
// sizing model guessed before planning (0 when it made no guess), what its planner model costs
// against the reference model (0 when unknown, which leaves it out), what the planner cost and how
// long it took until the plan was ready for approval, and what the master cost after that.
type CommissionSample struct {
	Pieces       int
	Guess        int
	PlannerRatio float64
	PlanMicros   int64
	PlanTime     time.Duration
	MasterMicros int64
}

// The parts of a forecast that learn from pieces, as Score names them.
const (
	PartBuilder  = "builder"
	PartReviewer = "reviewer"
	PartDuration = "duration"
)

// part is one piece model: where it sits in Models, and what a sample tells it.
type part struct {
	name  string
	model func(*Models) *LogModel
	// observe is the extra features the part adds to the feature set's, and the amount it
	// predicts; ok is false when the sample says nothing of this part.
	observe func(PieceSample) (extra []float64, amount float64, ok bool)
	// extra is how many features observe adds.
	extra int
}

// parts are the piece models.
var parts = []part{
	{PartBuilder, func(m *Models) *LogModel { return &m.Builder }, observeBuilder, 1},
	{PartReviewer, func(m *Models) *LogModel { return &m.Reviewer }, observeReviewer, 0},
	{PartDuration, func(m *Models) *LogModel { return &m.Duration }, observeDuration, 0},
}

func observeBuilder(p PieceSample) ([]float64, float64, bool) {
	if p.BuilderRatio <= 0 || p.BuilderMicros <= 0 {
		return nil, 0, false
	}
	return []float64{math.Log(p.BuilderRatio)}, float64(p.BuilderMicros) / 1e6, true
}

func observeReviewer(p PieceSample) ([]float64, float64, bool) {
	if p.ReviewerRatio <= 0 || p.ReviewMicros <= 0 {
		return nil, 0, false
	}
	return nil, float64(p.ReviewMicros) / 1e6 / p.ReviewerRatio, true
}

func observeDuration(p PieceSample) ([]float64, float64, bool) {
	if p.Duration <= 0 {
		return nil, 0, false
	}
	return nil, p.Duration.Seconds(), true
}

func lookupPart(name string) (part, bool) {
	for _, p := range parts {
		if p.name == name {
			return p, true
		}
	}
	return part{}, false
}

// observations are the samples of one part on one feature set, grouped by commission: x the
// features, y the amounts, k the spreads, group the commission of each, and index where each sits
// in the pieces it was read from.
type observations struct {
	x     [][]float64
	y, k  []float64
	group []string
	index []int
}

// observe is what the pieces tell part p on the features vector gives, sorted by group and keeping
// their order within a group, so the same commissions given in another order fit the same model.
func observe(pieces []PieceSample, vector func(Traits) []float64, p part) observations {
	order := make([]int, len(pieces))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(pieces[a].Group, pieces[b].Group) })
	var o observations
	for _, i := range order {
		s := pieces[i]
		extra, y, ok := p.observe(s)
		if !ok {
			continue
		}
		o.x = append(o.x, append(vector(s.Traits), extra...))
		o.y, o.k = append(o.y, y), append(o.k, s.spread())
		o.group, o.index = append(o.group, s.Group), append(o.index, i)
	}
	return o
}

// groups is how many commissions the observations come from.
func (o observations) groups() int {
	n := 0
	for i := range o.group {
		if i == 0 || o.group[i] != o.group[i-1] {
			n++
		}
	}
	return n
}

// candidate is one way to fit a piece part: a named feature set, or terms with the ridge they are
// fitted with. set is what its Score is called.
type candidate struct {
	set      string
	features string
	terms    []string
	lambda   float64
	vector   func(Traits) []float64
}

// setCandidate fits the named feature set fs.
func setCandidate(fs featureSet) candidate {
	return candidate{set: fs.name, features: fs.name, vector: fs.vector}
}

// formulaCandidate fits formula f, scored as set.
func formulaCandidate(set string, f Formula) (candidate, error) {
	vector, err := f.vector()
	if err != nil {
		return candidate{}, err
	}
	return candidate{set: set, features: FeatureTerms, terms: f.Terms, lambda: f.Lambda, vector: vector}, nil
}

// fit fits o, with at least minRidge on the slopes.
func (c candidate) fit(o observations) (LogModel, bool) {
	m, ok := FitLogRidge(o.x, o.y, o.k, max(c.lambda, minRidge))
	if !ok {
		return LogModel{}, false
	}
	m.Basis, m.Features, m.Terms = BasisHistory, c.features, slices.Clone(c.terms)
	return m, true
}

// fitInto fits o with c and puts the model in dst, keeping dst when o cannot be fitted.
func fitInto(dst *LogModel, o observations, c candidate) {
	if m, ok := c.fit(o); ok {
		*dst = m
	}
}

// Fit fits every model it has enough history for, the piece models on the feature set named set
// (FeatureBase for one it does not know), and keeps def for the rest. It is pure: the same samples
// give the same models.
func Fit(pieces []PieceSample, comms []CommissionSample, set string, def Models) Models {
	out := def
	c := setCandidate(featureSetOf(set))
	for _, p := range parts {
		if o := observe(pieces, c.vector, p); len(o.x) >= MinForecastPieces {
			fitInto(p.model(&out), o, c)
		}
	}
	fitCommissions(comms, &out)
	return out
}

// fitCommissions fits the master and planning models of out on comms, each when there are
// MinForecastCommissions usable commissions.
func fitCommissions(comms []CommissionSample, out *Models) {
	var master, plan observations
	var planTime []float64
	for _, c := range comms {
		r := c.PlannerRatio
		if r <= 0 || c.Pieces < 1 {
			continue
		}
		if c.MasterMicros > 0 {
			master.x, master.y = append(master.x, sizeFeatures(c.Pieces)), append(master.y, float64(c.MasterMicros)/1e6/r)
		}
		if c.Guess > 0 && c.PlanMicros > 0 && c.PlanTime > 0 {
			plan.x, plan.y = append(plan.x, sizeFeatures(c.Guess)), append(plan.y, float64(c.PlanMicros)/1e6/r)
			planTime = append(planTime, c.PlanTime.Seconds())
		}
	}
	var noFeatureSet candidate
	if len(master.x) >= MinForecastCommissions {
		fitInto(&out.Master, master, noFeatureSet)
	}
	if len(plan.x) >= MinForecastCommissions {
		fitInto(&out.PlanCost, plan, noFeatureSet)
		fitInto(&out.PlanTime, observations{x: plan.x, y: planTime}, noFeatureSet)
	}
}

// The sets a Score names besides the named feature sets.
const (
	// SetRubric is the formula RubricFormula builds, at the lambda of RubricLambdas that
	// backtested best.
	SetRubric = "rubric"
	// SetPinned is a formula pinned to a part.
	SetPinned = "pinned"
)

// Score is how well a feature set forecasts one part on history it was not fitted on: N held-out
// pieces, MedianMiss the median factor between their actual and predicted amounts (1 is exact,
// 2 twice or half; 0 when N is 0), and InRange the share of them inside their forecast range.
// Lambda is the ridge a formula was fitted with, 0 for a named feature set.
type Score struct {
	Set        string  `json:"set"`
	Part       string  `json:"part"`
	N          int     `json:"n"`
	MedianMiss float64 `json:"median_miss"`
	InRange    float64 `json:"in_range"`
	Lambda     float64 `json:"lambda,omitempty"`
}

// Prediction is one held-out piece of a backtest: Index is where it sits in the pieces backtested,
// Actual and Predicted its amount and the forecast of it, and InRange whether the amount fell
// inside the forecast range.
type Prediction struct {
	Index     int     `json:"index"`
	Actual    float64 `json:"actual"`
	Predicted float64 `json:"predicted"`
	InRange   bool    `json:"in_range"`
}

// Backtest scores the feature set named set on the part (PartBuilder, PartReviewer or
// PartDuration) by leaving one commission out at a time: it fits the others and forecasts the
// pieces of the one left out. A set or part it does not know scores N 0. It costs one fit per
// commission.
func Backtest(pieces []PieceSample, set, part string) Score {
	fs, okSet := lookupFeatureSet(set)
	p, okPart := lookupPart(part)
	if !okSet || !okPart {
		return Score{Set: set, Part: part}
	}
	c := setCandidate(fs)
	c.set = set
	s, _ := backtest(observe(pieces, c.vector, p), c, part)
	return s
}

// backtest scores c on o, whose observations are sorted by group, and is every forecast it made.
func backtest(o observations, c candidate, part string) (Score, []Prediction) {
	var misses []float64
	var preds []Prediction
	inRange := 0
	for start := 0; start < len(o.x); {
		end := start + 1
		for end < len(o.x) && o.group[end] == o.group[start] {
			end++
		}
		rest := observations{x: slices.Concat(o.x[:start], o.x[end:]), y: slices.Concat(o.y[:start], o.y[end:]), k: slices.Concat(o.k[:start], o.k[end:])}
		m, ok := c.fit(rest)
		for i := start; ok && i < end; i++ {
			predicted := m.Median(o.x[i])
			miss := math.Abs(math.Log(o.y[i]) - math.Log(predicted))
			in := miss <= forecastZ*m.Sigma*o.k[i]
			misses = append(misses, miss)
			preds = append(preds, Prediction{Index: o.index[i], Actual: o.y[i], Predicted: predicted, InRange: in})
			if in {
				inRange++
			}
		}
		start = end
	}
	s := Score{Set: c.set, Part: part, N: len(misses), Lambda: c.lambda}
	if s.N > 0 {
		s.MedianMiss = math.Exp(median(misses))
		s.InRange = float64(inRange) / float64(s.N)
	}
	return s, preds
}

// minGain is how much lower than the simpler set's a richer set's MedianMiss must be for it to
// be chosen, so a set that only fits the noise better is not.
const minGain = 0.02

// Select is SelectWith with no part pinned.
func Select(pieces []PieceSample, comms []CommissionSample, def Models) (Models, []Score) {
	return SelectWith(pieces, comms, def, nil)
}

// SelectWith fits the models the history supports best. Each piece part with at least
// MinForecastPieces usable pieces from MinForecastCommissions commissions is fitted on the formula
// pinned to it by part name (scored as SetPinned), or else backtested on every named feature set
// and on the rubric formula and fitted on the one choose picks. A pin that does not pass
// Formula.Check is ignored. A part with less history keeps def's model, and the commission models
// are fitted as Fit fits them. scores are one per candidate backtested, the rubric formula's at
// its best lambda.
func SelectWith(pieces []PieceSample, comms []CommissionSample, def Models, pinned map[string]Formula) (Models, []Score) {
	out := def
	fitCommissions(comms, &out)
	rubric := RubricFormula(pieces, 0).Terms
	var scores []Score
	for _, p := range parts {
		if probe := observe(pieces, featureSets[0].vector, p); len(probe.x) < MinForecastPieces || probe.groups() < MinForecastCommissions {
			continue
		}
		c, partScores := choosePart(pieces, p, pinned, rubric)
		scores = append(scores, partScores...)
		fitInto(p.model(&out), observe(pieces, c.vector, p), c)
	}
	return out, scores
}

// choosePart is the candidate part p is fitted on, the formula pinned to it or else
// automaticChoice's, with the scores of what it backtested.
func choosePart(pieces []PieceSample, p part, pinned map[string]Formula, rubric []string) (candidate, []Score) {
	if c, ok := pinnedCandidate(pinned, p); ok {
		return c, []Score{c.score(pieces, p)}
	}
	return automaticChoice(pieces, p, rubric)
}

// pinnedCandidate is the formula pinned to part p; ok is false when there is none or it does not
// pass Formula.Check.
func pinnedCandidate(pinned map[string]Formula, p part) (candidate, bool) {
	f, ok := pinned[p.name]
	if !ok {
		return candidate{}, false
	}
	c, err := formulaCandidate(SetPinned, f)
	return c, err == nil
}

// score backtests c on what the pieces tell part p.
func (c candidate) score(pieces []PieceSample, p part) Score {
	s, _ := backtest(observe(pieces, c.vector, p), c, p.name)
	return s
}

// automaticChoice backtests part p on every named feature set and then on the rubric terms at its
// best lambda, and is the candidate choose picks with every score.
func automaticChoice(pieces []PieceSample, p part, rubric []string) (candidate, []Score) {
	cands := make([]candidate, 0, len(featureSets)+1)
	scores := make([]Score, 0, len(featureSets)+1)
	for _, fs := range featureSets {
		c := setCandidate(fs)
		cands, scores = append(cands, c), append(scores, c.score(pieces, p))
	}
	c, s := bestRubric(pieces, p, rubric)
	cands, scores = append(cands, c), append(scores, s)
	return cands[choose(scores)], scores
}

// bestRubric backtests part p on the rubric terms at each of RubricLambdas, and is the one with
// the smallest MedianMiss (the smallest lambda of a tie) with its score. Terms that do not pass
// CheckTerms score N 0.
func bestRubric(pieces []PieceSample, p part, terms []string) (candidate, Score) {
	best, bestScore := candidate{}, Score{Set: SetRubric, Part: p.name}
	vector, err := termsVector(terms)
	if err != nil {
		return best, bestScore
	}
	o := observe(pieces, vector, p)
	for _, lambda := range RubricLambdas() {
		c := candidate{set: SetRubric, features: FeatureTerms, terms: terms, lambda: lambda, vector: vector}
		if s, _ := backtest(o, c, p.name); s.N > 0 && (bestScore.N == 0 || s.MedianMiss < bestScore.MedianMiss) {
			best, bestScore = c, s
		}
	}
	return best, bestScore
}

// choose is the index of the set to fit among scores, which follow the candidates, fewest features
// first: the first, unless a richer set misses at least minGain less than the best so far, and
// so on up. A set that could not be scored is never chosen over one that was.
func choose(scores []Score) int {
	best := 0
	for i, s := range scores[1:] {
		if scores[best].N > 0 && s.N > 0 && s.MedianMiss <= scores[best].MedianMiss*(1-minGain) {
			best = i + 1
		}
	}
	return best
}
