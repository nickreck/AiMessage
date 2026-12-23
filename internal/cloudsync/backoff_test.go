//go:build integration

package cloudsync

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/config"
)

// timers is a fake Options.After: every wait the agent asks for is handed to the test, which fires
// it. A wait of ignore never ends and is not handed over: it is a connected feed's presence read.
type timers struct {
	asked  chan timer
	ignore time.Duration
}

type timer struct {
	d    time.Duration
	fire chan time.Time
}

func (f *timers) after(d time.Duration) <-chan time.Time {
	if d == f.ignore {
		return nil
	}
	tm := timer{d, make(chan time.Time, 1)}
	f.asked <- tm // buffered: the agent never blocks on the test
	return tm.fire
}

// next is the next wait the agent asks for.
func (f *timers) next(t *testing.T) timer {
	t.Helper()
	select {
	case tm := <-f.asked:
		return tm
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for the agent to wait")
		return timer{}
	}
}

func TestFailedPassesBackOff(t *testing.T) {
	w := newWorld(t)
	a := w.newMac("alice")
	var attempts atomic.Int64
	down := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		rw.WriteHeader(http.StatusServiceUnavailable)
		_, _ = rw.Write([]byte(`{"error":"down","code":"github_unreachable"}`))
	}))
	t.Cleanup(down.Close)
	a.config(func(c *config.Config) { c.CloudURL = down.URL })
	tm := &timers{asked: make(chan timer, 100), ignore: time.Hour}
	a.Agent.o.After = tm.after
	a.Agent.o.PresenceEvery = tm.ignore
	a.Agent.o.ReconcileEvery = 1 << 62 // no ticks: only wakes and the backoff
	a.Agent.o.RetryEvery = 3 * time.Second
	a.Start()

	// The waits double from RetryEvery to the cap and stay there; a pass is tried only when one
	// ends, however many wakes came meanwhile.
	want := 3 * time.Second
	var wait timer
	for pass, capped := int64(1), 0; ; pass++ {
		wait = tm.next(t)
		if wait.d != want {
			t.Fatalf("pass %d: the agent waits %s, want %s", pass, wait.d, want)
		}
		if n := attempts.Load(); n != pass {
			t.Fatalf("%d attempts after %d passes", n, pass)
		}
		for range 50 { // a burst of events while it backs off: chat streaming, say
			a.Wake()
		}
		if want == maxPassBackoff {
			if capped++; capped == 2 {
				break
			}
		}
		wait.fire <- time.Now()
		want = min(2*want, maxPassBackoff)
	}

	// A pass that succeeds resets the backoff: the cloud is back.
	a.config(func(c *config.Config) { c.CloudURL = w.cloud.URL })
	wait.fire <- time.Now()
	waitUntil(t, "the good pass opens the feed", func() bool {
		st, _ := a.Status()
		return st.Repos[0].Connected
	})
	before := attempts.Load()
	a.config(func(c *config.Config) { c.CloudURL = down.URL })
	a.Wake()
	gap := tm.next(t)
	if gap.d != minGap {
		t.Fatalf("after a good pass the agent waits %s, want the %s gap", gap.d, minGap)
	}
	gap.fire <- time.Now()
	if wait := tm.next(t); wait.d != 3*time.Second || attempts.Load() != before+1 {
		t.Errorf("after the next failure the agent waits %s (attempts %d then %d), want the backoff reset to 3s", wait.d, before, attempts.Load())
	}
}

func TestKickCutsTheBackoffShort(t *testing.T) {
	w := newWorld(t)
	a := w.newMac("alice")
	var attempts atomic.Int64
	down := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		rw.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(down.Close)
	a.config(func(c *config.Config) { c.CloudURL = down.URL })
	tm := &timers{asked: make(chan timer, 100)}
	a.Agent.o.After = tm.after
	a.Agent.o.ReconcileEvery = 1 << 62
	a.Agent.o.RetryEvery = 3 * time.Second
	a.Start()
	tm.next(t).fire <- time.Now()
	if wait := tm.next(t); wait.d != 6*time.Second || attempts.Load() != 2 {
		t.Fatalf("second wait %s after %d attempts", wait.d, attempts.Load())
	}

	// Events still wait out the backoff; the owner's change does not.
	for range 50 {
		a.Wake()
	}
	a.Kick()
	wait := tm.next(t)
	if wait.d != 3*time.Second {
		t.Errorf("after a kicked pass failed the agent waits %s, want the backoff afresh from 3s", wait.d)
	}
	if n := attempts.Load(); n != 3 {
		t.Errorf("%d attempts, want 3: one for the kick and none for the 50 wakes", n)
	}
}
