package docsite

import (
	"bufio"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Problem is one thing wrong with the site sources. File is relative to the
// repository root, with forward slashes. Line is 1-based, or 0 when the
// problem is about the file as a whole.
type Problem struct {
	File string
	Line int
	Msg  string
}

func (p Problem) String() string {
	if p.Line > 0 {
		return fmt.Sprintf("%s:%d: %s", p.File, p.Line, p.Msg)
	}
	return fmt.Sprintf("%s: %s", p.File, p.Msg)
}

// NavFile is the sidebar's data file, relative to docs/.
const NavFile = "_data/nav.yml"

// Unlisted are the docs pages, relative to docs/, that the sidebar does not
// need to list. Pages in the exclude: list of docs/_config.yml (such as
// docs/README.md, the index for readers on GitHub) are not published, so they
// need no entry either, and a site page may not link to them.
var Unlisted = map[string]bool{}

var (
	// [text](target "title") and ![alt](target). The target ends at the first
	// space or closing parenthesis; <target> is unwrapped later.
	mdInlineLink = regexp.MustCompile(`\]\(\s*(<[^>]*>|[^)\s]+)`)
	// [label]: target
	mdRefDef = regexp.MustCompile(`^\s{0,3}\[[^\]]+\]:\s*(\S+)`)
	// href="..." and src="..." in raw HTML, in markdown or in templates.
	htmlAttr = regexp.MustCompile(`\b(?:href|src|action)\s*=\s*"([^"]*)"`)
	// Inline code spans, removed before looking for links.
	codeSpan = regexp.MustCompile("``[^`]*``|`[^`]*`")
	// Files of this repository on GitHub, on the default branch.
	repoFile = regexp.MustCompile(`(?i)https://(?:github\.com/nickreck/(?:Guild|AiMessage)/(?:blob|tree)/master|raw\.githubusercontent\.com/nickreck/(?:Guild|AiMessage)/master)/([^)\s"'<>#?]+)`)
	// '/path' | relative_url in templates.
	relativeURLArg = regexp.MustCompile(`'([^']*)'\s*\|\s*relative_url`)
	// A {% raw %} ... {% endraw %} block, where Liquid markers are allowed.
	rawBlock = regexp.MustCompile(`(?s)\{%-?\s*raw\s*-?%\}.*?\{%-?\s*endraw\s*-?%\}`)
	// page: x and url: x entries in nav.yml.
	navEntry = regexp.MustCompile(`^\s*(?:-\s+)?(page|url):\s*(.*?)\s*$`)
)

// Check reads the site sources under root/docs and reports every problem it
// finds, sorted by file and line. The error is for files it could not read.
func Check(root string) ([]Problem, error) {
	docs := filepath.Join(root, "docs")
	if st, err := os.Stat(docs); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("docsite: no docs folder in %s", root)
	}
	pages, err := markdownPages(docs)
	if err != nil {
		return nil, err
	}
	excluded, err := configExcludes(docs)
	if err != nil {
		return nil, err
	}
	var problems []Problem
	for _, rel := range pages {
		b, err := os.ReadFile(filepath.Join(docs, filepath.FromSlash(rel)))
		if err != nil {
			return nil, err
		}
		problems = append(problems, checkMarkdown(root, docs, rel, string(b), excluded)...)
	}
	navProblems, err := checkNav(docs, pages, excluded)
	if err != nil {
		return nil, err
	}
	problems = append(problems, navProblems...)
	tmplProblems, err := checkTemplates(root, docs)
	if err != nil {
		return nil, err
	}
	problems = append(problems, tmplProblems...)
	sort.SliceStable(problems, func(i, j int) bool {
		if problems[i].File != problems[j].File {
			return problems[i].File < problems[j].File
		}
		return problems[i].Line < problems[j].Line
	})
	return problems, nil
}

// markdownPages lists docs/**/*.md relative to docs/, skipping folders Jekyll
// does not publish as pages (names starting with "_" or ".").
func markdownPages(docs string) ([]string, error) {
	var pages []string
	err := filepath.WalkDir(docs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p != docs && (strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(name, ".md") {
			rel, err := filepath.Rel(docs, p)
			if err != nil {
				return err
			}
			pages = append(pages, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(pages)
	return pages, err
}

// configExcludes reads the exclude: list of docs/_config.yml (a line scan of
// "- name" items under the key): files Jekyll does not publish.
func configExcludes(docs string) (map[string]bool, error) {
	excluded := map[string]bool{}
	b, err := os.ReadFile(filepath.Join(docs, "_config.yml"))
	if os.IsNotExist(err) {
		return excluded, nil
	}
	if err != nil {
		return nil, err
	}
	in := false
	for _, line := range strings.Split(string(b), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "exclude:"):
			in = true
		case in && strings.HasPrefix(trimmed, "- "):
			item := trimmed[2:]
			if j := strings.Index(item, " #"); j >= 0 {
				item = item[:j]
			}
			excluded[path.Clean(unquote(strings.TrimSpace(item)))] = true
		case in && trimmed != "" && !strings.HasPrefix(trimmed, "#"):
			in = false
		}
	}
	return excluded, nil
}

func checkMarkdown(root, docs, rel, content string, excluded map[string]bool) []Problem {
	file := "docs/" + rel
	var problems []Problem
	add := func(line int, format string, args ...any) {
		problems = append(problems, Problem{File: file, Line: line, Msg: fmt.Sprintf(format, args...)})
	}

	// Liquid runs before markdown, so code blocks are no shelter: check the
	// raw text, minus {% raw %} blocks, which exist to allow it.
	stripped := rawBlock.ReplaceAllStringFunc(content, func(s string) string {
		return strings.Repeat("\n", strings.Count(s, "\n"))
	})
	for i, line := range strings.Split(stripped, "\n") {
		if strings.Contains(line, "{{") || strings.Contains(line, "{%") {
			add(i+1, "Liquid marker ({{ or {%%) in markdown; Jekyll would try to run it (wrap it in {%% raw %%})")
		}
	}

	inFence := false
	fence := ""
	sc := bufio.NewScanner(strings.NewReader(content))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	n := 0
	for sc.Scan() {
		n++
		line := sc.Text()
		trimmed := strings.TrimSpace(line)
		if inFence {
			if strings.HasPrefix(trimmed, fence) {
				inFence = false
			}
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = true
			fence = trimmed[:3]
			continue
		}
		line = codeSpan.ReplaceAllString(line, "")
		var targets []string
		for _, m := range mdInlineLink.FindAllStringSubmatch(line, -1) {
			targets = append(targets, strings.Trim(m[1], "<>"))
		}
		if m := mdRefDef.FindStringSubmatch(line); m != nil {
			targets = append(targets, strings.Trim(m[1], "<>"))
		}
		for _, m := range htmlAttr.FindAllStringSubmatch(line, -1) {
			targets = append(targets, m[1])
		}
		for _, t := range targets {
			if msg := checkMarkdownTarget(root, docs, rel, t, excluded); msg != "" {
				add(n, "%s", msg)
			}
		}
	}
	return problems
}

// checkMarkdownTarget returns what is wrong with one link target of the page
// rel (relative to docs/), or "".
func checkMarkdownTarget(root, docs, rel, target string, excluded map[string]bool) string {
	switch {
	case target == "":
		return ""
	case strings.HasPrefix(target, "#"):
		return checkAnchor(filepath.Join(docs, filepath.FromSlash(rel)), target[1:], target)
	case strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://"):
		return checkRepoURL(root, target)
	case strings.HasPrefix(target, "//"):
		return ""
	case strings.HasPrefix(target, "/"):
		return fmt.Sprintf("root-relative link %q ignores the site's baseurl; link relative to this page", target)
	case hasScheme(target):
		return "" // mailto:, tel: and friends
	}
	p, fragment := target, ""
	if i := strings.Index(p, "#"); i >= 0 {
		p, fragment = p[:i], p[i+1:]
	}
	if i := strings.Index(p, "?"); i >= 0 {
		p = p[:i]
	}
	if p == "" {
		return ""
	}
	if u, err := url.PathUnescape(p); err == nil {
		p = u
	}
	resolved := path.Clean(path.Join(path.Dir(rel), p))
	if resolved == ".." || strings.HasPrefix(resolved, "../") {
		return fmt.Sprintf("link %q leaves docs/; the site is built from docs/ only, so use a https://github.com/nickreck/Guild/blob/master/... URL", target)
	}
	full := filepath.Join(docs, filepath.FromSlash(resolved))
	st, err := os.Stat(full)
	if err != nil {
		return fmt.Sprintf("broken link %q: docs/%s does not exist", target, resolved)
	}
	if st.IsDir() && !hasIndex(full) {
		return fmt.Sprintf("link %q points at the folder docs/%s, which has no index page", target, resolved)
	}
	if excluded[resolved] {
		return fmt.Sprintf("link %q points at docs/%s, which docs/_config.yml excludes from the site", target, resolved)
	}
	return checkAnchor(full, fragment, target)
}

func hasScheme(s string) bool {
	i := strings.Index(s, ":")
	if i <= 0 {
		return false
	}
	for _, r := range s[:i] {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '+' || r == '-' || r == '.') {
			return false
		}
	}
	return true
}

func hasIndex(dir string) bool {
	for _, name := range []string{"index.html", "index.md"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

// checkRepoURL checks a link to a file of this repository on GitHub's default
// branch against the checkout. Other URLs are not checked (no network).
func checkRepoURL(root, target string) string {
	m := repoFile.FindStringSubmatch(target)
	if m == nil {
		return ""
	}
	p := strings.TrimSuffix(m[1], "/")
	if u, err := url.PathUnescape(p); err == nil {
		p = u
	}
	clean := path.Clean(p)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return fmt.Sprintf("link %q points outside the repository", target)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(clean))); err != nil {
		return fmt.Sprintf("link %q names %s, which is not in the repository", target, clean)
	}
	return ""
}

// checkNav checks docs/_data/nav.yml: every page it lists exists, every url it
// lists is absolute, and every docs page is listed (except Unlisted). It is a
// line scan of page: and url: keys, so it needs no YAML library.
func checkNav(docs string, pages []string, excluded map[string]bool) ([]Problem, error) {
	file := "docs/" + NavFile
	b, err := os.ReadFile(filepath.Join(docs, filepath.FromSlash(NavFile)))
	if err != nil {
		if os.IsNotExist(err) {
			return []Problem{{File: file, Msg: "missing: the sidebar needs it"}}, nil
		}
		return nil, err
	}
	var problems []Problem
	listed := map[string]bool{}
	for i, line := range strings.Split(string(b), "\n") {
		m := navEntry.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		key, val := m[1], unquote(m[2])
		if j := strings.Index(val, " #"); j >= 0 {
			val = strings.TrimSpace(val[:j])
		}
		switch key {
		case "page":
			p := path.Clean(strings.TrimPrefix(val, "/"))
			if val == "" || p == ".." || strings.HasPrefix(p, "../") {
				problems = append(problems, Problem{File: file, Line: i + 1, Msg: fmt.Sprintf("page %q is not a path inside docs/", val)})
				continue
			}
			if !strings.HasSuffix(p, ".md") && !strings.HasSuffix(p, ".html") {
				problems = append(problems, Problem{File: file, Line: i + 1, Msg: fmt.Sprintf("page %q must name a .md or .html file", val)})
				continue
			}
			if _, err := os.Stat(filepath.Join(docs, filepath.FromSlash(p))); err != nil {
				problems = append(problems, Problem{File: file, Line: i + 1, Msg: fmt.Sprintf("page %q does not exist under docs/", val)})
				continue
			}
			if excluded[p] {
				problems = append(problems, Problem{File: file, Line: i + 1, Msg: fmt.Sprintf("page %q is excluded from the site in docs/_config.yml", val)})
				continue
			}
			listed[p] = true
		case "url":
			if !strings.HasPrefix(val, "https://") && !strings.HasPrefix(val, "http://") {
				problems = append(problems, Problem{File: file, Line: i + 1, Msg: fmt.Sprintf("url %q must be absolute; use page: for a page of this site", val)})
			}
		}
	}
	for _, p := range pages {
		if !listed[p] && !Unlisted[p] && !excluded[p] {
			problems = append(problems, Problem{File: "docs/" + p, Msg: "not listed in docs/" + NavFile + "; add it to the sidebar (or to docsite.Unlisted)"})
		}
	}
	return problems, nil
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' && s[len(s)-1] == '"' || s[0] == '\'' && s[len(s)-1] == '\'') {
		return s[1 : len(s)-1]
	}
	return s
}

// templateFiles are the HTML sources of the site: the landing page, the
// layouts and the includes, relative to docs/.
func templateFiles(docs string) ([]string, error) {
	var files []string
	if _, err := os.Stat(filepath.Join(docs, "index.html")); err == nil {
		files = append(files, "index.html")
	}
	for _, dir := range []string{"_layouts", "_includes"} {
		entries, err := os.ReadDir(filepath.Join(docs, dir))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".html") {
				files = append(files, dir+"/"+e.Name())
			}
		}
	}
	return files, nil
}

// externalNavURL is the one Liquid link a template may print bare: the url of
// a nav.yml entry, which checkNav requires to be absolute.
const externalNavURL = "{{ item.url }}"

func checkTemplates(root, docs string) ([]Problem, error) {
	files, err := templateFiles(docs)
	if err != nil {
		return nil, err
	}
	var problems []Problem
	for _, rel := range files {
		b, err := os.ReadFile(filepath.Join(docs, filepath.FromSlash(rel)))
		if err != nil {
			return nil, err
		}
		file := "docs/" + rel
		for i, line := range strings.Split(string(b), "\n") {
			add := func(format string, args ...any) {
				problems = append(problems, Problem{File: file, Line: i + 1, Msg: fmt.Sprintf(format, args...)})
			}
			for _, m := range htmlAttr.FindAllStringSubmatch(line, -1) {
				v := strings.TrimSpace(m[1])
				switch {
				case v == "" || strings.HasPrefix(v, "#") || strings.HasPrefix(v, "mailto:") || strings.HasPrefix(v, "data:"):
				case strings.HasPrefix(v, "https://") || strings.HasPrefix(v, "http://"):
					if msg := checkRepoURL(root, v); msg != "" {
						add("%s", msg)
					}
				case strings.Contains(v, "relative_url") || strings.Contains(v, "absolute_url"):
				case v == externalNavURL:
				default:
					add("internal link or asset %q must go through relative_url, or the site breaks under its baseurl", v)
				}
			}
			for _, m := range relativeURLArg.FindAllStringSubmatch(line, -1) {
				if msg := checkSiteTarget(docs, m[1]); msg != "" {
					add("%s", msg)
				}
			}
		}
	}
	return problems, nil
}

// checkSiteTarget checks a site path given to relative_url, such as
// "/tutorials/first-job.html" or "/site.css", against the sources in docs/:
// a page published as x.html may come from x.md.
func checkSiteTarget(docs, target string) string {
	p, fragment := target, ""
	if i := strings.Index(p, "#"); i >= 0 {
		p, fragment = p[:i], p[i+1:]
	}
	if i := strings.Index(p, "?"); i >= 0 {
		p = p[:i]
	}
	p = strings.TrimPrefix(p, "/")
	if p == "" || strings.HasSuffix(p, "/") {
		p += "index.html"
	}
	clean := path.Clean(p)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return fmt.Sprintf("relative_url target %q leaves the site", target)
	}
	candidates := []string{clean}
	if strings.HasSuffix(clean, ".html") {
		candidates = append(candidates, strings.TrimSuffix(clean, ".html")+".md")
	}
	for _, c := range candidates {
		full := filepath.Join(docs, filepath.FromSlash(c))
		if _, err := os.Stat(full); err == nil {
			return checkAnchor(full, fragment, target)
		}
	}
	return fmt.Sprintf("relative_url target %q has no source in docs/ (looked for %s)", target, strings.Join(candidates, ", "))
}

var (
	mdHeading  = regexp.MustCompile(`^#{1,6}\s+(.*?)\s*#*\s*$`)
	mdLinkText = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	htmlIDAttr = regexp.MustCompile(`\bid\s*=\s*"([^"]+)"`)
)

// anchors returns the fragment ids a markdown page offers: one per heading,
// made the way GitHub and kramdown's GFM parser make them (lower case, spaces
// to dashes, punctuation dropped, "-1", "-2" for repeats), plus explicit
// id="..." attributes. Code blocks are skipped.
func anchors(content string) map[string]bool {
	ids := map[string]bool{}
	seen := map[string]int{}
	inFence, fence := false, ""
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if inFence {
			if strings.HasPrefix(trimmed, fence) {
				inFence = false
			}
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence, fence = true, trimmed[:3]
			continue
		}
		for _, m := range htmlIDAttr.FindAllStringSubmatch(line, -1) {
			ids[m[1]] = true
		}
		m := mdHeading.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		slug := headingSlug(m[1])
		if n := seen[slug]; n > 0 {
			ids[fmt.Sprintf("%s-%d", slug, n)] = true
		} else {
			ids[slug] = true
		}
		seen[slug]++
	}
	return ids
}

func headingSlug(text string) string {
	text = mdLinkText.ReplaceAllString(text, "$1")
	var b strings.Builder
	for _, r := range strings.ToLower(text) {
		switch {
		case r == ' ':
			b.WriteRune('-')
		case r == '-' || r == '_':
			b.WriteRune(r)
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
		case r > 127 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// checkAnchor reports a fragment that the markdown file at full does not
// offer. Only markdown targets are checked.
func checkAnchor(full, fragment, target string) string {
	if fragment == "" || !strings.HasSuffix(full, ".md") {
		return ""
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return "" // a missing file is reported by the caller
	}
	if !anchors(string(b))[fragment] {
		return fmt.Sprintf("link %q: no heading with the id %q on that page", target, fragment)
	}
	return ""
}
