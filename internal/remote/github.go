// Package remote holds the parts of remote access that do not need the daemon: the check of a
// phone's GitHub sign-in, pairing codes, device tokens, the TLS certificate phones pin and the
// addresses this Mac can be reached at.
package remote

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
)

// GitHubAPI is the GitHub REST API the token check asks by default.
const GitHubAPI = "https://api.github.com"

// CheckTTL is how long a GitHub answer about a token is reused.
const CheckTTL = 5 * time.Minute

// checkTimeout bounds one request to GitHub.
const checkTimeout = 10 * time.Second

var (
	// ErrGitHubRejected means the token is not a valid sign-in of an allowed GitHub account.
	ErrGitHubRejected = errors.New("this GitHub sign-in is not allowed")
	// ErrGitHubUnreachable means GitHub could not be asked and no recent answer was at hand.
	ErrGitHubUnreachable = errors.New("cannot reach GitHub to check your sign-in")
)

// Checker checks GitHub tokens against the allowed logins. A GitHub answer (the token's login,
// or a 401 or 403) is cached for CheckTTL by the SHA-256 of the token, never the token itself,
// and concurrent checks of one token share one request. It fails closed: when GitHub cannot be
// reached the check fails with ErrGitHubUnreachable.
type Checker struct {
	api    string
	client *http.Client
	now    func() time.Time

	mu       sync.Mutex
	allowed  map[string]bool // lowercase logins
	cache    map[[32]byte]answer
	inflight map[[32]byte]*flight
	gen      int // bumped by SetAllowed, so an answer asked for before it is not cached after it
}

// answer is what GitHub said about one token: its login, or that it rejected it. Only a login
// and a definite rejection (401 or 403) are kept; another refusal is asked again next time.
type answer struct {
	login    string
	rejected bool
	keep     bool
	at       time.Time
}

// flight is one request to GitHub that concurrent checks of the same token wait on.
type flight struct {
	done    chan struct{}
	ans     answer
	err     error // ErrGitHubUnreachable or nil
	waiters int   // checks waiting on it besides the one asking
}

// NewChecker returns a checker that asks the GitHub API at api (GitHubAPI in production) and
// reads the time from now.
func NewChecker(api string, now func() time.Time) *Checker {
	return &Checker{
		api:      strings.TrimSuffix(api, "/"),
		client:   &http.Client{Timeout: checkTimeout},
		now:      now,
		allowed:  map[string]bool{},
		cache:    map[[32]byte]answer{},
		inflight: map[[32]byte]*flight{},
	}
}

// SetAllowed replaces the allowed logins and forgets every cached answer, so a login that was
// removed is refused on its next check.
func (c *Checker) SetAllowed(logins []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.allowed = map[string]bool{}
	for _, l := range logins {
		c.allowed[strings.ToLower(l)] = true
	}
	c.cache = map[[32]byte]answer{}
	c.gen++
}

// Check returns the GitHub login of token when it is an allowed account. It returns
// ErrGitHubRejected for an invalid token or another account, ErrGitHubUnreachable when GitHub
// could not answer, and the context's error when ctx ends while another check of the same token
// is asking.
func (c *Checker) Check(ctx context.Context, token string) (string, error) {
	if token == "" {
		return "", ErrGitHubRejected
	}
	key := sha256.Sum256([]byte(token))
	ans, err := c.answer(ctx, key, token)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	ok := c.allowed[strings.ToLower(ans.login)]
	c.mu.Unlock()
	if ans.rejected || !ok {
		return "", ErrGitHubRejected
	}
	return ans.login, nil
}

// answer returns a fresh cached answer for the token, or asks GitHub, sharing the request with
// any concurrent check of the same token.
func (c *Checker) answer(ctx context.Context, key [32]byte, token string) (answer, error) {
	c.mu.Lock()
	if a, ok := c.cache[key]; ok && c.now().Sub(a.at) < CheckTTL {
		c.mu.Unlock()
		return a, nil
	}
	if f, ok := c.inflight[key]; ok {
		f.waiters++
		c.mu.Unlock()
		select {
		case <-f.done:
			return f.ans, f.err
		case <-ctx.Done():
			return answer{}, ctx.Err()
		}
	}
	f := &flight{done: make(chan struct{})}
	c.inflight[key] = f
	gen := c.gen
	c.mu.Unlock()

	// The request is not tied to one caller's context: others wait on it too.
	f.ans, f.err = c.ask(token)
	f.ans.at = c.now()

	c.mu.Lock()
	delete(c.inflight, key)
	if f.err == nil && f.ans.keep && gen == c.gen {
		c.cache[key] = f.ans
	}
	c.mu.Unlock()
	close(f.done)
	return f.ans, f.err
}

// ask sends GET /user with the token. A 200 with a login is the token's account and a 401 or 403
// a definite rejection, both kept; a 5xx or no answer is ErrGitHubUnreachable; anything else is a
// rejection that is not kept.
func (c *Checker) ask(token string) (answer, error) {
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.api+"/user", nil)
	if err != nil {
		return answer{}, ErrGitHubUnreachable
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := c.client.Do(req)
	if err != nil {
		return answer{}, ErrGitHubUnreachable
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK:
		var user struct {
			Login string `json:"login"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&user); err != nil || user.Login == "" {
			return answer{rejected: true}, nil
		}
		return answer{login: user.Login, keep: true}, nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return answer{rejected: true, keep: true}, nil
	case resp.StatusCode >= 500:
		return answer{}, ErrGitHubUnreachable
	default:
		return answer{rejected: true}, nil
	}
}
