package daemon

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/naming"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
)

// Bugs filed on their own (the start bar's Attach bug). The owner describes a bug and picks the
// project; the bug is saved at once with link_state pending. In the background the cheap model reads
// it against the project's recent commissions and errands and names the one it is a result of, or
// none; then the bug is triaged as usual. A bug linked to nothing stays on its own and is as usable
// as any other: it can be rated, closed and fixed.

// linkTimeout bounds the cheap model's linking of a bug.
const linkTimeout = 45 * time.Second

// maxLinkCandidates caps how many commissions, and how many errands, the model is shown.
const maxLinkCandidates = 25

// BugReportRequest is POST /v1/bugs: a bug the owner describes, in a project.
type BugReportRequest struct {
	Description string `json:"description"`
	// Repo is the project: a known repository's name or path.
	Repo string `json:"repo"`
}

// reportBug saves a bug the owner described in a project, replies at once with link_state pending,
// and links then triages it in the background.
func (s *Server) reportBug(w http.ResponseWriter, r *http.Request) {
	var req BugReportRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	desc, repo := strings.TrimSpace(req.Description), strings.TrimSpace(req.Repo)
	switch {
	case desc == "":
		writeErr(w, http.StatusBadRequest, "description is required")
		return
	case len([]rune(desc)) > maxBugText:
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("the description is longer than %d characters", maxBugText))
		return
	case repo == "":
		writeErr(w, http.StatusBadRequest, "repo is required")
		return
	}
	if _, err := s.repoPath(repo); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	b, err := s.store.FileBug(store.Bug{ID: id.New(), Repo: repo, Description: desc, Title: bugPlaceholder(desc),
		Source: store.BugSourceOwner, LinkState: store.LinkStatePending})
	if err != nil {
		bugErr(w, err)
		return
	}
	s.triages.run(func(ctx context.Context) { s.linkAndTriage(ctx, b) })
	s.bugsChanged(b)
	s.replyBug(w, b)
}

// linkAndTriage links a bug whose link is pending, then triages it against what it was linked to.
// A quit (ctx cancelled) cuts it short without writing anything; the daemon's next start does it.
func (s *Server) linkAndTriage(ctx context.Context, b store.Bug) {
	b, ok := s.linkBug(ctx, b)
	if !ok || b.TriageState != store.TriageStatePending {
		return
	}
	feature, err := s.bugFeature(b)
	if err != nil {
		slog.Warn("bugs: the work a bug was linked to", "bug", b.ID, "err", err)
		return
	}
	s.triageBug(ctx, b, feature)
}

// linkTarget is what a candidate's ref stands for: a commission or an errand.
type linkTarget struct {
	work   *store.Work
	errand *store.Session
}

// linkBug asks the cheap model which commission or errand of the bug's project the bug came from and
// records the answer. It returns the bug as it is afterwards, and false when ctx ended first (nothing
// was written).
func (s *Server) linkBug(ctx context.Context, b store.Bug) (store.Bug, bool) {
	cands, targets, lerr := s.linkCandidates(b.Repo)
	var l naming.Link
	if lerr == nil {
		l, lerr = naming.LinkBug(ctx, s.bin("claude"), triageReport(b), cands, linkTimeout)
	}
	if ctx.Err() != nil {
		return b, false
	}
	return s.recordLink(b, l, lerr, targets), true
}

// recordLink writes what linking found, with one linked event, while the bug's link is still pending:
// the commission (with what the feature was, and the commission's ledger pointing at the bug) or the
// errand (with its pull request), none, or failed with the error. It returns the bug as stored.
func (s *Server) recordLink(b store.Bug, l naming.Link, lerr error, targets map[string]linkTarget) store.Bug {
	var tgt linkTarget
	if lerr == nil && l.Match != naming.LinkNone {
		var ok bool
		if tgt, ok = targets[l.Match]; !ok { // ParseLink accepts only refs it was given
			lerr = fmt.Errorf("the model named %q, which is not a candidate", l.Match)
		}
	}
	var feature store.Bug // what the feature was, for a commission
	if tgt.work != nil {
		if err := s.copyFeature(*tgt.work, &feature); err != nil {
			lerr, tgt = fmt.Errorf("reading the commission it came from: %w", err), linkTarget{}
		}
	}
	data := map[string]any{"model": naming.CheapModel}
	state := store.LinkStateNone
	switch {
	case lerr != nil:
		state, data["failed"], data["error"] = store.LinkStateFailed, true, lerr.Error()
	case tgt.work != nil:
		state, data["work_id"], data["reason"] = store.LinkStateLinked, tgt.work.ID, l.Reason
	case tgt.errand != nil:
		state, data["session_id"], data["reason"] = store.LinkStateLinked, tgt.errand.ID, l.Reason
	default:
		data["none"], data["reason"] = true, l.Reason
	}
	linked := []store.BugNote{{Kind: store.BugEventLinked, Data: data}}
	got, err := s.store.UpdateBug(b.ID, func(x *store.Bug) ([]store.BugNote, error) {
		if x.LinkState != store.LinkStatePending {
			return nil, errBugConflict // linked meanwhile
		}
		x.LinkState, x.LinkModel = state, naming.CheapModel
		if lerr == nil {
			x.LinkReason = l.Reason
		}
		if w := tgt.work; w != nil {
			x.WorkID = w.ID
			x.FeatureMergedAt, x.FeaturePRNumber, x.FeaturePRURL = feature.FeatureMergedAt, feature.FeaturePRNumber, feature.FeaturePRURL
			x.FeatureChangedLines, x.FeatureCostMicros = feature.FeatureChangedLines, feature.FeatureCostMicros
		}
		if e := tgt.errand; e != nil {
			x.SessionID = e.ID
			if e.PRNumber > 0 {
				x.FeaturePRNumber, x.FeaturePRURL = e.PRNumber, e.PRURL
			}
		}
		return linked, nil
	})
	if errors.Is(err, errBugConflict) {
		if now, gerr := s.store.GetBug(b.ID); gerr == nil {
			return now
		}
		return b
	}
	if err != nil {
		slog.Warn("bugs: recording what a bug was linked to", "bug", b.ID, "err", err)
		return b
	}
	if got.WorkID != "" {
		s.pointLedgerAt(got, store.BugEventFiled, "A bug was filed: "+got.Title, store.Excerpt(got.Description, 500),
			map[string]any{"linked_by": naming.CheapModel})
	}
	s.bugsChanged(got)
	return got
}

// linkCandidates are the commissions and errands of repo a bug may be a result of: see
// linkCandidatesExcept.
func (s *Server) linkCandidates(repo string) ([]naming.LinkCandidate, map[string]linkTarget, error) {
	return s.linkCandidatesExcept(s.workRepoKey(store.Work{Repo: repo}), "")
}

// linkCandidatesExcept are the commissions and errands of the project key a bug may be a result of,
// or a new item may link to, newest first, leaving out the item exclude (none when ""), at most
// maxLinkCandidates of each, with the target each ref stands for. Commissions are labelled C1,
// C2, …; errands (sessions of no commission that are not a commission's agents) E1, E2, ….
func (s *Server) linkCandidatesExcept(key repoKey, exclude string) ([]naming.LinkCandidate, map[string]linkTarget, error) {
	items, err := s.store.ListWork(true)
	if err != nil {
		return nil, nil, fmt.Errorf("reading the commissions: %w", err)
	}
	var works []store.Work
	for _, wk := range items {
		if wk.ID != exclude && s.workRepoKey(wk).matches(key) {
			works = append(works, wk)
		}
	}
	slices.SortStableFunc(works, func(a, b store.Work) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	var errands []store.Session
	for _, closed := range []bool{false, true} {
		recs, err := s.store.ListSessions(closed)
		if err != nil {
			return nil, nil, fmt.Errorf("reading the errands: %w", err)
		}
		for _, rec := range recs {
			if rec.ID != exclude && linkableErrand(rec) && key.matches(repoKey{name: rec.Repo, path: canonPath(rec.RepoPath)}) {
				errands = append(errands, rec)
			}
		}
	}
	slices.SortStableFunc(errands, func(a, b store.Session) int {
		return cmp.Or(b.StartedAt.Compare(a.StartedAt), strings.Compare(a.ID, b.ID))
	})
	cands := []naming.LinkCandidate{}
	targets := map[string]linkTarget{}
	for i, wk := range works[:min(len(works), maxLinkCandidates)] {
		ref := fmt.Sprintf("C%d", i+1)
		cands = append(cands, naming.LinkCandidate{Ref: ref, Kind: naming.LinkCommission, Title: wk.Title,
			Summary: wk.Objective, Status: wk.Phase, When: wk.UpdatedAt})
		targets[ref] = linkTarget{work: &wk}
	}
	for i, rec := range errands[:min(len(errands), maxLinkCandidates)] {
		ref := fmt.Sprintf("E%d", i+1)
		when := rec.StateAt
		if when.IsZero() {
			when = rec.StartedAt
		}
		cands = append(cands, naming.LinkCandidate{Ref: ref, Kind: naming.LinkErrand, Title: rec.Name,
			Summary: rec.Prompt, Status: errandStatus(rec), When: when})
		targets[ref] = linkTarget{errand: &rec}
	}
	return cands, targets, nil
}

// linkableErrand reports whether a session is an errand a bug can be linked to: it belongs to no
// commission and is not one of a commission's agents.
func linkableErrand(rec store.Session) bool {
	if rec.WorkID != "" {
		return false
	}
	switch rec.Role {
	case sessions.RoleManager, sessions.RoleWorker, sessions.RoleReviewer:
		return false
	}
	return true
}

// errandStatus is an errand's status for the model: open or closed, with its pull request's state.
func errandStatus(rec store.Session) string {
	st := "open"
	if rec.Closed {
		st = "closed"
	}
	if rec.PRNumber > 0 && rec.PRState != "" {
		st += ", pull request " + strings.ToLower(rec.PRState)
	}
	return st
}

// bugFeature is what the work a bug was found in was asked to do, for triage: the commission's
// objective or the errand's prompt; "" for a bug of neither, or of an errand that no longer exists.
func (s *Server) bugFeature(b store.Bug) (string, error) {
	switch {
	case b.WorkID != "":
		wk, err := s.store.GetWork(b.WorkID)
		if err != nil {
			return "", err
		}
		return wk.Objective, nil
	case b.SessionID != "":
		rec, err := s.store.GetSession(b.SessionID)
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		return rec.Prompt, nil
	}
	return "", nil
}

// bugOrigin is where a bug's fix starts from: the repo and base branch, and the commission or errand
// the bug was found in (nil when it has none, or its errand no longer exists).
type bugOrigin struct {
	repo, base string
	work       *store.Work
	errand     *store.Session
}

func (s *Server) bugOrigin(b store.Bug) (bugOrigin, error) {
	o := bugOrigin{repo: b.Repo}
	if b.WorkID != "" {
		wk, err := s.store.GetWork(b.WorkID)
		if err != nil {
			return o, err
		}
		o.work, o.repo, o.base = &wk, wk.Repo, wk.Base
	}
	if b.SessionID != "" {
		rec, err := s.store.GetSession(b.SessionID)
		switch {
		case err == nil:
			o.errand, o.base = &rec, rec.BaseBranch
		case !errors.Is(err, sql.ErrNoRows):
			return o, fmt.Errorf("reading the errand the bug was found in: %w", err)
		}
	}
	return o, nil
}
