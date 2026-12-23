//go:build integration

package daemon

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/naming"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
)

// fakeSuggester plays the cheap model's related-work suggestion: it records what it was asked and
// answers with reply.
type fakeSuggester struct {
	mu    sync.Mutex
	calls []suggestCall
	reply func(cands []naming.LinkCandidate) ([]naming.SuggestedLink, error)
}

type suggestCall struct {
	subject string
	cands   []naming.LinkCandidate
}

func (f *fakeSuggester) suggest(_ context.Context, subject string, cands []naming.LinkCandidate) ([]naming.SuggestedLink, error) {
	f.mu.Lock()
	f.calls = append(f.calls, suggestCall{subject: subject, cands: cands})
	reply := f.reply
	f.mu.Unlock()
	if reply == nil {
		return nil, nil
	}
	return reply(cands)
}

func (f *fakeSuggester) asked() []suggestCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func useSuggester(srv *Server, reply func([]naming.LinkCandidate) ([]naming.SuggestedLink, error)) *fakeSuggester {
	f := &fakeSuggester{reply: reply}
	srv.relatedSuggester = f.suggest
	return f
}

// suggest answers one suggestion per title given, of kind, with the ref the candidate of that title has.
func suggest(t *testing.T, kind string, titles ...string) func([]naming.LinkCandidate) ([]naming.SuggestedLink, error) {
	return func(cands []naming.LinkCandidate) ([]naming.SuggestedLink, error) {
		var out []naming.SuggestedLink
		for _, title := range titles {
			i := slices.IndexFunc(cands, func(c naming.LinkCandidate) bool { return c.Title == title })
			if i < 0 {
				t.Errorf("no candidate %q in %+v", title, cands)
				continue
			}
			out = append(out, naming.SuggestedLink{Match: cands[i].Ref, Kind: kind, Reason: "it extends " + title})
		}
		return out, nil
	}
}

func titlesOf(cands []naming.LinkCandidate) []string {
	var out []string
	for _, c := range cands {
		out = append(out, c.Title)
	}
	slices.Sort(out)
	return out
}

func linksSuggested(t *testing.T, srv *Server, workID string) []store.WorkEntry {
	t.Helper()
	es, err := srv.store.EntriesOfKind(workID, kindLinksSuggested)
	if err != nil {
		t.Fatal(err)
	}
	return es
}

func storedLinks(t *testing.T, srv *Server, itemID string) []store.ItemLink {
	t.Helper()
	ls, err := srv.store.LinksOf(itemID)
	if err != nil {
		t.Fatal(err)
	}
	return ls
}

func seedCommission(t *testing.T, srv *Server, id, title, repo string) {
	t.Helper()
	if err := srv.store.SaveWork(store.Work{ID: id, Title: title, Repo: repo, Base: "main", Objective: "Do " + title, Phase: "done"}); err != nil {
		t.Fatal(err)
	}
}

func seedErrand(t *testing.T, srv *Server, id, name, repoPath string) {
	t.Helper()
	rec := store.Session{ID: id, Name: name, Repo: "proj", RepoPath: repoPath, Role: sessions.RoleQuick, Prompt: "Please " + name,
		Status: "exited", StartedAt: time.Now(), StateAt: time.Now()}
	if err := srv.store.SaveSession(rec); err != nil {
		t.Fatal(err)
	}
}

func (h *linkHarness) key() repoKey { return h.srv.workRepoKey(store.Work{Repo: h.repo}) }

func TestANewCommissionGetsSuggestedLinks(t *testing.T) {
	w := newWorkHarness(t)
	seedCommission(t, w.srv, "w-old", "Search index", w.repo)
	seedErrand(t, w.srv, "e-old", "Fix the search box", w.repo)
	f := useSuggester(w.srv, suggest(t, store.LinkBuildsOn, "Search index"))
	le := watchLinkEvents(t, w.harness)

	d := w.createWork()
	var links []store.ItemLink
	waitFor(t, "the suggested link", func() bool { links = storedLinks(t, w.srv, d.Work.ID); return len(links) == 1 })
	l := links[0]
	if l.Kind != store.LinkBuildsOn || l.State != store.LinkSuggested || l.Source != store.LinkSourceHaiku || l.Model != naming.CheapModel ||
		l.Reason != "it extends Search index" || l.FromID != d.Work.ID || l.FromKind != naming.LinkCommission || l.ToID != "w-old" || l.ToKind != naming.LinkCommission {
		t.Fatalf("%+v", l)
	}
	var es []store.WorkEntry
	waitFor(t, "the links_suggested ledger entry", func() bool { es = linksSuggested(t, w.srv, d.Work.ID); return len(es) == 1 })
	if es[0].Title != "Suggested related work: 1" || es[0].Data["model"] != naming.CheapModel || es[0].Data["failed"] != nil {
		t.Fatalf("%+v", es[0])
	}
	if ids, _ := es[0].Data["links"].([]any); len(ids) != 1 || ids[0] != l.ID {
		t.Fatalf("ledger links: %+v", es[0].Data)
	}
	waitFor(t, "the links event", func() bool { return le.count() >= 1 })
	le.mu.Lock()
	ev := le.got[0]
	le.mu.Unlock()
	if ev["id"] != l.ID || ev["from"] != d.Work.ID || ev["to"] != "w-old" {
		t.Fatalf("event %v", ev)
	}

	calls := f.asked()
	if len(calls) != 1 || calls[0].subject != d.Work.Title+"\n\n"+d.Work.Objective {
		t.Fatalf("asked %+v", calls)
	}
	if got := titlesOf(calls[0].cands); !slices.Equal(got, []string{"Fix the search box", "Search index"}) {
		t.Fatalf("the candidates are the project's other items, never the new one: %v", got)
	}
}

func TestANewErrandGetsSuggestedLinks(t *testing.T) {
	w := newWorkHarness(t)
	seedCommission(t, w.srv, "w-old", "Search index", w.repo)
	seedErrand(t, w.srv, "e-old", "Fix the search box", w.repo)
	f := useSuggester(w.srv, suggest(t, store.LinkRelatedTo, "Fix the search box"))
	le := watchLinkEvents(t, w.harness)

	row := w.create(sessions.CreateRequest{Repo: w.repo, Tool: "claude", Model: "opus", Name: "Search box focus", Mode: "chat", Prompt: "focus the search box on open"})
	var links []store.ItemLink
	waitFor(t, "the suggested link", func() bool { links = storedLinks(t, w.srv, row.ID); return len(links) == 1 })
	if l := links[0]; l.Kind != store.LinkRelatedTo || l.State != store.LinkSuggested || l.Source != store.LinkSourceHaiku ||
		l.FromID != row.ID || l.FromKind != naming.LinkErrand || l.ToID != "e-old" || l.ToKind != naming.LinkErrand {
		t.Fatalf("%+v", l)
	}
	waitFor(t, "the links event", func() bool { return le.count() >= 1 })
	calls := f.asked()
	if len(calls) != 1 || calls[0].subject != "Search box focus\n\nfocus the search box on open" {
		t.Fatalf("asked %+v", calls)
	}
	if got := titlesOf(calls[0].cands); !slices.Equal(got, []string{"Fix the search box", "Search index"}) {
		t.Fatalf("the candidates are the project's other items, never the new one: %v", got)
	}
}

// An errand started without a name is named from its prompt's first words, so only the prompt is sent.
func TestAnUnnamedErrandIsSuggestedFromItsPrompt(t *testing.T) {
	w := newWorkHarness(t)
	seedCommission(t, w.srv, "w-old", "Search index", w.repo)
	f := useSuggester(w.srv, nil)
	w.create(sessions.CreateRequest{Repo: w.repo, Tool: "claude", Model: "opus", Mode: "chat", Prompt: "focus the search box on open"})
	w.srv.triages.stop() // waits for every suggestion started
	if calls := f.asked(); len(calls) != 1 || calls[0].subject != "focus the search box on open" {
		t.Fatalf("asked %+v", calls)
	}
}

// A commission's agents, and an errand without a prompt, never ask for suggestions.
func TestAgentSessionsNeverSuggestLinks(t *testing.T) {
	w := newWorkHarness(t)
	seedCommission(t, w.srv, "w-old", "Search index", w.repo)
	if _, err := w.srv.store.SavePlan("w-old", "1. index", "", "", store.PlanCurrent); err != nil {
		t.Fatal(err)
	}
	f := useSuggester(w.srv, nil)
	for _, role := range []string{sessions.RoleManager, sessions.RoleWorker} {
		w.create(sessions.CreateRequest{Repo: w.repo, Tool: "claude", Model: "opus", Name: role, Mode: "chat", Role: role, WorkID: "w-old", Prompt: "look at search"})
	}
	w.create(sessions.CreateRequest{Repo: w.repo, Tool: "claude", Model: "opus", Name: "no prompt", Mode: "chat"})
	w.create(sessions.CreateRequest{Repo: w.repo, Tool: "claude", Model: "opus", Name: "errand", Mode: "chat", Prompt: "look at search"})
	w.srv.triages.stop() // waits for every suggestion started
	calls := f.asked()
	if len(calls) != 1 || calls[0].subject != "errand\n\nlook at search" {
		t.Fatalf("only the errand with a prompt asks: %+v", calls)
	}
}

func TestNoSuggestionWithoutOtherWorkInTheProject(t *testing.T) {
	h := newLinkHarness(t)
	h.commission("w-new", "Search")
	h.errandIn("e-elsewhere", "Elsewhere", "other", gitRepo(t))
	f := useSuggester(h.srv, suggest(t, store.LinkRelatedTo))
	h.srv.suggestLinks(context.Background(), LinkItem{Kind: naming.LinkCommission, ID: "w-new", Repo: h.repo}, h.key(), "Search")
	if calls := f.asked(); len(calls) != 0 {
		t.Fatalf("nothing to compare with: no model call, got %+v", calls)
	}
	if es := linksSuggested(t, h.srv, "w-new"); len(es) != 0 {
		t.Fatalf("%+v", es)
	}
}

func TestSuggestionsSkipALinkedPairAndALoop(t *testing.T) {
	h := newLinkHarness(t)
	a := h.commission("w-a", "New work")
	b, c := h.commission("w-b", "Builds on c"), h.commission("w-c", "Builds on a")
	paired, fresh := h.errand("e-p", "Already paired"), h.errand("e-f", "Fresh")
	h.link(b, c, store.LinkBuildsOn)
	h.link(c, a, store.LinkBuildsOn)
	h.link(paired, a, store.LinkRelatedTo)
	f := useSuggester(h.srv, suggest(t, store.LinkBuildsOn, "Builds on c", "Already paired", "Fresh"))
	h.srv.suggestLinks(context.Background(), LinkItem{Kind: naming.LinkCommission, ID: a, Repo: h.repo}, h.key(), "New work")
	if len(f.asked()) != 1 {
		t.Fatal("the suggester was asked once")
	}
	var suggested []store.ItemLink
	for _, l := range storedLinks(t, h.srv, a) {
		if l.State == store.LinkSuggested {
			suggested = append(suggested, l)
		}
	}
	if len(suggested) != 1 || suggested[0].ToID != fresh {
		t.Fatalf("only the fresh pair is suggested (a builds on b would loop, the paired errand is linked): %+v", suggested)
	}
	es := linksSuggested(t, h.srv, a)
	if len(es) != 1 || es[0].Title != "Suggested related work: 1" || es[0].Data["failed"] != nil {
		t.Fatalf("%+v", es)
	}
}

func TestAFailedSuggestionIsRecordedInTheLedger(t *testing.T) {
	h := newLinkHarness(t)
	a := h.commission("w-a", "New work")
	h.commission("w-b", "Old work")
	useSuggester(h.srv, func([]naming.LinkCandidate) ([]naming.SuggestedLink, error) {
		return nil, errors.New("claude is not installed")
	})
	h.srv.suggestLinks(context.Background(), LinkItem{Kind: naming.LinkCommission, ID: a, Repo: h.repo}, h.key(), "New work")
	if ls := storedLinks(t, h.srv, a); len(ls) != 0 {
		t.Fatalf("%+v", ls)
	}
	es := linksSuggested(t, h.srv, a)
	if len(es) != 1 || es[0].Title != "Could not suggest related work" || es[0].Data["failed"] != true || es[0].Data["error"] != "claude is not installed" {
		t.Fatalf("%+v", es)
	}
	if ids, ok := es[0].Data["links"].([]any); !ok || len(ids) != 0 {
		t.Fatalf("links is an empty list: %+v", es[0].Data)
	}
}

func TestASuggestionOfNoCandidateFails(t *testing.T) {
	h := newLinkHarness(t)
	a := h.commission("w-a", "New work")
	h.commission("w-b", "Old work")
	useSuggester(h.srv, func([]naming.LinkCandidate) ([]naming.SuggestedLink, error) {
		return []naming.SuggestedLink{{Match: "C9", Kind: store.LinkRelatedTo, Reason: "made up"}}, nil
	})
	h.srv.suggestLinks(context.Background(), LinkItem{Kind: naming.LinkCommission, ID: a, Repo: h.repo}, h.key(), "New work")
	if ls := storedLinks(t, h.srv, a); len(ls) != 0 {
		t.Fatalf("%+v", ls)
	}
	es := linksSuggested(t, h.srv, a)
	if len(es) != 1 || es[0].Data["failed"] != true || es[0].Data["error"] != `the model named "C9", which is not a candidate` {
		t.Fatalf("%+v", es)
	}
}

// An errand has no ledger: a failed suggestion for one writes nothing.
func TestAFailedSuggestionForAnErrandWritesNothing(t *testing.T) {
	h := newLinkHarness(t)
	old := h.commission("w-old", "Old work")
	e := h.errand("e-new", "New errand")
	f := useSuggester(h.srv, func([]naming.LinkCandidate) ([]naming.SuggestedLink, error) {
		return nil, errors.New("claude is not installed")
	})
	h.srv.suggestLinks(context.Background(), LinkItem{Kind: naming.LinkErrand, ID: e, Repo: "proj"}, repoKey{name: "proj", path: canonPath(h.repo)}, "New errand")
	if len(f.asked()) != 1 {
		t.Fatal("the suggester was asked")
	}
	if ls, err := h.srv.store.ListLinks(); err != nil || len(ls) != 0 {
		t.Fatalf("%+v %v", ls, err)
	}
	if es := linksSuggested(t, h.srv, old); len(es) != 0 {
		t.Fatalf("%+v", es)
	}
}

func TestNoRelatedWorkIsRecordedInTheLedger(t *testing.T) {
	h := newLinkHarness(t)
	a := h.commission("w-a", "New work")
	h.commission("w-b", "Old work")
	useSuggester(h.srv, nil)
	h.srv.suggestLinks(context.Background(), LinkItem{Kind: naming.LinkCommission, ID: a, Repo: h.repo}, h.key(), "New work")
	if es := linksSuggested(t, h.srv, a); len(es) != 1 || es[0].Title != "No related work found" || es[0].Data["failed"] != nil {
		t.Fatalf("%+v", es)
	}
}

func TestOnlyAnErrandWithAPromptSuggestsLinks(t *testing.T) {
	cases := []struct {
		rec    store.Session
		prompt string
		want   bool
	}{
		{store.Session{}, "look", true},
		{store.Session{Role: sessions.RoleQuick}, "look", true},
		{store.Session{}, "  ", false},
		{store.Session{Role: sessions.RoleManager, WorkID: "w"}, "look", false},
		{store.Session{Role: sessions.RoleWorker, WorkID: "w"}, "look", false},
		{store.Session{Role: sessions.RoleReviewer, WorkID: "w"}, "look", false},
		{store.Session{Role: sessions.RoleReviewer}, "look", false},
		{store.Session{WorkID: "w"}, "look", false},
	}
	for _, c := range cases {
		if got := suggestsLinks(c.rec, c.prompt); got != c.want {
			t.Errorf("%+v %q: %v, want %v", c.rec, c.prompt, got, c.want)
		}
	}
}

// A quit cuts the suggestion short: nothing is written, and it is not redone.
func TestASuggestionCutShortWritesNothing(t *testing.T) {
	h := newLinkHarness(t)
	a := h.commission("w-a", "New work")
	h.commission("w-b", "Old work")
	f := useSuggester(h.srv, suggest(t, store.LinkRelatedTo, "Old work"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h.srv.suggestLinks(ctx, LinkItem{Kind: naming.LinkCommission, ID: a, Repo: h.repo}, h.key(), "New work")
	if len(f.asked()) != 1 {
		t.Fatal("the suggester was asked")
	}
	if ls := storedLinks(t, h.srv, a); len(ls) != 0 {
		t.Fatalf("%+v", ls)
	}
	if es := linksSuggested(t, h.srv, a); len(es) != 0 {
		t.Fatalf("%+v", es)
	}
}

func TestWorkLinksForRelatedWork(t *testing.T) {
	h := newLinkHarness(t)
	a := h.commission("w-a", "Search")
	b := h.commission("w-b", "Faster search")
	e := h.errand("e-c", "Search box")
	if _, err := h.srv.store.SavePlan(b, "1. cache\n2. index", "", "", store.PlanCurrent); err != nil {
		t.Fatal(err)
	}
	h.link(b, a, store.LinkBuildsOn)
	h.suggested("l-s", e, naming.LinkErrand, a, naming.LinkCommission)
	h.errand("e-gone", "Gone")
	h.link("e-gone", a, store.LinkRelatedTo)
	if err := h.srv.store.DeleteSession("e-gone"); err != nil {
		t.Fatal(err)
	}

	wa, _ := h.srv.store.GetWork(a)
	got, err := h.srv.workLinks(wa)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]int{}
	for i, l := range got {
		byID[l.ItemID] = i
	}
	if len(got) != 2 {
		t.Fatalf("the gone errand is left out: %+v", got)
	}
	built := got[byID[b]]
	if built.Direction != "built_on_by" || built.ItemKind != naming.LinkCommission || built.Title != "Faster search" || built.Summary != "Do Faster search" ||
		built.PlanExcerpt != "1. cache\n2. index" || built.State != store.LinkConfirmed {
		t.Fatalf("%+v", built)
	}
	rel := got[byID[e]]
	if rel.Direction != "related_to" || rel.ItemKind != naming.LinkErrand || rel.State != store.LinkSuggested || rel.PlanExcerpt != "" || rel.LinkID != "l-s" {
		t.Fatalf("%+v", rel)
	}

	wb, _ := h.srv.store.GetWork(b)
	fromB, err := h.srv.workLinks(wb)
	if err != nil || len(fromB) != 1 || fromB[0].Direction != "builds_on" || fromB[0].ItemID != a {
		t.Fatalf("from the other side: %+v %v", fromB, err)
	}
}
