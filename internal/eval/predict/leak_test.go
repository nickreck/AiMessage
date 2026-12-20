package predict_test

import (
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/eval/asof"
	"github.com/nickreck/guild/internal/eval/asof/asoftest"
	"github.com/nickreck/guild/internal/eval/predict"
	"github.com/nickreck/guild/internal/eval/record"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// everyForecast is what every predictor says about every request at t.
func everyForecast(src *asof.Source, t time.Time) map[string][]record.Forecast {
	v := src.At(t)
	table := predict.CurrentTable{Estimates: factory.DefaultEstimates(), Prices: flatPrices{}}
	out := map[string][]record.Forecast{}
	for _, id := range src.RequestIDs() {
		var fs []record.Forecast
		for _, p := range predict.TimePredictors() {
			fs = append(fs, p.Forecast(v, id)...)
		}
		fs = append(fs, predict.IngestCost(id, v.Entries(id))...)
		fs = append(fs, table.Reprice(id, v.Entries(id))...)
		if len(fs) > 0 {
			out[id] = fs
		}
	}
	return out
}

// triggerTimes are the moments anything happened in the history: every creation and entry time.
func triggerTimes(src *asof.Source) []time.Time {
	v := src.At(asoftest.HistoryAsOf)
	seen := map[time.Time]bool{}
	for _, id := range src.RequestIDs() {
		r, _ := v.Request(id)
		seen[r.CreatedAt] = true
		for _, e := range v.Entries(id) {
			seen[e.At] = true
		}
	}
	out := make([]time.Time, 0, len(seen))
	for t := range seen {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	return out
}

// TestForecastsAtTDoNotDependOnAnythingAfterT builds, for every moment anything happened, a
// store holding only the rows dated at or before it, and checks every predictor says the same
// about every request from it as from the full history.
func TestForecastsAtTDoNotDependOnAnythingAfterT(t *testing.T) {
	full := asoftest.New(t)
	asoftest.History(full)
	src := load(t, full)
	times := triggerTimes(src)
	if len(times) < 40 {
		t.Fatalf("only %d trigger times: the history is not what the test expects", len(times))
	}
	predicted := 0
	for _, at := range times {
		cut := asoftest.Until(t, at)
		asoftest.History(cut)
		want := everyForecast(load(t, cut), at)
		got := everyForecast(src, at)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("at %v the full history gives different forecasts:\n got %+v\nwant %+v", at, got, want)
		}
		predicted += len(got)
	}
	if predicted == 0 {
		t.Fatal("no predictor said anything: the test proves nothing")
	}
}

// TestChangingMutableStateLeavesPastForecastsAlone changes everything Guild changes in place, and
// appends later rows, and checks the forecasts at every earlier moment stay the same.
func TestChangingMutableStateLeavesPastForecastsAlone(t *testing.T) {
	e := asoftest.New(t)
	asoftest.History(e)
	before := load(t, e)
	times := triggerTimes(before)
	want := map[time.Time]map[string][]record.Forecast{}
	for _, at := range times {
		want[at] = everyForecast(before, at)
	}

	later := asoftest.HistoryAsOf.Add(time.Hour)
	works, err := e.Store.ListWork(true)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range works {
		if _, err := e.Store.UpdateWork(w.ID, func(x *store.Work) error {
			x.Type, x.Phase, x.UpdatedAt = "investigation", "verifying", later
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := e.Store.ChangePiece(w.ID, 1, "p1", nil, func(p *store.WorkPiece) bool {
			p.Status, p.Kind, p.Grade, p.EstLowMicros, p.EstHighMicros = "merged", "docs", 5, 1, 99_000_000
			return true
		}); err != nil {
			t.Fatal(err)
		}
		if err := e.Store.SaveGraph(store.WorkGraph{WorkID: w.ID, Version: 1, GraphJSON: `{"pieces":[]}`, PlanGrade: 5}, nil); err != nil {
			t.Fatal(err)
		}
		entries, err := e.Store.ListEntries(w.ID, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, en := range entries {
			if en.Kind == asof.KindApprovalRequest || en.Kind == asof.KindOwnerQuestion {
				if _, err := e.Store.ResolveEntry(en.ID, later); err != nil {
					t.Fatal(err)
				}
				if err := e.Store.MergeEntryData(en.ID, map[string]any{"estimate_high_micros": 1, "kind": en.Data["kind"]}); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	e.Answer("w6", e.Question("w6", later), later.Add(time.Hour))
	e.MergePiece("w6", "p1", later)
	e.Deliver("w6", later.Add(time.Hour), "fix")
	e.Deliver("w7", later, "feature")
	e.Work("w8", later)
	e.Spend(asoftest.ManagerSession("w7"), later, 50)

	after := load(t, e)
	for _, at := range times {
		if got := everyForecast(after, at); !reflect.DeepEqual(got, want[at]) {
			t.Errorf("at %v the forecasts changed after the store was changed:\n got %+v\nwant %+v", at, got, want[at])
		}
	}
}
