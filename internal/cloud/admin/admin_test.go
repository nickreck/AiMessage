package admin

import (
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

// The script puts the service's data into the page only as text or SVG attributes.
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
	scriptTag   = regexp.MustCompile(`<script[^>]*>([^<]*)</script>`)
	inlineStyle = regexp.MustCompile(`<style|\sstyle=|\son[a-z]+=|javascript:`)
	otherOrigin = regexp.MustCompile(`(?i)(?:https?:)?//[a-z0-9-]+(?:\.[a-z0-9-]+)+`)
)

// svgNamespace names SVG elements; it is never fetched.
const svgNamespace = "http://www.w3.org/2000/svg"

// The page has no inline script, style or event handler, which its policy would block anyway.
func TestPageHasNoInlineCode(t *testing.T) {
	scripts := scriptTag.FindAllStringSubmatch(indexHTML, -1)
	if len(scripts) != strings.Count(indexHTML, "<script") {
		t.Fatalf("index.html has a script tag the scan cannot read")
	}
	for _, s := range scripts {
		if !strings.Contains(s[0], ` src="/admin/`) || s[1] != "" {
			t.Errorf("index.html has an inline script: %q", s[0])
		}
	}
	if m := inlineStyle.FindString(indexHTML); m != "" {
		t.Errorf("index.html has inline code: %q", m)
	}
}

// None of the dashboard's files names another origin: the only outside link is the GitHub page
// the sign-in relay answers with.
func TestPageNamesNoOtherOrigin(t *testing.T) {
	for _, a := range Assets() {
		if m := otherOrigin.FindString(strings.ReplaceAll(a.Body, svgNamespace, "")); m != "" {
			t.Errorf("%s names another origin: %q", a.Path, m)
		}
	}
	for _, bad := range []string{`<img src="https://example.com/x.png">`, `@import url(//cdn.example.org/a.css);`} {
		if !otherOrigin.MatchString(bad) {
			t.Errorf("the scan missed the origin in %q", bad)
		}
	}
}
