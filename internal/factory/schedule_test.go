package factory

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"
)

func graphOf(deps map[string][]string) Graph {
	var g Graph
	ids := make([]string, 0, len(deps))
	for id := range deps {
		ids = append(ids, id)
	}
	// stable order
	for i := 0; i < len(ids); i++ {
		for j := i + 1; j < len(ids); j++ {
			if ids[j] < ids[i] {
				ids[i], ids[j] = ids[j], ids[i]
			}
		}
	}
	for _, id := range ids {
		g.Pieces = append(g.Pieces, Piece{ID: id, DependsOn: deps[id]})
	}
	return g
}

func TestNextTable(t *testing.T) {
	g := graphOf(map[string][]string{"a": nil, "b": nil, "c": {"a", "b"}, "d": nil})
	ps := func(st ...string) []PieceState {
		out := []PieceState{}
		for i, id := range []string{"a", "b", "c", "d"} {
			out = append(out, PieceState{ID: id, Status: st[i], Grade: 3, EstLowMicros: 1000})
		}
		return out
	}
	cases := []struct {
		name   string
		pieces []PieceState
		lim    Limits
		want   []string
	}{
		{"roots start in id order within the limit", ps("ready", "ready", "planned", "ready"), Limits{MaxBuilders: 2}, []string{"a", "b"}},
		{"running pieces take slots", ps("building", "ready", "planned", "ready"), Limits{MaxBuilders: 2}, []string{"b"}},
		{"verifying holds a slot too", ps("verifying", "building", "planned", "ready"), Limits{MaxBuilders: 2}, nil},
		{"dependent waits for both", ps("merged", "building", "ready", "merged"), Limits{MaxBuilders: 3}, nil},
		{"dependent starts when both merged", ps("merged", "merged", "ready", "merged"), Limits{MaxBuilders: 3}, []string{"c"}},
		{"a skipped dependency counts as done", ps("skipped", "merged", "ready", "merged"), Limits{MaxBuilders: 3}, []string{"c"}},
		{"planned is never started", ps("planned", "planned", "planned", "planned"), Limits{MaxBuilders: 3}, nil},
		{"failed and blocked are not started", ps("failed", "blocked", "planned", "ready"), Limits{MaxBuilders: 3}, []string{"d"}},
		{"no slots", ps("ready", "ready", "planned", "ready"), Limits{}, nil},
		{"budget passes over what does not fit", []PieceState{{ID: "a", Status: "ready", Grade: 5, EstLowMicros: 900}, {ID: "b", Status: "ready", Grade: 1, EstLowMicros: 100}},
			Limits{MaxBuilders: 3, Budget: Budget{Limited: true, RemainingMicros: 500}}, []string{"b"}},
		{"running reservations are taken off the budget", []PieceState{{ID: "a", Status: "building", Grade: 3, EstLowMicros: 400}, {ID: "b", Status: "ready", Grade: 3, EstLowMicros: 200}},
			Limits{MaxBuilders: 3, Budget: Budget{Limited: true, RemainingMicros: 500}}, nil},
		{"nothing running and nothing fits: the first goes so that routing can block it", []PieceState{{ID: "a", Status: "ready", Grade: 3, EstLowMicros: 900}, {ID: "b", Status: "ready", Grade: 4, EstLowMicros: 800}},
			Limits{MaxBuilders: 3, Budget: Budget{Limited: true, RemainingMicros: 10}}, []string{"b"}},
		{"higher grade first", []PieceState{{ID: "a", Status: "ready", Grade: 2}, {ID: "b", Status: "ready", Grade: 5}, {ID: "d", Status: "ready", Grade: 5}},
			Limits{MaxBuilders: 2}, []string{"b", "d"}},
	}
	for _, c := range cases {
		got := Next(g, c.pieces, c.lim)
		if len(got) == 0 && len(c.want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// randomGraph makes a DAG whose edges only point to earlier pieces, with random statuses.
func randomState(r *rand.Rand, n int) (Graph, []PieceState) {
	statuses := []string{"planned", "ready", "building", "verifying", "merged", "failed", "blocked", "skipped"}
	var g Graph
	var ps []PieceState
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("p%02d", i)
		var deps []string
		for j := 0; j < i; j++ {
			if r.Intn(4) == 0 {
				deps = append(deps, fmt.Sprintf("p%02d", j))
			}
		}
		g.Pieces = append(g.Pieces, Piece{ID: id, DependsOn: deps})
		ps = append(ps, PieceState{ID: id, Status: statuses[r.Intn(len(statuses))], Grade: 1 + r.Intn(5), EstLowMicros: int64(r.Intn(1000))})
	}
	return g, ps
}

func TestNextProperties(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	for iter := 0; iter < 2000; iter++ {
		g, ps := randomState(r, 1+r.Intn(12))
		lim := Limits{MaxBuilders: r.Intn(5)}
		if r.Intn(2) == 0 {
			lim.Budget = Budget{Limited: true, RemainingMicros: int64(r.Intn(3000))}
		}
		got := Next(g, ps, lim)
		again := Next(g, ps, lim)
		if !reflect.DeepEqual(got, again) {
			t.Fatalf("not deterministic: %v vs %v", got, again)
		}
		// Shuffling the input must not change the answer.
		sh := append([]PieceState(nil), ps...)
		r.Shuffle(len(sh), func(i, j int) { sh[i], sh[j] = sh[j], sh[i] })
		if s := Next(g, sh, lim); !reflect.DeepEqual(got, s) {
			t.Fatalf("depends on input order: %v vs %v", got, s)
		}
		by := map[string]PieceState{}
		running := 0
		for _, p := range ps {
			by[p.ID] = p
			if Running(p.Status) {
				running++
			}
		}
		if running+len(got) > lim.MaxBuilders && !(running >= lim.MaxBuilders && len(got) == 0) {
			t.Fatalf("limit %d exceeded: %d running + %v", lim.MaxBuilders, running, got)
		}
		seen := map[string]bool{}
		for _, id := range got {
			if seen[id] {
				t.Fatalf("%s twice", id)
			}
			seen[id] = true
			if by[id].Status != StateReady {
				t.Fatalf("%s is %s, not ready", id, by[id].Status)
			}
			p, _ := g.Piece(id)
			for _, d := range p.DependsOn {
				if !Done(by[d].Status) {
					t.Fatalf("%s started before its dependency %s (%s)", id, d, by[d].Status)
				}
			}
		}
		for i := 1; i < len(got); i++ {
			a, b := by[got[i-1]], by[got[i]]
			if a.Grade < b.Grade || (a.Grade == b.Grade && a.ID > b.ID) {
				t.Fatalf("order %v", got)
			}
		}
	}
}
