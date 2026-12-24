package work

import (
	"fmt"
	"math"

	"github.com/nickreck/guild/cloudapi/forecast"
	"github.com/nickreck/guild/internal/store"
)

// PlanningEstimate is what a commission's planning phase is expected to cost and take, from the
// sizing model's guess of how many pieces its plan will have and the forecast models (see
// forecastModels).
type PlanningEstimate struct {
	forecast.PlanningForecast
	// SizedBy is the model that guessed the pieces; empty when it could not guess, so the
	// forecast assumed a plan of two pieces.
	SizedBy string  `json:"sized_by,omitempty"`
	LowUSD  float64 `json:"low_usd"`
	USD     float64 `json:"usd"`
	HighUSD float64 `json:"high_usd"`
}

// planningEstimateKey makes the planning estimate of a work item a one-time entry.
func planningEstimateKey(workID string) string { return "planning-estimate:" + workID }

// RecordPlanningEstimate writes the forecast of a commission's planning phase once, on the
// planner's model: from guess, the pieces sizedBy guessed (0 and "" when sizing failed). It does
// nothing when one is written already or the planner's model has no price.
func (s *Service) RecordPlanningEstimate(workID string, guess int, sizedBy string) error {
	w, err := s.Store.GetWork(workID)
	if err != nil {
		return err
	}
	planner := ""
	if mgrs, err := s.Store.WorkSessionsOfRole(workID, "manager"); err == nil && len(mgrs) > 0 {
		planner = mgrs[0].Model
	}
	models, ratio := s.forecastModels()
	fc, ok := forecast.ForecastPlanning(models, guess, planner, ratio)
	if !ok {
		return nil
	}
	e := PlanningEstimate{PlanningForecast: fc, SizedBy: sizedBy, LowUSD: usdOf(fc.LowMicros), USD: usdOf(fc.P50Micros), HighUSD: usdOf(fc.HighMicros)}
	if guess < 1 {
		e.SizedBy = ""
	}
	data := map[string]any{
		"guess_pieces": e.Guess, "sized_by": e.SizedBy, "basis": e.Basis,
		"p50_micros": e.P50Micros, "low_micros": e.LowMicros, "high_micros": e.HighMicros,
		"usd": e.USD, "low_usd": e.LowUSD, "high_usd": e.HighUSD, "p50_sec": e.P50Sec, "p85_sec": e.P85Sec,
	}
	_, created, err := s.appendEntry(w, store.WorkEntry{Kind: KindPlanningEstimate, FromRole: RoleSystem, Title: "Planning estimate",
		Body: planningText(e), Data: data, IdemKey: planningEstimateKey(workID)})
	if err == nil && created {
		s.changed(workID)
	}
	return err
}

// PlanningEstimateOf is the planning estimate recorded for a work item, or nil.
func (s *Service) PlanningEstimateOf(workID string) *PlanningEstimate {
	es, err := s.Store.EntriesOfKind(workID, KindPlanningEstimate)
	if err != nil || len(es) == 0 {
		return nil
	}
	d := es[0].Data
	num := func(k string) float64 { f, _ := d[k].(float64); return f }
	str := func(k string) string { v, _ := d[k].(string); return v }
	return &PlanningEstimate{
		PlanningForecast: forecast.PlanningForecast{Guess: int(num("guess_pieces")), P50Micros: int64(num("p50_micros")), LowMicros: int64(num("low_micros")),
			HighMicros: int64(num("high_micros")), P50Sec: int64(num("p50_sec")), P85Sec: int64(num("p85_sec")), Basis: str("basis")},
		SizedBy: str("sized_by"), LowUSD: num("low_usd"), USD: num("usd"), HighUSD: num("high_usd"),
	}
}

// planningText is the estimate in words, for the ledger.
func planningText(e PlanningEstimate) string {
	return fmt.Sprintf("Planning is likely to cost about %s (%s to %s) and take about %s, up to %s.",
		USDText(e.P50Micros), USDText(e.LowMicros), USDText(e.HighMicros), minutesText(e.P50Sec), minutesText(e.P85Sec))
}

// minutesText is "4 min" (at least 1).
func minutesText(sec int64) string {
	return fmt.Sprintf("%d min", max(1, int64(math.Round(float64(sec)/60))))
}
