// Package admin is the usage statistics dashboard the cloud service serves at /admin: one page,
// its script and its style sheet, embedded in the binary. The page signs in with GitHub through
// the service's sign-in relays and reads the admin routes with the token it gets.
package admin

import (
	_ "embed"
	"io"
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
)

// Asset is one file of the dashboard and the path the service serves it at.
type Asset struct {
	Path        string
	ContentType string
	Body        string
}

// Assets are the dashboard's page, script and style sheet.
func Assets() []Asset {
	return []Asset{
		{"/admin", "text/html; charset=utf-8", indexHTML},
		{"/admin/app.js", "text/javascript; charset=utf-8", appJS},
		{"/admin/app.css", "text/css; charset=utf-8", appCSS},
	}
}

// Write answers a request for the asset, with the policy that keeps the page to its own files
// and sends no referrer to the GitHub page it links to. A failed write means the client left,
// so it is only logged.
func (a Asset) Write(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", a.ContentType)
	h.Set("Content-Security-Policy", ContentSecurityPolicy)
	h.Set("Referrer-Policy", "no-referrer")
	if _, err := io.WriteString(w, a.Body); err != nil {
		slog.Debug("cloud admin page not written", "path", a.Path, "err", err)
	}
}
