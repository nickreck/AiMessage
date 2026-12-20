package record

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func openTemp(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "eval", "eval.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func num(v float64) *float64 { return &v }

var t0 = time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)

// sample is a recorded forecast; vary changes what makes it distinct.
func sample(vary func(*Forecast)) Forecast {
	f := Forecast{WorkID: "w1", Target: TargetRemainingSec, Predictor: "delivery.remaining", PredictorVersion: "2",
		MadeAt: t0, CapturedAt: t0.Add(time.Second), Provenance: ProvenanceRecorded, Trigger: TriggerCreated, TriggerRef: TriggerCreated,
		Quantiles: []Quantile{{P: 0.85, Value: 7200}, {P: 0.5, Value: 3600}}}
	if vary != nil {
		vary(&f)
	}
	return f
}

func mustAppend(t *testing.T, s *Store, fs ...Forecast) int {
	t.Helper()
	n, err := s.Append(fs)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRoundTripKeepsEveryField(t *testing.T) {
	s, _ := openTemp(t)
	full := sample(func(f *Forecast) {
		f.PieceID, f.Target, f.Predictor, f.PredictorVersion = "p1", TargetPieceCost, "factory.estimate", "1"
		f.Point, f.Low, f.High = num(2.5), num(1.5), num(5)
		f.Quantiles = []Quantile{}
		f.Trigger, f.TriggerRef = "routing", "ledger:7"
		f.Inputs = map[string]any{"grade": 3.0, "nested": map[string]any{"list": []any{"a", 1.5}}, "flag": true}
		f.MadeAt = time.Date(2026, 11, 2, 9, 0, 0, 123_000_000, time.FixedZone("x", 3600))
	})
	bare := sample(func(f *Forecast) { f.WorkID, f.Quantiles = "w2", nil })
	if n := mustAppend(t, s, full, bare); n != 2 {
		t.Fatalf("inserted %d, want 2", n)
	}
	got, err := s.List(Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d forecasts", len(got))
	}
	full.ID, full.MadeAt, full.CapturedAt = got[0].ID, full.MadeAt.UTC(), full.CapturedAt.UTC()
	if !reflect.DeepEqual(got[0], full) {
		t.Errorf("full forecast:\n got %+v\nwant %+v", got[0], full)
	}
	if got[0].MadeAt.Location() != time.UTC || got[0].MadeAt.Nanosecond() != 123_000_000 {
		t.Errorf("made_at %v is not UTC with millisecond precision", got[0].MadeAt)
	}
	b := got[1]
	if b.Point != nil || b.Low != nil || b.High != nil || b.Quantiles != nil || b.Inputs != nil || b.PieceID != "" {
		t.Errorf("absent fields came back set: %+v", b)
	}
}

func TestQuantilesAreStoredSortedByP(t *testing.T) {
	s, _ := openTemp(t)
	mustAppend(t, s, sample(nil))
	got, _ := s.List(Filter{})
	want := []Quantile{{P: 0.5, Value: 3600}, {P: 0.85, Value: 7200}}
	if !reflect.DeepEqual(got[0].Quantiles, want) {
		t.Errorf("quantiles %v, want %v", got[0].Quantiles, want)
	}
}

func TestAppendingTheSameForecastTwiceInsertsOnce(t *testing.T) {
	s, _ := openTemp(t)
	if n := mustAppend(t, s, sample(nil)); n != 1 {
		t.Fatalf("first append inserted %d", n)
	}
	again := sample(func(f *Forecast) { f.CapturedAt = t0.Add(time.Hour); f.Quantiles = []Quantile{{P: 0.5, Value: 1}} })
	if n := mustAppend(t, s, again); n != 0 {
		t.Errorf("second append inserted %d, want 0", n)
	}
	got, _ := s.List(Filter{})
	if len(got) != 1 || got[0].Quantiles[0].Value != 3600 {
		t.Errorf("the first forecast must stay as it was: %+v", got)
	}
}

func TestIgnoredDuplicatesUseNoIDs(t *testing.T) {
	s, _ := openTemp(t)
	mustAppend(t, s, sample(nil))
	mustAppend(t, s, sample(nil), sample(nil))
	mustAppend(t, s, sample(func(f *Forecast) { f.WorkID = "w2" }))
	got, _ := s.List(Filter{})
	if len(got) != 2 || got[0].ID != 1 || got[1].ID != 2 {
		t.Errorf("ids %d and %d, want 1 and 2", got[0].ID, got[len(got)-1].ID)
	}
}

func TestTheUniqueKeyTellsProvenanceRunAndTriggerApart(t *testing.T) {
	s, _ := openTemp(t)
	n := mustAppend(t, s,
		sample(nil),
		sample(func(f *Forecast) { f.Provenance, f.RunID = ProvenanceReconstructed, "run-a" }),
		sample(func(f *Forecast) { f.Provenance, f.RunID = ProvenanceReconstructed, "run-b" }),
		sample(func(f *Forecast) { f.Trigger, f.TriggerRef = "phase", "ledger:3" }),
		sample(func(f *Forecast) { f.PredictorVersion = "3" }),
		sample(func(f *Forecast) { f.PieceID = "p1" }),
	)
	if n != 6 {
		t.Errorf("inserted %d, want 6 distinct forecasts", n)
	}
}

func TestAppendRejectsIncompleteForecastsAndWritesNothing(t *testing.T) {
	cases := map[string]func(*Forecast){
		"no work":                 func(f *Forecast) { f.WorkID = "" },
		"no predictor":            func(f *Forecast) { f.Predictor = "" },
		"no made_at":              func(f *Forecast) { f.MadeAt = time.Time{} },
		"no trigger":              func(f *Forecast) { f.TriggerRef = "" },
		"recorded with a run":     func(f *Forecast) { f.RunID = "r" },
		"reconstructed, no run":   func(f *Forecast) { f.Provenance = ProvenanceReconstructed },
		"unknown provenance":      func(f *Forecast) { f.Provenance = "guessed" },
		"inputs that cannot save": func(f *Forecast) { f.Inputs = map[string]any{"c": make(chan int)} },
	}
	for name, vary := range cases {
		t.Run(name, func(t *testing.T) {
			s, _ := openTemp(t)
			ok := sample(func(f *Forecast) { f.WorkID = "ok" })
			if _, err := s.Append([]Forecast{ok, sample(vary)}); err == nil {
				t.Fatal("no error")
			}
			if got, _ := s.List(Filter{}); len(got) != 0 {
				t.Errorf("a failed append wrote %d forecasts", len(got))
			}
		})
	}
}

func TestListFiltersAndOrders(t *testing.T) {
	s, _ := openTemp(t)
	mustAppend(t, s,
		sample(func(f *Forecast) { f.WorkID, f.MadeAt = "w1", t0.Add(2*time.Hour) }),
		sample(func(f *Forecast) { f.WorkID, f.MadeAt, f.TriggerRef = "w1", t0, "ledger:1" }),
		sample(func(f *Forecast) { f.WorkID, f.MadeAt, f.Target = "w2", t0, TargetRequestCost }),
		sample(func(f *Forecast) {
			f.WorkID, f.MadeAt, f.Provenance, f.RunID = "w1", t0.Add(time.Hour), ProvenanceReconstructed, "run-a"
		}),
		sample(func(f *Forecast) {
			f.WorkID, f.MadeAt, f.Provenance, f.RunID, f.Predictor = "w1", t0.Add(time.Hour), ProvenanceReconstructed, "run-b", "other"
		}),
	)
	type key struct {
		work, prov, run string
		at              time.Duration
	}
	keys := func(fs []Forecast) []key {
		out := []key{}
		for _, f := range fs {
			out = append(out, key{f.WorkID, f.Provenance, f.RunID, f.MadeAt.Sub(t0)})
		}
		return out
	}
	cases := []struct {
		name string
		f    Filter
		want []key
	}{
		{"all, oldest first", Filter{}, []key{{"w1", "recorded", "", 0}, {"w2", "recorded", "", 0}, {"w1", "reconstructed", "run-a", time.Hour},
			{"w1", "reconstructed", "run-b", time.Hour}, {"w1", "recorded", "", 2 * time.Hour}}},
		{"recorded only", Filter{Provenance: ProvenanceRecorded}, []key{{"w1", "recorded", "", 0}, {"w2", "recorded", "", 0}, {"w1", "recorded", "", 2 * time.Hour}}},
		{"one run", Filter{RunID: "run-a"}, []key{{"w1", "reconstructed", "run-a", time.Hour}}},
		{"one work and target", Filter{WorkID: "w2", Target: TargetRequestCost}, []key{{"w2", "recorded", "", 0}}},
		{"one predictor", Filter{Predictor: "other"}, []key{{"w1", "reconstructed", "run-b", time.Hour}}},
		{"nothing", Filter{WorkID: "none"}, []key{}},
	}
	for _, c := range cases {
		got, err := s.List(c.f)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(keys(got), c.want) {
			t.Errorf("%s: got %v, want %v", c.name, keys(got), c.want)
		}
	}
}

func TestTheDatabaseRefusesUpdatesAndDeletes(t *testing.T) {
	s, _ := openTemp(t)
	mustAppend(t, s, sample(nil))
	for _, q := range []string{`UPDATE forecasts SET point = 1`, `DELETE FROM forecasts`} {
		_, err := s.db.Exec(q)
		if err == nil || !strings.Contains(err.Error(), "forecasts are immutable") {
			t.Errorf("%s: err = %v, want 'forecasts are immutable'", q, err)
		}
	}
	if got, _ := s.List(Filter{}); len(got) != 1 || got[0].Point != nil {
		t.Errorf("the forecast changed: %+v", got)
	}
}

func TestSaveRunIsIdempotentAndRefusesDifferentContent(t *testing.T) {
	s, _ := openTemp(t)
	r := Run{ID: "abc", Kind: "backtest", CreatedAt: t0, ParamsJSON: `{"a":1}`, InputDigest: "d", ResultJSON: `{"forecasts":2}`}
	if err := s.SaveRun(r); err != nil {
		t.Fatal(err)
	}
	later := r
	later.CreatedAt = t0.Add(time.Hour)
	if err := s.SaveRun(later); err != nil {
		t.Errorf("saving the same run again: %v", err)
	}
	changed := r
	changed.ResultJSON = `{"forecasts":3}`
	if err := s.SaveRun(changed); err == nil || !strings.Contains(err.Error(), "different content") {
		t.Errorf("different content: err = %v", err)
	}
	got, err := s.Run("abc")
	if err != nil || !reflect.DeepEqual(got, r) {
		t.Errorf("Run = %+v, %v; want %+v", got, err, r)
	}
	if _, err := s.Run("nope"); !errors.Is(err, ErrNoRun) {
		t.Errorf("unknown run: err = %v, want ErrNoRun", err)
	}
	second := Run{ID: "def", Kind: "backtest", CreatedAt: t0.Add(2 * time.Hour), ParamsJSON: "{}", ResultJSON: "{}"}
	if err := s.SaveRun(second); err != nil {
		t.Fatal(err)
	}
	runs, err := s.Runs()
	if err != nil || len(runs) != 2 || runs[0].ID != "def" || runs[1].ID != "abc" {
		t.Errorf("Runs = %+v, %v; want newest first", runs, err)
	}
}

// saveAtOnce saves the runs from one goroutine each, released together, and returns their errors.
func saveAtOnce(s *Store, runs []Run) []error {
	errs := make([]error, len(runs))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, r := range runs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = s.SaveRun(r)
		}()
	}
	close(start)
	wg.Wait()
	return errs
}

func TestSavingTheSameRunAtOnceIsANoOp(t *testing.T) {
	s, _ := openTemp(t)
	r := Run{ID: "same", Kind: "backtest", CreatedAt: t0, ParamsJSON: "{}", ResultJSON: "{}"}
	runs := make([]Run, 8)
	for i := range runs {
		runs[i] = r
		runs[i].CreatedAt = t0.Add(time.Duration(i) * time.Second)
	}
	for i, err := range saveAtOnce(s, runs) {
		if err != nil {
			t.Errorf("save %d: %v", i, err)
		}
	}
	if got, err := s.Runs(); err != nil || len(got) != 1 {
		t.Errorf("runs %+v, %v; want one", got, err)
	}
}

func TestSavingDifferentRunsUnderOneIDAtOnceLetsOneWin(t *testing.T) {
	s, _ := openTemp(t)
	runs := make([]Run, 8)
	for i := range runs {
		runs[i] = Run{ID: "contested", Kind: "backtest", CreatedAt: t0, ParamsJSON: "{}", ResultJSON: fmt.Sprintf(`{"forecasts":%d}`, i)}
	}
	ok := 0
	for _, err := range saveAtOnce(s, runs) {
		switch {
		case err == nil:
			ok++
		case !strings.Contains(err.Error(), "run contested is already saved with different content"):
			t.Errorf("unexpected error %v", err)
		}
	}
	if ok != 1 {
		t.Errorf("%d saves succeeded, want exactly 1", ok)
	}
	if got, err := s.Runs(); err != nil || len(got) != 1 {
		t.Errorf("runs %+v, %v; want one", got, err)
	}
}

func TestReopeningKeepsTheData(t *testing.T) {
	s, path := openTemp(t)
	mustAppend(t, s, sample(nil))
	if err := s.SaveRun(Run{ID: "r", Kind: "backtest", CreatedAt: t0, ParamsJSON: "{}", ResultJSON: "{}"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if got, _ := s2.List(Filter{}); len(got) != 1 {
		t.Errorf("after reopening: %d forecasts, want 1", len(got))
	}
	if _, err := s2.Run("r"); err != nil {
		t.Errorf("after reopening: %v", err)
	}
	if n := mustAppend(t, s2, sample(nil)); n != 0 {
		t.Errorf("the unique key was lost on reopening: inserted %d", n)
	}
}

func TestOpenFailsWhereTheDatabaseCannotBeCreated(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(filepath.Join(file, "eval.db")); err == nil {
		t.Error("opening under a file: no error")
	}
	garbage := filepath.Join(t.TempDir(), "eval.db")
	if err := os.WriteFile(garbage, []byte(strings.Repeat("not a database ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(garbage); err == nil {
		t.Error("opening a file that is not a database: no error")
	}
}

func TestOpenRefusesADatabaseFromANewerGuild(t *testing.T) {
	s, path := openTemp(t)
	if _, err := s.db.Exec(`PRAGMA user_version = 99`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "newer Guild") {
		t.Errorf("err = %v, want a newer-schema error", err)
	}
}

func TestAClosedStoreReportsErrors(t *testing.T) {
	s, _ := openTemp(t)
	s.Close()
	if _, err := s.Append([]Forecast{sample(nil)}); err == nil {
		t.Error("Append on a closed store: no error")
	}
	if _, err := s.List(Filter{}); err == nil {
		t.Error("List on a closed store: no error")
	}
	if err := s.SaveRun(Run{ID: "x"}); err == nil {
		t.Error("SaveRun on a closed store: no error")
	}
	if _, err := s.Runs(); err == nil {
		t.Error("Runs on a closed store: no error")
	}
}
