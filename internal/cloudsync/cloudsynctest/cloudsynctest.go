// Package cloudsynctest has the fakes the cloud sync tests share: an in-memory Guild cloud behind
// a fake GitHub API, held to the same contract as the real service (cloudapi/conformance), and
// GitHub's OAuth device flow and token refresh.
package cloudsynctest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/cloudapi/cloudtest"
	"github.com/nickreck/guild/cloudapi/ghauth"
	"github.com/nickreck/guild/cloudapi/wire"
)

// ClientID is the client id the fake OAuth expects.
const ClientID = ghauth.GuildClientID

// Cloud is a fake Guild cloud service on httptest, checking tokens with a fake GitHub API.
// Everything it started stops when the test ends.
type Cloud struct {
	URL    string
	GitHub *cloudtest.GitHub
	t      *testing.T
	fake   *fakeCloud
}

// NewCloud starts the cloud. Its feeds ping every ping.
func NewCloud(t *testing.T, ping time.Duration) *Cloud {
	t.Helper()
	gh := cloudtest.NewGitHub(t)
	url, fake := start(t, gh, ping)
	return &Cloud{URL: url, GitHub: gh, t: t, fake: fake}
}

// serve starts the fake cloud on httptest, checking tokens with gh, and returns its URL. Its
// feeds end and its server closes when the test ends.
func serve(t *testing.T, gh *cloudtest.GitHub, ping time.Duration) string {
	t.Helper()
	url, _ := start(t, gh, ping)
	return url
}

// start is serve that also returns the fake.
func start(t *testing.T, gh *cloudtest.GitHub, ping time.Duration) (string, *fakeCloud) {
	t.Helper()
	fake := newFakeCloud(gh.URL, ping, time.Now)
	hs := httptest.NewServer(fake)
	t.Cleanup(func() {
		fake.endFeeds()
		hs.CloseClientConnections()
		hs.Close()
	})
	return hs.URL, fake
}

// User makes token a valid token of login (id) with perm on each of repos.
func (c *Cloud) User(token, login string, id int64, perm cloudtest.Perm, repos ...string) {
	c.GitHub.SetUser(token, login, id)
	for _, r := range repos {
		c.GitHub.SetRepo(token, r, perm)
	}
}

// Records reads every record of the repo the cloud holds, as token sees them.
func (c *Cloud) Records(token, slug string) []wire.Record {
	c.t.Helper()
	var out []wire.Record
	after := int64(0)
	for {
		var page wire.RecordPage
		c.Get(token, fmt.Sprintf("/v1/repos/%s/records?after=%d&limit=%d", slug, after, wire.MaxRecordPage), &page)
		out = append(out, page.Records...)
		if len(page.Records) < wire.MaxRecordPage {
			return out
		}
		after = page.Next
	}
}

// Get reads a cloud route with token and decodes the 200 reply into v.
func (c *Cloud) Get(token, path string, v any) {
	c.t.Helper()
	req, err := http.NewRequest(http.MethodGet, c.URL+path, nil)
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		c.t.Fatalf("GET %s: %d %s", path, resp.StatusCode, raw)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		c.t.Fatalf("GET %s: %v", path, err)
	}
}

// OAuth answers like GitHub's device flow and token refresh. A code is approved by Approve;
// every token it hands out (and every refreshed one) is passed to Issued, so a test can make it
// valid at its fake GitHub API.
type OAuth struct {
	*httptest.Server

	mu        sync.Mutex
	t         *testing.T
	codes     map[string]*device // device code → its state
	refresh   map[string]string  // refresh token → the login it renews
	next      int
	expiresIn int64 // seconds an access token lasts; 0 for one that never expires
	issued    func(access, login string)
	requests  map[string]int // by grant: "device_code", "poll", "refresh"
}

type device struct {
	user  string // the user code
	login string // set once approved
	state string // "", "denied", "expired", "slow"
}

// NewOAuth starts the fake. Tokens last expiresIn seconds; issued, when set, is told of each.
func NewOAuth(t *testing.T, expiresIn int64, issued func(access, login string)) *OAuth {
	t.Helper()
	o := &OAuth{t: t, codes: map[string]*device{}, refresh: map[string]string{}, expiresIn: expiresIn, issued: issued, requests: map[string]int{}}
	o.Server = httptest.NewServer(http.HandlerFunc(o.serve))
	t.Cleanup(o.Close)
	return o
}

func (o *OAuth) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.Header.Get("Accept") != "application/json" {
		o.t.Errorf("OAuth got %s %s Accept %q", r.Method, r.URL.Path, r.Header.Get("Accept"))
	}
	if err := r.ParseForm(); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if r.Form.Get("client_id") != ClientID {
		reply(w, map[string]any{"error": "incorrect_client_credentials"})
		return
	}
	if r.Form.Has("client_secret") {
		o.t.Errorf("OAuth got a client secret")
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	switch {
	case r.URL.Path == "/login/device/code":
		o.requests["device_code"]++
		o.next++
		code, user := fmt.Sprintf("dev-%d", o.next), fmt.Sprintf("USER-%04d", o.next)
		o.codes[code] = &device{user: user}
		reply(w, map[string]any{"device_code": code, "user_code": user, "verification_uri": "https://github.com/login/device",
			"expires_in": 900, "interval": 5})
	case r.URL.Path == "/login/oauth/access_token" && r.Form.Get("grant_type") == "urn:ietf:params:oauth:grant-type:device_code":
		o.requests["poll"]++
		d := o.codes[r.Form.Get("device_code")]
		switch {
		case d == nil:
			reply(w, map[string]any{"error": "incorrect_device_code"})
		case d.state == "slow":
			d.state = ""
			reply(w, map[string]any{"error": "slow_down", "interval": 10})
		case d.state == "denied":
			reply(w, map[string]any{"error": "access_denied"})
		case d.state == "expired":
			reply(w, map[string]any{"error": "expired_token"})
		case d.login == "":
			reply(w, map[string]any{"error": "authorization_pending"})
		default:
			delete(o.codes, r.Form.Get("device_code"))
			reply(w, o.token(d.login))
		}
	case r.URL.Path == "/login/oauth/access_token" && r.Form.Get("grant_type") == "refresh_token":
		o.requests["refresh"]++
		login, ok := o.refresh[r.Form.Get("refresh_token")]
		if !ok {
			reply(w, map[string]any{"error": "bad_refresh_token"})
			return
		}
		delete(o.refresh, r.Form.Get("refresh_token")) // GitHub's refresh tokens are used once
		reply(w, o.token(login))
	default:
		o.t.Errorf("OAuth got unexpected %s with grant %q", r.URL.Path, r.Form.Get("grant_type"))
		w.WriteHeader(http.StatusNotFound)
	}
}

// token hands out a new access and refresh token of login. o.mu is held.
func (o *OAuth) token(login string) map[string]any {
	o.next++
	access, refresh := fmt.Sprintf("ghu_%s_%d", login, o.next), fmt.Sprintf("ghr_%s_%d", login, o.next)
	o.refresh[refresh] = login
	if o.issued != nil {
		o.issued(access, login)
	}
	out := map[string]any{"access_token": access, "token_type": "bearer", "scope": "",
		"refresh_token": refresh, "refresh_token_expires_in": 15897600}
	if o.expiresIn > 0 {
		out["expires_in"] = o.expiresIn
	}
	return out
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// Approve signs login in on the device flow with the user code.
func (o *OAuth) Approve(userCode, login string) { o.set(userCode, func(d *device) { d.login = login }) }

// Deny refuses the device flow with the user code.
func (o *OAuth) Deny(userCode string) { o.set(userCode, func(d *device) { d.state = "denied" }) }

// Expire lets the device flow with the user code expire.
func (o *OAuth) Expire(userCode string) { o.set(userCode, func(d *device) { d.state = "expired" }) }

// SlowDown answers the next poll of the user code with slow_down.
func (o *OAuth) SlowDown(userCode string) { o.set(userCode, func(d *device) { d.state = "slow" }) }

func (o *OAuth) set(userCode string, f func(*device)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, d := range o.codes {
		if d.user == userCode {
			f(d)
			return
		}
	}
	o.t.Fatalf("no device flow with user code %q", userCode)
}

// Requests is how many requests of a kind ("device_code", "poll" or "refresh") the fake got.
func (o *OAuth) Requests(kind string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.requests[kind]
}
