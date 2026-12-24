//go:build integration

package cloudsync

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickreck/guild/cloudapi/wire"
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

// flakyCloud stands in front of the fake cloud: while down is set it answers 503 and counts the
// request, else it forwards to the fake cloud. It lets a test take the cloud down and bring it back
// while the agent runs, without touching the agent's Options.
type flakyCloud struct {
	*httptest.Server
	down     atomic.Bool
	attempts atomic.Int64
}

// newFlakyCloud starts a flakyCloud that is down. Make it before the Mac that uses it, so the Mac
// stops (and its feeds close) before the front server waits for its requests to end.
func (w *world) newFlakyCloud() *flakyCloud {
	target, err := url.Parse(w.cloud.URL)
	if err != nil {
		w.t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.FlushInterval = -1 // the feed streams
	f := &flakyCloud{}
	f.down.Store(true)
	f.Server = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if !f.down.Load() {
			proxy.ServeHTTP(rw, r)
			return
		}
		f.attempts.Add(1)
		rw.WriteHeader(http.StatusServiceUnavailable)
		_, _ = rw.Write([]byte(`{"error":"down","code":"github_unreachable"}`))
	}))
	w.t.Cleanup(f.Close)
	return f
}

func TestFailedPassesBackOff(t *testing.T) {
	w := newWorld(t)
	cloud := w.newFlakyCloud()
	a := w.newMac("alice")
	a.Agent.o.URL = cloud.URL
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
		if n := cloud.attempts.Load(); n != pass {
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
	cloud.down.Store(false)
	wait.fire <- time.Now()
	waitUntil(t, "the good pass opens the feed", func() bool {
		st, _ := a.Status()
		return st.Repos[0].Connected
	})
	before := cloud.attempts.Load()
	cloud.down.Store(true)
	// The binding is kept while the address stays the same, so give the next pass a todo to push:
	// it must ask the cloud.
	a.local.set(appSlug, Snapshot{Kind: wire.KindTodo, ID: "t1", Body: TodoBody{ID: "t1", Title: "x"}})
	a.Wake()
	gap := tm.next(t)
	if gap.d != minGap {
		t.Fatalf("after a good pass the agent waits %s, want the %s gap", gap.d, minGap)
	}
	gap.fire <- time.Now()
	if wait := tm.next(t); wait.d != 3*time.Second || cloud.attempts.Load() != before+1 {
		t.Errorf("after the next failure the agent waits %s (attempts %d then %d), want the backoff reset to 3s", wait.d, before, cloud.attempts.Load())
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
	a.Agent.o.URL = down.URL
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
