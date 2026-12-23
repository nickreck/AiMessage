package daemon

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/naming"
	"github.com/nickreck/guild/internal/store"
)

// Links between work items: a commission or an errand that builds on another, or relates to it. The
// owner makes them, or keeps the ones the cheap model suggested. A builds_on link has a direction, so
// no loop of them is allowed; a pair of items has at most one link.

var (
	errNotLinkable = errors.New("only a commission or an errand can be linked")
	errNoItem      = errors.New("no such commission or errand")
	errLinkLoop    = errors.New("that would make a loop of builds-on links")
)

// LinkItem is one end of a link: a commission or an errand, with what the app shows of it.
type LinkItem struct {
	// Kind is commission or errand.
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Title  string `json:"title"`
	Repo   string `json:"repo"`
	Status string `json:"status"`
	Closed bool   `json:"closed"`
	// PRNumber and PRURL are the item's pull request, when it has one.
	PRNumber int    `json:"pr_number,omitempty"`
	PRURL    string `json:"pr_url,omitempty"`
}

// LinkView is a link with both of its ends.
type LinkView struct {
	store.ItemLink
	From LinkItem `json:"from"`
	To   LinkItem `json:"to"`
}

// LinkList is GET /v1/links: the links of one item, newest first.
type LinkList struct {
	Links []LinkView `json:"links"`
}

// LinkGraph is GET /v1/links/graph: every link with an end in a project, and the items at its ends.
type LinkGraph struct {
	Items []LinkItem `json:"items"`
	Links []LinkView `json:"links"`
}

// LinkCreateRequest is POST /v1/links: the owner links From to To; for builds_on, From builds on To.
type LinkCreateRequest struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Kind is builds_on or related_to.
	Kind string `json:"kind"`
}

// linkItem finds the commission or errand with the given id.
func (s *Server) linkItem(itemID string) (LinkItem, error) {
	it, _, err := s.linkItemWithSummary(itemID)
	return it, err
}

// linkItemWithSummary is linkItem that also returns what the item was asked to do: a commission's
// objective or an errand's prompt.
func (s *Server) linkItemWithSummary(itemID string) (LinkItem, string, error) {
	wk, err := s.store.GetWork(itemID)
	if err == nil {
		it := LinkItem{Kind: naming.LinkCommission, ID: wk.ID, Title: wk.Title, Repo: wk.Repo, Status: wk.Phase, Closed: wk.Closed}
		if d, ok := s.workPRDeliverable(wk.ID); ok {
			it.PRNumber, it.PRURL = d.Number, d.URL
		}
		return it, wk.Objective, nil
	}
	if !errors.Is(err, store.ErrNoWork) {
		return LinkItem{}, "", fmt.Errorf("reading commission %s: %w", itemID, err)
	}
	rec, err := s.store.GetSession(itemID)
	if errors.Is(err, sql.ErrNoRows) {
		return LinkItem{}, "", errNoItem
	}
	if err != nil {
		return LinkItem{}, "", fmt.Errorf("reading session %s: %w", itemID, err)
	}
	if !linkableErrand(rec) {
		return LinkItem{}, "", errNotLinkable
	}
	return LinkItem{Kind: naming.LinkErrand, ID: rec.ID, Title: rec.Name, Repo: rec.Repo, Status: errandStatus(rec), Closed: rec.Closed,
		PRNumber: rec.PRNumber, PRURL: rec.PRURL}, rec.Prompt, nil
}

// buildsOnCycle reports whether adding "from builds on to" would close a loop of builds_on links
// (suggested ones count). It walks the builds_on links from to, looking for from: O(items + links).
func buildsOnCycle(links []store.ItemLink, from, to string) bool {
	builtOn := map[string][]string{}
	for _, l := range links {
		if l.Kind == store.LinkBuildsOn {
			builtOn[l.FromID] = append(builtOn[l.FromID], l.ToID)
		}
	}
	seen := map[string]bool{to: true}
	stack := []string{to}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == from {
			return true
		}
		for _, next := range builtOn[cur] {
			if !seen[next] {
				seen[next] = true
				stack = append(stack, next)
			}
		}
	}
	return false
}

// linkViews joins each link to its two ends. Every item is read once; a link with an end that no
// longer exists is left out. The items it did resolve are returned by id.
func (s *Server) linkViews(links []store.ItemLink) ([]LinkView, map[string]LinkItem, error) {
	items := map[string]LinkItem{}
	gone := map[string]bool{}
	resolve := func(itemID string) (LinkItem, bool, error) {
		if it, ok := items[itemID]; ok {
			return it, true, nil
		}
		if gone[itemID] {
			return LinkItem{}, false, nil
		}
		it, err := s.linkItem(itemID)
		switch {
		case errors.Is(err, errNoItem), errors.Is(err, errNotLinkable):
			gone[itemID] = true
			return LinkItem{}, false, nil
		case err != nil:
			return LinkItem{}, false, err
		}
		items[itemID] = it
		return it, true, nil
	}
	views := []LinkView{}
	for _, l := range links {
		from, okFrom, err := resolve(l.FromID)
		if err != nil {
			return nil, nil, err
		}
		to, okTo, err := resolve(l.ToID)
		if err != nil {
			return nil, nil, err
		}
		if !okFrom || !okTo {
			slog.Debug("links: left out a link whose item is gone", "link", l.ID, "from", l.FromID, "to", l.ToID)
			continue
		}
		views = append(views, LinkView{ItemLink: l, From: from, To: to})
	}
	return views, items, nil
}

// linkErr answers a failed link action.
func linkErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errNoItem), errors.Is(err, sql.ErrNoRows):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, errNotLinkable):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, store.ErrLinkExists), errors.Is(err, errLinkLoop):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

// linksChanged tells the app to reload the links of both ends, and refreshes a commission's page.
func (s *Server) linksChanged(l store.ItemLink) {
	s.bus.Publish(events.Event{Type: "links", Data: map[string]string{"id": l.ID, "from": l.FromID, "to": l.ToID}})
	if l.FromKind == naming.LinkCommission {
		s.workChanged(l.FromID)
	}
	if l.ToKind == naming.LinkCommission {
		s.workChanged(l.ToID)
	}
}

// replyLink answers with one link and its two ends.
func (s *Server) replyLink(w http.ResponseWriter, l store.ItemLink) {
	views, _, err := s.linkViews([]store.ItemLink{l})
	if err != nil {
		linkErr(w, err)
		return
	}
	if len(views) == 0 {
		linkErr(w, errNoItem)
		return
	}
	writeJSON(w, http.StatusOK, views[0])
}

func (s *Server) listLinks(w http.ResponseWriter, r *http.Request) {
	itemID := strings.TrimSpace(r.URL.Query().Get("item"))
	if itemID == "" {
		writeErr(w, http.StatusBadRequest, "item is required")
		return
	}
	if _, err := s.linkItem(itemID); err != nil {
		linkErr(w, err)
		return
	}
	links, err := s.store.LinksOf(itemID)
	if err != nil {
		linkErr(w, err)
		return
	}
	slices.Reverse(links) // the store lists oldest first
	views, _, err := s.linkViews(links)
	if err != nil {
		linkErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, LinkList{Links: views})
}

func (s *Server) linkGraph(w http.ResponseWriter, r *http.Request) {
	repo := strings.TrimSpace(r.URL.Query().Get("repo"))
	if repo == "" {
		writeErr(w, http.StatusBadRequest, "repo is required")
		return
	}
	if _, err := s.repoPath(repo); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	inRepo, err := s.projectItemIDs(s.workRepoKey(store.Work{Repo: repo}))
	if err != nil {
		linkErr(w, err)
		return
	}
	all, err := s.store.ListLinks()
	if err != nil {
		linkErr(w, err)
		return
	}
	var links []store.ItemLink
	for _, l := range all {
		if inRepo[l.FromID] || inRepo[l.ToID] {
			links = append(links, l)
		}
	}
	views, _, err := s.linkViews(links)
	if err != nil {
		linkErr(w, err)
		return
	}
	graph := LinkGraph{Items: []LinkItem{}, Links: views}
	listed := map[string]bool{}
	for _, v := range views {
		for _, it := range []LinkItem{v.From, v.To} {
			if !listed[it.ID] {
				listed[it.ID] = true
				graph.Items = append(graph.Items, it)
			}
		}
	}
	slices.SortFunc(graph.Items, func(a, b LinkItem) int {
		return cmp.Or(strings.Compare(a.Kind, b.Kind), strings.Compare(a.Title, b.Title), strings.Compare(a.ID, b.ID))
	})
	writeJSON(w, http.StatusOK, graph)
}

// projectItemIDs are the ids of the commissions and linkable errands of a project.
func (s *Server) projectItemIDs(key repoKey) (map[string]bool, error) {
	ids := map[string]bool{}
	works, err := s.store.ListWork(true)
	if err != nil {
		return nil, fmt.Errorf("reading the commissions: %w", err)
	}
	for _, wk := range works {
		if s.workRepoKey(wk).matches(key) {
			ids[wk.ID] = true
		}
	}
	for _, closed := range []bool{false, true} {
		recs, err := s.store.ListSessions(closed)
		if err != nil {
			return nil, fmt.Errorf("reading the errands: %w", err)
		}
		for _, rec := range recs {
			if linkableErrand(rec) && key.matches(repoKey{name: rec.Repo, path: canonPath(rec.RepoPath)}) {
				ids[rec.ID] = true
			}
		}
	}
	return ids, nil
}

func (s *Server) createLink(w http.ResponseWriter, r *http.Request) {
	var req LinkCreateRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	switch {
	case req.Kind != store.LinkBuildsOn && req.Kind != store.LinkRelatedTo:
		writeErr(w, http.StatusBadRequest, "kind must be builds_on or related_to")
		return
	case req.From == "" || req.To == "":
		writeErr(w, http.StatusBadRequest, "from and to are required")
		return
	case req.From == req.To:
		writeErr(w, http.StatusBadRequest, "an item cannot link to itself")
		return
	}
	from, err := s.linkItem(req.From)
	if err != nil {
		linkErr(w, err)
		return
	}
	to, err := s.linkItem(req.To)
	if err != nil {
		linkErr(w, err)
		return
	}
	if req.Kind == store.LinkBuildsOn {
		links, err := s.store.ListLinks()
		if err != nil {
			linkErr(w, err)
			return
		}
		if buildsOnCycle(links, from.ID, to.ID) {
			linkErr(w, errLinkLoop)
			return
		}
	}
	l, err := s.store.AddLink(store.ItemLink{ID: id.New(), Kind: req.Kind, FromKind: from.Kind, FromID: from.ID, ToKind: to.Kind, ToID: to.ID,
		State: store.LinkConfirmed, Source: store.LinkSourceOwner})
	if err != nil {
		linkErr(w, err)
		return
	}
	s.linksChanged(l)
	s.replyLink(w, l)
}

func (s *Server) confirmLink(w http.ResponseWriter, r *http.Request) {
	l, changed, err := s.store.ConfirmLink(r.PathValue("id"), time.Now())
	if err != nil {
		linkErr(w, err)
		return
	}
	if changed {
		s.linksChanged(l)
	}
	s.replyLink(w, l)
}

func (s *Server) deleteLink(w http.ResponseWriter, r *http.Request) {
	l, err := s.store.GetLink(r.PathValue("id"))
	if err != nil {
		linkErr(w, err)
		return
	}
	if err := s.store.DeleteLink(l.ID); err != nil {
		linkErr(w, err)
		return
	}
	s.linksChanged(l)
	w.WriteHeader(http.StatusNoContent)
}
