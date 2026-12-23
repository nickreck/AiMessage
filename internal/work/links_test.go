//go:build integration

package work

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/store"
)

func TestLinkDirectionFromBothSides(t *testing.T) {
	cases := []struct {
		kind, from, self, want string
	}{
		{store.LinkBuildsOn, "w1", "w1", LinkedBuildsOn},
		{store.LinkBuildsOn, "w2", "w1", LinkedBuiltOnBy},
		{store.LinkRelatedTo, "w1", "w1", LinkedRelatedTo},
		{store.LinkRelatedTo, "w2", "w1", LinkedRelatedTo},
	}
	for _, c := range cases {
		if got := LinkDirection(c.kind, c.from, c.self); got != c.want {
			t.Errorf("%s from %s seen from %s: %q, want %q", c.kind, c.from, c.self, got, c.want)
		}
	}
}

func TestRelatedWorkListsLinkedWork(t *testing.T) {
	f := newSvc(t, 5)
	f.Activity = (&fakeActivity{}).fn
	var asked []string
	linked := []LinkedWork{
		{LinkID: "l1", Kind: store.LinkBuildsOn, State: store.LinkConfirmed, Direction: LinkedBuildsOn, ItemKind: "commission", ItemID: "w0", Title: "Search", Status: PhaseMerged, Summary: "Add search", PRURL: "https://example.test/pr/1", PlanExcerpt: "1. index"},
		{LinkID: "l2", Kind: store.LinkBuildsOn, State: store.LinkSuggested, Direction: LinkedBuiltOnBy, ItemKind: "errand", ItemID: "e1", Title: "Faster search"},
	}
	f.Links = func(w store.Work) ([]LinkedWork, error) {
		asked = append(asked, w.ID)
		return linked, nil
	}
	out := f.call(t, "related_work", nil, "")
	got, _ := out["linked"].([]LinkedWork)
	if len(got) != 2 || got[0] != linked[0] || got[1] != linked[1] {
		t.Fatalf("linked: %+v", out["linked"])
	}
	if len(asked) != 1 || asked[0] != "w1" {
		t.Fatalf("links asked for %v", asked)
	}
	if _, ok := out["linked_error"]; ok {
		t.Fatalf("no error: %+v", out)
	}
	raw, _ := json.Marshal(out["linked"])
	for _, key := range []string{`"link_id":"l1"`, `"direction":"built_on_by"`, `"item_kind":"errand"`, `"plan_excerpt":"1. index"`, `"pr_url":"https://example.test/pr/1"`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("%s missing from %s", key, raw)
		}
	}
}

func TestRelatedWorkWithoutLinksHookListsNone(t *testing.T) {
	f := newSvc(t, 5)
	f.Activity = (&fakeActivity{}).fn
	raw, _ := json.Marshal(f.call(t, "related_work", nil, ""))
	if !strings.Contains(string(raw), `"linked":[]`) {
		t.Fatalf("linked is an empty list: %s", raw)
	}
	f.Links = func(store.Work) ([]LinkedWork, error) { return nil, nil }
	raw, _ = json.Marshal(f.call(t, "related_work", nil, ""))
	if !strings.Contains(string(raw), `"linked":[]`) {
		t.Fatalf("no links is an empty list: %s", raw)
	}
}

func TestRelatedWorkKeepsOverlapsWhenLinksFail(t *testing.T) {
	f := newSvc(t, 5)
	fa := &fakeActivity{self: Activity{Scopes: []string{"internal/work/**"}}}
	fa.set([]Activity{{Kind: ActivityErrand, ID: "s1", Title: "Fix typo", Changed: []string{"internal/work/tools.go"}}}, nil)
	f.Activity = fa.fn
	f.Links = func(store.Work) ([]LinkedWork, error) { return nil, errors.New("links table gone") }
	out := f.call(t, "related_work", nil, "")
	if overlaps, _ := out["overlaps"].([]Overlap); len(overlaps) != 1 || overlaps[0].ID != "s1" {
		t.Fatalf("overlaps kept: %+v", out["overlaps"])
	}
	if out["linked_error"] != "links table gone" {
		t.Fatalf("linked_error: %+v", out["linked_error"])
	}
	if got, _ := out["linked"].([]LinkedWork); got == nil || len(got) != 0 {
		t.Fatalf("linked is empty: %+v", out["linked"])
	}
}
