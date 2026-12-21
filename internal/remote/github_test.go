package remote

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/remote/remotetest"
)

func newTestChecker(t *testing.T, api string, allowed ...string) (*Checker, *remotetest.Clock) {
	t.Helper()
	clock := remotetest.NewClock()
	c := NewChecker(api, clock.Now)
	c.SetAllowed(allowed)
	return c, clock
}

func TestCheckerAllowedLogin(t *testing.T) {
	gh := remotetest.NewGitHub(t)
	gh.SetLogin("tok-octo", "OctoCat")
	c, _ := newTestChecker(t, gh.URL, "octocat")
	login, err := c.Check(context.Background(), "tok-octo")
	if err != nil || login != "OctoCat" {
		t.Fatalf("allowed login (case differs): %q, %v", login, err)
	}
}

func TestCheckerRefusals(t *testing.T) {
	gh := remotetest.NewGitHub(t)
	gh.SetLogin("tok-other", "someone")
	gh.SetStatus("tok-401", http.StatusUnauthorized)
	gh.SetStatus("tok-403", http.StatusForbidden)
	gh.SetStatus("tok-404", http.StatusNotFound)
	gh.SetStatus("tok-500", http.StatusInternalServerError)
	gh.SetStatus("tok-502", http.StatusBadGateway)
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
	gh := remotetest.NewGitHub(t)
	api := gh.URL
	gh.Close() // nothing listens there any more
	c, _ := newTestChecker(t, api, "octocat")
	if _, err := c.Check(context.Background(), "tok"); !errors.Is(err, ErrGitHubUnreachable) {
		t.Fatalf("unreachable GitHub: %v", err)
	}
}

func TestCheckerCachesByTokenHashForFiveMinutes(t *testing.T) {
	gh := remotetest.NewGitHub(t)
	gh.SetLogin("tok-octo", "octocat")
	gh.SetStatus("tok-401", http.StatusUnauthorized)
	gh.SetStatus("tok-404", http.StatusNotFound)
	gh.SetStatus("tok-500", http.StatusInternalServerError)
	c, clock := newTestChecker(t, gh.URL, "octocat")
	check := func(token string) error {
		_, err := c.Check(context.Background(), token)
		return err
	}
	for _, tok := range []string{"tok-octo", "tok-401", "tok-404", "tok-500"} {
		_ = check(tok)
	}
	if n := gh.Requests(); n != 4 {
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
	if n := gh.Requests(); n != 6 {
		t.Fatalf("within five minutes: %d requests, want 6", n)
	}
	for key := range c.cache {
		if strings.Contains(string(key[:]), "tok-") {
			t.Fatal("the cache is keyed by the token itself")
		}
	}

	// The GitHub answer changed; after five minutes the check sees it.
	gh.SetStatus("tok-octo", http.StatusUnauthorized)
	if err := check("tok-octo"); err != nil {
		t.Fatalf("cached pass: %v", err)
	}
	clock.Add(time.Second)
	if err := check("tok-octo"); !errors.Is(err, ErrGitHubRejected) {
		t.Fatalf("after five minutes: %v", err)
	}
}

func TestCheckerExpiredPassFailsClosed(t *testing.T) {
	gh := remotetest.NewGitHub(t)
	gh.SetLogin("tok-octo", "octocat")
	c, clock := newTestChecker(t, gh.URL, "octocat")
	if _, err := c.Check(context.Background(), "tok-octo"); err != nil {
		t.Fatal(err)
	}
	gh.SetStatus("tok-octo", http.StatusServiceUnavailable)
	clock.Add(CheckTTL)
	if _, err := c.Check(context.Background(), "tok-octo"); !errors.Is(err, ErrGitHubUnreachable) {
		t.Fatalf("GitHub down after the pass expired: %v", err)
	}
}

func TestCheckerSetAllowedClearsCache(t *testing.T) {
	gh := remotetest.NewGitHub(t)
	gh.SetLogin("tok-octo", "octocat")
	gh.SetLogin("tok-mona", "mona")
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
	if n := gh.Requests(); n != 4 {
		t.Fatalf("%d requests, want 4: the cache was not cleared", n)
	}
}

func TestCheckerSingleFlight(t *testing.T) {
	gh := remotetest.NewGitHub(t)
	gh.SetLogin("tok-octo", "octocat")
	hold := make(chan struct{})
	gh.Hold(hold)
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
	if got := gh.Requests(); got != 1 {
		t.Fatalf("%d concurrent checks made %d requests", n, got)
	}
}

func TestCheckerAnswerFromBeforeSetAllowedIsNotKept(t *testing.T) {
	gh := remotetest.NewGitHub(t)
	gh.SetLogin("tok-octo", "octocat")
	hold := make(chan struct{})
	gh.Hold(hold)
	c, _ := newTestChecker(t, gh.URL, "octocat")
	done := make(chan error, 1)
	go func() {
		_, err := c.Check(context.Background(), "tok-octo")
		done <- err
	}()
	waitUntil(t, "the request is sent", func() bool { return gh.Requests() == 1 })
	c.SetAllowed([]string{"octocat"})
	close(hold)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	gh.Hold(nil)
	if _, err := c.Check(context.Background(), "tok-octo"); err != nil {
		t.Fatal(err)
	}
	if got := gh.Requests(); got != 2 {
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
