//go:build integration

package sessions

import (
	"slices"
	"testing"
	"time"
)

func TestOnScreenHoldsWhatAClientShowedForFourSeconds(t *testing.T) {
	m, clk := newTestManager(t)
	m.SetViewing([]string{"s2", "s1"})
	m.SetViewingWork([]string{"w1", ""})
	ids, works := m.OnScreen()
	if !slices.Equal(ids, []string{"s1", "s2"}) || !slices.Equal(works, []string{"w1"}) {
		t.Fatalf("on screen: %v %v", ids, works)
	}
	clk.Advance(3 * time.Second)
	m.SetViewing([]string{"s1"}) // s2 left the screen
	clk.Advance(3 * time.Second)
	ids, works = m.OnScreen()
	if !slices.Equal(ids, []string{"s1"}) || len(works) != 0 {
		t.Fatalf("after 6s with only s1 repeated: %v %v", ids, works)
	}
	clk.Advance(time.Second)
	if ids, _ := m.OnScreen(); len(ids) != 0 {
		t.Fatalf("a report 4s old still holds: %v", ids)
	}
}

func TestTypedWithin(t *testing.T) {
	m, clk := newTestManager(t)
	if m.TypedWithin("s1", time.Minute) {
		t.Fatal("never typed in, yet typed within a minute")
	}
	m.NoteInput("s1")
	clk.Advance(59 * time.Second)
	if !m.TypedWithin("s1", time.Minute) {
		t.Fatal("typed 59s ago, yet not within a minute")
	}
	if m.TypedWithin("s2", time.Minute) {
		t.Fatal("input in s1 counted for s2")
	}
	clk.Advance(time.Second)
	if m.TypedWithin("s1", time.Minute) {
		t.Fatal("typed a minute ago, yet still within a minute")
	}
}

func TestNowReadsTheManagersClock(t *testing.T) {
	m, clk := newTestManager(t)
	clk.Advance(time.Hour)
	if got := m.Now(); !got.Equal(clk.Now()) {
		t.Fatalf("Now %v, the clock %v", got, clk.Now())
	}
}
