package daemon

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/github"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/integrate"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/ship"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// The git side of work items that run a plan graph: the integration branch with the daemon's own
// worktree, builder sessions per piece, merges, and the one pull request.

// workRepoPath is the path of the repository a work item is about.
func (s *Server) workRepoPath(w store.Work) (string, error) { return s.repoPath(w.Repo) }

// repoPath is the checkout of a known repo, named by its name or path, or of any git repository path.
func (s *Server) repoPath(repo string) (string, error) {
	return s.repoPathIn(configOf(s.store), repo)
}

// repoPathIn is repoPath with the settings cfg already read.
func (s *Server) repoPathIn(cfg config.Config, repo string) (string, error) {
	for _, r := range sessions.Repos(cfg) {
		if r.Name == repo || r.Path == repo {
			return r.Path, nil
		}
	}
	if gitx.IsRepo(repo) {
		return gitx.Root(repo)
	}
	return "", fmt.Errorf("unknown repo %q", repo)
}

// integrationPlace is where a project's integration branch lives: the project (repo named as pieces
// name it, "" for the primary one), its checkout and the daemon's worktree of the branch there,
// whether or not that worktree exists yet.
func (s *Server) integrationPlace(w store.Work, repo string) (proj store.WorkRepo, path, dir string, err error) {
	if w.IntegrationBranch == "" {
		return proj, "", "", errors.New("this work item has no integration branch")
	}
	proj, ok := w.RepoNamed(repo)
	if !ok {
		return proj, "", "", fmt.Errorf("the work item does not change project %q", repo)
	}
	if path, err = s.repoPath(proj.Repo); err != nil {
		return proj, "", "", err
	}
	if proj.Repo != w.Repo { // by its name: two projects' folders may have one name
		return proj, path, integrate.Worktree(paths.Worktrees(), proj.Repo, w.IntegrationBranch), nil
	}
	if w.IntegrationWorktree != "" {
		return proj, path, w.IntegrationWorktree, nil
	}
	return proj, path, integrate.Worktree(paths.Worktrees(), gitx.Slug(baseName(path)), w.IntegrationBranch), nil
}

// integrationDir prepares (idempotently) and returns a project's integration worktree.
func (s *Server) integrationDir(w store.Work, repo string) (path, dir string, err error) {
	proj, path, dir, err := s.integrationPlace(w, repo)
	if err != nil {
		return "", "", err
	}
	return path, dir, integrate.Prepare(path, w.IntegrationBranch, proj.Base, dir)
}

func baseName(p string) string {
	p = strings.TrimRight(p, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func (a workAgents) PrepareIntegration(w store.Work, repo string) (string, error) {
	w.IntegrationWorktree = ""
	_, dir, err := a.srv.integrationDir(w, repo)
	return dir, err
}

// StartBuilder creates the builder session of a piece in its own worktree of the piece's project: a
// new branch cut from that project's integration branch as it is now, or an existing piece branch
// to continue on.
func (a workAgents) StartBuilder(w store.Work, spec work.BuilderSpec) (string, string, error) {
	proj, ok := w.RepoNamed(spec.Repo)
	if !ok {
		return "", "", fmt.Errorf("piece %s changes project %q, which the work item does not have", spec.Piece, spec.Repo)
	}
	req := sessions.CreateRequest{ID: spec.SessionID, Name: spec.Name, Repo: proj.Repo, Base: spec.Base, Tool: agents.Claude, Model: spec.Model, Effort: spec.Effort,
		Role: sessions.RoleWorker, WorkID: w.ID, Mode: sessions.ModeChat, Prompt: spec.Kickoff, Skills: spec.Skills}
	if spec.Branch != "" {
		req.Branch = spec.Branch
	}
	row, err := a.srv.startSession(req)
	if err != nil {
		return "", "", err
	}
	return row.Worktree, row.Branch, nil
}

// IsAncestor reports whether a merge commit is part of a project's integration branch.
func (a workAgents) IsAncestor(w store.Work, repo, sha string) (bool, error) {
	_, dir, err := a.srv.integrationDir(w, repo)
	if err != nil {
		return false, err
	}
	full, err := gitx.Run(dir, "rev-parse", "--verify", "--quiet", sha+"^{commit}")
	if err != nil || full == "" {
		return false, nil // the commit is not in the repository at all
	}
	base, err := gitx.Run(dir, "merge-base", full, "HEAD")
	if err != nil {
		return false, err
	}
	return base == full, nil
}

// SessionPlace is the worktree and branch a builder's session record holds.
func (a workAgents) SessionPlace(sessionID string) (string, string, bool) {
	rec, err := a.srv.store.GetSession(sessionID)
	if err != nil || rec.Branch == "" {
		return "", "", false
	}
	return rec.Worktree, rec.Branch, true
}

// StartReviewer creates a reviewer session: read-only, with a scratch worktree in each of
// spec.Repos that starts at the tip of spec.Ref there (the piece branch or the integration branch),
// and the work server for the reviewer role. With no project given it is in the primary one.
func (a workAgents) StartReviewer(w store.Work, spec work.ReviewerSpec) (string, error) {
	projects := make([]sessions.RepoRef, 0, len(spec.Repos))
	for _, repo := range spec.Repos {
		proj, ok := w.RepoNamed(repo)
		if !ok {
			return "", fmt.Errorf("the reviewer's project %q is not one the work item changes", repo)
		}
		projects = append(projects, sessions.RepoRef{Repo: proj.Repo, Base: spec.Ref})
	}
	if len(projects) == 0 {
		projects = append(projects, sessions.RepoRef{Repo: w.Repo, Base: spec.Ref})
	}
	row, err := a.srv.startSession(sessions.CreateRequest{ID: spec.SessionID, Name: spec.Name, Repo: projects[0].Repo, Base: spec.Ref, ExtraRepos: projects[1:], Tool: agents.Claude, Model: spec.Model, Effort: spec.Effort,
		Role: sessions.RoleReviewer, WorkID: w.ID, Policy: sessions.PolicyReadOnly, Mode: sessions.ModeChat, Prompt: spec.Kickoff, Skills: readOnlySkillIDs(configOf(a.srv.store), spec.Skills)})
	if err != nil {
		return "", err
	}
	return row.Worktree, nil
}

// RefreshReviewer checks ref out into every scratch tree of the reviewer, detached and clean, and
// returns the commit of its own.
func (a workAgents) RefreshReviewer(sessionID, ref string) (string, error) {
	rec, err := a.srv.store.GetSession(sessionID)
	if err != nil {
		return "", err
	}
	if ref == "" {
		return "", errors.New("a reviewer is refreshed to a branch or commit")
	}
	noRef := func() (string, error) { return "", errors.New("no ref") }
	var sha string
	for i := range sessions.Trees(rec) {
		res, err := a.srv.refreshTree(rec, i, "the reviewer", ref, noRef)
		if err != nil {
			return "", err
		}
		if i == 0 {
			sha = res.SHA
		}
	}
	return sha, nil
}

func (a workAgents) MergePiece(w store.Work, p store.WorkPiece, message string) (work.MergeOutcome, error) {
	if p.Branch == "" {
		return work.MergeOutcome{}, fmt.Errorf("piece %s has no branch", p.ID)
	}
	if p.SessionID != "" { // what the builder left uncommitted must not be lost in the merge
		if note, err := a.Salvage(p.SessionID); err != nil {
			slog.Warn("work: saving a builder's uncommitted work before its merge", "piece", p.ID, "err", err)
		} else if note != "" {
			slog.Info("work: "+note, "piece", p.ID)
		}
	}
	_, dir, err := a.srv.integrationDir(w, p.Repo)
	if err != nil {
		return work.MergeOutcome{}, err
	}
	res, err := integrate.Merge(dir, p.Branch, message)
	return work.MergeOutcome{SHA: res.SHA, Already: res.Already, Conflict: res.Conflict, Files: res.Files, Reset: res.Reset}, err
}

func (a workAgents) BranchSummary(w store.Work, project, branch string) string {
	_, repo, _, err := a.srv.integrationPlace(w, project)
	if err != nil || gitx.BranchTip(repo, branch) == "" {
		return ""
	}
	base := w.IntegrationBranch
	if base == "" || gitx.BranchTip(repo, base) == "" {
		base = "HEAD"
	}
	var b strings.Builder
	if out, err := gitx.Run(repo, "log", "--oneline", "-30", base+".."+branch); err == nil && out != "" {
		b.WriteString("Commits on the branch:\n" + out + "\n")
	}
	if out, err := gitx.Run(repo, "diff", "--stat", base+"..."+branch); err == nil && out != "" {
		b.WriteString("Changes against " + base + ":\n" + out + "\n")
	}
	return b.String()
}

// Salvage commits what a builder left uncommitted in its worktree to its branch.
func (a workAgents) Salvage(sessionID string) (string, error) {
	rec, err := a.srv.store.GetSession(sessionID)
	if err != nil || rec.Worktree == "" {
		return "", nil
	}
	if _, err := os.Stat(rec.Worktree); err != nil {
		return "", nil
	}
	out, err := gitx.Run(rec.Worktree, "status", "--porcelain")
	if err != nil || strings.TrimSpace(out) == "" {
		return "", err
	}
	if err := gitx.Commit(rec.Worktree, "WIP: saved by guild before this builder was replaced or merged"); err != nil {
		return "", err
	}
	return fmt.Sprintf("Uncommitted work in %s was committed to branch %s so nothing is lost.", rec.Worktree, rec.Branch), nil
}

// OpenPR pushes req.Branch from req.Dir and opens one draft pull request for it, its body naming
// the GitHub issues of the to-dos planned as w, then adds the labels (a failure there is reported
// in LabelError, not as an error). It never rewrites or force-pushes anything.
func (a workAgents) OpenPR(w store.Work, req work.PRRequest) (work.PR, error) {
	req.Body = withIssueRefs(req.Body, a.srv.linkedIssues(func(td store.Todo) bool { return td.WorkID == w.ID }))
	pr, err := openDraftPR(w, req)
	if err != nil || len(req.Labels) == 0 {
		return pr, err
	}
	if err := github.AddLabels(req.Dir, pr.Number, req.Labels); err != nil {
		pr.LabelError = err.Error()
	}
	return pr, nil
}

// openDraftPR opens the draft pull request of req.Branch, or adopts the open one an earlier attempt
// made that died before it was recorded: creating a second one would fail ("already exists") and
// the work would never finish.
func openDraftPR(w store.Work, req work.PRRequest) (work.PR, error) {
	if pr, ok := findOpenPR(req.Dir, req.Branch); ok {
		return pr, nil
	}
	res, err := ship.Run(req.Dir, req.Branch, ship.Request{Push: true, OpenPR: true, Title: req.Title, Body: req.Body, Base: ship.ResolveBase(req.Dir, "", w.Base), Draft: true})
	if err != nil {
		return work.PR{}, err
	}
	state := res.PR.State
	if state == "" {
		state = "OPEN"
	}
	return work.PR{URL: res.PR.URL, Number: res.PR.Number, Title: res.PR.Title, State: state}, nil
}

// findOpenPR is the open pull request of a branch, if GitHub has one.
func findOpenPR(dir, branch string) (work.PR, bool) {
	pr, ok, err := github.Find(dir, branch)
	if err != nil || !ok {
		return work.PR{}, false
	}
	state := pr.State
	if state == "" {
		state = "OPEN"
	}
	return work.PR{URL: pr.URL, Number: pr.Number, Title: pr.Title, State: state}, true
}

// SyncIntegration fast-forwards a project's integration branch to origin's copy before a tweak round.
func (a workAgents) SyncIntegration(w store.Work, repo string) (string, error) {
	_, dir, err := a.srv.integrationDir(w, repo)
	if err != nil {
		return "", err
	}
	return integrate.Sync(dir, w.IntegrationBranch)
}

// UpdatePR pushes a tweak round to the work item's open pull request, never forced, then rewrites
// its body (naming the GitHub issues of the work item's to-dos, as OpenPR does) and adds the labels.
// A label failure is logged: the push and the body are what matter.
func (a workAgents) UpdatePR(w store.Work, req work.PRUpdate) error {
	if err := gitx.Push(req.Dir, req.Branch); err != nil {
		return fmt.Errorf("pushing %s: %w", req.Branch, err)
	}
	body := withIssueRefs(req.Body, a.srv.linkedIssues(func(td store.Todo) bool { return td.WorkID == w.ID }))
	if err := github.EditBody(req.Dir, req.Number, body); err != nil {
		return fmt.Errorf("rewriting the description of pull request #%d: %w", req.Number, err)
	}
	if err := github.AddLabels(req.Dir, req.Number, req.Labels); err != nil {
		slog.Warn("work: the labels of a tweak round could not be added; the pull request is up to date otherwise", "work", w.ID, "number", req.Number, "err", err)
	}
	return nil
}

func (a workAgents) RemoveIntegration(w store.Work, repo string) error {
	_, path, dir, err := a.srv.integrationPlace(w, repo)
	if err != nil {
		return err
	}
	return integrate.Remove(path, dir)
}

// DropIntegration removes a project's integration worktree, and its branch when that holds no
// commits the project's base lacks: a project that gets no pull request.
func (a workAgents) DropIntegration(w store.Work, repo string) error {
	return a.srv.dropIntegration(w, repo)
}

// dropIntegration removes a project's integration worktree and deletes, of its integration branch
// and branches, those that hold no commits the project's base lacks.
func (s *Server) dropIntegration(w store.Work, repo string, branches ...string) error {
	proj, path, dir, err := s.integrationPlace(w, repo)
	if err != nil {
		return err
	}
	if err := integrate.Remove(path, dir); err != nil {
		return err
	}
	_ = gitx.PruneWorktrees(path)
	base := proj.Base
	if base == "" {
		base = gitx.DefaultBranch(path)
	}
	deleteEmptyBranches(path, base, append(branches, w.IntegrationBranch))
	return nil
}

// PieceCosts is what each piece's builder sessions cost, by piece id.
func (a workAgents) PieceCosts(w store.Work) map[string]int64 {
	return a.srv.pieceCosts(w.ID)
}

// pieceCosts sums the cost of every builder session each piece has had.
func (s *Server) pieceCosts(workID string) map[string]int64 {
	byPiece := s.pieceSessions(workID)
	if len(byPiece) == 0 {
		return map[string]int64{}
	}
	spent, err := s.usageOf(pieceSessionIDs(byPiece))
	if err != nil {
		slog.Warn("the pieces' costs are unavailable: usage cannot be read", "work", workID, "err", err)
		return map[string]int64{}
	}
	return pieceCostsFrom(byPiece, spent)
}

// pieceSessions are the builder sessions each piece has had and its reviewers', by piece id; nil
// when no piece started or they cannot be read.
func (s *Server) pieceSessions(workID string) map[string][]string {
	byPiece, err := s.store.PieceSessionMap(workID)
	if err != nil || len(byPiece) == 0 {
		return nil
	}
	if revs, err := s.store.ReviewSessionMap(workID); err == nil {
		for piece, sess := range revs {
			if piece == "" {
				continue // the whole-change reviewer counts in the work's cost, not in a piece's
			}
			byPiece[piece] = append(byPiece[piece], sess...) // a piece's cost includes its reviewer
		}
	}
	return byPiece
}

// pieceSessionIDs are the sessions of every piece.
func pieceSessionIDs(byPiece map[string][]string) []string {
	var ids []string
	for _, sess := range byPiece {
		ids = append(ids, sess...)
	}
	return ids
}

// pieceCostsFrom sums each piece's sessions from usage events that are already loaded.
func pieceCostsFrom(byPiece map[string][]string, spent usageBySession) map[string]int64 {
	out := map[string]int64{}
	for piece, sess := range byPiece {
		var total int64
		for _, sid := range sess {
			if c := spent.of(sid); c.CostMicros != nil {
				total += *c.CostMicros
			}
		}
		out[piece] = total
	}
	return out
}

// workSessionIDs are every session of a work item that may be running: the manager, the single
// worker and the current builder of each piece.
func (s *Server) workSessionIDs(w store.Work) []string {
	ids := []string{w.ManagerSession, w.WorkerSession}
	if rows, err := s.workSvc().PieceRows(w); err == nil {
		for _, r := range rows {
			ids = append(ids, r.SessionID, r.ReviewerSession)
		}
	}
	ids = append(ids, w.IntegrationReviewer)
	var out []string
	for _, id := range ids {
		if id != "" {
			out = append(out, id)
		}
	}
	return out
}

// workerWorktrees are the worktrees the manager may read: the single worker's, or every builder's
// and the integration worktree of each project that has one.
func (s *Server) workerWorktrees(w store.Work) []string {
	var out []string
	if dir := s.workerWorktree(w); dir != "" {
		out = append(out, dir)
	}
	if w.IntegrationWorktree != "" {
		out = append(out, w.IntegrationWorktree)
	}
	for _, r := range w.ExtraRepos {
		if _, _, dir, err := s.integrationPlace(w, r.Repo); err == nil && gitx.IsRepo(dir) {
			out = append(out, dir)
		}
	}
	if rows, err := s.workSvc().PieceRows(w); err == nil {
		for _, r := range rows {
			if r.Worktree != "" {
				out = append(out, r.Worktree)
			}
		}
	}
	return out
}

// teardownWork closes the builder sessions of a work item and, on cancel, removes the builder
// worktrees and every project's integration worktree. Branches are never deleted when they hold
// commits: the work stays reachable.
func (s *Server) teardownWork(w store.Work, cancel bool) {
	// The ledger lists the sessions the daemon recorded, but a session created while the work was
	// being cancelled never gets its record. Sessions carry their work item's id, so find them by it.
	strays := s.workRoleSessions(w.ID)
	if w.IntegrationBranch == "" {
		for _, sid := range strays {
			_ = workAgents{m: s.sess, srv: s}.Close(sid)
		}
		return
	}
	primary, _ := s.workRepoPath(w)
	byPiece, _ := s.store.PieceSessionMap(w.ID)
	if revs, err := s.store.ReviewSessionMap(w.ID); err == nil {
		for piece, sids := range revs { // reviewers are closed with the builders; they have no branch of their own
			byPiece[piece] = append(byPiece[piece], sids...)
		}
	}
	if w.IntegrationReviewer != "" {
		byPiece[""] = append(byPiece[""], w.IntegrationReviewer)
	}
	byPiece[""] = append(byPiece[""], strays...)
	extra := map[string]bool{}
	for _, r := range w.ExtraRepos {
		extra[r.Repo] = true
	}
	branches := map[string][]string{} // by project, as pieces name it ("" the primary one)
	seen := map[string]bool{}
	for _, sids := range byPiece {
		for _, sid := range sids {
			if seen[sid] {
				continue
			}
			seen[sid] = true
			rec, err := s.store.GetSession(sid)
			if err != nil {
				continue
			}
			_ = workAgents{m: s.sess, srv: s}.Close(sid)
			for _, t := range sessions.Trees(rec) {
				repo := firstNonEmptyStr(t.RepoPath, primary)
				if cancel && repo != "" && t.Worktree != "" {
					if _, err := os.Stat(t.Worktree); err == nil {
						_ = gitx.RemoveWorktree(repo, t.Worktree, true)
					}
				}
				if project := t.Repo; t.Branch != "" {
					if !extra[project] {
						project = ""
					}
					branches[project] = append(branches[project], t.Branch)
				}
			}
		}
	}
	if !cancel {
		return
	}
	for _, project := range work.PieceRepoNames(w) {
		if err := s.dropIntegration(w, project, branches[project]...); err != nil {
			slog.Warn("work: a project of a cancelled work item cannot be found, or its integration worktree removed; its branches stay", "work", w.ID, "repo", project, "err", err)
		}
	}
}

// deleteEmptyBranches deletes the branches of repo that have no commits base lacks.
func deleteEmptyBranches(repo, base string, branches []string) {
	for _, b := range branches {
		if b != "" && gitx.BranchTip(repo, b) != "" && !integrate.HasCommits(repo, b, base) {
			if err := gitx.DeleteBranch(repo, b); err != nil {
				slog.Debug("work: deleting an empty branch of a cancelled work item", "branch", b, "err", err)
			}
		}
	}
}

// workRoleSessions are the manager, builder and reviewer sessions that carry a work item's id, found
// from the session records and not from the ledger. The owner's own hand-off sessions are not among them.
func (s *Server) workRoleSessions(workID string) []string {
	var out []string
	for _, row := range s.workSessions(workID) {
		switch row.Role {
		case sessions.RoleManager, sessions.RoleWorker, sessions.RoleReviewer:
			out = append(out, row.ID)
		}
	}
	return out
}

// sweepClosedWorkSessions closes the sessions of work items that were closed, cancelled or deleted
// while their sessions kept running (the daemon stopped half way through closing them, or a session
// was created as the work closed). Restore brought them back on this boot; nothing would close them.
func (s *Server) sweepClosedWorkSessions() {
	recs, err := s.store.ListSessions(false)
	if err != nil {
		return
	}
	for _, rec := range recs {
		if rec.WorkID == "" || (rec.Role != sessions.RoleManager && rec.Role != sessions.RoleWorker && rec.Role != sessions.RoleReviewer) {
			continue
		}
		wk, err := s.store.GetWork(rec.WorkID)
		if errors.Is(err, store.ErrNoWork) || (err == nil && (wk.Closed || wk.Phase == work.PhaseCancelled)) {
			slog.Info("work: closing a session of a work item that is closed", "work", rec.WorkID, "session", rec.ID)
			_ = workAgents{m: s.sess, srv: s}.Close(rec.ID)
		}
	}
}

// workRepoName is the name the project of a work item goes by in the skills' project lists.
func (s *Server) workRepoName(w store.Work) string {
	for _, r := range sessions.Repos(configOf(s.store)) {
		if r.Name == w.Repo || r.Path == w.Repo {
			return r.Name
		}
	}
	return w.Repo
}

// workSkills are the skills the project of a work item may use, with what the planner may see of
// them: never a secret.
func (s *Server) workSkills(w store.Work) []work.SkillInfo {
	repo := s.workRepoName(w)
	var out []work.SkillInfo
	cfg, _ := s.skillsFor(repo)
	for _, sk := range cfg.Skills {
		if sk.AllowedIn(repo) {
			out = append(out, work.SkillInfo{ID: sk.ID, Name: sk.Name, Description: sk.Description, ReadOnly: sk.ReadOnly, Risk: append([]string{}, sk.Risk...)})
		}
	}
	return out
}

// plannerSkills are the read-only skills of the work item's project: the planner may use them to
// investigate, and never any other.
func (s *Server) plannerSkills(w store.Work) []string {
	var out []string
	for _, sk := range s.workSkills(w) {
		if sk.ReadOnly {
			out = append(out, sk.ID)
		}
	}
	return out
}

// readOnlySkillIDs keeps the skills of ids that are read-only in the library: a reviewer never gets
// more, whatever it was asked for.
func readOnlySkillIDs(cfg config.Config, ids []string) []string {
	var out []string
	for _, id := range ids {
		if sk, ok := cfg.Skill(id); ok && sk.ReadOnly {
			out = append(out, id)
		}
	}
	return out
}
