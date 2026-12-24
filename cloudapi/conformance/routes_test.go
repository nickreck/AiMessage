package conformance

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nickreck/guild/cloudapi/wire"
)

// routerAnswer tells the router's own 404 and 405, and any 404 with no wire error code, from a
// handler's answer, even a handler's 404.
func TestRouterAnswer(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/thing", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		if err := json.NewEncoder(w).Encode(wire.Error{Code: wire.CodeNotFound, Error: "no such thing"}); err != nil {
			t.Error(err)
		}
	})
	mux.HandleFunc("GET /v1/bare", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		if _, err := w.Write([]byte("{}")); err != nil {
			t.Error(err)
		}
	})
	for _, tc := range []struct {
		method, path, want string
	}{
		{http.MethodGet, "/v1/other", "404"},
		{http.MethodGet, "/v1/bare", "404"},
		{http.MethodPut, "/v1/thing", "405"},
		{http.MethodGet, "/v1/thing", ""},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		got, err := routerAnswer(rec.Result())
		if err != nil {
			t.Fatalf("%s %s: %v", tc.method, tc.path, err)
		}
		if !strings.HasPrefix(got, tc.want) || (got == "") != (tc.want == "") {
			t.Errorf("%s %s: routerAnswer = %q, want one starting %q (empty only if that is)", tc.method, tc.path, got, tc.want)
		}
	}
}
