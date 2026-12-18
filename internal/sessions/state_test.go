package sessions

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/aimessage/internal/events"
	"github.com/nickreck/aimessage/internal/store"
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
func addLive(t *testing.T, m *Manager, clk *fakeClock, id, status, hook string) *live {
	t.Helper()
	rec := store.Session{ID: id, Status: status, HookState: hook, StatusSource: "hook"}
	if err := m.store.SaveSession(rec); err != nil {
		t.Fatal(err)
	}
	lv := &live{rec: rec, proc: silentRunner{last: clk.Now()}}
	m.mu.Lock()
	m.live[id] = lv
	m.mu.Unlock()
	return lv
}

func TestEffectiveFollowsHookState(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ hook, want string }{
		{StatusWorking, StatusWorking},
		{StatusWaiting, StatusWaiting},
		{StatusApproval, StatusApproval},
	} {
		lv := &live{rec: store.Session{HookState: tc.hook}}
		if got, src := effective(lv, now); got != tc.want || src != "hook" {
			t.Errorf("%s: got %s/%s", tc.hook, got, src)
		}
	}
	lv := &live{rec: store.Session{Status: StatusWaiting, StatusSource: "x"}}
	if got, _ := effective(lv, now); got != StatusWaiting {
		t.Errorf("no hook state should keep the current status, got %s", got)
	}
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
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	lv := &live{
		rec:  store.Session{HookState: StatusWorking},
		proc: silentRunner{last: now.Add(-10 * time.Minute)},
	}
	if got, src := effective(lv, now); got != StatusWorking || src != "hook" {
		t.Fatalf("silent working session got %s/%s, want working/hook", got, src)
	}
}

func TestSetStateTransitions(t *testing.T) {
	m, _ := newTestManager(t)
	if err := m.store.SaveSession(store.Session{ID: "s1", Status: StatusWaiting}); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{StatusWorking, StatusWaiting} {
		if err := m.SetState("s1", state); err != nil {
			t.Fatal(err)
		}
		rec, _ := m.store.GetSession("s1")
		if rec.Status != state || rec.HookState != state || rec.StatusSource != "hook" {
			t.Fatalf("after %s: %+v", state, rec)
		}
	}
	if err := m.SetState("s1", "bogus"); err == nil {
		t.Fatal("expected error for unknown state")
	}
}

// The Stop hook's waiting is held back while the status is working, and flips
// only once the session has stayed finished for settleAfter.
func TestWorkingHoldsBackWaitingUntilSettled(t *testing.T) {
	m, clk := newTestManager(t)
	lv := addLive(t, m, clk, "s", StatusWorking, StatusWorking)
	if err := m.SetState("s", StatusWaiting); err != nil {
		t.Fatal(err)
	}
	if lv.rec.Status != StatusWorking {
		t.Fatalf("hook must not flip working to waiting at once, got %s", lv.rec.Status)
	}
	m.Tick()
	clk.Advance(settleAfter - time.Second)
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
	m.relaunching = map[string]bool{"s1": true}
	m.mu.Unlock()
	if lv := m.Liveness("s1"); lv.Exited || !lv.Exists {
		t.Fatalf("a session being relaunched is not exited: %+v", lv)
	}
	if _, err := m.relaunch(store.Session{ID: "s1"}, "", true); err == nil {
		t.Fatal("a second relaunch of the same session must be refused while one runs")
	}
}
