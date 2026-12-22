package cloudsync

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/cloud/wire"
)

// renewing is a token source that hands out "old" until the cloud refuses it, then "new".
type renewing struct{ asked []string }

func (r *renewing) token(_ context.Context, failed string) (string, error) {
	r.asked = append(r.asked, failed)
	if failed == "old" {
		return "new", nil
	}
	return "old", nil
}

func TestClientRenewsARefusedTokenOnce(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		seen = append(seen, tok)
		if tok != "new" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"GitHub rejected the token","code":"github"}`))
			return
		}
		_, _ = w.Write([]byte(`{"login":"alice","id":1}`))
	}))
	t.Cleanup(srv.Close)
	src := &renewing{}
	c := &client{base: srv.URL, http: srv.Client(), token: src.token}
	me, err := c.me(context.Background())
	if err != nil || me.Login != "alice" {
		t.Fatalf("me %+v %v", me, err)
	}
	if strings.Join(seen, ",") != "old,new" || strings.Join(src.asked, ",") != ",old" {
		t.Errorf("sent %v, asked %v", seen, src.asked)
	}

	// A renewed token that is refused too is the answer: no third try.
	seen, src.asked = nil, nil
	c.token = func(context.Context, string) (string, error) { return "bad", nil }
	_, err = c.me(context.Background())
	if !isCode(err, wire.CodeGitHub) || len(seen) != 2 {
		t.Errorf("err %v after %d requests", err, len(seen))
	}
}

func TestClientMapsErrorAnswers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/repos/acme/app/commands":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"you need write access to acme/app on GitHub","code":"repo"}`))
		default:
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`<html>bad gateway</html>`))
		}
	}))
	t.Cleanup(srv.Close)
	c := &client{base: srv.URL, http: srv.Client(), token: func(context.Context, string) (string, error) { return "t", nil }}
	_, err := c.sendCommand(context.Background(), "acme/app", wire.CommandPost{})
	ae, ok := err.(*APIError)
	if !ok || ae.Status != http.StatusForbidden || ae.Code != wire.CodeRepo || !strings.Contains(ae.Error(), "write access") {
		t.Errorf("err %#v", err)
	}
	_, err = c.me(context.Background())
	if ae, ok := err.(*APIError); !ok || ae.Status != http.StatusBadGateway || ae.Error() != "the cloud answered 502" {
		t.Errorf("a non-JSON error: %#v", err)
	}
}
