//go:build integration

package sessions

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/status"
	"github.com/nickreck/guild/internal/store"
)

// fakeClock is a clock the test moves by hand. Each test makes its own.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// newTestManager builds a manager on its own database and a fake clock.
func newTestManager(t *testing.T) (*Manager, *fakeClock) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m := New(st, events.New(), "")
	clk := &fakeClock{t: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	m.SetClock(clk.Now)
	return m, clk
}

// addLive registers a running session with a store row and a silent process.
func addLive(t *testing.T, m *Manager, clk *fakeClock, id, stat, hook string) *live {
	t.Helper()
	rec := store.Session{ID: id, Status: stat, HookState: hook, StatusSource: "hook"}
	if err := m.store.SaveSession(rec); err != nil {
		t.Fatal(err)
	}
	lv := &live{rec: rec, proc: silentRunner{last: clk.Now()}}
	lv.sm = status.FromRecord(rec.Status, rec.HookState, rec.StatusSource, rec.StateAt, rec.ExitCode)
	m.mu.Lock()
	m.live[id] = lv
	m.mu.Unlock()
	return lv
}

// silentRunner is a fake process whose output went quiet long ago.
type silentRunner struct{ last time.Time }

func (silentRunner) Kill() error           { return nil }
func (silentRunner) Done() <-chan struct{} { return nil }
func (silentRunner) Exited() (bool, int)   { return false, 0 }
func (r silentRunner) LastData() time.Time { return r.last }
func (silentRunner) Tail(n int) string     { return "" }

// A hook that says working is trusted even when the process has been silent
// for a long time (a long test run or build prints nothing).
func TestWorkingHookIgnoresOutputSilence(t *testing.T) {
	m, clk := newTestManager(t)
	lv := addLive(t, m, clk, "s", StatusWorking, StatusWorking)
	lv.proc = silentRunner{last: clk.Now().Add(-10 * time.Minute)}
	m.Tick()
	clk.Advance(time.Hour)
	m.Tick()
	if got := m.statusOf("s"); got != StatusWorking {
		t.Fatalf("silent working session got %s, want working", got)
	}
}

// Without any hook report, output timing decides, and the settle delay still applies.
func TestOutputTimingFallbackWithoutHooks(t *testing.T) {
	m, clk := newTestManager(t)
	lv := addLive(t, m, clk, "s", StatusWorking, "")
	lv.proc = silentRunner{last: clk.Now().Add(-time.Minute)}
	m.Tick()
	if got := m.statusOf("s"); got != StatusWorking {
		t.Fatalf("settle delay skipped: %s", got)
	}
	clk.Advance(status.SettleAfter)
	m.Tick()
	if got := m.statusOf("s"); got != StatusWaiting {
		t.Fatalf("got %s, want waiting", got)
	}
}

// hook posts what the daemon does for a hook body: adapter, then machine.
func hook(t *testing.T, m *Manager, id, state, inflight string) {
	t.Helper()
	evs, err := HookEvents(state, inflight, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Report(id, evs...); err != nil {
		t.Fatal(err)
	}
}

func TestReportOnStoredSession(t *testing.T) {
	m, _ := newTestManager(t)
	if err := m.store.SaveSession(store.Session{ID: "s1", Status: StatusWaiting}); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{StatusWorking, StatusWaiting} {
		hook(t, m, "s1", state, "")
		rec, _ := m.store.GetSession("s1")
		if rec.Status != state || rec.HookState != state || rec.StatusSource != "hook" {
			t.Fatalf("after %s: %+v", state, rec)
		}
	}
	if _, err := HookEvents("bogus", "", false); err == nil {
		t.Fatal("expected error for unknown state")
	}
}

// A hook arriving after the process ended cannot revive the session.
func TestLateHookAfterExitIgnored(t *testing.T) {
	m, _ := newTestManager(t)
	if err := m.store.SaveSession(store.Session{ID: "s1", Status: StatusFinished, StatusSource: "exit"}); err != nil {
		t.Fatal(err)
	}
	hook(t, m, "s1", StatusWorking, "")
	rec, _ := m.store.GetSession("s1")
	if rec.Status != StatusFinished {
		t.Fatalf("late hook changed a finished session to %s", rec.Status)
	}
}

// The Stop hook's waiting is held back while the status is working, and flips
// only once the session has stayed finished for status.SettleAfter.
func TestWorkingHoldsBackWaitingUntilSettled(t *testing.T) {
	m, clk := newTestManager(t)
	lv := addLive(t, m, clk, "s", StatusWorking, StatusWorking)
	hook(t, m, "s", StatusWaiting, "")
	if lv.rec.Status != StatusWorking {
		t.Fatalf("hook must not flip working to waiting at once, got %s", lv.rec.Status)
	}
	m.Tick()
	clk.Advance(status.SettleAfter - time.Second)
	m.Tick()
	if got := m.statusOf("s"); got != StatusWorking {
		t.Fatalf("flipped before the settle delay: %s", got)
	}
	clk.Advance(2 * time.Second)
	m.Tick()
	if got := m.statusOf("s"); got != StatusWaiting {
		t.Fatalf("after the settle delay got %s, want waiting", got)
	}
}

// statusOf reads a live session's status under the lock.
func (m *Manager) statusOf(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.live[id].rec.Status
}

// While a relaunch replaces a session's process it has no live entry; the work orchestrator must
// not read that gap as a dead session and start a second, fresh copy.
func TestLivenessDuringARelaunchIsNotExited(t *testing.T) {
	m, _ := newTestManager(t)
	if err := m.store.SaveSession(store.Session{ID: "s1", Status: StatusWorking}); err != nil {
		t.Fatal(err)
	}
	if lv := m.Liveness("s1"); !lv.Exited {
		t.Fatalf("a session with no process is exited: %+v", lv)
	}
	m.mu.Lock()
	m.relaunching = map[string]uint64{"s1": 1}
	m.mu.Unlock()
	if lv := m.Liveness("s1"); lv.Exited || !lv.Exists {
		t.Fatalf("a session being relaunched is not exited: %+v", lv)
	}
	if _, err := m.relaunch(store.Session{ID: "s1"}, "", true); err == nil {
		t.Fatal("a second relaunch of the same session must be refused while one runs")
	}
}
