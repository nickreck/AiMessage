package sessions

import (
	"testing"
	"time"
)

// countersOf reads a live session's in-flight counters under the lock.
func (m *Manager) countersOf(id string) (tools, subagents int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lv := m.live[id]
	return lv.tools, lv.subagents
}

// turnEnd applies what the daemon does for a Stop hook: clear the running
// tools, then record the waiting state.
func turnEnd(t *testing.T, m *Manager, id string) {
	t.Helper()
	if err := m.NoteInflight(id, "turn-end"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetState(id, StatusWaiting); err != nil {
		t.Fatal(err)
	}
}

// A waiting hook that is not a Stop (a notification while a tool runs) must not
// flip a session with a tool still running. It flips once the tool ends and the
// session has stayed finished for settleAfter.
func TestNotificationWaitingHeldWhileToolRuns(t *testing.T) {
	m, clk := newTestManager(t)
	addLive(t, m, clk, "s", StatusWorking, StatusWorking)
	if err := m.NoteInflight("s", "tool+"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetState("s", StatusWaiting); err != nil {
		t.Fatal(err)
	}
	m.Tick()
	clk.Advance(time.Minute)
	m.Tick()
	if got := m.statusOf("s"); got != StatusWorking {
		t.Fatalf("waiting hook flipped a running tool to %s", got)
	}
	if err := m.NoteInflight("s", "tool-"); err != nil {
		t.Fatal(err)
	}
	m.Tick()
	clk.Advance(settleAfter - time.Second)
	m.Tick()
	if got := m.statusOf("s"); got != StatusWorking {
		t.Fatalf("flipped before the settle delay after the tool ended: %s", got)
	}
	clk.Advance(2 * time.Second)
	m.Tick()
	if got := m.statusOf("s"); got != StatusWaiting {
		t.Fatalf("after the tool ended and settled got %s, want waiting", got)
	}
}

// The Stop hook clears running tools, so a turn whose tool never reported its
// end (lost event, or an interrupted tool) still settles to waiting. A late
// tool end then cannot drive the count below zero.
func TestStopClearsRunningToolsSoTurnSettles(t *testing.T) {
	m, clk := newTestManager(t)
	addLive(t, m, clk, "s", StatusWorking, StatusWorking)
	if err := m.NoteInflight("s", "tool+"); err != nil {
		t.Fatal(err)
	}
	turnEnd(t, m, "s")
	m.Tick()
	clk.Advance(settleAfter + time.Second)
	m.Tick()
	if got := m.statusOf("s"); got != StatusWaiting {
		t.Fatalf("turn with a lost tool end got %s, want waiting", got)
	}
	if err := m.NoteInflight("s", "tool-"); err != nil {
		t.Fatal(err)
	}
	if tools, _ := m.countersOf("s"); tools != 0 {
		t.Fatalf("late tool end left tools=%d", tools)
	}
}

// A subagent still running keeps the session working after the Stop hook, and
// the session settles only once the subagent reports its end.
func TestSubagentKeepsWorkingAfterStop(t *testing.T) {
	m, clk := newTestManager(t)
	addLive(t, m, clk, "s", StatusWorking, StatusWorking)
	if err := m.NoteInflight("s", "subagent+"); err != nil {
		t.Fatal(err)
	}
	turnEnd(t, m, "s")
	m.Tick()
	clk.Advance(time.Minute)
	m.Tick()
	if got := m.statusOf("s"); got != StatusWorking {
		t.Fatalf("after Stop with a subagent running got %s, want working", got)
	}
	if err := m.NoteInflight("s", "subagent-"); err != nil {
		t.Fatal(err)
	}
	m.Tick()
	clk.Advance(settleAfter + time.Second)
	m.Tick()
	if got := m.statusOf("s"); got != StatusWaiting {
		t.Fatalf("after the subagent ended got %s, want waiting", got)
	}
}

// Counters never go below zero, and a prompt clears both.
func TestCountersClampAndResetOnPrompt(t *testing.T) {
	m, clk := newTestManager(t)
	addLive(t, m, clk, "s", StatusWorking, StatusWorking)
	if err := m.NoteInflight("s", "tool-"); err != nil {
		t.Fatal(err)
	}
	if err := m.NoteInflight("s", "subagent-"); err != nil {
		t.Fatal(err)
	}
	if tools, subs := m.countersOf("s"); tools != 0 || subs != 0 {
		t.Fatalf("ends at zero went negative or nonzero: tools=%d subagents=%d", tools, subs)
	}
	for _, kind := range []string{"tool+", "tool+", "subagent+"} {
		if err := m.NoteInflight("s", kind); err != nil {
			t.Fatal(err)
		}
	}
	if tools, subs := m.countersOf("s"); tools != 2 || subs != 1 {
		t.Fatalf("counted tools=%d subagents=%d, want 2 and 1", tools, subs)
	}
	if err := m.NotePrompt("s"); err != nil {
		t.Fatal(err)
	}
	if tools, subs := m.countersOf("s"); tools != 0 || subs != 0 {
		t.Fatalf("prompt left tools=%d subagents=%d", tools, subs)
	}
	if err := m.NoteInflight("s", "bogus"); err == nil {
		t.Fatal("expected an error for an unknown in-flight kind")
	}
}

// Approval is not held back by work in flight: a permission prompt is shown
// at once.
func TestApprovalNotHeldByInflight(t *testing.T) {
	m, clk := newTestManager(t)
	lv := addLive(t, m, clk, "s", StatusWorking, StatusWorking)
	if err := m.NoteInflight("s", "tool+"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetState("s", StatusApproval); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	got := lv.rec.Status
	m.mu.Unlock()
	if got != StatusApproval {
		t.Fatalf("approval with a tool in flight got %s, want approval at once", got)
	}
}
