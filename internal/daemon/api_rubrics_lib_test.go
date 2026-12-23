//go:build integration

package daemon

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/rubrics"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

func rubricPath(use, file string) string {
	return "/v1/rubrics/" + use + "/" + url.PathEscape(file)
}

func (h *harness) rubricUse(id string) RubricUseView {
	h.t.Helper()
	var list RubricUseList
	h.want(200, "GET", "/v1/rubrics", nil, &list)
	for _, u := range list.Uses {
		if u.ID == id {
			return u
		}
	}
	h.t.Fatalf("no use %s in %+v", id, list)
	return RubricUseView{}
}

func TestRubricFilesAPI(t *testing.T) {
	h := newHarness(t)
	var list RubricUseList
	h.want(200, "GET", "/v1/rubrics", nil, &list)
	if len(list.Uses) != 3 || list.Uses[0].ID != "code-review" || list.Uses[0].Title != "Code review" || list.Uses[1].ID != "estimating" || list.Uses[2].ID != "routing" {
		t.Fatalf("uses: %+v", list)
	}
	for _, u := range list.Uses {
		if u.Files == nil || len(u.Files) != 0 {
			t.Fatalf("a new install has no files, as an empty list: %+v", u)
		}
	}
	if !strings.Contains(h.lastBody, `"files":[]`) || strings.Contains(h.lastBody, "migration_error") {
		t.Fatalf("files must be [] not null, and no migration error without a failure: %s", h.lastBody)
	}

	var f rubrics.File
	h.want(200, "POST", "/v1/rubrics/code-review", RubricFileCreate{File: "House style.md", Content: "Be kind."}, &f)
	if f.File != "House style.md" || f.Name != "House style" || f.Kind != rubrics.Markdown || f.Content != "Be kind." || f.ModifiedAt.IsZero() {
		t.Fatalf("created %+v", f)
	}
	if raw, err := os.ReadFile(filepath.Join(h.home, "rubrics", "code-review", "House style.md")); err != nil || string(raw) != "Be kind." {
		t.Fatalf("on disk: %q %v", raw, err)
	}
	h.want(200, "POST", "/v1/rubrics/code-review", RubricFileCreate{File: "house STYLE.md", Content: "Again."}, &f)
	if f.File != "house STYLE 2.md" {
		t.Fatalf("a clash gets \" 2\": %+v", f)
	}
	h.want(200, "POST", "/v1/rubrics/code-review", RubricFileCreate{File: "lint.py", Content: "print(1)"}, &f)
	if f.Kind != rubrics.Python {
		t.Fatalf("%+v", f)
	}
	for name, body := range map[string]RubricFileCreate{
		"wrong kind": {File: "notes.txt", Content: "x"},
		"traversal":  {File: "../x.md"},
		"dot":        {File: ".hidden.md"},
		"control":    {File: "a\x01b.md"},
		"no name":    {File: ".md"},
		"too big":    {File: "big.md", Content: strings.Repeat("a", rubrics.MaxMarkdownBytes+1)},
	} {
		if got := h.call("POST", "/v1/rubrics/code-review", body, nil); got != 400 {
			t.Errorf("%s: status %d: %s", name, got, h.lastBody)
		} else if !strings.Contains(h.lastBody, "error") {
			t.Errorf("%s: no message: %s", name, h.lastBody)
		}
	}
	h.want(404, "POST", "/v1/rubrics/grading", RubricFileCreate{File: "a.md"}, nil)

	// PUT saves and renames; the extension cannot change and a taken name is 409.
	h.want(200, "PUT", rubricPath("code-review", "House style.md"), RubricFileSave{Content: "Be kinder."}, &f)
	if f.Content != "Be kinder." || f.File != "House style.md" {
		t.Fatalf("%+v", f)
	}
	h.want(409, "PUT", rubricPath("code-review", "House style.md"), RubricFileSave{File: "HOUSE style 2.md", Content: "x"}, nil)
	h.want(400, "PUT", rubricPath("code-review", "House style.md"), RubricFileSave{File: "House style.py", Content: "x"}, nil)
	h.want(404, "PUT", rubricPath("code-review", "Missing.md"), RubricFileSave{Content: "x"}, nil)
	h.want(404, "PUT", rubricPath("nope", "House style.md"), RubricFileSave{Content: "x"}, nil)
	h.want(200, "PUT", rubricPath("code-review", "House style.md"), RubricFileSave{File: "Style.md", Content: "Renamed."}, &f)
	if f.File != "Style.md" || f.Content != "Renamed." {
		t.Fatalf("%+v", f)
	}
	if got := h.rubricUse("code-review"); len(got.Files) != 3 || got.Files[0].File != "house STYLE 2.md" || got.Files[1].File != "lint.py" || got.Files[2].File != "Style.md" {
		t.Fatalf("listing after a rename: %+v", got.Files)
	}

	// DELETE.
	h.want(200, "DELETE", rubricPath("code-review", "lint.py"), nil, nil)
	h.want(404, "DELETE", rubricPath("code-review", "lint.py"), nil, nil)
	h.want(404, "DELETE", rubricPath("nope", "Style.md"), nil, nil)
	// An escaped slash is one path segment, and never reaches another folder.
	h.want(200, "POST", "/v1/rubrics/routing", RubricFileCreate{File: "Style.md", Content: "keep"}, nil)
	h.want(404, "DELETE", "/v1/rubrics/code-review/..%2Frouting%2FStyle.md", nil, nil)
	if got := h.rubricUse("routing"); len(got.Files) != 1 {
		t.Fatalf("a file of another use was removed: %+v", got.Files)
	}

	// A file added in Finder appears; the app's edit changes it.
	if err := os.WriteFile(filepath.Join(h.home, "rubrics", "code-review", "From Finder.md"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := h.rubricUse("code-review"); len(got.Files) != 3 || got.Files[0].File != "From Finder.md" || got.Files[0].Content != "hi" {
		t.Fatalf("a file from Finder: %+v", got.Files)
	}
}

// File names with spaces, unicode and URL-special characters round-trip through the paths.
func TestRubricFileNamesRoundTrip(t *testing.T) {
	h := newHarness(t)
	for i, file := range []string{"Größe & Kosten.md", "日本語 ガイド.md", "50% off? #1.md", "a+b=c.py", "  spaced  .md"} {
		var f rubrics.File
		h.want(200, "POST", "/v1/rubrics/estimating", RubricFileCreate{File: file, Content: "v1"}, &f)
		want := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(file, ".md"), ".py"))
		if f.Name != want {
			t.Fatalf("%d: name %q, want %q", i, f.Name, want)
		}
		h.want(200, "PUT", rubricPath("estimating", f.File), RubricFileSave{Content: "v2"}, &f)
		if f.Content != "v2" {
			t.Fatalf("%d: %+v", i, f)
		}
		renamed := f.Name + " renamed" + filepath.Ext(f.File)
		h.want(200, "PUT", rubricPath("estimating", f.File), RubricFileSave{File: renamed, Content: "v3"}, &f)
		if f.File != renamed {
			t.Fatalf("%d: rename %+v", i, f)
		}
		if raw, err := os.ReadFile(filepath.Join(h.home, "rubrics", "estimating", renamed)); err != nil || string(raw) != "v3" {
			t.Fatalf("%d: on disk %q %v", i, raw, err)
		}
		h.want(200, "DELETE", rubricPath("estimating", f.File), nil, nil)
	}
	if got := h.rubricUse("estimating"); len(got.Files) != 0 {
		t.Fatalf("left: %+v", got.Files)
	}
}

// A request records the rubric files of all three uses when it is created, whatever its project;
// editing or deleting a file later changes nothing about it.
func TestRequestSnapshotsTheRubricFiles(t *testing.T) {
	w := newWorkHarness(t)
	idA, _ := w.plannedWork(5)
	if a := w.detail(idA); !a.Rubrics.Shipped {
		t.Fatalf("no files: the shipped hash must stay: %+v", a.Rubrics)
	}
	for _, c := range []struct{ use, file, content string }{
		{"code-review", "Style.md", "Be kind."},
		{"code-review", "Lint.py", "print(1)"},
		{"estimating", "Sizes.md", "Billing is risky."},
		{"estimating", "facts.py", "print('{}')"},
		{"routing", "Models.md", "Docs go to haiku."},
		{"routing", "pick.py", "print('{}')"},
	} {
		w.want(200, "POST", "/v1/rubrics/"+c.use, RubricFileCreate{File: c.file, Content: c.content}, nil)
	}
	if a := w.detail(idA); !a.Rubrics.Differs {
		t.Fatalf("A must say the rubrics differ now: %+v", a.Rubrics)
	}
	other := gitRepo(t)
	var ids []string
	for _, repo := range []string{w.repo, other} {
		d := w.createWork(func(r *WorkCreateRequest) { r.Repo = repo })
		ids = append(ids, d.Work.ID)
	}
	for _, id := range ids {
		b := w.detail(id)
		if b.Rubrics.Shipped || b.Rubrics.Differs {
			t.Fatalf("%s records the files: %+v", id, b.Rubrics)
		}
		snap := work.RubricsOf(w.work(id))
		if len(snap.Library) != 1 || snap.Library[0].ID != "style" || snap.Library[0].Markdown != "Be kind." || len(snap.Library[0].Checks) != 0 {
			t.Fatalf("library: %+v", snap.Library)
		}
		if len(snap.ReviewScripts) != 1 || snap.ReviewScripts[0].Name != "lint" || len(snap.Checks()) != 1 || snap.Checks()[0].Name != "review/lint" {
			t.Fatalf("review scripts: %+v", snap.ReviewScripts)
		}
		if len(snap.Estimating) != 1 || len(snap.EstimatingScripts) != 1 || len(snap.Guides) != 1 || len(snap.RoutingScripts) != 1 || snap.Guides[0].Markdown != "Docs go to haiku." {
			t.Fatalf("estimating and routing: %+v", snap)
		}
	}
	w.want(200, "PUT", rubricPath("code-review", "Style.md"), RubricFileSave{Content: "Changed."}, nil)
	w.want(200, "DELETE", rubricPath("routing", "Models.md"), nil, nil)
	got := work.RubricsOf(w.work(ids[0]))
	if got.Library[0].Markdown != "Be kind." || len(got.Guides) != 1 {
		t.Fatalf("an edit changed a request that exists: %+v", got)
	}
	if b := w.detail(ids[0]); !b.Rubrics.Differs {
		t.Fatalf("the request must say it differs now: %+v", b.Rubrics)
	}
}

func (w *workHarness) work(id string) store.Work {
	w.t.Helper()
	wk, err := w.srv.store.GetWork(id)
	if err != nil {
		w.t.Fatal(err)
	}
	return wk
}

// The rubrics that ship with Guild are listed, can be switched off and on, cannot be changed or
// removed, and a work item records only the ones that are on.
func TestShippedRubricsAPI(t *testing.T) {
	h := newHarness(t)
	t.Setenv(rubrics.NoDefaultsEnv, "")
	find := func(use, file string) rubrics.File {
		for _, f := range h.rubricUse(use).Files {
			if f.File == file {
				return f
			}
		}
		t.Fatalf("no %s in %s", file, use)
		return rubrics.File{}
	}
	if f := find("code-review", "gofmt.py"); !f.Default || f.Disabled {
		t.Fatalf("a shipped rubric is on and marked as shipped: %+v", f)
	}
	h.want(400, "PUT", rubricPath("code-review", "gofmt.py"), RubricFileSave{Content: "x"}, nil)
	h.want(400, "DELETE", rubricPath("code-review", "gofmt.py"), nil, nil)

	var on RubricEnabled
	h.want(200, "PUT", rubricPath("code-review", "gofmt.py")+"/enabled", RubricEnabled{Enabled: false}, &on)
	if on.Enabled || !find("code-review", "gofmt.py").Disabled {
		t.Fatal("it was not switched off")
	}
	snap := rubricsFor(configOf(h.srv.store), nil)
	for _, c := range snap.ReviewScripts {
		if c.Name == "gofmt" {
			t.Fatal("a work item recorded a rubric that is off")
		}
	}
	if len(snap.ReviewScripts) != 3 {
		t.Fatalf("scripts: %+v", snap.ReviewScripts)
	}
	h.want(200, "PUT", rubricPath("code-review", "gofmt.py")+"/enabled", RubricEnabled{Enabled: true}, nil)
	if find("code-review", "gofmt.py").Disabled {
		t.Fatal("it was not switched back on")
	}
	h.want(404, "PUT", rubricPath("code-review", "nope.md")+"/enabled", RubricEnabled{Enabled: false}, nil)
	h.want(404, "PUT", rubricPath("grading", "x.md")+"/enabled", RubricEnabled{Enabled: false}, nil)
}
