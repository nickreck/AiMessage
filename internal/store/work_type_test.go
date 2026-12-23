//go:build integration

package store

import "testing"

func TestWorkTypeRoundTripAndLabels(t *testing.T) {
	s := workStore(t)
	if w, _ := s.GetWork("w1"); w.Type != "" || w.TypeLabel != "Not tagged yet" {
		t.Fatalf("%+v", w)
	}
	if _, err := s.UpdateWork("w1", func(w *Work) error {
		w.Type, w.TypeSource, w.TypeReason = WorkTypeFix, TypeSourcePlanner, "repaired"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	w, _ := s.GetWork("w1")
	if w.Type != "fix" || w.TypeLabel != "Fix" || w.TypeSource != "planner" || w.TypeReason != "repaired" {
		t.Fatalf("%+v", w)
	}
	w.Title = "again"
	if err := s.SaveWork(w); err != nil {
		t.Fatal(err)
	}
	if g, _ := s.GetWork("w1"); g.Type != "fix" {
		t.Fatal("SaveWork keeps the type")
	}
}

func TestGuessWorkType(t *testing.T) {
	for _, tc := range []struct {
		kinds []string
		want  string
	}{
		{nil, "feature"},
		{[]string{"backend", "ui"}, "feature"},
		{[]string{"docs", "test"}, "maintenance"},
		{[]string{"refactor", "infra", "backend"}, "maintenance"},
		{[]string{"docs", "backend", "ui"}, "feature"},
		{[]string{"investigation"}, "investigation"},
	} {
		if got := GuessWorkType(tc.kinds); got != tc.want {
			t.Errorf("%v: got %s want %s", tc.kinds, got, tc.want)
		}
	}
}
