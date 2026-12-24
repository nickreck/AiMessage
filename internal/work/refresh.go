package work

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nickreck/guild/internal/store"
)

// RefreshResult is what a workspace refresh did.
type RefreshResult struct {
	// SHA is the commit now checked out; Ref what was asked for; Path the manager's scratch tree.
	SHA, Ref, Path string
}

// MirrorOwnerToWorker records what the owner typed into the worker's own chat as a directive to the
// manager ("The owner told the worker: ..."), delivered like any other entry, so the manager stays
// aligned with the person steering the worker. The caller only mirrors the owner's own messages.
func (s *Service) MirrorOwnerToWorker(workID, workerSession, text string, attachments int) (store.WorkEntry, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return store.WorkEntry{}, err
	}
	data := map[string]any{"mirrored": true, "worker_session": workerSession}
	if w.WorkerSession != workerSession {
		p, ok, _ := s.Store.PieceBySession(workID, workerSession)
		if !ok {
			return store.WorkEntry{}, nil // not this work item's worker (a session started from the plan)
		}
		data["piece"] = p.ID
	}
	if text == "" && attachments == 0 {
		return store.WorkEntry{}, nil
	}
	body := "The owner told the worker: " + text
	if attachments > 0 {
		body += fmt.Sprintf("\n(with %d attachment(s))", attachments)
	}
	e, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindDirective, FromRole: RoleOwner, ToRole: RoleManager,
		Title: "Owner message to the worker", Body: body, Data: data})
	if err != nil {
		return e, err
	}
	s.changed(workID)
	s.wake(workID)
	return e, nil
}

// refreshWorkspace is the manager's refresh_workspace tool. The daemon runs the git commands (the
// manager never does): the worker's branch tip, or ref, is checked out detached into the manager's
// scratch tree after forcing it clean, so tests can run against the worker's committed work.
func (s *Service) refreshWorkspace(workID string, args map[string]any, idem string) (any, error) {
	w, err := s.open(workID)
	if err != nil {
		return nil, err
	}
	if s.Refresh == nil {
		return nil, errors.New("refreshing the workspace is not available")
	}
	ref, repo := str(args, "ref"), str(args, "repo")
	if id := str(args, "piece"); id != "" && ref == "" {
		_, row, err := s.pieceOf(w, id)
		if err != nil {
			return nil, err
		}
		if row.Branch == "" {
			return nil, fmt.Errorf("piece %q has no branch yet", id)
		}
		ref, repo = row.Branch, row.Repo
	}
	project, err := ProjectIndex(w, repo)
	if err != nil {
		return nil, err
	}
	if ref == "" && w.WorkerSession == "" && w.IntegrationBranch == "" {
		return nil, errors.New("there is no worker branch yet: pass ref")
	}
	res, err := s.Refresh(w, project, ref)
	if err != nil {
		return nil, err
	}
	s.note(w, store.WorkEntry{Kind: KindProgress, FromRole: RoleSystem, ToRole: RoleOwner, Title: "Manager workspace refreshed",
		Body: fmt.Sprintf("The manager's scratch tree now holds %s (%s).", res.SHA, firstNonEmpty(res.Ref, "the worker's branch tip")),
		Data: map[string]any{"refreshed": true, "sha": res.SHA, "ref": res.Ref}})
	s.changed(workID)
	return map[string]any{"status": "refreshed", "sha": res.SHA, "ref": res.Ref, "path": res.Path,
		"note": "Your working folder is now a detached checkout of that commit. Run tests and builds here; nothing you create survives the next refresh."}, nil
}

// ProjectIndex is the place in w.Repos() of the work item's project repo: 0 for its main one,
// also named by "". A repo the item does not change is an error that lists the ones it does.
func ProjectIndex(w store.Work, repo string) (int, error) {
	if repo == "" {
		return 0, nil
	}
	repos := w.Repos()
	names := make([]string, len(repos))
	for i, r := range repos {
		if r.Repo == repo {
			return i, nil
		}
		names[i] = r.Repo
	}
	return 0, fmt.Errorf("repo %q is not a project of this work: it changes %s", repo, strings.Join(names, ", "))
}
