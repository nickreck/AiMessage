package daemon

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nickreck/aimessage/internal/gitx"
	"github.com/nickreck/aimessage/internal/readonly"
	"github.com/nickreck/aimessage/internal/sessions"
	"github.com/nickreck/aimessage/internal/store"
	"github.com/nickreck/aimessage/internal/work"
)

// refreshWorkspace is the daemon side of the manager's refresh_workspace tool: it checks the
// worker's branch tip (or ref) out into the manager's scratch tree, detached, after forcing the
// tree clean, then takes a new tripwire baseline so the checkout is not reported as a violation.
// The agent never runs the git commands. It refuses while the tripwire sees an unreported change.
func (s *Server) refreshWorkspace(w store.Work, ref string) (work.RefreshResult, error) {
	mgr, err := s.store.GetSession(w.ManagerSession)
	if err != nil {
		return work.RefreshResult{}, err
	}
	return s.refreshSession(mgr, "the manager", ref, func() (string, error) {
		if w.IntegrationBranch != "" { // built by pieces: the integrated result is what the planner verifies
			if sha := gitx.BranchTip(mgr.RepoPath, w.IntegrationBranch); sha != "" {
				return sha, nil
			}
			return "", errors.New("the integration branch does not exist yet")
		}
		wk, err := s.store.GetSession(w.WorkerSession)
		if err != nil {
			return "", errors.New("there is no worker branch yet: pass ref")
		}
		if sha := gitx.BranchTip(wk.RepoPath, wk.Branch); sha != "" {
			return sha, nil
		}
		return gitx.Head(wk.Worktree)
	})
}

// refreshSession checks ref out into a read-only session's scratch tree (the manager's or a
// reviewer's), under the tripwire's tree lock so it does not look while HEAD is moving. tip is what
// an empty ref means.
func (s *Server) refreshSession(sess store.Session, who, ref string, tip func() (string, error)) (work.RefreshResult, error) {
	dir := sessions.Workdir(sess)
	if !sessions.IsScratch(sess) || dir == "" {
		return work.RefreshResult{}, fmt.Errorf("%s has no scratch tree to refresh", who)
	}
	if s.tw != nil {
		defer s.tw.lockTree(sess.ID)() // the tripwire must not look while HEAD is moving
	}
	return refreshScratch(dir, sess.ID, ref, tip)
}

// refreshScratch does the git work of a refresh in the scratch tree dir of session id.
func refreshScratch(dir, id, ref string, workerTip func() (string, error)) (work.RefreshResult, error) {
	if base, ok := readonly.LoadBaseline(id); ok {
		if what, err := readonly.Violation(dir, base); err != nil {
			return work.RefreshResult{}, err
		} else if what != "" {
			return work.RefreshResult{}, fmt.Errorf("the scratch tree has an unreported change (%s): the tripwire resets it and tells the owner first; refresh after that", what)
		}
	}
	var sha string
	if ref == "" {
		tip, err := workerTip()
		if err != nil {
			return work.RefreshResult{}, err
		}
		sha = tip
	} else {
		if strings.HasPrefix(ref, "-") {
			return work.RefreshResult{}, fmt.Errorf("%q is not a commit or branch", ref)
		}
		out, err := gitx.Run(dir, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
		if err != nil {
			return work.RefreshResult{}, fmt.Errorf("%q is not a commit or branch of this repository", ref)
		}
		sha = out
	}
	if err := gitx.ResetScratch(dir, sha); err != nil { // forced clean, detached
		return work.RefreshResult{}, err
	}
	b, err := readonly.TakeBaseline(dir)
	if err != nil {
		return work.RefreshResult{}, err
	}
	if err := readonly.SaveBaseline(id, b); err != nil {
		return work.RefreshResult{}, err
	}
	return work.RefreshResult{SHA: sha, Ref: ref, Path: dir}, nil
}
