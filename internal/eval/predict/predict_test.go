package predict_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/analytics"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/eval/asof"
	"github.com/nickreck/guild/internal/eval/asof/asoftest"
	"github.com/nickreck/guild/internal/eval/predict"
	"github.com/nickreck/guild/internal/eval/record"
)

var at = asoftest.T

func load(t *testing.T, e *asoftest.Env) *asof.Source {
	t.Helper()
	src, err := asof.Load(e.Store)
	if err != nil {
		t.Fatal(err)
	}
	return src
}

// quantiles is a forecast's P50 and P85 in hours; ok is false when there is no forecast.
func quantiles(t *testing.T, fs []record.Forecast) (p50, p85 float64, ok bool) {
	t.Helper()
	if len(fs) == 0 {
		return 0, 0, false
	}
	if len(fs) != 1 || len(fs[0].Quantiles) != 2 || fs[0].Quantiles[0].P != 0.5 || fs[0].Quantiles[1].P != 0.85 {
		t.Fatalf("not one P50/P85 forecast: %+v", fs)
	}
	return fs[0].Quantiles[0].Value / 3600, fs[0].Quantiles[1].Value / 3600, true
}

// delivered scripts a request asked at +ask hours, approved at +approve (0: never asked or
// approved) and delivered at +lead, created at day 00:00 of November.
func delivered(e *asoftest.Env, id string, day int, ask, approve, lead int) {
	created := at(11, day, 0, 0)
	e.Work(id, created)
	if ask > 0 {
		r := e.AskApproval(id, created.Add(time.Duration(ask)*time.Hour), 1)
		if approve > 0 {
			e.Approve(id, created.Add(time.Duration(approve)*time.Hour), r)
		}
	}
	e.Deliver(id, created.Add(time.Duration(lead)*time.Hour), "feature")
}

func TestExpectedFinishGivesTheDeliveryTabsDates(t *testing.T) {
	t.Setenv("GUILD_HOME", t.TempDir())
	e := asoftest.New(t)
	for i, lead := range []int{24, 48, 96, 144} { // 1, 2, 4 and 6 days
		e.Work("d"+string(rune('a'+i)), at(11, 1+i, 0, 0))
		e.Deliver("d"+string(rune('a'+i)), at(11, 1+i, 0, 0).Add(time.Duration(lead)*time.Hour), "feature")
	}
	e.Work("young", at(11, 18, 12, 0)) // 1.5 days old at now: some of each quantile is left
	e.Phase("young", "planning", at(11, 18, 12, 0))
	e.Work("old", at(11, 10, 0, 0)) // older than every lead time: both are now
	e.Phase("old", "planning", at(11, 10, 0, 0))
	now := at(11, 20, 0, 0)

	rep, err := analytics.Delivery(e.Store, config.Default(), "month", 0, now)
	if err != nil {
		t.Fatal(err)
	}
	src := load(t, e)
	for _, id := range []string{"young", "old"} {
		var prod *analytics.DeliveryInFlight
		for i := range rep.Now.InFlight {
			if rep.Now.InFlight[i].ID == id {
				prod = &rep.Now.InFlight[i]
			}
		}
		if prod == nil || prod.ExpectedFinishP50 == nil || prod.ExpectedFinishP85 == nil {
			t.Fatalf("%s: the Delivery tab has no forecast: %+v", id, prod)
		}
		fs := predict.ExpectedFinishPredictor{}.Forecast(src.At(now), id)
		if len(fs) != 1 {
			t.Fatalf("%s: forecasts %+v", id, fs)
		}
		date := func(sec float64) string {
			return now.Add(time.Duration(sec * float64(time.Second))).Format("2006-01-02")
		}
		if got := date(fs[0].Quantiles[0].Value); got != *prod.ExpectedFinishP50 {
			t.Errorf("%s: P50 date %s, Delivery tab %s", id, got, *prod.ExpectedFinishP50)
		}
		if got := date(fs[0].Quantiles[1].Value); got != *prod.ExpectedFinishP85 {
			t.Errorf("%s: P85 date %s, Delivery tab %s", id, got, *prod.ExpectedFinishP85)
		}
	}
	// young is 36h old: P50 is the 2nd of 4 lead times (48h), P85 the 4th (144h).
	p50, p85, _ := quantiles(t, predict.ExpectedFinishPredictor{}.Forecast(src.At(now), "young"))
	if p50 != 12 || p85 != 108 {
		t.Errorf("young: P50 %vh P85 %vh, want 12h and 108h", p50, p85)
	}
	fs := predict.ExpectedFinishPredictor{}.Forecast(src.At(now), "young")
	want := map[string]any{"age_sec": 36 * 3600.0, "history_n": 4, "history_scope": "all"}
	if !reflect.DeepEqual(fs[0].Inputs, want) {
		t.Errorf("inputs %v, want %v", fs[0].Inputs, want)
	}
	if fs[0].Predictor != "delivery.expected_finish" || fs[0].PredictorVersion != "1" || fs[0].Target != record.TargetRemainingSec || fs[0].WorkID != "young" {
		t.Errorf("forecast names %+v", fs[0])
	}
}

func TestExpectedFinishNeedsThreeDelivered(t *testing.T) {
	e := asoftest.New(t)
	delivered(e, "a", 1, 0, 0, 5)
	delivered(e, "b", 2, 0, 0, 7)
	e.Work("s", at(11, 10, 0, 0))
	src := load(t, e)
	if fs := (predict.ExpectedFinishPredictor{}).Forecast(src.At(at(11, 10, 1, 0)), "s"); fs != nil {
		t.Errorf("forecast from two delivered requests: %+v", fs)
	}
	if fs := (predict.ExpectedFinishPredictor{}).Forecast(src.At(at(11, 10, 1, 0)), "missing"); fs != nil {
		t.Errorf("forecast for an unknown request: %+v", fs)
	}
}

// milestoneHistory: six delivered requests, each put to the owner at +1h. Approved at +2, +3, +2,
// +4, +2, +2h and delivered at +6, +11, +4, +20, +14, +20h, so the remaining time from building
// (approval) was 4, 8, 2, 16, 12 and 18h.
func milestoneHistory(e *asoftest.Env) {
	for i, d := range []struct{ approve, lead int }{{2, 6}, {3, 11}, {2, 4}, {4, 20}, {2, 14}, {2, 20}} {
		delivered(e, "h"+string(rune('1'+i)), 2+i, 1, d.approve, d.lead)
	}
}

func TestRemainingUsesTheFurthestMilestoneAndTheTimeSpentThere(t *testing.T) {
	e := asoftest.New(t)
	milestoneHistory(e)
	e.Work("s", at(11, 10, 0, 0))
	r := e.AskApproval("s", at(11, 10, 1, 0), 1)
	e.Approve("s", at(11, 10, 2, 0), r)
	src := load(t, e)

	// At 05:00 the request has been building for 3h. Remaining from building above 3h: 4, 8, 16,
	// 12, 18, less 3: 1, 5, 13, 9, 15. Of five, P50 is the 3rd (9h) and P85 the 5th (15h).
	fs := predict.RemainingPredictor{}.Forecast(src.At(at(11, 10, 5, 0)), "s")
	if p50, p85, ok := quantiles(t, fs); !ok || p50 != 9 || p85 != 15 {
		t.Errorf("at 05:00: P50 %vh P85 %vh, want 9h and 15h", p50, p85)
	}
	want := map[string]any{"milestone": "building", "milestone_used": "building", "elapsed_sec": 3 * 3600.0, "history_n": 5, "age_sec": 5 * 3600.0,
		"pieces_known": 0, "pieces_merged": 0, "plan_grade": 0, "guessed_type": "feature"}
	if !reflect.DeepEqual(fs[0].Inputs, want) {
		t.Errorf("inputs:\n got %v\nwant %v", fs[0].Inputs, want)
	}
	if fs[0].Predictor != "delivery.remaining" || fs[0].PredictorVersion != "2" {
		t.Errorf("names %+v", fs[0])
	}

	// At 13:00, 13h old: the Delivery tab's P50 (the 3rd of 4, 6, 11, 14, 20, 20 = 11h) is used up
	// and says zero. Building for 11h, those that took longer from building (16, 12, 18h) still had
	// 5, 1 and 7h to go: P50 5h, P85 7h.
	if p50, _, _ := quantiles(t, predict.ExpectedFinishPredictor{}.Forecast(src.At(at(11, 10, 13, 0)), "s")); p50 != 0 {
		t.Fatalf("the Delivery tab's P50 at 13:00 is %vh; the case needs 0", p50)
	}
	if p50, p85, ok := quantiles(t, predict.RemainingPredictor{}.Forecast(src.At(at(11, 10, 13, 0)), "s")); !ok || p50 != 5 || p85 != 7 {
		t.Errorf("at 13:00: P50 %vh P85 %vh, want 5h and 7h", p50, p85)
	}
}

// fallbackHistory: a1..a3 were put to the owner at +1h and delivered at +5, +7, +9h without an
// approval in the ledger; b1 was approved at +2h and delivered at +10h; p1..p3 have only planning,
// delivered at +3, +12, +13h.
func fallbackHistory(e *asoftest.Env) {
	day := 1
	for _, d := range []struct {
		id                 string
		ask, approve, lead int
	}{{"a1", 1, 0, 5}, {"a2", 1, 0, 7}, {"a3", 1, 0, 9}, {"b1", 1, 2, 10}, {"p1", 0, 0, 3}, {"p2", 0, 0, 12}, {"p3", 0, 0, 13}} {
		delivered(e, d.id, day, d.ask, d.approve, d.lead)
		day++
	}
}

func TestRemainingFallsBackAMilestoneAtATime(t *testing.T) {
	e := asoftest.New(t)
	fallbackHistory(e)
	e.Work("bld", at(11, 20, 0, 0))
	r := e.AskApproval("bld", at(11, 20, 1, 0), 1)
	e.Approve("bld", at(11, 20, 2, 0), r)
	e.Work("ask", at(11, 21, 0, 0))
	e.AskApproval("ask", at(11, 21, 1, 0), 1)
	e.Work("plan", at(11, 22, 0, 0))
	src := load(t, e)

	// bld at 03:00: only b1 reached building, so it falls back to awaiting approval, where it has
	// been 2h: remaining from there 4, 6, 8, 9h, less 2: 2, 4, 6, 7. P50 4h, P85 7h.
	fs := predict.RemainingPredictor{}.Forecast(src.At(at(11, 20, 3, 0)), "bld")
	if p50, p85, ok := quantiles(t, fs); !ok || p50 != 4 || p85 != 7 {
		t.Errorf("bld: P50 %vh P85 %vh, want 4h and 7h", p50, p85)
	}
	if fs[0].Inputs["milestone"] != "building" || fs[0].Inputs["milestone_used"] != "awaiting_approval" || fs[0].Inputs["elapsed_sec"] != 7200.0 || fs[0].Inputs["history_n"] != 4 {
		t.Errorf("bld inputs %v", fs[0].Inputs)
	}
	// ask at 08:00, waiting 7h: only 8 and 9h are longer, so planning, 8h old: lead times longer
	// than 8h are 9, 10, 12, 13, less 8: 1, 2, 4, 5. P50 2h, P85 5h.
	fs = predict.RemainingPredictor{}.Forecast(src.At(at(11, 21, 8, 0)), "ask")
	if p50, p85, ok := quantiles(t, fs); !ok || p50 != 2 || p85 != 5 {
		t.Errorf("ask: P50 %vh P85 %vh, want 2h and 5h", p50, p85)
	}
	if fs[0].Inputs["milestone_used"] != "planning" {
		t.Errorf("ask inputs %v", fs[0].Inputs)
	}
	// plan at 12:00: only 13h is longer than its 12h: nothing to say.
	if fs := (predict.RemainingPredictor{}).Forecast(src.At(at(11, 22, 12, 0)), "plan"); fs != nil {
		t.Errorf("plan: %+v, want none", fs)
	}
	if fs := (predict.RemainingPredictor{}).Forecast(src.At(at(11, 22, 12, 0)), "missing"); fs != nil {
		t.Errorf("unknown request: %+v", fs)
	}
}

func TestRemainingNeedsThreeComparableRequests(t *testing.T) {
	e := asoftest.New(t)
	delivered(e, "a", 1, 0, 0, 5)
	delivered(e, "b", 2, 0, 0, 7)
	e.Work("s", at(11, 10, 0, 0))
	if fs := (predict.RemainingPredictor{}).Forecast(load(t, e).At(at(11, 10, 0, 0)), "s"); fs != nil {
		t.Errorf("forecast from two delivered requests: %+v", fs)
	}
}

func TestPredictorNames(t *testing.T) {
	for _, p := range predict.TimePredictors() {
		got, ok := predict.TimePredictorNamed(p.Info().Name)
		if !ok || got.Info() != p.Info() {
			t.Errorf("TimePredictorNamed(%q) = %v, %v", p.Info().Name, got, ok)
		}
	}
	if _, ok := predict.TimePredictorNamed("factory.estimate"); ok {
		t.Error("a cost predictor was found among the finish predictors")
	}
	if v := predict.RemainingByMilestone.Variant(); v != "delivery.remaining@2" {
		t.Errorf("variant %q", v)
	}
	if len(predict.All()) != 5 {
		t.Errorf("All() = %v", predict.All())
	}
}
