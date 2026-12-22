package rubrics

import (
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/factory"
)

func shared(t *testing.T, use, file, content string) Shared {
	t.Helper()
	sh, err := NewShared(use, file, content)
	if err != nil {
		t.Fatal(err)
	}
	return sh
}

func TestAddSharedAddsTeammatesFilesUnlessTheOwnerHasThem(t *testing.T) {
	home(t)
	writeRaw(t, CodeReview, "House style.md", "Ours.")
	r := factory.DefaultRubrics()
	err := AddShared(&r, []Shared{
		shared(t, CodeReview, "house STYLE.md", "Theirs."), // the owner's file of that name wins
		shared(t, CodeReview, "Tests.md", "Every change has a test."),
		shared(t, CodeReview, "lint.py", "print(1)"),
		shared(t, Routing, "Guide.md", "Docs to haiku."),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Library) != 2 || r.Library[0].Markdown != "Ours." || r.Library[1].Name != "Tests" || r.Library[1].Markdown != "Every change has a test." {
		t.Fatalf("library %+v", r.Library)
	}
	if len(r.ReviewScripts) != 1 || r.ReviewScripts[0].Script != "print(1)" {
		t.Fatalf("review scripts %+v", r.ReviewScripts)
	}
	if len(r.Guides) != 1 || r.Guides[0].Markdown != "Docs to haiku." || len(r.Estimating) != 0 {
		t.Fatalf("guides %+v, estimating %+v", r.Guides, r.Estimating)
	}
	if errs := r.Validate(); len(errs) > 0 {
		t.Fatal(errs)
	}
	// What is shared adds to the snapshot only: the owner's files are as they were.
	files, _ := List(CodeReview)
	if len(files) != 1 {
		t.Fatalf("shared files were written: %v", names(files))
	}
	if has, err := HasLocal(CodeReview, "HOUSE style.md"); !has || err != nil {
		t.Fatalf("HasLocal %v %v", has, err)
	}
	if has, _ := HasLocal(CodeReview, "Tests.md"); has {
		t.Fatal("a shared file counts as the owner's")
	}
}

func TestNewSharedChecksTheFile(t *testing.T) {
	home(t)
	for _, c := range []struct{ use, file, content string }{
		{"nope", "a.md", "x"},
		{CodeReview, "a.txt", "x"},
		{CodeReview, "../escape.md", "x"},
		{CodeReview, ".hidden.md", "x"},
		{CodeReview, "big.md", strings.Repeat("x", MaxMarkdownBytes+1)},
		{CodeReview, "bad.md", "\xff"},
	} {
		if _, err := NewShared(c.use, c.file, c.content); err == nil {
			t.Errorf("%s/%s was taken", c.use, c.file)
		}
	}
	sh := shared(t, Estimating, "Sizes.py", "print('{}')")
	if sh.Kind != Python || sh.Name != "Sizes" || sh.Use != Estimating {
		t.Fatalf("shared %+v", sh)
	}
}

// The rubrics that ship with Guild and the switches stay in force when a repo's shared files are added.
func TestAddSharedKeepsTheShippedRubricsAndTheSwitches(t *testing.T) {
	shipped(t)
	if err := SetEnabled(CodeReview, "gofmt.py", false); err != nil {
		t.Fatal(err)
	}
	r := factory.DefaultRubrics()
	err := AddShared(&r, []Shared{shared(t, CodeReview, "lint.py", "print(1)"), shared(t, CodeReview, "go vet.py", "print(2)")})
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, c := range r.ReviewScripts {
		names[c.Name] = true
	}
	if !names["lint"] || names["gofmt"] || !names["openapi-in-step"] || len(r.ReviewScripts) != 5 {
		t.Fatalf("the shipped scripts must stay, the one switched off must not: %+v", r.ReviewScripts)
	}
	if len(r.Library) != 6 || len(r.EstimatingScripts) != 2 || len(r.RoutingScripts) != 1 {
		t.Fatalf("the shipped documents must stay: %d %d %d", len(r.Library), len(r.EstimatingScripts), len(r.RoutingScripts))
	}
}
