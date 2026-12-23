//go:build integration

package daemon

import (
	"net/url"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
)

// linkHarness is the API with a git project and a way to save commissions and errands in it.
type linkHarness struct {
	*harness
	repo string
}

func newLinkHarness(t *testing.T) *linkHarness {
	t.Helper()
	return &linkHarness{harness: newHarness(t), repo: gitRepo(t)}
}

func (h *linkHarness) commission(id, title string) string {
	h.t.Helper()
	if err := h.srv.store.SaveWork(store.Work{ID: id, Title: title, Repo: h.repo, Base: "main", Objective: "Do " + title, Phase: "planning"}); err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *linkHarness) errand(id, name string) string {
	h.t.Helper()
	return h.errandIn(id, name, "proj", h.repo)
}

func (h *linkHarness) errandIn(id, name, repo, repoPath string) string {
	h.t.Helper()
	rec := store.Session{ID: id, Name: name, Repo: repo, RepoPath: repoPath, Role: sessions.RoleQuick, Status: "exited", StartedAt: time.Now(), StateAt: time.Now()}
	if err := h.srv.store.SaveSession(rec); err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *linkHarness) link(from, to, kind string) LinkView {
	h.t.Helper()
	var v LinkView
	h.want(200, "POST", "/v1/links", LinkCreateRequest{From: from, To: to, Kind: kind}, &v)
	return v
}

// older makes a link d older, so that order by creation time never depends on the clock's tick.
func (h *linkHarness) older(linkID string, d time.Duration) {
	h.t.Helper()
	if _, err := h.srv.store.(*store.Store).DB.Exec(`UPDATE item_links SET created_at = created_at - ? WHERE id = ?`, d.Milliseconds(), linkID); err != nil {
		h.t.Fatal(err)
	}
}

func (h *linkHarness) linksOf(item string) []LinkView {
	h.t.Helper()
	var l LinkList
	h.want(200, "GET", "/v1/links?item="+url.QueryEscape(item), nil, &l)
	return l.Links
}

// suggested stores a suggested link, as the cheap model's suggestion leaves one.
func (h *linkHarness) suggested(id, from, fromKind, to, toKind string) {
	h.t.Helper()
	l := store.ItemLink{ID: id, Kind: store.LinkRelatedTo, FromKind: fromKind, FromID: from, ToKind: toKind, ToID: to, State: store.LinkSuggested, Source: store.LinkSourceHaiku}
	if _, err := h.srv.store.AddLink(l); err != nil {
		h.t.Fatal(err)
	}
}

func TestLinkCreateListConfirmDelete(t *testing.T) {
	h := newLinkHarness(t)
	a, b := h.commission("w-a", "Search"), h.errand("e-b", "Faster search")
	v := h.link(b, a, store.LinkBuildsOn)
	h.older(v.ID, time.Minute)
	if v.State != store.LinkConfirmed || v.Source != store.LinkSourceOwner || v.ConfirmedAt == nil || v.From.ID != b || v.From.Kind != "errand" || v.To.ID != a || v.To.Kind != "commission" || v.To.Title != "Search" || v.To.Status != "planning" {
		t.Fatalf("%+v", v)
	}
	for _, end := range []string{a, b} {
		if got := h.linksOf(end); len(got) != 1 || got[0].ID != v.ID {
			t.Fatalf("links of %s: %+v", end, got)
		}
	}
	c := h.commission("w-c", "Export")
	h.link(a, c, store.LinkRelatedTo)
	if got := h.linksOf(a); len(got) != 2 || got[0].To.ID != c {
		t.Fatalf("newest first: %+v", got)
	}

	h.suggested("l-s", a, "commission", "e-x", "errand")
	h.errand("e-x", "Other")
	var kept LinkView
	h.want(200, "POST", "/v1/links/l-s/confirm", nil, &kept)
	if kept.State != store.LinkConfirmed || kept.ConfirmedAt == nil {
		t.Fatalf("%+v", kept)
	}
	var again LinkView
	h.want(200, "POST", "/v1/links/l-s/confirm", nil, &again)
	if again.State != store.LinkConfirmed || !again.ConfirmedAt.Equal(*kept.ConfirmedAt) {
		t.Fatalf("confirming twice changes nothing: %+v", again)
	}

	h.want(204, "DELETE", "/v1/links/"+v.ID, nil, nil)
	if got := h.linksOf(b); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestLinkListIsNeverNull(t *testing.T) {
	h := newLinkHarness(t)
	a := h.commission("w-a", "Search")
	h.want(200, "GET", "/v1/links?item="+a, nil, nil)
	if h.lastBody != "{\"links\":[]}\n" {
		t.Fatalf("%q", h.lastBody)
	}
}

func TestLinkRefusals(t *testing.T) {
	h := newLinkHarness(t)
	a, b := h.commission("w-a", "Search"), h.errand("e-b", "Faster search")
	if err := h.srv.store.SaveSession(store.Session{ID: "mgr", Name: "manager", WorkID: a, Role: sessions.RoleManager, Status: "exited", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	h.want(400, "GET", "/v1/links", nil, nil)
	h.want(404, "GET", "/v1/links?item=nope", nil, nil)
	h.want(400, "GET", "/v1/links?item=mgr", nil, nil)
	h.want(400, "POST", "/v1/links", LinkCreateRequest{From: a, To: b, Kind: "likes"}, nil)
	h.want(400, "POST", "/v1/links", LinkCreateRequest{From: a, To: a, Kind: store.LinkRelatedTo}, nil)
	h.want(400, "POST", "/v1/links", LinkCreateRequest{From: a, To: "", Kind: store.LinkRelatedTo}, nil)
	h.want(400, "POST", "/v1/links", LinkCreateRequest{From: a, To: "mgr", Kind: store.LinkRelatedTo}, nil)
	h.want(404, "POST", "/v1/links", LinkCreateRequest{From: a, To: "nope", Kind: store.LinkRelatedTo}, nil)
	h.want(404, "POST", "/v1/links/nope/confirm", nil, nil)
	h.want(404, "DELETE", "/v1/links/nope", nil, nil)
	if links, _ := h.srv.store.ListLinks(); len(links) != 0 {
		t.Fatalf("a refused link writes nothing: %+v", links)
	}
}

func TestLinkDuplicateIsRefusedInBothDirectionsAndKinds(t *testing.T) {
	h := newLinkHarness(t)
	a, b := h.commission("w-a", "Search"), h.commission("w-b", "Export")
	h.link(a, b, store.LinkRelatedTo)
	for _, req := range []LinkCreateRequest{
		{From: a, To: b, Kind: store.LinkRelatedTo},
		{From: b, To: a, Kind: store.LinkRelatedTo},
		{From: a, To: b, Kind: store.LinkBuildsOn},
	} {
		h.want(409, "POST", "/v1/links", req, nil)
		if h.lastBody != "{\"error\":\"these two are already linked\"}\n" {
			t.Fatalf("%s", h.lastBody)
		}
	}
}

func TestLinkBuildsOnLoopIsRefused(t *testing.T) {
	h := newLinkHarness(t)
	a, b, c := h.commission("w-a", "A"), h.commission("w-b", "B"), h.errand("e-c", "C")
	h.link(a, b, store.LinkBuildsOn)
	h.want(409, "POST", "/v1/links", LinkCreateRequest{From: b, To: a, Kind: store.LinkBuildsOn}, nil)
	if h.lastBody != "{\"error\":\"that would make a loop of builds-on links\"}\n" {
		t.Fatalf("%s", h.lastBody)
	}
	h.link(b, c, store.LinkBuildsOn)
	h.want(409, "POST", "/v1/links", LinkCreateRequest{From: c, To: a, Kind: store.LinkBuildsOn}, nil)
	h.link(c, a, store.LinkRelatedTo) // a loop needs builds-on all the way round
}

func TestBuildsOnCycle(t *testing.T) {
	edge := func(kind, from, to string) store.ItemLink { return store.ItemLink{Kind: kind, FromID: from, ToID: to} }
	chain := []store.ItemLink{edge(store.LinkBuildsOn, "a", "b"), edge(store.LinkBuildsOn, "b", "c")}
	for _, tc := range []struct {
		name     string
		links    []store.ItemLink
		from, to string
		want     bool
	}{
		{"no links", nil, "a", "b", false},
		{"the reverse of a link", chain[:1], "b", "a", true},
		{"closes a chain of three", chain, "c", "a", true},
		{"the same direction again", chain, "a", "c", false},
		{"unrelated items", chain, "x", "y", false},
		{"related_to does not count", []store.ItemLink{edge(store.LinkRelatedTo, "a", "b")}, "b", "a", false},
		{"a diamond is no loop", []store.ItemLink{edge(store.LinkBuildsOn, "a", "b"), edge(store.LinkBuildsOn, "a", "c"), edge(store.LinkBuildsOn, "b", "d"), edge(store.LinkBuildsOn, "c", "d")}, "a", "d", false},
		{"ends on an old loop without hanging", []store.ItemLink{edge(store.LinkBuildsOn, "b", "c"), edge(store.LinkBuildsOn, "c", "b")}, "a", "b", false},
	} {
		if got := buildsOnCycle(tc.links, tc.from, tc.to); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestLinkGraph(t *testing.T) {
	h := newLinkHarness(t)
	a, b := h.commission("w-a", "Search"), h.errand("e-b", "Faster search")
	other := gitRepo(t)
	if err := h.srv.store.SaveWork(store.Work{ID: "w-o", Title: "Billing", Repo: other, Base: "main", Phase: "planning"}); err != nil {
		t.Fatal(err)
	}
	h.errandIn("e-p", "Elsewhere", "other", other)
	h.errandIn("e-q", "Elsewhere 2", "other", other)
	inside := h.link(b, a, store.LinkBuildsOn)
	h.older(inside.ID, time.Minute)
	cross := h.link(a, "w-o", store.LinkRelatedTo)
	h.link("e-p", "e-q", store.LinkRelatedTo) // both ends in another project
	h.errandIn("e-r", "Elsewhere 3", "other", other)
	h.link("e-p", "e-r", store.LinkRelatedTo)
	if _, err := h.srv.store.(*store.Store).DB.Exec(`DELETE FROM sessions WHERE id = ?`, "e-r"); err != nil {
		t.Fatal(err) // a link of another project whose end is gone must not break this project's map
	}

	var g LinkGraph
	h.want(200, "GET", "/v1/links/graph?repo="+url.QueryEscape(h.repo), nil, &g)
	if len(g.Links) != 2 || g.Links[0].ID != inside.ID || g.Links[1].ID != cross.ID {
		t.Fatalf("links: %+v", g.Links)
	}
	var got []string
	for _, it := range g.Items {
		got = append(got, it.Kind+":"+it.ID)
	}
	if want := []string{"commission:w-o", "commission:w-a", "errand:e-b"}; !slices.Equal(got, want) {
		t.Fatalf("items %v, want %v: kind, then title (Billing, Search)", got, want)
	}

	h.want(400, "GET", "/v1/links/graph", nil, nil)
	h.want(400, "GET", "/v1/links/graph?repo=nowhere", nil, nil)
	h.want(200, "GET", "/v1/links/graph?repo="+url.QueryEscape(gitRepo(t)), nil, &g)
	if g.Items == nil || g.Links == nil || len(g.Items) != 0 || len(g.Links) != 0 {
		t.Fatalf("an unlinked project gives empty lists, not null: %+v", g)
	}
}

func TestLinkWhoseErrandWasDeletedIsLeftOut(t *testing.T) {
	h := newLinkHarness(t)
	a, b, c := h.commission("w-a", "Search"), h.errand("e-b", "Gone soon"), h.commission("w-c", "Export")
	h.link(a, b, store.LinkRelatedTo)
	h.link(a, c, store.LinkRelatedTo)
	if _, err := h.srv.store.(*store.Store).DB.Exec(`DELETE FROM sessions WHERE id = ?`, b); err != nil {
		t.Fatal(err)
	}
	if got := h.linksOf(a); len(got) != 1 || got[0].To.ID != c {
		t.Fatalf("%+v", got)
	}
	var g LinkGraph
	h.want(200, "GET", "/v1/links/graph?repo="+url.QueryEscape(h.repo), nil, &g)
	if len(g.Links) != 1 || len(g.Items) != 2 {
		t.Fatalf("%+v", g)
	}
}

// linkEvents collects the links events the bus publishes, until the test ends.
type linkEvents struct {
	mu  sync.Mutex
	got []map[string]string
}

func watchLinkEvents(t *testing.T, h *harness) *linkEvents {
	t.Helper()
	sub, unsub := h.srv.bus.Subscribe()
	le := &linkEvents{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for e := range sub {
			if m, ok := e.Data.(map[string]string); ok && e.Type == "links" {
				le.mu.Lock()
				le.got = append(le.got, m)
				le.mu.Unlock()
			}
		}
	}()
	t.Cleanup(func() { unsub(); <-done })
	return le
}

func (le *linkEvents) count() int {
	le.mu.Lock()
	defer le.mu.Unlock()
	return len(le.got)
}

func TestLinksEventOnCreateConfirmAndDelete(t *testing.T) {
	h := newLinkHarness(t)
	le := watchLinkEvents(t, h.harness)
	works, unsub := h.srv.bus.Subscribe()
	defer unsub()
	a, b := h.commission("w-a", "Search"), h.errand("e-b", "Faster")
	v := h.link(b, a, store.LinkBuildsOn)
	waitFor(t, "the links event of the new link", func() bool { return le.count() == 1 })
	le.mu.Lock()
	first := le.got[0]
	le.mu.Unlock()
	if first["id"] != v.ID || first["from"] != b || first["to"] != a {
		t.Fatalf("%v", first)
	}
	if !sawWorkEvent(works, a) {
		t.Fatal("a commission end reloads its page with a work event")
	}

	h.suggested("l-s", a, "commission", "e-b2", "errand")
	h.errand("e-b2", "Other")
	h.want(200, "POST", "/v1/links/l-s/confirm", nil, nil)
	waitFor(t, "the links event of the kept link", func() bool { return le.count() == 2 })
	h.want(200, "POST", "/v1/links/l-s/confirm", nil, nil) // unchanged: no event
	h.want(204, "DELETE", "/v1/links/"+v.ID, nil, nil)
	waitFor(t, "the links event of the removed link", func() bool { return le.count() == 3 })
	time.Sleep(100 * time.Millisecond) // a short window to see that the second confirm published nothing
	if n := le.count(); n != 3 {
		t.Fatalf("%d events, want 3", n)
	}
}

// sawWorkEvent reports whether a work event for id arrives on ch within the test's patience.
func sawWorkEvent(ch <-chan events.Event, id string) bool {
	deadline := time.After(15 * time.Second)
	for {
		select {
		case e := <-ch:
			if m, ok := e.Data.(map[string]string); ok && e.Type == "work" && m["id"] == id {
				return true
			}
		case <-deadline:
			return false
		}
	}
}
