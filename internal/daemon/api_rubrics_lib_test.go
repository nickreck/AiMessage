package daemon

import (
	"strings"
	"testing"

	"github.com/nickreck/aimessage/internal/store"
	"github.com/nickreck/aimessage/internal/work"
)

func TestRubricLibraryCRUD(t *testing.T) {
	h := newHarness(t)
	var list RubricLibraryList
	h.want(200, "GET", "/v1/rubrics", nil, &list)
	if len(list.Rubrics) != 0 {
		t.Fatalf("a new install has no rubrics: %+v", list)
	}
	var v RubricView
	h.want(200, "POST", "/v1/rubrics", RubricWrite{Name: "House Style", Markdown: "Be kind.", Checks: []RubricCheckBody{{Name: "lint", Script: "print('ok')"}}}, &v)
	if v.ID != "house-style" || len(v.Projects) != 1 || v.Projects[0] != "*" || v.Markdown != "Be kind." || len(v.Checks) != 1 {
		t.Fatalf("created: %+v", v)
	}
	var again RubricView
	h.want(200, "POST", "/v1/rubrics", RubricWrite{Name: "House style 2"}, &again)
	h.want(400, "POST", "/v1/rubrics", RubricWrite{Name: "house STYLE"}, nil) // a name is used once
	h.want(409, "POST", "/v1/rubrics", RubricWrite{ID: "house-style", Name: "Other"}, nil)
	h.want(400, "POST", "/v1/rubrics", RubricWrite{Name: "Bad check", Checks: []RubricCheckBody{{Name: "../x", Script: "1"}}}, nil)
	h.want(200, "PUT", "/v1/rubrics/house-style", RubricWrite{Name: "House style", Markdown: "Be kinder.", Projects: []string{"app"}}, &v)
	if v.Markdown != "Be kinder." || len(v.Checks) != 0 || v.Projects[0] != "app" {
		t.Fatalf("put replaces everything: %+v", v)
	}
	h.want(200, "GET", "/v1/rubrics/house-style", nil, &v)
	if v.Markdown != "Be kinder." {
		t.Fatalf("%+v", v)
	}
	h.want(404, "PUT", "/v1/rubrics/nope", RubricWrite{Name: "x"}, nil)
	h.want(200, "DELETE", "/v1/rubrics/house-style", nil, nil)
	h.want(404, "GET", "/v1/rubrics/house-style", nil, nil)
	h.want(200, "GET", "/v1/rubrics", nil, &list)
	if len(list.Rubrics) != 1 || list.Rubrics[0].ID != "house-style-2" {
		t.Fatalf("%+v", list)
	}
}

// A request records the rubrics that apply to its project when it is created; editing or deleting
// the rubric later changes nothing about it, and a rubric of another project is not recorded.
func TestRequestSnapshotsTheRubricLibrary(t *testing.T) {
	w := newWorkHarness(t)
	idA, _ := w.plannedWork(5)
	if a := w.detail(idA); !a.Rubrics.Shipped {
		t.Fatalf("no rubrics: the shipped hash must stay: %+v", a.Rubrics)
	}
	w.want(200, "POST", "/v1/rubrics", RubricWrite{Name: "Style", Markdown: "Be kind.", Checks: []RubricCheckBody{{Name: "lint", Script: "print(1)"}}}, nil)
	w.want(200, "POST", "/v1/rubrics", RubricWrite{Name: "Elsewhere", Markdown: "Other.", Projects: []string{"no-such-project"}}, nil)
	idB, _ := w.plannedWork(5)
	b := w.detail(idB)
	if b.Rubrics.Shipped || b.Rubrics.Differs {
		t.Fatalf("B records the library: %+v", b.Rubrics)
	}
	snap := work.RubricsOf(w.work(idB))
	if len(snap.Library) != 1 || snap.Library[0].ID != "style" || snap.Library[0].Checks[0].Script != "print(1)" || len(snap.Checks()) != 1 {
		t.Fatalf("snapshot: %+v", snap.Library)
	}
	items := snap.LibraryItems()
	if len(items) != 1 || !items[0].Required || !strings.HasPrefix(items[0].ID, "rubric_") {
		t.Fatalf("items: %+v", items)
	}
	w.want(200, "PUT", "/v1/rubrics/style", RubricWrite{Name: "Style", Markdown: "Changed."}, nil)
	w.want(200, "DELETE", "/v1/rubrics/style", nil, nil)
	if got := work.RubricsOf(w.work(idB)); len(got.Library) != 1 || got.Library[0].Markdown != "Be kind." {
		t.Fatalf("an edit changed a request that exists: %+v", got.Library)
	}
	if b2 := w.detail(idB); !b2.Rubrics.Differs {
		t.Fatalf("B must say it differs now: %+v", b2.Rubrics)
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
