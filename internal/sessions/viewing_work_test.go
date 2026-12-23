//go:build integration

package sessions

import (
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
)

func TestViewingWorkRecordsViewedSecondsAgainstTheWork(t *testing.T) {
	m, clk := newTestManager(t)
	if err := m.store.SaveWork(store.Work{ID: "w1", Title: "t", Repo: "api", Autonomy: 3, Phase: "implementing"}); err != nil {
		t.Fatal(err)
	}
	m.SetViewingWork([]string{"w1"})
	m.Tick()
	clk.Advance(time.Second)
	m.SetViewingWork([]string{"w1"})
	m.Tick()
	// Nothing on screen any more: no more seconds.
	clk.Advance(time.Second)
	m.SetViewingWork(nil)
	m.Tick()
	acts, err := m.store.ListActivity(clk.Now().Add(-time.Hour), clk.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(acts) != 1 || acts[0].SessionID != WorkViewSession("w1") || acts[0].ViewedSec != 2 || acts[0].Repo != "api" {
		t.Fatalf("%+v", acts)
	}
}

func TestViewingWorkExpiresWhenTheClientStopsReporting(t *testing.T) {
	m, clk := newTestManager(t)
	m.SetViewingWork([]string{"w1"})
	clk.Advance(10 * time.Second)
	m.Tick()
	acts, _ := m.store.ListActivity(clk.Now().Add(-time.Hour), clk.Now().Add(time.Hour))
	if len(acts) != 0 {
		t.Fatalf("a crashed client must not keep counting: %+v", acts)
	}
}
