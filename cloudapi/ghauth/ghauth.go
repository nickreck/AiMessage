// Package ghauth asks GitHub who a token belongs to and what it may do in a repo, for the
// Guild cloud service. Tokens are GitHub user tokens from Guild's OAuth app; a repo answer is
// what the user may do there.
package ghauth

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

// GuildClientID is the client id of Guild's GitHub App. It is public: the device flow needs no
// client secret. The app has read-only permissions and sees only the repos it is installed on, so
// private repos sync once it is installed on them. It is not the release automation app of the
// workflows.
//
// TODO: replace this placeholder with the client id of the registered GitHub App before release.
const GuildClientID = "Iv23liPLACEHOLDER0000"

// LegacyOAuthClientID is the client id of the earlier OAuth app, which asked for no scopes and so
// could not see private repos. A settings document that still names it signs in with GuildClientID.
const LegacyOAuthClientID = "Ov23liOfjQH7D9QrL8J9"

// API is the GitHub REST API the checker asks by default.
const API = "https://api.github.com"

// CheckTTL is how long a GitHub answer about a token is reused.
const CheckTTL = 5 * time.Minute

// requestTimeout bounds one request to GitHub.
const requestTimeout = 10 * time.Second

var (
	// ErrRejected means GitHub does not accept the token.
	ErrRejected = errors.New("GitHub did not accept this sign-in")
	// ErrUnreachable means GitHub could not be asked and no recent answer was at hand.
	ErrUnreachable = errors.New("cannot reach GitHub to check your sign-in")
)

// User is the GitHub account a token belongs to.
type User struct {
	Login string
	ID    int64
}

// Access is what a token may do in one repo: Pull to read it, Push to write it, Admin to
// administer it.
type Access struct {
	Pull  bool
	Push  bool
	Admin bool
}

// Checker asks GitHub about tokens. An answer is cached for CheckTTL by a hash of the token and
// the question, never the token itself, and concurrent questions share one request. It fails
// closed: when GitHub cannot be reached and no fresh answer is cached, a check fails with
// ErrUnreachable.
type Checker struct {
	api    string
	client *http.Client
	now    func() time.Time

	mu       sync.Mutex
	cache    map[[32]byte]answer
	inflight map[[32]byte]*flight
	swept    time.Time // when expired answers were last dropped
}

// answer is what GitHub said about one question: the user or the repo access, or that it
// rejected the token. keep says whether the answer is definite enough to cache.
type answer struct {
	user     User
	access   Access
	rejected bool
	keep     bool
	at       time.Time
}

// flight is one request to GitHub that concurrent checks of the same question wait on.
type flight struct {
	done    chan struct{}
	ans     answer
	err     error // ErrUnreachable or nil
	waiters int   // checks waiting on it besides the one asking
}

// NewChecker returns a checker that asks the GitHub API at api (API in production) and reads
// the time from now.
func NewChecker(api string, now func() time.Time) *Checker {
	return &Checker{
		api:      strings.TrimSuffix(api, "/"),
		client:   &http.Client{Timeout: requestTimeout},
		now:      now,
		cache:    map[[32]byte]answer{},
		inflight: map[[32]byte]*flight{},
	}
}

// User returns the account of token (GET /user). It returns ErrRejected for a token GitHub
// does not accept, ErrUnreachable when GitHub could not answer, and the context's error when
// ctx ends while another check of the same token is asking.
func (c *Checker) User(ctx context.Context, token string) (User, error) {
	a, err := c.lookup(ctx, token, "/user", decodeUser)
	if err != nil {
		return User{}, err
	}
	if a.rejected {
		return User{}, ErrRejected
	}
	return a.user, nil
}

// Repo returns what token may do in the repo slug ("owner/repo", GET /repos/{slug}). A repo the
// token cannot see is the zero Access, not an error. The errors are those of User.
func (c *Checker) Repo(ctx context.Context, token, slug string) (Access, error) {
	a, err := c.lookup(ctx, token, "/repos/"+slug, decodeRepo)
	if err != nil {
		return Access{}, err
	}
	if a.rejected {
		return Access{}, ErrRejected
	}
	return a.access, nil
}

// lookup returns a fresh cached answer to GET path with token, or asks GitHub, sharing the
// request with any concurrent check of the same question.
func (c *Checker) lookup(ctx context.Context, token, path string, decode func(*http.Response) answer) (answer, error) {
	if token == "" {
		return answer{rejected: true}, nil
	}
	tokenHash := sha256.Sum256([]byte(token))
	key := sha256.Sum256(append(tokenHash[:], path...))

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
	c.mu.Unlock()

	// The request is not tied to one caller's context: others wait on it too.
	f.ans, f.err = c.ask(token, path, decode)
	f.ans.at = c.now()

	c.mu.Lock()
	delete(c.inflight, key)
	if f.err == nil && f.ans.keep {
		c.sweepLocked(f.ans.at)
		c.cache[key] = f.ans
	}
	c.mu.Unlock()
	close(f.done)
	return f.ans, f.err
}

// sweepLocked drops expired answers, at most once per CheckTTL, so the cache holds only the
// tokens seen lately.
func (c *Checker) sweepLocked(now time.Time) {
	if now.Sub(c.swept) < CheckTTL {
		return
	}
	for k, a := range c.cache {
		if now.Sub(a.at) >= CheckTTL {
			delete(c.cache, k)
		}
	}
	c.swept = now
}

// ask sends GET path with the token. No answer, a 5xx or a rate limit is ErrUnreachable and a
// 401 a definite rejection; decode reads any other response.
func (c *Checker) ask(token, path string, decode func(*http.Response) answer) (answer, error) {
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.api+path, nil)
	if err != nil {
		return answer{}, ErrUnreachable
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := c.client.Do(req)
	if err != nil {
		return answer{}, ErrUnreachable
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= 500 || rateLimited(resp):
		return answer{}, ErrUnreachable
	case resp.StatusCode == http.StatusUnauthorized:
		return answer{rejected: true, keep: true}, nil
	default:
		return decode(resp), nil
	}
}

// rateLimited reports whether GitHub refused the request for its rate limit rather than for
// the token: a 429, or a 403 with no requests left or a Retry-After.
func rateLimited(resp *http.Response) bool {
	if resp.StatusCode == http.StatusTooManyRequests {
		return true
	}
	return resp.StatusCode == http.StatusForbidden &&
		(resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "")
}

// decodeUser reads GET /user: a 200 with a login is the token's account and a 403 a definite
// rejection, both kept; anything else is a rejection that is asked again next time.
func decodeUser(resp *http.Response) answer {
	switch resp.StatusCode {
	case http.StatusOK:
		var u struct {
			Login string `json:"login"`
			ID    int64  `json:"id"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&u); err != nil || u.Login == "" || u.ID == 0 {
			return answer{rejected: true}
		}
		return answer{user: User{Login: u.Login, ID: u.ID}, keep: true}
	case http.StatusForbidden:
		return answer{rejected: true, keep: true}
	default:
		return answer{rejected: true}
	}
}

// decodeRepo reads GET /repos/{slug}: a 200 carries the token's permissions, and a 403 or 404
// means no access; those are kept. Anything else is no access, asked again next time.
func decodeRepo(resp *http.Response) answer {
	switch resp.StatusCode {
	case http.StatusOK:
		var r struct {
			Permissions struct {
				Pull  bool `json:"pull"`
				Push  bool `json:"push"`
				Admin bool `json:"admin"`
			} `json:"permissions"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
			return answer{}
		}
		p := r.Permissions
		return answer{access: Access{Pull: p.Pull, Push: p.Push, Admin: p.Admin}, keep: true}
	case http.StatusForbidden, http.StatusNotFound:
		return answer{keep: true}
	default:
		return answer{}
	}
}
