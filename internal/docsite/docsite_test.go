package docsite

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// repoRoot walks up from this test file to the folder holding go.mod.
func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot find the test file's path")
	}
	dir := filepath.Dir(file)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above " + filepath.Dir(file))
		}
		dir = parent
	}
}

// TestDocsSite checks the real docs/ folder of this repository.
func TestDocsSite(t *testing.T) {
	problems, err := Check(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) > 0 {
		var b strings.Builder
		for _, p := range problems {
			b.WriteString("\n  " + p.String())
		}
		t.Fatalf("%d problem(s) in the docs site:%s", len(problems), b.String())
	}
}

// TestDocsSiteHasThePlannedPages makes sure the site's own pages exist, so a
// rename cannot quietly drop one from the build.
func TestDocsSiteHasThePlannedPages(t *testing.T) {
	root := repoRoot(t)
	for _, p := range []string{
		"docs/_config.yml",
		"docs/_data/nav.yml",
		"docs/_layouts/default.html",
		"docs/_layouts/doc.html",
		"docs/_layouts/home.html",
		"docs/index.html",
		"docs/site.css",
		"docs/contribute.md",
		"docs/tutorials/first-job.md",
		"docs/tutorials/first-task.md",
		"docs/tutorials/choosing-autonomy.md",
		"docs/how-to/add-a-skill.md",
		"docs/how-to/set-a-budget.md",
		"docs/how-to/route-pieces-to-models.md",
		"docs/how-to/compare-claude-and-grok.md",
		".github/workflows/pages.yml",
	} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(p))); err != nil {
			t.Errorf("%s is missing", p)
		}
	}
}

// TestConfigSetsBaseurlAndPlugins reads docs/_config.yml as text: the site
// lives under /AiMessage and needs these github-pages plugins.
func TestConfigSetsBaseurlAndPlugins(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", "_config.yml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := string(b)
	for _, want := range []string{
		"baseurl: /AiMessage",
		"url: https://nickreck.github.io",
		"jekyll-relative-links",
		"jekyll-optional-front-matter",
		"jekyll-titles-from-headings",
		"jekyll-seo-tag",
		"jekyll-sitemap",
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("docs/_config.yml does not contain %q", want)
		}
	}
}

// site builds a throwaway repository with the given files and returns its root.
func site(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	base := map[string]string{
		"go.mod":             "module example\n",
		"CONTRIBUTING.md":    "# Contributing\n",
		"docs/README.md":     "# Docs\n",
		"docs/_config.yml":   "title: T\nexclude:\n  - README.md # GitHub only\n  - \"vendor\"\nplugins: []\n",
		"docs/a.md":          "# A\n",
		"docs/_data/nav.yml": "- title: Start\n  pages:\n    - title: A\n      page: a.md\n",
	}
	for k, v := range files {
		base[k] = v
	}
	for name, body := range base {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func check(t *testing.T, root string) []Problem {
	t.Helper()
	problems, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	return problems
}

// expect asserts that exactly the wanted problems were found: each want is a
// file:line prefix plus a fragment of the message.
func expect(t *testing.T, problems []Problem, wants ...string) {
	t.Helper()
	if len(problems) != len(wants) {
		var got []string
		for _, p := range problems {
			got = append(got, p.String())
		}
		t.Fatalf("got %d problem(s), want %d:\n  %s", len(problems), len(wants), strings.Join(got, "\n  "))
	}
	for i, w := range wants {
		loc, frag, _ := strings.Cut(w, " ")
		if s := problems[i].String(); !strings.HasPrefix(s, loc+":") || !strings.Contains(s, frag) {
			t.Errorf("problem %d = %q, want %q containing %q", i, s, loc, frag)
		}
	}
}

func TestCleanSitePasses(t *testing.T) {
	root := site(t, map[string]string{
		"docs/a.md": "# A\n\nSee [b](sub/b.md#part), [top](#a), [mail](mailto:x@example.com),\n" +
			"[web](https://example.com/x), [contributing](https://github.com/nickreck/AiMessage/blob/master/CONTRIBUTING.md)\n" +
			"and ![pic](img/p.png).\n\n[ref]: sub/b.md\n",
		"docs/sub/b.md":        "# B\n\nBack to [a](../a.md#a) and the [folder](../sub2/).\n\n## Part\n",
		"docs/sub2/index.html": "<p>hi</p>\n",
		"docs/img/p.png":       "png",
		"docs/_data/nav.yml": "- title: Start\n  pages:\n    - title: A\n      page: a.md\n    - title: B\n      page: \"sub/b.md\"\n" +
			"    - title: Guide\n      url: https://github.com/nickreck/AiMessage/blob/master/CONTRIBUTING.md\n",
		"docs/index.html": `<a href="{{ '/sub/b.html' | relative_url }}">B</a>` + "\n" +
			`<link rel="stylesheet" href="{{ '/site.css' | relative_url }}">` + "\n" +
			`<a href="https://github.com/nickreck/AiMessage">repo</a> <a href="#top">top</a>` + "\n",
		"docs/site.css": "body{}\n",
		"docs/_layouts/doc.html": `{% for item in section.pages %}{% if item.url %}<a href="{{ item.url }}">` +
			`{% else %}<a href="{{ item.page | replace: '.md', '.html' | prepend: '/' | relative_url }}">{% endif %}{% endfor %}` + "\n" +
			`<a href="https://github.com/nickreck/AiMessage/edit/master/docs/{{ page.path }}">Edit</a>` + "\n",
	})
	expect(t, check(t, root))
}

func TestBrokenRelativeLinkFails(t *testing.T) {
	root := site(t, map[string]string{
		"docs/a.md": "# A\n\nSee [missing](nope.md) and [anchor](gone.md#x).\n",
	})
	expect(t, check(t, root),
		`docs/a.md:3 broken link "nope.md"`,
		`docs/a.md:3 broken link "gone.md#x"`,
	)
}

func TestLinkLeavingDocsFails(t *testing.T) {
	root := site(t, map[string]string{
		"docs/a.md": "# A\n\n[contributing](../CONTRIBUTING.md)\n\n[api]: ../api/openapi.json\n",
	})
	expect(t, check(t, root),
		`docs/a.md:3 leaves docs/`,
		`docs/a.md:5 leaves docs/`,
	)
}

func TestRootRelativeLinkFails(t *testing.T) {
	root := site(t, map[string]string{"docs/a.md": "# A\n\n[x](/a.md)\n"})
	expect(t, check(t, root), `docs/a.md:3 root-relative`)
}

func TestLinksInCodeAreIgnored(t *testing.T) {
	root := site(t, map[string]string{
		"docs/a.md": "# A\n\n```md\n[x](nope.md)\n```\n\nInline `[y](nope.md)` too.\n\n~~~\n[z](nope.md)\n~~~\n",
	})
	expect(t, check(t, root))
}

func TestLiquidInMarkdownFails(t *testing.T) {
	root := site(t, map[string]string{
		"docs/a.md": "# A\n\nThe value is {{ x }}.\n\n```\n{% if y %}\n```\n\n{% raw %}\nAllowed {{ here }}\n{% endraw %}\n",
	})
	expect(t, check(t, root),
		`docs/a.md:3 Liquid marker`,
		`docs/a.md:6 Liquid marker`,
	)
}

func TestMissingRepoFileFails(t *testing.T) {
	root := site(t, map[string]string{
		"docs/a.md": "# A\n\n[gone](https://github.com/nickreck/AiMessage/blob/master/NOPE.md)\n" +
			"![gif](https://raw.githubusercontent.com/nickreck/AiMessage/master/assets/none.gif)\n",
	})
	expect(t, check(t, root),
		`docs/a.md:3 NOPE.md, which is not in the repository`,
		`docs/a.md:4 assets/none.gif, which is not in the repository`,
	)
}

func TestAnchors(t *testing.T) {
	root := site(t, map[string]string{
		"docs/a.md": "# A\n\n" +
			"[ok](b.md#the-new-session-wizard-mac-app) [ok](b.md#grading-rubric-work_grading_rubric) [ok](b.md#again-1)\n" +
			"[ok](b.md#custom) [ok](#a) [ok](b.md#see-skills)\n" +
			"[bad](b.md#nope) [bad](#missing) [bad](b.md#in-code)\n",
		"docs/b.md": "# B\n\n### The new-session wizard (Mac app)\n\n### Grading rubric: `work_grading_rubric`\n\n" +
			"## Again\n\n## Again\n\n<a id=\"custom\"></a>\n\n## See [skills](a.md) ##\n\n```\n# in code\n```\n",
		"docs/_data/nav.yml": "- title: S\n  pages:\n    - title: A\n      page: a.md\n    - title: B\n      page: b.md\n",
		"docs/index.html":    `<a href="{{ '/b.html#again' | relative_url }}">x</a> <a href="{{ '/b.html#gone' | relative_url }}">y</a>` + "\n",
	})
	expect(t, check(t, root),
		`docs/a.md:5 "b.md#nope": no heading with the id "nope"`,
		`docs/a.md:5 "#missing": no heading`,
		`docs/a.md:5 "b.md#in-code": no heading`,
		`docs/index.html:1 "/b.html#gone": no heading`,
	)
}

func TestNavProblems(t *testing.T) {
	root := site(t, map[string]string{
		"docs/b.md": "# B\n",
		"docs/_data/nav.yml": "- title: Start\n  pages:\n    - title: A\n      page: a.md\n" +
			"    - title: Gone\n      page: gone.md\n    - title: Up\n      page: ../x.md\n" +
			"    - title: Local\n      url: /a.html\n",
	})
	expect(t, check(t, root),
		`docs/_data/nav.yml:6 "gone.md" does not exist`,
		`docs/_data/nav.yml:8 not a path inside docs/`,
		`docs/_data/nav.yml:10 must be absolute`,
		`docs/b.md not listed in docs/_data/nav.yml`,
	)
}

func TestMissingNavFails(t *testing.T) {
	root := site(t, nil)
	if err := os.Remove(filepath.Join(root, "docs", "_data", "nav.yml")); err != nil {
		t.Fatal(err)
	}
	problems := check(t, root)
	var navMissing bool
	for _, p := range problems {
		if p.File == "docs/_data/nav.yml" && strings.Contains(p.Msg, "missing") {
			navMissing = true
		}
	}
	if !navMissing {
		t.Fatalf("missing nav.yml not reported: %v", problems)
	}
}

func TestExcludedPages(t *testing.T) {
	root := site(t, map[string]string{
		"docs/a.md": "# A\n\nThe [index](README.md) is GitHub only.\n",
		"docs/_data/nav.yml": "- title: Start\n  pages:\n    - title: A\n      page: a.md\n" +
			"    - title: Index\n      page: README.md\n",
	})
	expect(t, check(t, root),
		`docs/_data/nav.yml:6 excluded from the site`,
		`docs/a.md:3 excludes from the site`,
	)
}

func TestTemplateProblems(t *testing.T) {
	root := site(t, map[string]string{
		"docs/_layouts/default.html": `<link rel="stylesheet" href="/site.css">` + "\n" +
			`<a href="{{ '/nope.html' | relative_url }}">x</a>` + "\n" +
			`<img src="{{ page.image }}">` + "\n" +
			`<img src="https://raw.githubusercontent.com/nickreck/AiMessage/master/assets/none.gif">` + "\n",
		"docs/_includes/nav.html": `<a href="a.html">a</a>` + "\n",
	})
	expect(t, check(t, root),
		`docs/_includes/nav.html:1 must go through relative_url`,
		`docs/_layouts/default.html:1 must go through relative_url`,
		`docs/_layouts/default.html:2 "/nope.html" has no source`,
		`docs/_layouts/default.html:3 must go through relative_url`,
		`docs/_layouts/default.html:4 not in the repository`,
	)
}

func TestNoDocsFolderIsAnError(t *testing.T) {
	if _, err := Check(t.TempDir()); err == nil {
		t.Fatal("Check of a folder without docs/ returned no error")
	}
}
