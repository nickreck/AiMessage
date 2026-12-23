package admin

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// markupWriters are the calls that parse a string as markup or code.
var markupWriters = []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(",
	"new Function", "setHTMLUnsafe", "createContextualFragment", "DOMParser"}

// usedMarkupWriters returns the markup writers js uses.
func usedMarkupWriters(js string) []string {
	var used []string
	for _, w := range markupWriters {
		if strings.Contains(js, w) {
			used = append(used, w)
		}
	}
	return used
}

// The script puts text into the page, never markup: htmx swaps in what the service rendered.
func TestScriptWritesNoMarkup(t *testing.T) {
	if used := usedMarkupWriters(appJS); len(used) > 0 {
		t.Errorf("app.js uses %v", used)
	}
	bad := `el.innerHTML = x; document.write(y); eval("z")`
	if got, want := usedMarkupWriters(bad), []string{"innerHTML", "document.write", "eval("}; !slices.Equal(got, want) {
		t.Errorf("the scan found %v in %q, want %v", got, bad, want)
	}
}

var (
	scriptTag = regexp.MustCompile(`<script[^>]*>([^<]*)</script>`)
	// inlineCode is what the policy would block or htmx would have to eval: inline style, event
	// handlers, script URLs, htmx's own handlers and values, and trigger filters.
	inlineCode  = regexp.MustCompile(`<style|\sstyle=|\son[a-z]+=|javascript:|hx-on|hx-vals|js:|hx-trigger="[^"]*\[`)
	otherOrigin = regexp.MustCompile(`(?i)(?:https?:)?//[a-z0-9-]+(?:\.[a-z0-9-]+)+`)
)

// markup is index.html and every template, by name.
func markup(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{"index.html": indexHTML}
	err := fs.WalkDir(templateFiles, "templates", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := fs.ReadFile(templateFiles, path)
		files[path] = string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 3 {
		t.Fatalf("found only %d files with markup", len(files))
	}
	return files
}

// inlineCodeIn returns why html has code inline, or "" when it has none.
func inlineCodeIn(html string) string {
	scripts := scriptTag.FindAllStringSubmatch(html, -1)
	if len(scripts) != strings.Count(html, "<script") {
		return "a script tag the scan cannot read"
	}
	for _, s := range scripts {
		if !strings.Contains(s[0], ` src="/admin/`) || s[1] != "" {
			return "an inline script: " + s[0]
		}
	}
	if m := inlineCode.FindString(html); m != "" {
		return "inline code: " + m
	}
	return ""
}

// The page and its fragments have no inline script, style or event handler, which the policy
// would block, and nothing htmx would have to eval, which its config forbids.
func TestPageHasNoInlineCode(t *testing.T) {
	for name, html := range markup(t) {
		if why := inlineCodeIn(html); why != "" {
			t.Errorf("%s has %s", name, why)
		}
	}
	for _, bad := range []string{`<script>alert(1)</script>`, `<p style="color:red">`, `<a onclick="x()">`,
		`<a href="javascript:x()">`, `<b hx-on:click="x">`, `<b hx-vals='{"a":1}'>`, `<b hx-get="js:x">`,
		`<b hx-trigger="click[ctrlKey]">`, `<style>p{}</style>`} {
		if inlineCodeIn(bad) == "" {
			t.Errorf("the scan missed the inline code in %q", bad)
		}
	}
}

// None of the dashboard's own files names another origin: the only outside link is the GitHub
// page the sign-in answers with. htmx is exempt, being the pinned file (TestHTMXIsThePinnedFile).
func TestPageNamesNoOtherOrigin(t *testing.T) {
	files := markup(t)
	for _, a := range Assets() {
		if a.Path != "/admin/htmx.min.js" {
			files[a.Path] = a.Body
		}
	}
	for name, body := range files {
		if m := otherOrigin.FindString(body); m != "" {
			t.Errorf("%s names another origin: %q", name, m)
		}
	}
	for _, bad := range []string{`<img src="https://example.com/x.png">`, `@import url(//cdn.example.org/a.css);`} {
		if !otherOrigin.MatchString(bad) {
			t.Errorf("the scan missed the origin in %q", bad)
		}
	}
}

// The embedded htmx is the release the source pins, byte for byte.
func TestHTMXIsThePinnedFile(t *testing.T) {
	sum := sha256.Sum256([]byte(htmxJS))
	if got := hex.EncodeToString(sum[:]); got != htmxSHA256 {
		t.Fatalf("htmx.min.js has sha256 %s, want %s (htmx %s)", got, htmxSHA256, htmxVersion)
	}
	if !strings.Contains(htmxJS, `version:"`+htmxVersion+`"`) {
		t.Errorf("htmx.min.js does not say it is version %s", htmxVersion)
	}
}

// The page loads htmx before its own script, so the script can use it, and configures htmx so
// that it evals nothing, injects no style and keeps no copy of the page in localStorage.
func TestPageLoadsAndConfiguresHTMX(t *testing.T) {
	htmx := strings.Index(indexHTML, `<script src="/admin/htmx.min.js" defer></script>`)
	app := strings.Index(indexHTML, `<script src="/admin/app.js" defer></script>`)
	if htmx < 0 || app < htmx {
		t.Errorf("the page loads htmx at %d and app.js at %d", htmx, app)
	}
	for _, want := range []string{`"allowEval":false`, `"allowScriptTags":false`, `"includeIndicatorStyles":false`,
		`"selfRequestsOnly":true`, `"historyCacheSize":0`} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("the htmx config has no %s", want)
		}
	}
	for _, bad := range []string{"hx-push-url", "hx-boost"} {
		if strings.Contains(indexHTML, bad) {
			t.Errorf("the page uses %s", bad)
		}
	}
}
