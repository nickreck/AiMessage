// Package remotetest has the fakes the remote access tests share: a GitHub API that answers
// GET /user, and a clock moved by hand.
package remotetest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Clock is a clock a test moves by hand.
type Clock struct {
	mu sync.Mutex
	t  time.Time
}

// NewClock returns a clock at a fixed time.
func NewClock() *Clock { return &Clock{t: time.Unix(1_700_000_000, 0)} }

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

// GitHub answers GET /user like the GitHub API: a known token gets its login, any other a 401.
// It checks the request's headers and counts the requests. The server is closed when the test
// ends.
type GitHub struct {
	*httptest.Server

	mu       sync.Mutex
	logins   map[string]string
	status   map[string]int
	hold     chan struct{}
	requests atomic.Int32
}

// NewGitHub starts the fake GitHub API.
func NewGitHub(t *testing.T) *GitHub {
	t.Helper()
	g := &GitHub{logins: map[string]string{}, status: map[string]int{}}
	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.requests.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/user" {
			t.Errorf("GitHub got %s %s, want GET /user", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Accept"); got != "application/vnd.github+json" {
			t.Errorf("GitHub got Accept %q", got)
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			t.Errorf("GitHub got Authorization %q, want a bearer token", r.Header.Get("Authorization"))
		}
		g.mu.Lock()
		login, known := g.logins[token]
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

// SetLogin makes token a valid token of login.
func (g *GitHub) SetLogin(token, login string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.logins[token] = login
	delete(g.status, token)
}

// SetStatus makes GitHub answer token with the status code alone.
func (g *GitHub) SetStatus(token string, code int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.status[token] = code
}

// Hold makes every request wait until hold is closed; nil stops holding.
func (g *GitHub) Hold(hold chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.hold = hold
}

// Requests is how many requests GitHub got.
func (g *GitHub) Requests() int { return int(g.requests.Load()) }
