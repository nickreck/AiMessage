// Package predict holds Guild's predictors. A predictor is pure: it reads only the as-of view (or
// the ledger entries) it is given, never the store or the clock, and returns forecast values and
// the inputs that led to them. The engine stamps when, why and with what provenance.
package predict

import (
	"time"

	"github.com/nickreck/guild/internal/analytics"
	"github.com/nickreck/guild/internal/eval/asof"
	"github.com/nickreck/guild/internal/eval/record"
)

// Info names a predictor and what it predicts.
type Info struct {
	Name    string
	Version string
	Target  string
	// Shadow predictors are captured and scored but shown only in the forecast report.
	Shadow bool
}

// Variant is how evaluation names the predictor: "<name>@<version>".
func (i Info) Variant() string { return i.Name + "@" + i.Version }

// forecast is a forecast of this predictor for a request, with only the predictor's part filled in.
func (i Info) forecast(workID, pieceID string) record.Forecast {
	return record.Forecast{WorkID: workID, PieceID: pieceID, Target: i.Target, Predictor: i.Name, PredictorVersion: i.Version}
}

// The predictors.
var (
	// ExpectedFinish is the Delivery tab's finish forecast.
	ExpectedFinish = Info{Name: "delivery.expected_finish", Version: "1", Target: record.TargetRemainingSec}
	// RemainingByMilestone is the stage-aware finish forecast, tried out in shadow.
	RemainingByMilestone = Info{Name: "delivery.remaining", Version: "2", Target: record.TargetRemainingSec, Shadow: true}
	// RecordedPieceCost and RecordedRequestCost are the cost estimates production recorded in the ledger.
	RecordedPieceCost   = Info{Name: "factory.estimate", Version: "1", Target: record.TargetPieceCost}
	RecordedRequestCost = Info{Name: "factory.estimate", Version: "1", Target: record.TargetRequestCost}
	// RepricedPieceCost is each routed piece re-priced with the current token table and prices.
	RepricedPieceCost = Info{Name: "factory.estimate.current_table", Version: "1", Target: record.TargetPieceCost, Shadow: true}
)

// All lists every predictor, for reports that compare them.
func All() []Info {
	return []Info{ExpectedFinish, RemainingByMilestone, RecordedPieceCost, RecordedRequestCost, RepricedPieceCost}
}

// TimePredictor forecasts from the history as it stood at a moment.
type TimePredictor interface {
	Info() Info
	// Forecast is the request's forecasts at the view's time; nil when it cannot say.
	Forecast(v asof.View, workID string) []record.Forecast
}

// TimePredictors are the finish forecasts captured for every open request.
func TimePredictors() []TimePredictor {
	return []TimePredictor{ExpectedFinishPredictor{}, RemainingPredictor{}}
}

// TimePredictorNamed finds a finish predictor by name.
func TimePredictorNamed(name string) (TimePredictor, bool) {
	for _, p := range TimePredictors() {
		if p.Info().Name == name {
			return p, true
		}
	}
	return nil, false
}

// quantileForecast is a finish forecast of P50 and P85 seconds remaining.
func quantileForecast(f record.Forecast, p50, p85 time.Duration, inputs map[string]any) []record.Forecast {
	f.Quantiles = []record.Quantile{{P: 0.5, Value: p50.Seconds()}, {P: 0.85, Value: p85.Seconds()}}
	f.Inputs = inputs
	return []record.Forecast{f}
}

// ExpectedFinishPredictor is the Delivery tab's maths: the P50 and P85 lead time of delivered
// requests, less the request's age, never below zero. Like the Delivery tab it learns from every
// delivered request, because an open request has no type yet.
type ExpectedFinishPredictor struct{}

// Info implements TimePredictor.
func (ExpectedFinishPredictor) Info() Info { return ExpectedFinish }

// Forecast implements TimePredictor.
func (ExpectedFinishPredictor) Forecast(v asof.View, workID string) []record.Forecast {
	req, ok := v.Request(workID)
	if !ok {
		return nil
	}
	hist := v.History()
	leads := make([]time.Duration, 0, len(hist))
	for _, h := range hist {
		leads = append(leads, h.LeadTime())
	}
	p50, p85, n, ok := analytics.LeadTimeQuantiles(nil, leads)
	if !ok {
		return nil
	}
	age := v.Time().Sub(req.CreatedAt)
	left := func(q time.Duration) time.Duration { return max(q-age, 0) }
	return quantileForecast(ExpectedFinish.forecast(workID, ""), left(p50), left(p85),
		map[string]any{"age_sec": age.Seconds(), "history_n": n, "history_scope": "all"})
}

// RemainingPredictor forecasts from the furthest milestone the request has reached: of the
// delivered requests that reached it, those that took longer from there than the request has
// already spent there, by how much longer. With fewer than three such requests it falls back to
// the milestone before (measuring the time spent from there), down to planning.
type RemainingPredictor struct{}

// Info implements TimePredictor.
func (RemainingPredictor) Info() Info { return RemainingByMilestone }

// Forecast implements TimePredictor.
func (RemainingPredictor) Forecast(v asof.View, workID string) []record.Forecast {
	req, ok := v.Request(workID)
	if !ok {
		return nil
	}
	ms := v.Milestones(workID)
	reached, _ := ms.Furthest()
	hist := v.History()
	for used := reached; used >= asof.Planning; used-- {
		elapsed := v.Time().Sub(ms[used])
		var left []time.Duration
		for _, h := range hist {
			if h.Milestones[used].IsZero() {
				continue
			}
			if rem := h.DeliveredAt.Sub(h.Milestones[used]); rem > elapsed {
				left = append(left, rem-elapsed)
			}
		}
		p50, p85, n, ok := analytics.LeadTimeQuantiles(nil, left)
		if !ok {
			continue
		}
		pieces := v.Pieces(workID)
		merged := 0
		for _, p := range pieces {
			if p.Merged {
				merged++
			}
		}
		return quantileForecast(RemainingByMilestone.forecast(workID, ""), p50, p85, map[string]any{
			"milestone": reached.String(), "milestone_used": used.String(), "elapsed_sec": elapsed.Seconds(), "history_n": n,
			"age_sec": v.Time().Sub(req.CreatedAt).Seconds(), "pieces_known": len(pieces), "pieces_merged": merged,
			"plan_grade": v.PlanGrade(workID), "guessed_type": v.GuessedType(workID),
		})
	}
	return nil
}
