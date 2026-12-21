package remote

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeClock is a clock a test moves by hand.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock { return &fakeClock{t: time.Unix(1_700_000_000, 0)} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// gitHubStub answers GET /user: tokens maps a token to its login, status to a status code to
// reply with instead. It counts the requests it gets.
type gitHubStub struct {
	*httptest.Server
	t        *testing.T
	mu       sync.Mutex
	tokens   map[string]string
	status   map[string]int
	requests atomic.Int32
	hold     chan struct{} // when set, each request waits for it to close
}

func newGitHubStub(t *testing.T) *gitHubStub {
	g := &gitHubStub{t: t, tokens: map[string]string{}, status: map[string]int{}}
	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.requests.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/user" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Accept"); got != "application/vnd.github+json" {
			t.Errorf("Accept %q", got)
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			t.Errorf("Authorization %q", r.Header.Get("Authorization"))
		}
		g.mu.Lock()
		login, known := g.tokens[token]
		code := g.status[token]
		hold := g.hold
		g.mu.Unlock()
		if hold != nil {
			<-hold
		}
		switch {
		case code != 0:
			w.WriteHeader(code)
		case !known:
			w.WriteHeader(http.StatusUnauthorized)
		default:
			fmt.Fprintf(w, `{"login":%q,"id":1}`, login)
		}
	}))
	t.Cleanup(g.Close)
	return g
}

func (g *gitHubStub) set(token, login string, status int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.tokens[token], g.status[token] = login, status
}

func (g *gitHubStub) setHold(hold chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.hold = hold
}

func newTestChecker(t *testing.T, api string, allowed ...string) (*Checker, *fakeClock) {
	t.Helper()
	clock := newFakeClock()
	c := NewChecker(api, clock.Now)
	c.SetAllowed(allowed)
	return c, clock
}

func TestCheckerAllowedLogin(t *testing.T) {
	gh := newGitHubStub(t)
	gh.set("tok-octo", "OctoCat", 0)
	c, _ := newTestChecker(t, gh.URL, "octocat")
	login, err := c.Check(context.Background(), "tok-octo")
	if err != nil || login != "OctoCat" {
		t.Fatalf("allowed login (case differs): %q, %v", login, err)
	}
}

func TestCheckerRefusals(t *testing.T) {
	gh := newGitHubStub(t)
	gh.set("tok-other", "someone", 0)
	gh.set("tok-401", "", http.StatusUnauthorized)
	gh.set("tok-403", "", http.StatusForbidden)
	gh.set("tok-404", "", http.StatusNotFound)
	gh.set("tok-500", "", http.StatusInternalServerError)
	gh.set("tok-502", "", http.StatusBadGateway)
	c, _ := newTestChecker(t, gh.URL, "octocat")
	for _, tc := range []struct {
		token string
		want  error
	}{
		{"", ErrGitHubRejected},
		{"tok-other", ErrGitHubRejected},
		{"tok-401", ErrGitHubRejected},
		{"tok-403", ErrGitHubRejected},
		{"tok-404", ErrGitHubRejected},
		{"tok-500", ErrGitHubUnreachable},
		{"tok-502", ErrGitHubUnreachable},
	} {
		if login, err := c.Check(context.Background(), tc.token); !errors.Is(err, tc.want) || login != "" {
			t.Errorf("%q: %q, %v; want %v", tc.token, login, err, tc.want)
		}
	}
}

func TestCheckerUnreachable(t *testing.T) {
	gh := newGitHubStub(t)
	api := gh.URL
	gh.Close() // nothing listens there any more
	c, _ := newTestChecker(t, api, "octocat")
	if _, err := c.Check(context.Background(), "tok"); !errors.Is(err, ErrGitHubUnreachable) {
		t.Fatalf("unreachable GitHub: %v", err)
	}
}

func TestCheckerCachesByTokenHashForFiveMinutes(t *testing.T) {
	gh := newGitHubStub(t)
	gh.set("tok-octo", "octocat", 0)
	gh.set("tok-401", "", http.StatusUnauthorized)
	gh.set("tok-404", "", http.StatusNotFound)
	gh.set("tok-500", "", http.StatusInternalServerError)
	c, clock := newTestChecker(t, gh.URL, "octocat")
	check := func(token string) error {
		_, err := c.Check(context.Background(), token)
		return err
	}
	for _, tok := range []string{"tok-octo", "tok-401", "tok-404", "tok-500"} {
		_ = check(tok)
	}
	if n := gh.requests.Load(); n != 4 {
		t.Fatalf("first checks made %d requests", n)
	}
	clock.Add(CheckTTL - time.Second)
	// A pass and a 401 are kept; a 404 and a 5xx are asked again.
	if err := check("tok-octo"); err != nil {
		t.Fatal(err)
	}
	if err := check("tok-401"); !errors.Is(err, ErrGitHubRejected) {
		t.Fatal(err)
	}
	_ = check("tok-404")
	_ = check("tok-500")
	if n := gh.requests.Load(); n != 6 {
		t.Fatalf("within five minutes: %d requests, want 6", n)
	}
	for key := range c.cache {
		if strings.Contains(string(key[:]), "tok-") {
			t.Fatal("the cache is keyed by the token itself")
		}
	}

	// The GitHub answer changed; after five minutes the check sees it.
	gh.set("tok-octo", "", http.StatusUnauthorized)
	if err := check("tok-octo"); err != nil {
		t.Fatalf("cached pass: %v", err)
	}
	clock.Add(time.Second)
	if err := check("tok-octo"); !errors.Is(err, ErrGitHubRejected) {
		t.Fatalf("after five minutes: %v", err)
	}
}

func TestCheckerExpiredPassFailsClosed(t *testing.T) {
	gh := newGitHubStub(t)
	gh.set("tok-octo", "octocat", 0)
	c, clock := newTestChecker(t, gh.URL, "octocat")
	if _, err := c.Check(context.Background(), "tok-octo"); err != nil {
		t.Fatal(err)
	}
	gh.set("tok-octo", "", http.StatusServiceUnavailable)
	clock.Add(CheckTTL)
	if _, err := c.Check(context.Background(), "tok-octo"); !errors.Is(err, ErrGitHubUnreachable) {
		t.Fatalf("GitHub down after the pass expired: %v", err)
	}
}

func TestCheckerSetAllowedClearsCache(t *testing.T) {
	gh := newGitHubStub(t)
	gh.set("tok-octo", "octocat", 0)
	gh.set("tok-mona", "mona", 0)
	c, _ := newTestChecker(t, gh.URL, "octocat", "mona")
	for _, tok := range []string{"tok-octo", "tok-mona"} {
		if _, err := c.Check(context.Background(), tok); err != nil {
			t.Fatal(err)
		}
	}
	c.SetAllowed([]string{"mona"})
	if _, err := c.Check(context.Background(), "tok-octo"); !errors.Is(err, ErrGitHubRejected) {
		t.Fatalf("removed login: %v", err)
	}
	if _, err := c.Check(context.Background(), "tok-mona"); err != nil {
		t.Fatalf("kept login: %v", err)
	}
	if n := gh.requests.Load(); n != 4 {
		t.Fatalf("%d requests, want 4: the cache was not cleared", n)
	}
}

func TestCheckerSingleFlight(t *testing.T) {
	gh := newGitHubStub(t)
	gh.set("tok-octo", "octocat", 0)
	hold := make(chan struct{})
	gh.setHold(hold)
	c, _ := newTestChecker(t, gh.URL, "octocat")
	const n = 8
	errs := make(chan error, n)
	for range n {
		go func() {
			_, err := c.Check(context.Background(), "tok-octo")
			errs <- err
		}()
	}
	waitUntil(t, "every check waits on one request", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, f := range c.inflight {
			return f.waiters == n-1
		}
		return false
	})
	close(hold)
	for range n {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if got := gh.requests.Load(); got != 1 {
		t.Fatalf("%d concurrent checks made %d requests", n, got)
	}
}

func TestCheckerAnswerFromBeforeSetAllowedIsNotKept(t *testing.T) {
	gh := newGitHubStub(t)
	gh.set("tok-octo", "octocat", 0)
	hold := make(chan struct{})
	gh.setHold(hold)
	c, _ := newTestChecker(t, gh.URL, "octocat")
	done := make(chan error, 1)
	go func() {
		_, err := c.Check(context.Background(), "tok-octo")
		done <- err
	}()
	waitUntil(t, "the request is sent", func() bool { return gh.requests.Load() == 1 })
	c.SetAllowed([]string{"octocat"})
	close(hold)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	gh.setHold(nil)
	if _, err := c.Check(context.Background(), "tok-octo"); err != nil {
		t.Fatal(err)
	}
	if got := gh.requests.Load(); got != 2 {
		t.Fatalf("%d requests: an answer asked for before the allowlist changed was kept", got)
	}
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
