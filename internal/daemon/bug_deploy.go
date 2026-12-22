package daemon

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/github"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
)

// A deployment bug is not fixed when its fix merges: it waits (awaiting_deploy) until its fix has
// deployed. The watcher reads the runs of the project's deploy workflow (config.Repo.DeployWorkflow)
// on the default branch, and a successful run whose commit contains the fix's merge commit fixes the
// bug; a failed one is recorded once and the bug keeps waiting. The owner can mark it deployed, which
// is the only way when the project has no deploy workflow or the merge commit is unknown.

const (
	// deployWatchEvery is how often the watcher reads the deploy runs, while a bug waits.
	deployWatchEvery = 2 * time.Minute
	// deployGrace is how long before Guild saw the merge a deploy run may have started: the run the
	// merge's push starts can begin before the fix is settled.
	deployGrace = 10 * time.Minute
)

// deployWatchLoop watches the deploys once at the start and then every interval, until ctx ends.
func (s *Server) deployWatchLoop(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		s.watchDeploys(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// watchDeploys is one pass of the watcher over the bugs waiting for a deploy, a repo at a time. It
// asks GitHub nothing when no bug waits.
func (s *Server) watchDeploys(ctx context.Context) {
	bugs, err := s.store.ListBugs(store.BugQuery{Status: store.BugAwaitingDeploy})
	if err != nil {
		slog.Warn("bugs: listing the bugs waiting for a deploy", "err", err)
		return
	}
	byRepo := map[string][]store.Bug{}
	for _, b := range bugs {
		if b.DeploySHA != "" && b.DeployWaitingAt != nil {
			byRepo[b.Repo] = append(byRepo[b.Repo], b)
		}
	}
	if len(byRepo) == 0 {
		return
	}
	repos := map[string]config.Repo{}
	for _, r := range sessions.Repos(configOf(s.store)) {
		repos[r.Path], repos[r.Name] = r, r
	}
	for name, waiting := range byRepo {
		if ctx.Err() != nil {
			return
		}
		if r, ok := repos[name]; ok && r.DeployWorkflow != "" {
			s.watchRepoDeploys(r, waiting)
		}
	}
}

// watchRepoDeploys reads the repo's deploy runs once and settles each waiting bug by the newest run
// since it waits: deployed when that run succeeded and contains its fix, a failed deploy when it
// failed and contains it. A GitHub error is logged and tried again on the next pass.
func (s *Server) watchRepoDeploys(r config.Repo, waiting []store.Bug) {
	runs, err := github.WorkflowRuns(r.Path, r.DeployWorkflow, gitx.DefaultBranch(r.Path))
	if err != nil {
		slog.Warn("bugs: reading the deploy runs; trying again on the next pass", "repo", r.Name, "workflow", r.DeployWorkflow, "err", err)
		return
	}
	if len(runs) == 0 {
		return
	}
	newest := runs[0]
	checks := commitChecks{dir: r.Path, seen: map[[2]string]commitCheck{}}
	for _, b := range waiting {
		if !newest.CreatedAt.After(b.DeployWaitingAt.Add(-deployGrace)) {
			continue
		}
		in, err := checks.contains(b.DeploySHA, newest.HeadSHA)
		if err != nil {
			slog.Warn("bugs: checking whether a deploy run has the fix; trying again on the next pass", "bug", b.ID, "run", newest.URL, "err", err)
			continue
		}
		if !in {
			continue
		}
		switch {
		case newest.Conclusion == "success":
			if _, err := s.deployed(b.ID, deployTime(newest, *b.DeployWaitingAt), &newest); err != nil && !errors.Is(err, errBugConflict) {
				slog.Warn("bugs: recording a deploy", "bug", b.ID, "err", err)
			}
		case deployFailed(newest.Conclusion) && newest.URL != b.DeployRunURL:
			s.deployFailure(b.ID, newest)
		}
	}
}

// deployFailed reports whether a completed run's conclusion means its deploy failed.
func deployFailed(conclusion string) bool {
	return conclusion == "failure" || conclusion == "cancelled" || conclusion == "timed_out"
}

// deployTime is when a successful run deployed a fix that waited since waitingAt: when the run
// finished, never before the wait began.
func deployTime(run github.Run, waitingAt time.Time) time.Time {
	if run.UpdatedAt.Before(waitingAt) {
		return waitingAt
	}
	return run.UpdatedAt
}

// commitCheck is GitHub's answer to whether a commit contains another.
type commitCheck struct {
	in  bool
	err error
}

// commitChecks remembers, for one pass in one repo, whether a commit contains another, so GitHub is
// asked once per pair.
type commitChecks struct {
	dir  string
	seen map[[2]string]commitCheck
}

func (c commitChecks) contains(base, head string) (bool, error) {
	key := [2]string{base, head}
	got, ok := c.seen[key]
	if !ok {
		got.in, got.err = github.Contains(c.dir, base, head)
		c.seen[key] = got
	}
	return got.in, got.err
}

// deployed ends a bug's wait for a deploy at at: fixed by run, or by the owner when run is nil. A bug
// no longer waiting is a conflict.
func (s *Server) deployed(id string, at time.Time, run *github.Run) (store.Bug, error) {
	data := map[string]any{"by": store.SetByOwner}
	if run != nil {
		data = runData(*run)
	}
	got, err := s.store.UpdateBug(id, func(x *store.Bug) ([]store.BugNote, error) {
		if x.Status != store.BugAwaitingDeploy {
			return nil, bugConflict("only a bug waiting for a deploy can be marked deployed; the bug is %s", x.Status)
		}
		x.Status, x.FixedAt, x.ClosedAt, x.DeployedAt = store.BugFixed, &at, &at, &at
		if run != nil {
			x.DeployRunURL = run.URL
		}
		return []store.BugNote{{Kind: store.BugEventDeployed, Data: data}}, nil
	})
	if err != nil {
		return got, err
	}
	s.pointLedgerAt(got, store.BugEventDeployed, "A bug was fixed when its fix deployed: "+got.Title, "", data)
	s.bugsChanged(got)
	return got, nil
}

// deployFailure records a failed deploy run that contains a waiting bug's fix, once per run; the bug
// keeps waiting.
func (s *Server) deployFailure(id string, run github.Run) {
	data := runData(run)
	data["conclusion"] = run.Conclusion
	got, err := s.store.UpdateBug(id, func(x *store.Bug) ([]store.BugNote, error) {
		if x.Status != store.BugAwaitingDeploy || x.DeployRunURL == run.URL {
			return nil, errBugConflict
		}
		x.DeployRunURL, x.DeployFailures = run.URL, x.DeployFailures+1
		return []store.BugNote{{Kind: store.BugEventDeployFailed, Data: data}}, nil
	})
	if err != nil {
		if !errors.Is(err, errBugConflict) {
			slog.Warn("bugs: recording a failed deploy", "bug", id, "err", err)
		}
		return
	}
	s.pointLedgerAt(got, store.BugEventDeployFailed, "A deploy failed; the bug still waits: "+got.Title, run.URL, data)
	s.bugsChanged(got)
}

// runData is what a deploy event records of its run.
func runData(run github.Run) map[string]any {
	return map[string]any{"run_id": run.ID, "run_url": run.URL, "sha": run.HeadSHA}
}

// mergeCommit is the merge commit of a bug's fix as GitHub says, "" when it cannot say.
func (s *Server) mergeCommit(b store.Bug, pr fixedBy) string {
	ref := pr.url
	if ref == "" && pr.number > 0 {
		ref = strconv.Itoa(pr.number)
	}
	if ref == "" {
		return ""
	}
	dir, err := s.repoPath(b.Repo)
	if err != nil {
		slog.Warn("bugs: finding the repo of a deployment bug's fix", "bug", b.ID, "err", err)
		return ""
	}
	d, err := github.ViewDetailRef(dir, ref)
	if err != nil {
		slog.Warn("bugs: reading the merge commit of a deployment bug's fix", "bug", b.ID, "pr", ref, "err", err)
		return ""
	}
	return d.MergeSHA
}

// markDeployed is the owner saying a bug's fix deployed: the fallback when no deploy workflow says so.
func (s *Server) markDeployed(w http.ResponseWriter, r *http.Request) {
	b, err := s.deployed(r.PathValue("id"), time.Now(), nil)
	if err != nil {
		bugErr(w, err)
		return
	}
	s.replyBug(w, b)
}

// setRepoDeploy sets or clears the GitHub Actions workflow that deploys a repo.
func (s *Server) setRepoDeploy(w http.ResponseWriter, r *http.Request) {
	var body RepoDeployRequest
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	workflow, err := config.CleanDeployWorkflow(body.Workflow)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.changeRepo(w, r.PathValue("name"), func(repo *config.Repo) { repo.DeployWorkflow = workflow })
}
