package cloudtest

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
)

// OAuth paths of GitHub's device flow.
const (
	DeviceCodePath  = "/login/device/code"
	AccessTokenPath = "/login/oauth/access_token"
)

// OAuth answers like GitHub's OAuth endpoints: every POST to a path gets the status and JSON
// body set for it with Answer (404 for a path with none). It checks that each request is a form
// asking for JSON and keeps the forms it got. The server is closed when the test ends.
type OAuth struct {
	*httptest.Server

	mu      sync.Mutex
	answers map[string]oauthAnswer
	forms   map[string][]url.Values
}

type oauthAnswer struct {
	status int
	body   string
}

// NewOAuth starts the fake OAuth endpoints, with nothing to answer yet.
func NewOAuth(t *testing.T) *OAuth {
	t.Helper()
	o := &OAuth{answers: map[string]oauthAnswer{}, forms: map[string][]url.Values{}}
	o.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("OAuth got %s %s, want POST", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Accept"); got != "application/json" {
			t.Errorf("OAuth got Accept %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
			t.Errorf("OAuth got Content-Type %q", got)
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("OAuth body: %v", err)
		}
		form, err := url.ParseQuery(string(raw))
		if err != nil {
			t.Errorf("OAuth form %q: %v", raw, err)
		}
		o.mu.Lock()
		o.forms[r.URL.Path] = append(o.forms[r.URL.Path], form)
		a, ok := o.answers[r.URL.Path]
		o.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(a.status)
		_, _ = io.WriteString(w, a.body)
	}))
	t.Cleanup(o.Close)
	return o
}

// Answer makes every later POST to path get status and the JSON body.
func (o *OAuth) Answer(path string, status int, body string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.answers[path] = oauthAnswer{status, body}
}

// Forms returns the forms posted to path, in order.
func (o *OAuth) Forms(path string) []url.Values {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]url.Values(nil), o.forms[path]...)
}
