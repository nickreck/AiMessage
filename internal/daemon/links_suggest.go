package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/naming"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// When a commission or an errand is created, the cheap model reads it against the other commissions
// and errands of its project and suggests up to naming.MaxSuggestedLinks links, each with a reason.
// They are stored as suggested until the owner keeps or declines them. A suggestion cut short by a
// quit is not redone.

// suggestRelatedWithClaude is the related-work suggester the daemon runs with: Claude's cheapest model.
func (s *Server) suggestRelatedWithClaude(ctx context.Context, subject string, cands []naming.LinkCandidate) ([]naming.SuggestedLink, error) {
	return naming.SuggestRelated(ctx, s.bin("claude"), subject, cands, linkTimeout)
}

// suggestLinksSoon suggests, in the background, links for a new item of the project key, described
// by subject.
func (s *Server) suggestLinksSoon(item LinkItem, key repoKey, subject string) {
	if s.relatedSuggester == nil {
		return
	}
	s.triages.run(func(ctx context.Context) { s.suggestLinks(ctx, item, key, subject) })
}

// suggestsLinks reports whether a new session asks for suggested links: an errand (not a
// commission's agent) started with a prompt.
func suggestsLinks(rec store.Session, prompt string) bool {
	return linkableErrand(rec) && strings.TrimSpace(prompt) != ""
}

// suggestLinks asks the suggester which of the other items of the project key the new item links
// to, and stores each suggestion as a suggested link from the item. A project with nothing else in it
// asks nothing; a quit (ctx ended) writes nothing.
func (s *Server) suggestLinks(ctx context.Context, item LinkItem, key repoKey, subject string) {
	cands, targets, err := s.linkCandidatesExcept(key, item.ID)
	if err == nil && len(cands) == 0 {
		return
	}
	var suggested []naming.SuggestedLink
	if err == nil {
		suggested, err = s.relatedSuggester(ctx, subject, cands)
	}
	if ctx.Err() != nil {
		return
	}
	var added []string
	if err == nil {
		added, err = s.addSuggestedLinks(item, suggested, targets)
	}
	s.recordSuggestedLinks(item, added, err)
}

// addSuggestedLinks stores the suggestions as links from item to the targets their refs stand for,
// skipping a pair already linked and a builds_on link that would close a loop. It returns the ids of
// the links it added: O(links) to read them once, then O(links) per suggestion for the loop check.
func (s *Server) addSuggestedLinks(item LinkItem, suggested []naming.SuggestedLink, targets map[string]linkTarget) ([]string, error) {
	links, err := s.store.ListLinks()
	if err != nil {
		return nil, fmt.Errorf("reading the links: %w", err)
	}
	added := []string{}
	for _, sl := range suggested {
		tgt, ok := targets[sl.Match]
		if !ok { // ParseRelated accepts only refs it was given
			return added, fmt.Errorf("the model named %q, which is not a candidate", sl.Match)
		}
		toKind, toID := tgt.item()
		if sl.Kind == store.LinkBuildsOn && buildsOnCycle(links, item.ID, toID) {
			slog.Debug("links: skipped a suggestion that would make a loop", "item", item.ID, "to", toID)
			continue
		}
		l, err := s.store.AddLink(store.ItemLink{ID: id.New(), Kind: sl.Kind, FromKind: item.Kind, FromID: item.ID, ToKind: toKind, ToID: toID,
			State: store.LinkSuggested, Source: store.LinkSourceHaiku, Reason: sl.Reason, Model: naming.CheapModel})
		if errors.Is(err, store.ErrLinkExists) {
			slog.Debug("links: skipped a suggestion of a pair already linked", "item", item.ID, "to", toID)
			continue
		}
		if err != nil {
			return added, fmt.Errorf("saving a suggested link: %w", err)
		}
		links = append(links, l)
		added = append(added, l.ID)
		s.linksChanged(l)
	}
	return added, nil
}

// recordSuggestedLinks tells what the suggestion found: in a commission's ledger, or for an errand
// (which has none) in the log when it failed.
func (s *Server) recordSuggestedLinks(item LinkItem, added []string, err error) {
	if item.Kind != naming.LinkCommission {
		if err != nil {
			slog.Warn("links: suggesting related work for an errand", "errand", item.ID, "err", err)
		}
		return
	}
	if added == nil {
		added = []string{}
	}
	data := map[string]any{"model": naming.CheapModel, "links": added}
	title := fmt.Sprintf("Suggested related work: %d", len(added))
	switch {
	case err != nil:
		title, data["failed"], data["error"] = "Could not suggest related work", true, err.Error()
	case len(added) == 0:
		title = "No related work found"
	}
	if _, _, rerr := s.workSvc().Record(item.ID, store.WorkEntry{Kind: kindLinksSuggested, FromRole: work.RoleSystem, Title: title, Data: data}); rerr != nil {
		slog.Warn("links: recording the suggested related work", "work", item.ID, "err", rerr)
	}
}

// item is the kind and id of the commission or errand a candidate's ref stands for.
func (t linkTarget) item() (kind, itemID string) {
	if t.work != nil {
		return naming.LinkCommission, t.work.ID
	}
	return naming.LinkErrand, t.errand.ID
}
