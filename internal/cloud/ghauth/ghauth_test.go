package ghauth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloud/cloudtest"
)

func newTestChecker(api string) (*Checker, *cloudtest.Clock) {
	clock := cloudtest.NewClock()
	return NewChecker(api, clock.Now), clock
}

func TestUser(t *testing.T) {
	gh := cloudtest.NewGitHub(t)
	gh.SetUser("tok-octo", "OctoCat", 7)
	c, _ := newTestChecker(gh.URL)
	u, err := c.User(context.Background(), "tok-octo")
	if err != nil || u != (User{Login: "OctoCat", ID: 7}) {
		t.Fatalf("User: %+v, %v", u, err)
	}
}

func TestUserRefusals(t *testing.T) {
	gh := cloudtest.NewGitHub(t)
	gh.SetStatus("tok-401", http.StatusUnauthorized)
	gh.SetStatus("tok-403", http.StatusForbidden)
	gh.SetStatus("tok-404", http.StatusNotFound)
	gh.SetStatus("tok-500", http.StatusInternalServerError)
	gh.SetStatus("tok-502", http.StatusBadGateway)
	gh.SetStatus("tok-429", http.StatusTooManyRequests)
	gh.SetUser("tok-limited", "octocat", 1)
	gh.SetRateLimited("tok-limited")
	c, _ := newTestChecker(gh.URL)
	for _, tc := range []struct {
		token string
		want  error
	}{
		{"", ErrRejected},
		{"tok-unknown", ErrRejected},
		{"tok-401", ErrRejected},
		{"tok-403", ErrRejected},
		{"tok-404", ErrRejected},
		{"tok-500", ErrUnreachable},
		{"tok-502", ErrUnreachable},
		{"tok-429", ErrUnreachable},
		{"tok-limited", ErrUnreachable},
	} {
		if u, err := c.User(context.Background(), tc.token); !errors.Is(err, tc.want) || u != (User{}) {
			t.Errorf("%q: %+v, %v; want %v", tc.token, u, err, tc.want)
		}
	}
	if n := gh.Requests(); n != 8 {
		t.Fatalf("%d requests, want 8: an empty token must not be sent", n)
	}
}

func TestRepo(t *testing.T) {
	gh := cloudtest.NewGitHub(t)
	gh.SetUser("tok", "octocat", 1)
	gh.SetRepo("tok", "acme/admin", cloudtest.Admin)
	gh.SetRepo("tok", "acme/write", cloudtest.Write)
	gh.SetRepo("tok", "acme/read", cloudtest.Read)
	gh.SetRepo("tok", "acme/none", cloudtest.None)
	c, _ := newTestChecker(gh.URL)
	for _, tc := range []struct {
		slug string
		want Access
	}{
		{"acme/admin", Access{Pull: true, Push: true, Admin: true}},
		{"acme/write", Access{Pull: true, Push: true}},
		{"acme/read", Access{Pull: true}},
		{"acme/none", Access{}},
		{"acme/hidden", Access{}}, // GitHub answers 404
	} {
		if a, err := c.Repo(context.Background(), "tok", tc.slug); err != nil || a != tc.want {
			t.Errorf("%s: %+v, %v; want %+v", tc.slug, a, err, tc.want)
		}
	}
}

func TestRepoRefusals(t *testing.T) {
	gh := cloudtest.NewGitHub(t)
	gh.SetStatus("tok-403", http.StatusForbidden)
	gh.SetStatus("tok-503", http.StatusServiceUnavailable)
	gh.SetUser("tok-limited", "octocat", 1)
	gh.SetRateLimited("tok-limited")
	c, _ := newTestChecker(gh.URL)
	if _, err := c.Repo(context.Background(), "tok-unknown", "acme/app"); !errors.Is(err, ErrRejected) {
		t.Errorf("rejected token: %v", err)
	}
	if a, err := c.Repo(context.Background(), "tok-403", "acme/app"); err != nil || a != (Access{}) {
		t.Errorf("403 is no access: %+v, %v", a, err)
	}
	for _, tok := range []string{"tok-503", "tok-limited"} {
		if _, err := c.Repo(context.Background(), tok, "acme/app"); !errors.Is(err, ErrUnreachable) {
			t.Errorf("%s: %v", tok, err)
		}
	}
}

func TestUnreachable(t *testing.T) {
	gh := cloudtest.NewGitHub(t)
	api := gh.URL
	gh.Close() // nothing listens there any more
	c, _ := newTestChecker(api)
	if _, err := c.User(context.Background(), "tok"); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("User with GitHub down: %v", err)
	}
	if _, err := c.Repo(context.Background(), "tok", "acme/app"); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("Repo with GitHub down: %v", err)
	}
}

func TestCachesByTokenHashForFiveMinutes(t *testing.T) {
	gh := cloudtest.NewGitHub(t)
	gh.SetUser("tok-octo", "octocat", 1)
	gh.SetRepo("tok-octo", "acme/app", cloudtest.Write)
	gh.SetStatus("tok-401", http.StatusUnauthorized)
	gh.SetStatus("tok-404", http.StatusNotFound)
	gh.SetStatus("tok-500", http.StatusInternalServerError)
	c, clock := newTestChecker(gh.URL)
	user := func(token string) error {
		_, err := c.User(context.Background(), token)
		return err
	}
	for _, tok := range []string{"tok-octo", "tok-401", "tok-404", "tok-500"} {
		_ = user(tok)
	}
	if _, err := c.Repo(context.Background(), "tok-octo", "acme/app"); err != nil {
		t.Fatal(err)
	}
	if n := gh.Requests(); n != 5 {
		t.Fatalf("first checks made %d requests", n)
	}
	clock.Add(CheckTTL - time.Second)
	// A pass, a repo answer and a 401 are kept; a 404 on /user and a 5xx are asked again.
	if err := user("tok-octo"); err != nil {
		t.Fatal(err)
	}
	if a, err := c.Repo(context.Background(), "tok-octo", "acme/app"); err != nil || !a.Push {
		t.Fatalf("cached repo answer: %+v, %v", a, err)
	}
	if err := user("tok-401"); !errors.Is(err, ErrRejected) {
		t.Fatal(err)
	}
	_ = user("tok-404")
	_ = user("tok-500")
	if n := gh.Requests(); n != 7 {
		t.Fatalf("within five minutes: %d requests, want 7", n)
	}
	for key := range c.cache {
		if strings.Contains(string(key[:]), "tok-") {
			t.Fatal("the cache is keyed by the token itself")
		}
	}

	// GitHub's answer changed; after five minutes the check sees it.
	gh.SetStatus("tok-octo", http.StatusUnauthorized)
	if err := user("tok-octo"); err != nil {
		t.Fatalf("cached pass: %v", err)
	}
	clock.Add(time.Second)
	if err := user("tok-octo"); !errors.Is(err, ErrRejected) {
		t.Fatalf("after five minutes: %v", err)
	}
	if _, err := c.Repo(context.Background(), "tok-octo", "acme/app"); !errors.Is(err, ErrRejected) {
		t.Fatalf("repo after five minutes: %v", err)
	}
}

func TestRepoAnswersAreCachedPerRepo(t *testing.T) {
	gh := cloudtest.NewGitHub(t)
	gh.SetUser("tok", "octocat", 1)
	gh.SetRepo("tok", "acme/a", cloudtest.Write)
	c, _ := newTestChecker(gh.URL)
	a, _ := c.Repo(context.Background(), "tok", "acme/a")
	b, _ := c.Repo(context.Background(), "tok", "acme/b")
	if !a.Push || b.Pull {
		t.Fatalf("acme/a %+v, acme/b %+v: one repo's answer was used for another", a, b)
	}
}

func TestExpiredAnswerFailsClosed(t *testing.T) {
	gh := cloudtest.NewGitHub(t)
	gh.SetUser("tok-octo", "octocat", 1)
	gh.SetRepo("tok-octo", "acme/app", cloudtest.Write)
	c, clock := newTestChecker(gh.URL)
	if _, err := c.User(context.Background(), "tok-octo"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Repo(context.Background(), "tok-octo", "acme/app"); err != nil {
		t.Fatal(err)
	}
	gh.SetStatus("tok-octo", http.StatusServiceUnavailable)
	clock.Add(CheckTTL)
	if _, err := c.User(context.Background(), "tok-octo"); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("GitHub down after the pass expired: %v", err)
	}
	if _, err := c.Repo(context.Background(), "tok-octo", "acme/app"); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("GitHub down after the repo answer expired: %v", err)
	}
}

func TestExpiredAnswersAreDropped(t *testing.T) {
	gh := cloudtest.NewGitHub(t)
	gh.SetUser("tok-a", "a", 1)
	gh.SetUser("tok-b", "b", 2)
	c, clock := newTestChecker(gh.URL)
	if _, err := c.User(context.Background(), "tok-a"); err != nil {
		t.Fatal(err)
	}
	clock.Add(CheckTTL)
	if _, err := c.User(context.Background(), "tok-b"); err != nil {
		t.Fatal(err)
	}
	if n := len(c.cache); n != 1 {
		t.Fatalf("%d cached answers, want only tok-b's", n)
	}
}

func TestSingleFlight(t *testing.T) {
	gh := cloudtest.NewGitHub(t)
	gh.SetUser("tok-octo", "octocat", 1)
	hold := make(chan struct{})
	gh.Hold(hold)
	c, _ := newTestChecker(gh.URL)
	const n = 8
	errs := make(chan error, n)
	for range n {
		go func() {
			_, err := c.User(context.Background(), "tok-octo")
			errs <- err
		}()
	}
	cloudtest.WaitUntil(t, "every check waits on one request", func() bool {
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

func TestWaiterGivesUpWhenItsContextEnds(t *testing.T) {
	gh := cloudtest.NewGitHub(t)
	gh.SetUser("tok-octo", "octocat", 1)
	hold := make(chan struct{})
	gh.Hold(hold)
	c, _ := newTestChecker(gh.URL)
	first := make(chan error, 1)
	go func() {
		_, err := c.User(context.Background(), "tok-octo")
		first <- err
	}()
	cloudtest.WaitUntil(t, "the request is sent", func() bool { return gh.Requests() == 1 })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.User(ctx, "tok-octo"); !errors.Is(err, context.Canceled) {
		t.Fatalf("waiter with an ended context: %v", err)
	}
	close(hold)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
}
