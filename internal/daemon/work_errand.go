package daemon

import (
	"fmt"
	"net/http"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/naming"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
)

// WorkErrandDecision is POST /v1/work/{id}/errand-requests/{entry}: the owner's answer to the master's
// request to start an errand. Reason is for a decline.
type WorkErrandDecision struct {
	Approve bool   `json:"approve"`
	Reason  string `json:"reason,omitempty"`
}

func (s *Server) workErrandDecide(w http.ResponseWriter, r *http.Request) {
	var req WorkErrandDecision
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	var entry int64
	if _, err := fmt.Sscan(r.PathValue("entry"), &entry); err != nil || entry <= 0 {
		writeErr(w, http.StatusBadRequest, "entry must be the id of the errand request")
		return
	}
	_, err := s.workSvc().DecideErrand(id, entry, req.Approve, req.Reason)
	s.replyWork(w, id, err)
}

// startWorkErrand starts the errand the owner approved for a commission: a quick session in its
// repo and on its base branch, on the worker model, linked to the commission as related work. It is
// no agent of the commission (it has no work id), so it is listed as an errand of its own.
func (s *Server) startWorkErrand(wk store.Work, title, prompt string) (string, error) {
	row, err := s.startSession(sessions.CreateRequest{Name: title, Repo: wk.Repo, Base: wk.Base, Tool: agents.Claude,
		Model: firstNonEmptyStr(configOf(s.store).WorkWorkerModel), Role: sessions.RoleQuick, Prompt: prompt})
	if err != nil {
		return "", fmt.Errorf("starting the errand: %w", err)
	}
	l, err := s.store.AddLink(store.ItemLink{ID: id.New(), Kind: store.LinkRelatedTo, FromKind: naming.LinkErrand, FromID: row.ID, ToKind: naming.LinkCommission, ToID: wk.ID,
		State: store.LinkConfirmed, Source: store.LinkSourceOwner})
	if err != nil {
		return row.ID, nil // the errand runs; only its link is missing
	}
	s.linksChanged(l)
	return row.ID, nil
}
