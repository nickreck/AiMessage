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
// features, y the amounts, k the spreads, and group the commission of each.
type observations struct {
	x     [][]float64
	y, k  []float64
	group []string
}

// observe is what the pieces, sorted by group, tell part p on feature set fs.
func observe(pieces []PieceSample, fs featureSet, p part) observations {
	var o observations
	for _, s := range pieces {
		extra, y, ok := p.observe(s)
		if !ok {
			continue
		}
		o.x = append(o.x, append(fs.vector(s.Traits), extra...))
		o.y, o.k, o.group = append(o.y, y), append(o.k, s.spread()), append(o.group, s.Group)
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

// byGroup is a copy of pieces sorted by group, keeping their order within a group, so the same
// commissions given in another order fit the same model.
func byGroup(pieces []PieceSample) []PieceSample {
	out := slices.Clone(pieces)
	slices.SortStableFunc(out, func(a, b PieceSample) int { return cmp.Compare(a.Group, b.Group) })
	return out
}

// fitInto fits o and puts the model in dst, keeping dst when o cannot be fitted.
func fitInto(dst *LogModel, o observations, set string) {
	m, ok := FitLog(o.x, o.y, o.k)
	if !ok {
		return
	}
	m.Basis, m.Features = BasisHistory, set
	*dst = m
}

// Fit fits every model it has enough history for, the piece models on the feature set named set
// (FeatureBase for one it does not know), and keeps def for the rest. It is pure: the same samples
// give the same models.
func Fit(pieces []PieceSample, comms []CommissionSample, set string, def Models) Models {
	out := def
	fs := featureSetOf(set)
	sorted := byGroup(pieces)
	for _, p := range parts {
		if o := observe(sorted, fs, p); len(o.x) >= MinForecastPieces {
			fitInto(p.model(&out), o, fs.name)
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
	if len(master.x) >= MinForecastCommissions {
		fitInto(&out.Master, master, "")
	}
	if len(plan.x) >= MinForecastCommissions {
		fitInto(&out.PlanCost, plan, "")
		fitInto(&out.PlanTime, observations{x: plan.x, y: planTime}, "")
	}
}

// Score is how well a feature set forecasts one part on history it was not fitted on: N held-out
// pieces, MedianMiss the median factor between their actual and predicted amounts (1 is exact,
// 2 twice or half; 0 when N is 0), and InRange the share of them inside their forecast range.
type Score struct {
	Set        string  `json:"set"`
	Part       string  `json:"part"`
	N          int     `json:"n"`
	MedianMiss float64 `json:"median_miss"`
	InRange    float64 `json:"in_range"`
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
	return backtest(observe(byGroup(pieces), fs, p), set, part)
}

// backtest scores o, whose observations are sorted by group.
func backtest(o observations, set, part string) Score {
	var misses []float64
	inRange := 0
	for start := 0; start < len(o.x); {
		end := start + 1
		for end < len(o.x) && o.group[end] == o.group[start] {
			end++
		}
		m, ok := FitLog(slices.Concat(o.x[:start], o.x[end:]), slices.Concat(o.y[:start], o.y[end:]), slices.Concat(o.k[:start], o.k[end:]))
		for i := start; ok && i < end; i++ {
			miss := math.Abs(math.Log(o.y[i]) - math.Log(m.Median(o.x[i])))
			misses = append(misses, miss)
			if miss <= forecastZ*m.Sigma*o.k[i] {
				inRange++
			}
		}
		start = end
	}
	s := Score{Set: set, Part: part, N: len(misses)}
	if s.N > 0 {
		s.MedianMiss = math.Exp(median(misses))
		s.InRange = float64(inRange) / float64(s.N)
	}
	return s
}

// minGain is how much lower than FeatureBase's a richer set's MedianMiss must be for it to be
// chosen, so a set that only fits the noise better is not.
const minGain = 0.02

// Select fits the models the history supports best. Each piece part with at least
// MinForecastPieces usable pieces from MinForecastCommissions commissions is backtested on every
// feature set and fitted on the set chosen: FeatureBase unless a richer one misses at least
// minGain less, and among those the one that misses least (the one with fewer features on a tie).
// A part with less history keeps def's model, and the commission models are fitted as Fit fits
// them. scores are every backtest it ran.
func Select(pieces []PieceSample, comms []CommissionSample, def Models) (Models, []Score) {
	out := def
	fitCommissions(comms, &out)
	sorted := byGroup(pieces)
	var scores []Score
	for _, p := range parts {
		obs := make([]observations, len(featureSets))
		for i, fs := range featureSets {
			obs[i] = observe(sorted, fs, p)
		}
		if len(obs[0].x) < MinForecastPieces || obs[0].groups() < MinForecastCommissions {
			continue
		}
		partScores := make([]Score, len(featureSets))
		for i, fs := range featureSets {
			partScores[i] = backtest(obs[i], fs.name, p.name)
		}
		scores = append(scores, partScores...)
		best := choose(partScores)
		fitInto(p.model(&out), obs[best], featureSets[best].name)
	}
	return out, scores
}

// choose is the index of the set to fit among scores, which follow featureSets: 0 (FeatureBase)
// unless a richer set misses at least minGain less than it, and then the one that misses least.
func choose(scores []Score) int {
	base := scores[0]
	best := 0
	for i, s := range scores[1:] {
		beatsBase := base.N > 0 && s.N > 0 && s.MedianMiss <= base.MedianMiss*(1-minGain)
		if beatsBase && (best == 0 || s.MedianMiss < scores[best].MedianMiss) {
			best = i + 1
		}
	}
	return best
}
