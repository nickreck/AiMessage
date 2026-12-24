package daemon

import (
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

const (
	// overlapTick is how often every open work item is scanned for overlapping work.
	overlapTick = 2 * time.Minute
	// overlapSettle is how long a requested scan waits for more requests before it runs.
	overlapSettle = 2 * time.Second
	// overlapObjectiveMax and overlapPlanMax bound the text an activity carries.
	overlapObjectiveMax = 600
	overlapPlanMax      = 1500
)

// overlapScanner is the daemon's memory of overlap scans: the newest overlaps of each open work
// item (for the app) and the pending request for a scan soon.
type overlapScanner struct {
	mu    sync.Mutex
	cache map[string][]work.Overlap
	soon  chan struct{}
}

// soonChan is the channel a scan request is signalled on, made on first use.
func (o *overlapScanner) soonChan() chan struct{} {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.soon == nil {
		o.soon = make(chan struct{}, 1)
	}
	return o.soon
}

// get is a copy of the work item's cached overlaps, never nil.
func (o *overlapScanner) get(workID string) []work.Overlap {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]work.Overlap{}, o.cache[workID]...)
}

// set caches the work item's overlaps and says whether they differ from the cached ones.
func (o *overlapScanner) set(workID string, ovs []work.Overlap) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.cache == nil {
		o.cache = map[string][]work.Overlap{}
	}
	old, had := o.cache[workID]
	o.cache[workID] = append([]work.Overlap{}, ovs...)
	return !(had && sameOverlaps(old, ovs)) && (had || len(ovs) > 0)
}

// retain drops the cached overlaps of every work item not in open.
func (o *overlapScanner) retain(open map[string]bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for id := range o.cache {
		if !open[id] {
			delete(o.cache, id)
		}
	}
}

func sameOverlaps(a, b []work.Overlap) bool {
	return slices.EqualFunc(a, b, func(x, y work.Overlap) bool {
		return x.Kind == y.Kind && x.ID == y.ID && x.Title == y.Title && x.Truncated == y.Truncated &&
			slices.Equal(x.Basis, y.Basis) && slices.Equal(x.Paths, y.Paths)
	})
}

// overlapScanSoon asks the overlap loop to scan soon; requests that come close together make one
// scan. It never blocks.
func (s *Server) overlapScanSoon(string) {
	select {
	case s.overlaps.soonChan() <- struct{}{}:
	default: // a scan is already requested
	}
}

// overlapLoop scans every open work item for overlapping work once at the start, every `every`,
// and settle after a scan is requested, until the daemon quits.
func (s *Server) overlapLoop(every, settle time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	soon := s.overlaps.soonChan()
	for {
		s.scanAllOverlaps()
		select {
		case <-s.quit:
			return
		case <-t.C:
		case <-soon:
			select {
			case <-s.quit:
				return
			case <-time.After(settle):
			}
			select { // requests made while settling are covered by this scan
			case <-soon:
			default:
			}
		}
	}
}

// scanAllOverlaps scans every open work item, caches what it finds and tells the app about an item
// whose overlaps changed. A failed scan keeps the item's previous overlaps.
func (s *Server) scanAllOverlaps() {
	s.scanOverlapPass(s.commissionActivity)
}

// scanOverlapPass is scanAllOverlaps with each commission's activity gathered by activityOf, once
// for the whole pass rather than once per item that compares with it.
func (s *Server) scanOverlapPass(activityOf commissionActivityFunc) {
	items, err := s.store.ListWork(false)
	if err != nil {
		slog.Warn("work: listing work items for the overlap scan", "err", err)
		return
	}
	pass, passErr := s.gatherPass(items, activityOf)
	gather := func(w store.Work) (work.Activity, []work.Activity, error) {
		return s.activityIn(pass, passErr, w, activityOf)
	}
	open := map[string]bool{}
	for _, wk := range items {
		select {
		case <-s.quit:
			return
		default:
		}
		open[wk.ID] = true
		ovs, err := s.workSvc().ScanOverlapsWith(wk.ID, gather)
		if err != nil {
			slog.Warn("work: scanning for overlapping work", "work", wk.ID, "err", err)
			continue
		}
		if s.overlaps.set(wk.ID, ovs) {
			s.workChanged(wk.ID)
		}
	}
	s.overlaps.retain(open)
}

// repoKey is how overlap detection tells repos apart: the configured name and the checkout path.
type repoKey struct{ name, path string }

// workRepoKey is the repo key of the work item's main project.
func (s *Server) workRepoKey(w store.Work) repoKey { return s.repoKeyOf(w.Repo) }

// repoKeyOf is the repo key of a repo named as a work item names it (its name or its path).
func (s *Server) repoKeyOf(repo string) repoKey {
	k := repoKey{name: s.workRepoName(store.Work{Repo: repo})}
	if p, err := s.repoPath(repo); err == nil {
		k.path = canonPath(p)
	}
	return k
}

// workProject is one project of a work item as overlap detection sees it: the repo as its pieces
// name it ("" for the main one), the base its changes start from, and its repo key.
type workProject struct {
	repo, base string
	key        repoKey
}

// workProjects are the projects of a work item, the main one first.
func (s *Server) workProjects(w store.Work) []workProject {
	out := []workProject{{base: w.Base, key: s.workRepoKey(w)}}
	for _, r := range w.ExtraRepos {
		out = append(out, workProject{repo: r.Repo, base: r.Base, key: s.repoKeyOf(r.Repo)})
	}
	return out
}

// projectNamed is the project of projects that pieces name repo ("" for the main one); ok is
// false when there is none.
func projectNamed(projects []workProject, repo string) (workProject, bool) {
	i := slices.IndexFunc(projects, func(p workProject) bool { return p.repo == repo })
	if i < 0 {
		return workProject{}, false
	}
	return projects[i], true
}

func (k repoKey) matches(o repoKey) bool {
	return (k.name != "" && k.name == o.name) || (k.path != "" && k.path == o.path)
}

// canonPath resolves symbolic links so two spellings of one directory compare equal.
func canonPath(p string) string {
	if p == "" {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(r)
	}
	return filepath.Clean(p)
}

// workActivity is the daemon side of overlap detection: the work item's own activity and that of
// the other open commissions and running errands in its repo. A git failure leaves that activity's
// changed files partial; it never fails the whole call.
func (s *Server) workActivity(w store.Work) (work.Activity, []work.Activity, error) {
	return s.workActivityBy(w, s.commissionActivity)
}

// workActivityBy is workActivity with each commission's activity gathered by activityOf.
func (s *Server) workActivityBy(w store.Work, activityOf commissionActivityFunc) (work.Activity, []work.Activity, error) {
	projects := s.workProjects(w)
	items, err := s.store.ListWork(false)
	if err != nil {
		return activityOf(w, ""), nil, err
	}
	inAny := func(k repoKey) bool {
		return slices.ContainsFunc(projects, func(p workProject) bool { return p.key.matches(k) })
	}
	p := activityPass{commissions: s.commissionActivities(items, inAny, activityOf)}
	p.errands, err = s.errandActivities(inAny)
	return s.activityIn(p, err, w, activityOf)
}

// commissionActivityFunc gathers what a commission is doing in one of its projects, named as its
// pieces name it ("" for the main one; see commissionActivity).
type commissionActivityFunc func(w store.Work, repo string) work.Activity

// repoActivity is an activity in one repo: its key, and for a commission the project as the
// commission's pieces name it ("" for its main one).
type repoActivity struct {
	key      repoKey
	project  string
	activity work.Activity
}

// activityPass is what the open commissions and running errands are doing, each gathered once.
type activityPass struct {
	commissions []repoActivity
	errands     []repoActivity
}

// gatherPass gathers the activity of every open commission in items, by activityOf, and of every
// running errand in a repo one of them is in. An error reading the sessions leaves the errands out.
func (s *Server) gatherPass(items []store.Work, activityOf commissionActivityFunc) (activityPass, error) {
	p := activityPass{commissions: s.commissionActivities(items, func(repoKey) bool { return true }, activityOf)}
	var err error
	p.errands, err = s.errandActivities(func(k repoKey) bool {
		return slices.ContainsFunc(p.commissions, func(c repoActivity) bool { return c.key.matches(k) })
	})
	return p, err
}

// commissionActivities is the activity, by activityOf, of each commission in items that is not
// cancelled, in each of its projects whose repo keep accepts.
func (s *Server) commissionActivities(items []store.Work, keep func(repoKey) bool, activityOf commissionActivityFunc) []repoActivity {
	var out []repoActivity
	for _, o := range items {
		if o.Phase == work.PhaseCancelled {
			continue
		}
		for _, p := range s.workProjects(o) {
			if keep(p.key) {
				out = append(out, repoActivity{key: p.key, project: p.repo, activity: activityOf(o, p.repo)})
			}
		}
	}
	return out
}

// errandActivities is the activity of each running errand, in each of its projects whose worktree
// is there and whose repo keep accepts.
func (s *Server) errandActivities(keep func(repoKey) bool) ([]repoActivity, error) {
	recs, err := s.store.ListSessions(false)
	if err != nil {
		return nil, err
	}
	var out []repoActivity
	for _, rec := range recs {
		if !isErrand(rec) {
			continue
		}
		for _, tree := range sessions.Trees(rec) {
			k := repoKey{name: tree.Repo, path: canonPath(tree.RepoPath)}
			if !keep(k) {
				continue
			}
			if _, err := os.Stat(tree.Worktree); err != nil {
				continue // a worktree that is gone has nothing unmerged to compare
			}
			out = append(out, repoActivity{key: k, activity: errandActivity(rec, tree)})
		}
	}
	return out, nil
}

// activityIn is what workActivity answers for w from the pass: its own activity (gathered now when
// the pass lacks it), the others in its repos, commissions then errands, compared project by
// project (see work.AcrossProjects), and passErr.
func (s *Server) activityIn(p activityPass, passErr error, w store.Work, activityOf commissionActivityFunc) (work.Activity, []work.Activity, error) {
	projects := s.workProjects(w)
	compared := make([]work.ProjectActivity, len(projects))
	for i, proj := range projects {
		compared[i] = work.ProjectActivity{Repo: proj.key.name, Self: s.selfIn(p, w, proj, activityOf), Others: othersIn(p, w.ID, proj.key)}
	}
	self, others := work.AcrossProjects(compared)
	return self, others, passErr
}

// selfIn is the activity of w in its project proj: the pass's, else gathered now.
func (s *Server) selfIn(p activityPass, w store.Work, proj workProject, activityOf commissionActivityFunc) work.Activity {
	if i := slices.IndexFunc(p.commissions, func(c repoActivity) bool { return c.activity.ID == w.ID && c.project == proj.repo }); i >= 0 {
		return p.commissions[i].activity
	}
	return activityOf(w, proj.repo)
}

// othersIn is the activity in repo key of the pass's commissions other than self and its errands,
// commissions first; never nil.
func othersIn(p activityPass, self string, key repoKey) []work.Activity {
	others := []work.Activity{}
	for _, c := range p.commissions {
		if c.activity.ID != self && key.matches(c.key) {
			others = append(others, c.activity)
		}
	}
	for _, e := range p.errands {
		if key.matches(e.key) {
			others = append(others, e.activity)
		}
	}
	return others
}

// isErrand reports whether the session is a live errand with a worktree of its own: not part of a
// work item, an ordinary or quick session, not closed.
func isErrand(rec store.Session) bool {
	return rec.WorkID == "" && !rec.Closed && rec.Worktree != "" &&
		(rec.Role == "" || rec.Role == sessions.RoleQuick)
}

// commissionActivity is what a commission is doing in its project named repo, as its pieces name
// it ("" for its main one): its purpose, plan, declared scopes and the files its live branches
// and worktrees change there. A single worker works in the main project.
func (s *Server) commissionActivity(w store.Work, repo string) work.Activity {
	a := work.Activity{
		Kind:      work.ActivityCommission,
		ID:        w.ID,
		Title:     w.Title,
		Phase:     w.Phase,
		Objective: truncateText(w.Objective, overlapObjectiveMax),
	}
	projects := s.workProjects(w)
	project, ok := projectNamed(projects, repo)
	if !ok {
		slog.Warn("work: the overlap scan skips a project the commission does not change", "work", w.ID, "repo", repo)
		return a
	}
	a.Scopes = s.workSvc().DeclaredScopes(w, project.repo)
	if p, ok, _ := s.store.PlanInState(w.ID, store.PlanCurrent); ok {
		a.PlanExcerpt = truncateText(p.Body, overlapPlanMax)
	} else if p, ok, _ := s.store.PlanInState(w.ID, store.PlanProposed); ok {
		a.PlanExcerpt = truncateText(p.Body, overlapPlanMax)
	}
	var branches, worktrees []string
	if w.IntegrationBranch != "" {
		branches = append(branches, w.IntegrationBranch)
	}
	rows, err := s.workSvc().PieceRows(w)
	if err != nil {
		slog.Debug("work: reading pieces for the overlap scan", "work", w.ID, "err", err)
	}
	for _, p := range rows {
		if _, known := projectNamed(projects, p.Repo); !known {
			slog.Warn("work: the overlap scan skips a piece of a project the commission does not change", "work", w.ID, "piece", p.ID, "repo", p.Repo)
			continue
		}
		if p.Repo != project.repo || p.Status == store.PieceStatusMerged || p.Status == store.PieceStatusSkipped {
			continue
		}
		if p.Branch != "" {
			branches = append(branches, p.Branch)
		}
		if p.Worktree != "" {
			worktrees = append(worktrees, p.Worktree)
		}
	}
	if w.WorkerSession != "" && project.repo == "" {
		if wk, err := s.store.GetSession(w.WorkerSession); err == nil {
			if wk.Branch != "" {
				branches = append(branches, wk.Branch)
			}
			if wk.Worktree != "" {
				worktrees = append(worktrees, wk.Worktree)
			}
		}
	}
	var changed []string
	if dir := project.key.path; dir != "" {
		base := project.base
		if base == "" {
			base = gitx.DefaultBranch(dir)
		}
		for _, b := range uniqueSorted(branches) {
			if strings.HasPrefix(b, "-") || gitx.BranchTip(dir, b) == "" {
				continue // not created yet, or not a branch name
			}
			a.Branches = append(a.Branches, b)
			files, err := diffNames(dir, base, b)
			if err != nil {
				slog.Debug("work: diffing a branch for the overlap scan", "work", w.ID, "branch", b, "err", err)
			}
			changed = append(changed, files...)
		}
	}
	for _, dir := range uniqueSorted(worktrees) {
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		files, err := uncommittedNames(dir)
		if err != nil {
			slog.Debug("work: reading a worktree for the overlap scan", "work", w.ID, "worktree", dir, "err", err)
		}
		changed = append(changed, files...)
	}
	a.Changed = uniqueSorted(changed)
	return a
}

// errandActivity is what an errand is doing in one of its projects' folders: its prompt and the
// files that worktree changes, committed since its base or not. Errands declare no scopes.
func errandActivity(rec store.Session, tree store.SessionWorktree) work.Activity {
	a := work.Activity{
		Kind:      work.ActivityErrand,
		ID:        rec.ID,
		Title:     rec.Name,
		Phase:     rec.Status,
		Objective: truncateText(rec.Prompt, overlapObjectiveMax),
	}
	if tree.Branch != "" {
		a.Branches = []string{tree.Branch}
	}
	base := tree.BaseBranch
	if base == "" || strings.HasPrefix(base, "-") {
		base = gitx.DefaultBranch(tree.Worktree)
	}
	changed, err := diffNames(tree.Worktree, base, "HEAD")
	if err != nil {
		slog.Debug("work: diffing an errand for the overlap scan", "session", rec.ID, "err", err)
	}
	files, err := uncommittedNames(tree.Worktree)
	if err != nil {
		slog.Debug("work: reading an errand's worktree for the overlap scan", "session", rec.ID, "err", err)
	}
	a.Changed = uniqueSorted(append(changed, files...))
	return a
}

// diffNames lists the files changed on head since it forked from base.
func diffNames(dir, base, head string) ([]string, error) {
	out, err := gitx.Run(dir, "-c", "core.quotePath=false", "diff", "--name-only", base+"..."+head, "--")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			files = append(files, l)
		}
	}
	return files, nil
}

// uncommittedNames lists the tracked files with uncommitted changes in dir; a rename counts both
// paths.
func uncommittedNames(dir string) ([]string, error) {
	lines, err := gitx.TrackedChanges(dir)
	if err != nil {
		return nil, err
	}
	return porcelainPaths(lines), nil
}

// porcelainPaths is the paths of `git status --porcelain` lines ("XY path" or "XY old -> new").
func porcelainPaths(lines []string) []string {
	var out []string
	for _, l := range lines {
		if len(l) < 4 {
			continue
		}
		for _, p := range strings.Split(l[3:], " -> ") {
			if p = unquoteGitPath(strings.TrimSpace(p)); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

// unquoteGitPath removes the quotes git puts around a path with unusual characters.
func unquoteGitPath(p string) string {
	if len(p) >= 2 && p[0] == '"' && p[len(p)-1] == '"' {
		return p[1 : len(p)-1]
	}
	return p
}

// uniqueSorted drops empty and repeated entries and sorts the rest.
func uniqueSorted(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range in {
		if x != "" && !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	sort.Strings(out)
	return out
}

// truncateText cuts s to at most max runes, marking the cut.
func truncateText(s string, max int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return strings.TrimSpace(string(r[:max-1])) + "…"
}
