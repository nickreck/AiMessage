// Package cloudtest has the fakes the Guild cloud tests share: a GitHub API that answers
// GET /user and GET /repos/{owner}/{repo}, GitHub's OAuth device flow endpoints, and a clock
// moved by hand.
package cloudtest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Clock is a clock a test moves by hand.
type Clock struct {
	mu sync.Mutex
	t  time.Time
}

// NewClock returns a clock at a fixed time.
func NewClock() *Clock { return &Clock{t: time.Unix(1_700_000_000, 0).UTC()} }

// Now is the clock's time.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

// Add moves the clock forward by d.
func (c *Clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// GitHub answers like the GitHub API: GET /user gives a known token's account and
// GET /repos/{owner}/{repo} its permissions there (404 for a repo it was not given); an unknown
// token gets a 401. It checks the request's headers and counts the requests. The server is
// closed when the test ends.
type GitHub struct {
	*httptest.Server

	mu       sync.Mutex
	users    map[string]user
	repos    map[string]map[string]Perm // token → lowercase slug → permissions
	status   map[string]int
	limited  map[string]bool
	hold     chan struct{}
	requests map[string]int // by path
}

type user struct {
	login string
	id    int64
}

// Perm is a token's access to one repo.
type Perm int

// None sees the repo (GitHub says pull, push and admin false), Read is pull access, Write push
// and Admin admin.
const (
	None Perm = iota
	Read
	Write
	Admin
)

// NewGitHub starts the fake GitHub API.
func NewGitHub(t *testing.T) *GitHub {
	t.Helper()
	g := &GitHub{
		users:    map[string]user{},
		repos:    map[string]map[string]Perm{},
		status:   map[string]int{},
		limited:  map[string]bool{},
		requests: map[string]int{},
	}
	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("GitHub got %s %s, want GET", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Accept"); got != "application/vnd.github+json" {
			t.Errorf("GitHub got Accept %q", got)
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			t.Errorf("GitHub got Authorization %q, want a bearer token", r.Header.Get("Authorization"))
		}
		g.mu.Lock()
		g.requests[r.URL.Path]++
		u, known := g.users[token]
		code := g.status[token]
		limited := g.limited[token]
		perm, hasRepo := g.repos[token][strings.ToLower(strings.TrimPrefix(r.URL.Path, "/repos/"))]
		hold := g.hold
		g.mu.Unlock()
		if hold != nil {
			<-hold
		}
		switch {
		case limited:
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(http.StatusForbidden)
		case code != 0:
			w.WriteHeader(code)
		case !known:
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/user":
			fmt.Fprintf(w, `{"login":%q,"id":%d}`, u.login, u.id)
		case strings.HasPrefix(r.URL.Path, "/repos/") && hasRepo:
			fmt.Fprintf(w, `{"full_name":%q,"permissions":{"admin":%t,"push":%t,"pull":%t}}`,
				strings.TrimPrefix(r.URL.Path, "/repos/"), perm >= Admin, perm >= Write, perm >= Read)
		case strings.HasPrefix(r.URL.Path, "/repos/"):
			w.WriteHeader(http.StatusNotFound)
		default:
			t.Errorf("GitHub got unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(g.Close)
	return g
}

// SetUser makes token a valid token of the account login with the given id.
func (g *GitHub) SetUser(token, login string, id int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.users[token] = user{login, id}
	delete(g.status, token)
	delete(g.limited, token)
}

// SetRepo gives token the permissions perm in the repo slug ("owner/repo").
func (g *GitHub) SetRepo(token, slug string, perm Perm) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.repos[token] == nil {
		g.repos[token] = map[string]Perm{}
	}
	g.repos[token][strings.ToLower(slug)] = perm
}

// SetStatus makes GitHub answer every request with token with the status code alone.
func (g *GitHub) SetStatus(token string, code int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.status[token] = code
}

// SetRateLimited makes GitHub refuse every request with token for its rate limit.
func (g *GitHub) SetRateLimited(token string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.limited[token] = true
}

// Hold makes every request wait until hold is closed; nil stops holding.
func (g *GitHub) Hold(hold chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.hold = hold
}

// Requests is how many requests GitHub got, to every path or, given paths, to those.
func (g *GitHub) Requests(paths ...string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for p, c := range g.requests {
		if len(paths) == 0 {
			n += c
			continue
		}
		for _, want := range paths {
			if p == want {
				n += c
			}
		}
	}
	return n
}

// WaitUntil polls ok until it holds, failing the test after 15 seconds.
func WaitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
