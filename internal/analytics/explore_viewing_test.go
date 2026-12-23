//go:build integration

package analytics

import (
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
)

func TestExploreActivityShowsRequestPageViewingUnderTheWork(t *testing.T) {
	e := newEnv(t)
	start := day.Add(10 * time.Hour)
	if err := e.st.SaveWork(store.Work{ID: "wpage00001", Title: "Invoice export", Repo: "api", Autonomy: 3, Phase: "implementing", CreatedAt: start, UpdatedAt: start}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.AddActivity(store.Activity{Bucket: start.Unix() / 60, SessionID: "work:wpage00001", Repo: "api", ViewedSec: 45}); err != nil {
		t.Fatal(err)
	}
	r := e.explore(t, Query{Dataset: "activity", By: []string{"work"}, Measures: []string{"viewed_sec"}, NoHistory: true})
	var got float64
	for _, g := range r.Groups {
		if g.Keys["work"] == "Invoice export (wpage0)" {
			got = g.Values["viewed_sec"]
		}
	}
	if got != 45 {
		t.Fatalf("%+v", r.Groups)
	}
}
