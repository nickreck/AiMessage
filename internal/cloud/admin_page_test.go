//go:build integration

package cloud

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The dashboard's page, script, style sheet and htmx are served to anyone, each with its own
// type, a policy that allows only the service's own files and no referrer, and nothing else
// under /admin.
func TestAdminPageIsServedWithItsPolicy(t *testing.T) {
	e := newEnv(t)
	const csp = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; " +
		"img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"
	for _, tc := range []struct{ path, file, contentType string }{
		{"/admin", "index.html", "text/html; charset=utf-8"},
		{"/admin/app.js", "app.js", "text/javascript; charset=utf-8"},
		{"/admin/app.css", "app.css", "text/css; charset=utf-8"},
		{"/admin/htmx.min.js", "htmx.min.js", "text/javascript; charset=utf-8"},
	} {
		resp, err := http.Get(e.url + tc.path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join("admin", tc.file))
		if err != nil {
			t.Fatal(err)
		}
		h := resp.Header
		switch {
		case resp.StatusCode != http.StatusOK:
			t.Errorf("GET %s: status %d", tc.path, resp.StatusCode)
		case h.Get("Content-Type") != tc.contentType:
			t.Errorf("GET %s: Content-Type %q, want %q", tc.path, h.Get("Content-Type"), tc.contentType)
		case h.Get("Content-Security-Policy") != csp:
			t.Errorf("GET %s: Content-Security-Policy %q", tc.path, h.Get("Content-Security-Policy"))
		case h.Get("Referrer-Policy") != "no-referrer":
			t.Errorf("GET %s: Referrer-Policy %q", tc.path, h.Get("Referrer-Policy"))
		case h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff":
			t.Errorf("GET %s: caching headers %v", tc.path, h)
		case string(body) != string(want):
			t.Errorf("GET %s: body is not admin/%s", tc.path, tc.file)
		}
	}
	for _, path := range []string{"/admin/", "/admin/index.html", "/admin/admin.go", "/admin/templates/signin.html"} {
		if r := e.do(http.MethodGet, path, "", nil); r.status != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404", path, r.status)
		}
	}
	if r := e.do(http.MethodPost, "/admin", "", nil); r.status != http.StatusMethodNotAllowed {
		t.Errorf("POST /admin: status %d, want 405", r.status)
	}
}

// The page loads htmx, then its script, and its style sheet from the paths the service serves
// them at.
func TestAdminPageLoadsItsOwnFiles(t *testing.T) {
	e := newEnv(t)
	page := string(e.do(http.MethodGet, "/admin", "", nil).body)
	at := -1
	for _, ref := range []string{`<link rel="stylesheet" href="/admin/app.css">`,
		`<script src="/admin/htmx.min.js" defer></script>`, `<script src="/admin/app.js" defer></script>`} {
		i := strings.Index(page, ref)
		if i < at {
			t.Errorf("the page does not load %s after the files before it", ref)
		}
		at = i
	}
	for _, path := range []string{`hx-get="/admin/dashboard"`, `hx-post="/admin/signin"`} {
		if !strings.Contains(page, path) {
			t.Errorf("the page does not use %s", path)
		}
	}
}
