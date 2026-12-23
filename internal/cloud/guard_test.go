//go:build integration

package cloud

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/cloud/cloudtest"
	"github.com/nickreck/guild/internal/cloud/wire"
)

// concrete turns a route pattern into a request path that matches it.
func concrete(pattern string) (method, path string) {
	method, path, _ = strings.Cut(pattern, " ")
	for from, to := range map[string]string{"{o}": "acme", "{r}": "app", "{kind}": "todo", "{id...}": "t1", "{id}": "c1", "{cid}": "c1", "{device}": "phone1"} {
		path = strings.ReplaceAll(path, from, to)
	}
	return method, path
}

// Every route the service declares is guarded by the middleware: the only public ones are
// /healthz, the admin sign-in fragments and the dashboard page's files, and a route that asks for
// sign-in refuses a request with no token, an unknown token and a revoked one before its handler
// runs.
func TestEveryRouteIsGuarded(t *testing.T) {
	e := newEnv(t)
	e.gh.SetStatus("tok-revoked", http.StatusUnauthorized)
	if len(e.srv.routes) < 10 {
		t.Fatalf("the server declares %d routes", len(e.srv.routes))
	}
	var public []string
	for _, rt := range e.srv.routes {
		method, path := concrete(rt.pattern)
		if rt.access == accessPublic {
			public = append(public, rt.pattern)
			continue
		}
		for _, token := range []string{"", "tok-unknown", "tok-revoked"} {
			var body any
			if method != http.MethodGet {
				body = map[string]any{}
			}
			e.do(method, path, token, body).refused(t, http.StatusUnauthorized, wire.CodeGitHub)
		}
	}
	want := []string{"GET /healthz", "POST /admin/signin", "POST /admin/signin/poll",
		"GET /admin", "GET /admin/app.js", "GET /admin/app.css", "GET /admin/htmx.min.js"}
	if !slices.Equal(public, want) {
		t.Errorf("public routes = %v, want %v", public, want)
	}
}

// An admin route lets in only an admin of the admin repo: write access there is not enough, nor
// is an account GitHub shows no access, and GitHub down is a 503, never a pass.
func TestAdminRoutesNeedAdminOfTheAdminRepo(t *testing.T) {
	e := newEnv(t)
	var admin []string
	for _, rt := range e.srv.routes {
		if rt.access != accessAdmin {
			continue
		}
		admin = append(admin, rt.pattern)
		method, path := concrete(rt.pattern)
		for _, token := range []string{alice, bob, dave} {
			r := e.fromPage(method, path, token, nil)
			r.refused(t, http.StatusForbidden, wire.CodeAdmin)
			if !strings.Contains(string(r.body), "admin access to "+adminRepo) {
				t.Errorf("%s refusal: %s", rt.pattern, r.body)
			}
		}
		if r := e.fromPage(method, path, erin, nil); r.status != http.StatusOK {
			t.Errorf("%s as an admin: %d %s", rt.pattern, r.status, r.body)
		}
	}
	if want := []string{"GET /v1/admin/summary", "GET /v1/admin/users", "GET /admin/dashboard"}; !slices.Equal(admin, want) {
		t.Errorf("admin routes = %v, want %v", admin, want)
	}

	// Signed in already (its account is cached), but its admin repo access cannot be checked.
	e.gh.SetUser("tok-frank", "frank", 6)
	e.gh.SetRepo("tok-frank", adminRepo, cloudtest.Admin)
	e.do(http.MethodGet, "/v1/me", "tok-frank", nil).ok(t, http.StatusOK, nil)
	e.gh.SetStatus("tok-frank", http.StatusServiceUnavailable)
	for _, path := range []string{"/v1/admin/summary", "/v1/admin/users", "/admin/dashboard"} {
		e.fromPage(http.MethodGet, path, "tok-frank", nil).refused(t, http.StatusServiceUnavailable, wire.CodeGitHubUnreachable)
	}
}

// The admin repo comes from the options; a bad one stops the service from starting.
func TestAdminRepoMustBeASlug(t *testing.T) {
	_, err := New(Options{DB: filepath.Join(t.TempDir(), "cloud.db"), AdminRepo: "not a repo"})
	if err == nil || !strings.Contains(err.Error(), "admin repo") {
		t.Fatalf("New with a bad admin repo: %v", err)
	}
}

// A route that declares a repo access gets exactly that: reading needs pull access, and writing,
// sending a command or answering one needs push access.
func TestRepoRoutesCheckTheDeclaredAccess(t *testing.T) {
	e := newEnv(t)
	for _, rt := range e.srv.routes {
		if !rt.access.needsRepo() {
			continue
		}
		method, path := concrete(rt.pattern)
		var body any
		if method != http.MethodGet {
			body = map[string]any{}
		}
		// No access to the repo at all: refused on every repo route, before the handler.
		e.do(method, path, dave, body).refused(t, http.StatusForbidden, wire.CodeRepo)
		// Read-only access: refused where the route writes, and not refused for the access where it reads.
		if rt.access == accessRepoWrite {
			e.do(method, path, carol, body).refused(t, http.StatusForbidden, wire.CodeRepo)
		} else if !strings.HasSuffix(path, "/feed") { // a feed that is allowed streams until it is closed
			if r := e.do(method, path, carol, body); r.status == http.StatusForbidden {
				t.Errorf("%s refused read access: %s", rt.pattern, r.body)
			}
		}
	}
}

// A route cannot be added without saying who may call it, and a repo route's path must name the
// repo the middleware checks.
func TestRouteWithoutAnAccessIsRefused(t *testing.T) {
	e := newEnv(t)
	defer func() {
		if recover() == nil {
			t.Error("a route with no declared access was registered")
		}
	}()
	e.srv.route("GET /v1/unguarded", accessUnset, func(http.ResponseWriter, *http.Request) error { return nil })
}

func TestRepoRoutesNameTheRepo(t *testing.T) {
	e := newEnv(t)
	for _, rt := range e.srv.routes {
		if rt.access.needsRepo() != strings.Contains(rt.pattern, "/v1/repos/{o}/{r}/") {
			t.Errorf("%s declares access %d, which does not match its path", rt.pattern, rt.access)
		}
	}
}

// Only route registers a handler: any other way into the mux would skip the middleware.
func TestNothingRegistersHandlersButRoute(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(raw), "\n") {
			if f == "server.go" && strings.Contains(line, "s.mux.HandleFunc(pattern,") {
				continue // route itself
			}
			if strings.Contains(line, "mux.Handle") || strings.Contains(line, "http.Handle") {
				t.Errorf("%s:%d registers a handler outside route: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}

// Nothing the service answers may be cached or sniffed.
func TestResponsesAreNotCacheable(t *testing.T) {
	e := newEnv(t)
	for _, tc := range []struct{ path, token string }{{"/healthz", ""}, {"/v1/me", alice}, {"/v1/me", ""}} {
		req, err := http.NewRequest(http.MethodGet, e.url+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s headers: %v", tc.path, resp.Header)
		}
	}
}
