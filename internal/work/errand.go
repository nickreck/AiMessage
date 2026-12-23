package work

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nickreck/guild/internal/store"
)

// errandKind is data.kind of the approval request the master raises to start an errand.
const errandKind = "errand"

// requestErrand is the master's request_errand tool: a card in front of the owner asking whether
// to start an errand (one agent, working at once) for side work. Nothing starts until the owner
// approves, and the call returns at once.
func (s *Service) requestErrand(workID string, args map[string]any, idem string) (any, error) {
	w, err := s.open(workID)
	if err != nil {
		return nil, err
	}
	prompt, reason := strings.TrimSpace(str(args, "prompt")), strings.TrimSpace(str(args, "reason"))
	if prompt == "" || reason == "" {
		return nil, errors.New("prompt (what the errand does) and reason (why it is worth the owner's money) are required")
	}
	title := strings.TrimSpace(str(args, "title"))
	if title == "" {
		title = store.Excerpt(prompt, 60)
	}
	// "version" is -1 so the plan and cost cap decisions, which look a request up by version, never
	// mistake this request for theirs.
	e, created, err := s.appendEntry(w, store.WorkEntry{Kind: KindApprovalRequest, FromRole: RoleManager, ToRole: RoleOwner,
		Title: "Start an errand: " + title, Body: reason,
		Data:    map[string]any{"kind": errandKind, "version": -1, "title": title, "prompt": prompt, "reason": reason},
		IdemKey: key(workID, idem, "")})
	if err != nil {
		return nil, err
	}
	if created {
		s.changed(workID)
	}
	return map[string]any{"status": "asked", "request": e.ID, "note": "The owner is asked whether to start this errand; this returns at once. Their decision arrives later as a message naming request #" + fmt.Sprint(e.ID) + ". Carry on with work that does not depend on it."}, nil
}

// DecideErrand settles the master's errand request: approving starts the errand through StartErrand
// and tells the master which session runs it, declining tells the master why (reason may be empty).
// A request that is not open, or not an errand request of this work item, is a conflict. If the
// errand cannot be started the request stays open and the error is returned.
func (s *Service) DecideErrand(workID string, requestID int64, approve bool, reason string) (store.Work, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return w, err
	}
	var req *store.WorkEntry
	items, _ := s.Store.OwnerItems(workID)
	for i := range items {
		if items[i].ID == requestID && items[i].Kind == KindApprovalRequest && items[i].Data["kind"] == errandKind {
			req = &items[i]
		}
	}
	if req == nil {
		return w, conflict("there is no open errand request #%d", requestID)
	}
	title, _ := req.Data["title"].(string)
	prompt, _ := req.Data["prompt"].(string)
	data := map[string]any{"approved": approve, "kind": errandKind, "request": requestID}
	var body string
	if approve {
		if s.StartErrand == nil {
			return w, errors.New("errands cannot be started here")
		}
		session, err := s.StartErrand(w, title, prompt)
		if err != nil {
			return w, err
		}
		data["session"] = session
		body = fmt.Sprintf("The owner approved the errand %q. It runs as session %s, on its own: you do not supervise it, and it is linked to this commission.", title, session)
	} else {
		reason = strings.TrimSpace(reason)
		data["reason"] = reason
		body = fmt.Sprintf("The owner declined the errand %q.", title)
		if reason != "" {
			body += " Their reason: " + reason
		}
	}
	if _, err := s.Store.ResolveEntry(req.ID, s.now()); err != nil {
		return w, err
	}
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindApproval, FromRole: RoleOwner, ToRole: RoleManager, ReplyTo: req.ID,
		Title: "errand " + title, Body: body, Data: data, IdemKey: fmt.Sprintf("approval:%d", req.ID)}); err != nil {
		return w, err
	}
	s.changed(workID)
	s.wake(workID)
	return w, nil
}
