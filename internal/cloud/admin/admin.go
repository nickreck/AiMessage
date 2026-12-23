// Package admin is the usage statistics dashboard the cloud service serves at /admin: one page,
// its script, its style sheet and the vendored htmx, embedded in the binary, and the HTML
// fragments htmx swaps into the page, rendered here from the service's wire types. The page
// signs in with GitHub through the service's sign-in fragments and loads the dashboard fragment
// with the token it gets.
package admin

import (
	_ "embed"
	"log/slog"
	"net/http"
)

// ContentSecurityPolicy keeps the page to its own script, style sheet and API: no inline code,
// no other origin, no framing.
const ContentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; " +
	"img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

var (
	//go:embed index.html
	indexHTML string
	//go:embed app.js
	appJS string
	//go:embed app.css
	appCSS string
	//go:embed htmx.min.js
	htmxJS string
)

// The vendored htmx: the minified build of the htmx.org npm package, unchanged. A test checks
// the embedded file against htmxSHA256, so replacing it means changing both.
const (
	htmxVersion = "2.0.11"
	htmxSHA256  = "d6fdc75f204e6bdefa99b69bf1e6d4ac69b8a364f77929f45c13476b4000f717"
)

// Asset is one file of the dashboard and the path the service serves it at.
type Asset struct {
	Path        string
	ContentType string
	Body        string
}

// Assets are the dashboard's page, script, style sheet and htmx.
func Assets() []Asset {
	return []Asset{
		{"/admin", "text/html; charset=utf-8", indexHTML},
		{"/admin/app.js", "text/javascript; charset=utf-8", appJS},
		{"/admin/app.css", "text/css; charset=utf-8", appCSS},
		{"/admin/htmx.min.js", "text/javascript; charset=utf-8", htmxJS},
	}
}

// Write answers a request for the asset, with the policy that keeps the page to its own files
// and sends no referrer to the GitHub page it links to. A failed write means the client left,
// so it is only logged.
func (a Asset) Write(w http.ResponseWriter) { write(w, a.Path, a.ContentType, []byte(a.Body)) }

// write answers with body, of contentType, under the page's policy; what names it in the log.
func write(w http.ResponseWriter, what, contentType string, body []byte) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Content-Security-Policy", ContentSecurityPolicy)
	h.Set("Referrer-Policy", "no-referrer")
	if _, err := w.Write(body); err != nil {
		slog.Debug("cloud admin page not written", "what", what, "err", err)
	}
}
