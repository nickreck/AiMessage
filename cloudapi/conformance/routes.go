package conformance

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/nickreck/guild/cloudapi/wire"
)

// placeholders fills a route pattern's wildcards with values the router accepts.
var placeholders = strings.NewReplacer(
	"{o}/{r}", repo, "{kind}", wire.KindWork, "{id...}", "w1", "{id}", "c1", "{cid}", "c1", "{device}", "phone1")

// The service serves every route of wire.Routes: a request from an account with push access gets
// an answer from the route's handler, whatever it is, and never the router's own 404 or 405.
// Handlers answer a 404 with a wire error; the router's has none.
func testRoutes(t *testing.T, start Start) {
	c := newCloud(t, start, idleFeed)
	for _, rt := range wire.Routes() {
		method, pattern, _ := strings.Cut(rt, " ")
		r := request{token: alice, method: method, path: placeholders.Replace(pattern)}
		if strings.Contains(r.path, "{") {
			t.Fatalf("route %q has a wildcard the suite cannot fill: %s", rt, r.path)
		}
		if method != http.MethodGet {
			r.body = map[string]any{}
		}
		reason, err := c.routerAnswerTo(r)
		if err != nil {
			t.Fatalf("%s: reading the 404: %v", rt, err)
		}
		if reason != "" {
			t.Errorf("%s (sent as %s %s): %s, so the service does not serve it", rt, method, r.path, reason)
		}
	}
}

// routerAnswerTo sends r and returns routerAnswer of its response.
func (c *cloud) routerAnswerTo(r request) (string, error) {
	c.t.Helper()
	resp := c.send(r)
	defer resp.Body.Close()
	return routerAnswer(resp)
}

// routerAnswer says how resp is the router's own refusal, or "" when a handler answered. It
// reads the body only of a 404, so an open feed is never read to its end.
func routerAnswer(resp *http.Response) (string, error) {
	switch resp.StatusCode {
	case http.StatusMethodNotAllowed:
		return "405 method not allowed", nil
	case http.StatusNotFound:
		raw, err := io.ReadAll(io.LimitReader(resp.Body, wire.MaxBody))
		if err != nil {
			return "", err
		}
		var e wire.Error
		if json.Unmarshal(raw, &e) != nil || e.Code == "" {
			return "404 with no wire error: " + strings.TrimSpace(string(raw)), nil
		}
	}
	return "", nil
}
