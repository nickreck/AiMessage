//go:build integration

package daemon

import (
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/rubrics"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// A commission across projects refuses an unknown project, one named twice and the main project
// again, creating nothing; one it accepts records each project with its rubrics, and its master
// gets a read-only scratch in each, named in the kickoff and in get_work_state.
func TestWorkCreateAcrossProjects(t *testing.T) {
	w := newWorkHarness(t)
	app, mobile := twoProjects(t, w.harness)
	for name, extras := range map[string][]sessions.RepoRef{
		"unknown":                {{Repo: "elsewhere"}},
		"twice":                  {{Repo: "mobile"}, {Repo: "mobile"}},
		"the main again":         {{Repo: "app"}},
		"the main by its folder": {{Repo: app}},
	} {
		req := WorkCreateRequest{Title: name, Repo: "app", Objective: "o", Autonomy: 5, ManagerModel: "opus", ExtraRepos: extras}
		if code := w.call("POST", "/v1/work", req, nil); code != http.StatusBadRequest || !strings.Contains(w.lastBody, "extra_repos") {
			t.Errorf("%s: %d %s, want 400 about extra_repos", name, code, w.lastBody)
		}
	}
	var list WorkList
	w.want(http.StatusOK, "GET", "/v1/work", nil, &list)
	if len(list.Work) != 0 {
		t.Fatalf("a refused request created %+v", list.Work)
	}

	d := w.createWork(func(r *WorkCreateRequest) {
		r.Repo, r.Base, r.ExtraRepos = "app", "main", []sessions.RepoRef{{Repo: "mobile", Base: "main"}}
	})
	wk, err := w.srv.store.GetWork(d.Work.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(wk.ExtraRepos) != 1 || wk.ExtraRepos[0].Repo != "mobile" || wk.ExtraRepos[0].Base != "main" {
		t.Fatalf("extra repos %+v", wk.ExtraRepos)
	}
	if want := w.srv.workRubrics(configOf(w.srv.store), "mobile"); wk.ExtraRepos[0].RubricsHash != want.Hash() || wk.ExtraRepos[0].RubricsJSON != want.JSON() {
		t.Fatal("the extra project's rubrics are not recorded")
	}

	mgr, err := w.srv.store.GetSession(wk.ManagerSession)
	if err != nil {
		t.Fatal(err)
	}
	if len(mgr.ExtraWorktrees) != 1 || mgr.ExtraWorktrees[0].RepoPath != mobile {
		t.Fatalf("the master's extra folders: %+v", mgr.ExtraWorktrees)
	}
	scratch := mgr.ExtraWorktrees[0].Worktree
	if _, err := os.Stat(scratch); err != nil {
		t.Fatalf("no scratch checkout of mobile: %v", err)
	}
	kick, ok, err := w.srv.store.EntryByIdem(work.KickoffKey(wk.ID))
	if err != nil || !ok || !strings.Contains(kick.Body, "- mobile: start point main") {
		t.Fatalf("the kickoff does not name mobile: %q %v", kick.Body, err)
	}
	state, err := w.srv.workSvc().Call(wk.ID, work.RoleManager, "get_work_state", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	repos, _ := state.(map[string]any)["repos"].([]map[string]any)
	if len(repos) != 2 || repos[0]["scratch"] != mgr.Worktree || repos[1]["repo"] != "mobile" || repos[1]["scratch"] != scratch {
		t.Fatalf("get_work_state repos = %+v", repos)
	}

	// refresh_workspace(repo) checks the integration branch of that project out into its scratch.
	commitOnBranch(t, mobile, "agent/multi", map[string]string{"App.swift": "new"})
	if _, err := w.srv.store.UpdateWork(wk.ID, func(x *store.Work) error { x.IntegrationBranch = "agent/multi"; return nil }); err != nil {
		t.Fatal(err)
	}
	out, err := w.srv.workSvc().Call(wk.ID, work.RoleManager, "refresh_workspace", map[string]any{"repo": "mobile"}, "")
	if err != nil {
		t.Fatal(err)
	}
	tip := gitx.BranchTip(mobile, "agent/multi")
	if head, _ := gitx.Head(scratch); head != tip || out.(map[string]any)["path"] != scratch {
		t.Fatalf("refresh_workspace = %+v; the mobile scratch is at %s, want %s", out, head, tip)
	}
	if head, _ := gitx.Head(mgr.Worktree); head == tip {
		t.Fatal("the main scratch was refreshed to mobile's branch")
	}
}

// A commission in one project is created as before: no extra projects, a master with one folder,
// and a kickoff that names no others.
func TestWorkCreateInOneProjectIsUnchanged(t *testing.T) {
	w := newWorkHarness(t)
	d := w.createWork()
	wk, _ := w.srv.store.GetWork(d.Work.ID)
	mgr, err := w.srv.store.GetSession(wk.ManagerSession)
	if err != nil || wk.ExtraRepos != nil || mgr.ExtraWorktrees != nil {
		t.Fatalf("work %+v, master %+v, %v", wk.ExtraRepos, mgr.ExtraWorktrees, err)
	}
	kick, _, _ := w.srv.store.EntryByIdem(work.KickoffKey(wk.ID))
	if strings.Contains(kick.Body, "several projects") {
		t.Fatalf("the kickoff names more projects: %q", kick.Body)
	}
}

// Each project records the rubrics of its own shared settings: here only app shares a rubric.
func TestWorkCreateRecordsEachProjectsRubrics(t *testing.T) {
	cw := newCloudWorld(t)
	d := cw.newCloudDaemon("alice")
	tick := make(chan time.Time)
	d.srv.startWork(tick)
	t.Cleanup(func() { stopWork(d.srv) })
	d.mirrorSettings("acme/app", cloudsync.SettingsBody{Rubrics: []cloudsync.SharedRubric{sharedRubric(rubrics.CodeReview, "Tests.md", "Every change has a test.")}})
	var dt WorkDetail
	d.want(http.StatusOK, "POST", "/v1/work", WorkCreateRequest{Title: "x", Repo: "site", Objective: "Do it.", Autonomy: 5, ManagerModel: "opus",
		ExtraRepos: []sessions.RepoRef{{Repo: "app"}}}, &dt)
	wk, err := d.srv.store.GetWork(dt.Work.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(work.RubricsOf(wk).Library) != 0 {
		t.Fatalf("site records app's rubric: %+v", work.RubricsOf(wk).Library)
	}
	lib := work.RepoRubrics(wk.ExtraRepos[0]).Library
	if len(lib) != 1 || lib[0].Name != "Tests" {
		t.Fatalf("app records %+v, want its shared Tests rubric", lib)
	}
}

// Another commission in the extra project overlaps there, on the same path; one in the main
// project that changes that path does not, because this work's pieces there touch other paths.
// An errand in both projects is one activity, and overlaps only in the extra one. From the other
// side, the commission in the extra project sees this work and the errand there.
func TestOverlapAcrossProjects(t *testing.T) {
	h := newHarness(t)
	main, mobile := twoProjects(t, h)
	saveWork(t, h, store.Work{ID: "w", Title: "Both", Repo: "app", Base: "main", ExtraRepos: []store.WorkRepo{{Repo: "mobile", Base: "main"}},
		IntegrationBranch: "agent/w", ApprovedVersion: 1, PlanVersion: 1})
	graph := `{"pieces":[{"id":"docs","title":"docs","kind":"docs","scope":["cloudapi/README.md"]},{"id":"app","title":"app","kind":"backend","repo":"mobile","scope":["cloudapi/**"]}]}`
	if err := h.srv.store.SaveGraph(store.WorkGraph{WorkID: "w", Version: 1, GraphJSON: graph}, []store.WorkPiece{
		{ID: "docs", Kind: "docs", Status: store.PieceStatusPlanned}, {ID: "app", Repo: "mobile", Kind: "backend", Status: store.PieceStatusPlanned}}); err != nil {
		t.Fatal(err)
	}
	commitOnBranch(t, mobile, "agent/x", map[string]string{"cloudapi/wire.go": "x"})
	saveWork(t, h, store.Work{ID: "x", Title: "Mobile", Repo: "mobile", Base: "main", IntegrationBranch: "agent/x"})
	commitOnBranch(t, main, "agent/z", map[string]string{"cloudapi/wire.go": "z"})
	saveWork(t, h, store.Work{ID: "z", Title: "Main", Repo: "app", Base: "main", IntegrationBranch: "agent/z"})

	commitOnBranch(t, main, "feat-e", map[string]string{"docs/e.md": "e"})
	commitOnBranch(t, mobile, "feat-e", map[string]string{"cloudapi/other.go": "e"})
	wtMain, wtMobile := filepath.Join(t.TempDir(), "e-app"), filepath.Join(t.TempDir(), "e-mobile")
	gitIn(t, main, "worktree", "add", "-q", wtMain, "feat-e")
	gitIn(t, mobile, "worktree", "add", "-q", wtMobile, "feat-e")
	if err := h.srv.store.SaveSession(store.Session{ID: "e", Name: "Errand in both", Repo: "app", RepoPath: main, Branch: "feat-e", BaseBranch: "main",
		Worktree: wtMain, Status: "idle", StartedAt: time.Now(),
		ExtraWorktrees: []store.SessionWorktree{{Repo: "mobile", RepoPath: mobile, Branch: "feat-e", BaseBranch: "main", Worktree: wtMobile}}}); err != nil {
		t.Fatal(err)
	}

	out, err := h.srv.workSvc().Call("w", work.RoleManager, "related_work", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	related := out.(map[string]any)
	self := related["self"].(work.Activity)
	if !slices.Equal(self.Scopes, []string{"app:/cloudapi/README.md", "mobile:/cloudapi/**"}) {
		t.Fatalf("self scopes %v, want each project's pieces' scopes in their project", self.Scopes)
	}
	others := related["others"].([]work.Activity)
	if x, ok := findActivity(others, "x"); !ok || !slices.Equal(x.Changed, []string{"mobile:/cloudapi/wire.go"}) {
		t.Fatalf("others = %+v, want x changing cloudapi/wire.go in mobile", others)
	}
	if _, ok := findActivity(others, "z"); !ok {
		t.Fatalf("others = %+v, want z, in the main project", others)
	}
	if e, ok := findActivity(others, "e"); !ok || !slices.Equal(e.Changed, []string{"app:/docs/e.md", "mobile:/cloudapi/other.go"}) {
		t.Fatalf("others = %+v, want the errand once, with its changes in both projects", others)
	}
	ovs := related["overlaps"].([]work.Overlap)
	if len(ovs) != 2 || ovs[0].ID != "x" || !slices.Equal(ovs[0].Paths, []string{"mobile:/cloudapi/wire.go"}) ||
		ovs[1].ID != "e" || !slices.Equal(ovs[1].Paths, []string{"mobile:/cloudapi/other.go"}) {
		t.Fatalf("overlaps = %+v, want x and the errand, both in mobile", ovs)
	}

	x, _ := h.srv.store.GetWork("x")
	selfX, othersX, err := h.srv.workActivity(x)
	if err != nil {
		t.Fatal(err)
	}
	if ov, ok := findOverlap(work.FindOverlaps(selfX, othersX), "w"); !ok || !slices.Equal(ov.Paths, []string{"cloudapi/wire.go"}) {
		t.Fatalf("x overlaps %+v, want w on cloudapi/wire.go", work.FindOverlaps(selfX, othersX))
	}
	if e, ok := findActivity(othersX, "e"); !ok || !slices.Equal(e.Changed, []string{"cloudapi/other.go"}) {
		t.Fatalf("x sees %+v, want the errand's changes in mobile only", othersX)
	}
	z, _ := h.srv.store.GetWork("z")
	selfZ, othersZ, _ := h.srv.workActivity(z)
	if _, ok := findOverlap(work.FindOverlaps(selfZ, othersZ), "w"); ok {
		t.Fatalf("z overlaps w, whose main pieces touch only cloudapi/README.md: %+v", work.FindOverlaps(selfZ, othersZ))
	}
}

// The hand-started implementation session of a commission across projects works in each of them,
// on one branch.
func TestWorkHandoffSessionWorksInEveryProject(t *testing.T) {
	w := newWorkHarness(t)
	_, mobile := twoProjects(t, w.harness)
	d := w.createWork(func(r *WorkCreateRequest) { r.Repo, r.ExtraRepos = "app", []sessions.RepoRef{{Repo: "mobile"}} })
	if _, err := w.srv.store.SavePlan(d.Work.ID, "Change both.", "", "", store.PlanCurrent); err != nil {
		t.Fatal(err)
	}
	var row sessions.Row
	w.want(http.StatusOK, "POST", "/v1/work/"+d.Work.ID+"/handoff-session", WorkHandoffRequest{}, &row)
	if len(row.ExtraWorktrees) != 1 || row.ExtraWorktrees[0].RepoPath != mobile || row.ExtraWorktrees[0].Branch != row.Branch {
		t.Fatalf("the hand-off session's extra folders: %+v (branch %s)", row.ExtraWorktrees, row.Branch)
	}
	wantOnBranch(t, row.ExtraWorktrees[0].Worktree, row.Branch)
}

// commissionInProjects is a builders harness whose commission changes app (primary), mobile and
// cloud, with a graph of pieces (piece id → project, "" for app) handed off and approved. It returns
// the work item, its master and the three repositories.
func commissionInProjects(t *testing.T, repoOf map[string]string) (w *buildersHarness, id, mgr string, app, mobile, cloud string) {
	t.Helper()
	var pieces []factory.Piece
	for _, pid := range slices.Sorted(maps.Keys(repoOf)) {
		p := testPiece(pid, 1, "pkg/"+pid+"/**")
		p.Repo = repoOf[pid]
		pieces = append(pieces, p)
	}
	return commissionWithPieces(t, pieces...)
}

// commissionWithPieces is commissionInProjects with the pieces given.
func commissionWithPieces(t *testing.T, pieces ...factory.Piece) (w *buildersHarness, id, mgr string, app, mobile, cloud string) {
	t.Helper()
	w = newBuildersHarness(t)
	app, mobile = twoProjects(t, w.harness)
	cloud = gitRepo(t)
	cfg, err := w.srv.store.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Repos = append(cfg.Repos, config.Repo{Name: "cloud", Path: cloud})
	if err := w.srv.store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	d := w.createWork(func(r *WorkCreateRequest) {
		r.Repo, r.Base, r.Autonomy = "app", "main", 1
		r.ExtraRepos = []sessions.RepoRef{{Repo: "mobile", Base: "main"}, {Repo: "cloud", Base: "main"}}
	})
	id, mgr = d.Work.ID, d.Work.ManagerSession
	w.mustTool(mgr, "update_plan", map[string]any{"body": handoffPlan, "change_note": "draft"}, "")
	w.mustTool(mgr, "submit_plan_graph", graphArg(t, pieces...), "")
	w.mustTool(mgr, "submit_plan", nil, "")
	return w, id, mgr, app, mobile, cloud
}

// wantWorktreeOf fails unless dir is a worktree of the repository repo.
func wantWorktreeOf(t *testing.T, dir, repo string) {
	t.Helper()
	got, err := filepath.EvalSymlinks(gitOut(t, dir, "rev-parse", "--path-format=absolute", "--git-common-dir"))
	want, err2 := filepath.EvalSymlinks(filepath.Join(repo, ".git"))
	if err != nil || err2 != nil || got != want {
		t.Fatalf("%s is a worktree of %s (%v %v), want %s", dir, got, err, err2, want)
	}
}

// integrationWorktreeIn is where the daemon keeps a project's integration worktree.
func (w *buildersHarness) integrationWorktreeIn(id, repo string) string {
	w.t.Helper()
	_, _, dir, err := w.srv.integrationPlace(w.work(id), repo)
	if err != nil {
		w.t.Fatal(err)
	}
	return dir
}

// A commission in three projects builds each piece in its own project, from that project's
// integration branch, and merges it there; cloud, which no piece changes, gets no branch. The
// whole change's reviewer has each project with pieces at its integration tip. Cancelling removes
// every worktree and keeps the branches that hold commits.
func TestCommissionBuildsAndMergesInEachProject(t *testing.T) {
	w, id, mgr, app, mobile, cloud := commissionInProjects(t, map[string]string{"a": "", "m": "mobile"})
	a, m := w.waitPiece(id, "a", "building"), w.waitPiece(id, "m", "building")
	integ := w.work(id).IntegrationBranch
	wantWorktreeOf(t, a.Worktree, app)
	wantWorktreeOf(t, m.Worktree, mobile)
	for _, x := range []struct {
		p    work.PieceView
		repo string
	}{{a, app}, {m, mobile}} {
		if base, tip := gitOut(t, x.p.Worktree, "merge-base", "HEAD", integ), gitOut(t, x.repo, "rev-parse", integ); base != tip {
			t.Fatalf("piece %s is cut from %s in its own project: merge-base %s, tip %s", x.p.ID, integ, base, tip)
		}
	}
	if gitx.BranchTip(cloud, integ) != "" {
		t.Fatal("cloud has no piece, so it gets no integration branch")
	}

	w.commitBuilder(t, a, "pkg/a/a.txt", "a\n")
	w.commitBuilder(t, m, "pkg/m/m.txt", "m\n")
	for _, p := range []work.PieceView{a, m} {
		w.mustTool(p.Session, "report_done", map[string]any{"summary": "built " + p.ID}, "")
		w.reviewPiece(id, p.ID, true)
		w.mustTool(mgr, "accept_piece", map[string]any{"piece": p.ID}, "")
		w.waitPiece(id, p.ID, "merged")
	}
	if gitOut(t, app, "show", integ+":pkg/a/a.txt") != "a" || gitOut(t, mobile, "show", integ+":pkg/m/m.txt") != "m" {
		t.Fatal("each piece is merged into its own project's integration branch")
	}
	if _, err := gitx.Run(app, "cat-file", "-e", integ+":pkg/m/m.txt"); err == nil {
		t.Fatal("mobile's piece is not merged into app")
	}
	if _, err := gitx.Run(mobile, "cat-file", "-e", integ+":pkg/a/a.txt"); err == nil {
		t.Fatal("app's piece is not merged into mobile")
	}

	var rv store.Session
	w.pump("the whole-change reviewer in both projects", func() bool {
		wk := w.work(id)
		if wk.IntegrationReviewer == "" {
			return false
		}
		rec, err := w.srv.store.GetSession(wk.IntegrationReviewer)
		rv = rec
		return err == nil && rec.Worktree != "" && len(rec.ExtraWorktrees) == 1
	})
	if rv.Repo != "app" || rv.ExtraWorktrees[0].Repo != "mobile" {
		t.Fatalf("the whole-change reviewer's projects: %s + %+v", rv.Repo, rv.ExtraWorktrees)
	}
	if head, tip := gitOut(t, rv.Worktree, "rev-parse", "HEAD"), gitOut(t, app, "rev-parse", integ); head != tip {
		t.Fatalf("the reviewer's app checkout is at %s, want app's tip %s", head, tip)
	}
	if head, tip := gitOut(t, rv.ExtraWorktrees[0].Worktree, "rev-parse", "HEAD"), gitOut(t, mobile, "rev-parse", integ); head != tip {
		t.Fatalf("the reviewer's mobile checkout is at %s, want mobile's tip %s", head, tip)
	}

	mobileInteg := w.integrationWorktreeIn(id, "mobile")
	moved := commitFile(t, mobileInteg, "later.txt", "a later merge\n")
	sha, err := workAgents{m: w.srv.sess, srv: w.srv}.RefreshReviewer(rv.ID, integ)
	if err != nil {
		t.Fatal(err)
	}
	if head := gitOut(t, rv.ExtraWorktrees[0].Worktree, "rev-parse", "HEAD"); head != moved || sha != gitOut(t, app, "rev-parse", integ) {
		t.Fatalf("a refresh brings every checkout to its project's tip: mobile at %s (want %s), returned %s", head, moved, sha)
	}

	w.want(200, "POST", "/v1/work/"+id+"/cancel", nil, nil)
	for _, dir := range []string{a.Worktree, m.Worktree, w.detail(id).Integration.Worktree, mobileInteg, rv.Worktree, rv.ExtraWorktrees[0].Worktree} {
		if _, err := os.Stat(dir); err == nil {
			t.Errorf("%s should be removed", dir)
		}
	}
	for _, x := range [][2]string{{app, a.Branch}, {mobile, m.Branch}, {app, integ}, {mobile, integ}} {
		if gitx.BranchTip(x[0], x[1]) == "" {
			t.Errorf("%s holds commits in %s and is kept", x[1], x[0])
		}
	}
}

// A commission whose pieces all change the extra project still has the primary project's
// integration branch. Removing a project's integration worktree leaves its branch; cancelling
// removes every project's worktrees and the branches that hold no commits.
func TestCancelRemovesEveryProjectsIntegrationBranch(t *testing.T) {
	w, id, _, app, mobile, cloud := commissionInProjects(t, map[string]string{"m": "mobile"})
	m := w.waitPiece(id, "m", "building")
	wk := w.work(id)
	integ := wk.IntegrationBranch
	wantWorktreeOf(t, m.Worktree, mobile)
	if gitx.BranchTip(app, integ) == "" || gitx.BranchTip(mobile, integ) == "" || gitx.BranchTip(cloud, integ) != "" {
		t.Fatal("the primary project and mobile have the integration branch, cloud has not")
	}
	appInteg, mobileInteg := wk.IntegrationWorktree, w.integrationWorktreeIn(id, "mobile")

	a := workAgents{m: w.srv.sess, srv: w.srv}
	if err := a.RemoveIntegration(wk, "mobile"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mobileInteg); err == nil || gitx.BranchTip(mobile, integ) == "" {
		t.Fatalf("removing mobile's integration worktree keeps its branch: %v", err)
	}
	if _, err := os.Stat(appInteg); err != nil {
		t.Fatalf("removing mobile's integration worktree leaves app's: %v", err)
	}
	if _, err := a.PrepareIntegration(wk, "mobile"); err != nil {
		t.Fatal(err)
	}

	w.want(200, "POST", "/v1/work/"+id+"/cancel", nil, nil)
	for _, dir := range []string{m.Worktree, appInteg, mobileInteg} {
		if _, err := os.Stat(dir); err == nil {
			t.Errorf("%s should be removed", dir)
		}
	}
	for _, x := range [][2]string{{mobile, m.Branch}, {app, integ}, {mobile, integ}} {
		if gitx.BranchTip(x[0], x[1]) != "" {
			t.Errorf("%s holds no commits in %s and is deleted", x[1], x[0])
		}
	}
}

// A builder, a reviewer and the rubric checks of a project the work item does not change are
// refused: nothing falls back to the primary project.
func TestAProjectTheWorkDoesNotHaveIsRefused(t *testing.T) {
	h := newHarness(t)
	twoProjects(t, h)
	saveWork(t, h, store.Work{ID: "w", Title: "Both", Repo: "app", Base: "main", ExtraRepos: []store.WorkRepo{{Repo: "mobile", Base: "main"}}, IntegrationBranch: "main"})
	wk, err := h.srv.store.GetWork("w")
	if err != nil {
		t.Fatal(err)
	}
	a := workAgents{m: h.srv.sess, srv: h.srv}

	if _, _, err := a.StartBuilder(wk, work.BuilderSpec{Piece: "x", Repo: "elsewhere", SessionID: "b1", Name: "Build x", Model: "sonnet", Base: "main", Kickoff: "build"}); err == nil || !strings.Contains(err.Error(), `"elsewhere"`) {
		t.Fatalf("a builder in an unknown project: %v", err)
	}
	if _, err := h.srv.store.GetSession("b1"); err == nil {
		t.Fatal("the refused builder's session was created")
	}

	if _, err := a.StartReviewer(wk, work.ReviewerSpec{Piece: "x", SessionID: "r1", Name: "Review x", Model: "sonnet", Ref: "main", Kickoff: "review", Repos: []string{"elsewhere"}}); err == nil || !strings.Contains(err.Error(), `"elsewhere"`) {
		t.Fatalf("a reviewer in an unknown project: %v", err)
	}
	if _, err := h.srv.store.GetSession("r1"); err == nil {
		t.Fatal("the refused reviewer's session was created")
	}

	res := h.srv.runRubricChecks(wk, work.ChecksTarget{Repo: "elsewhere", Ref: "main"}, []factory.RubricCheck{{Name: "house/ok", Script: "print('ok')"}})
	if len(res) != 1 || res[0].Passed || !strings.Contains(res[0].Output, "does not change project elsewhere") {
		t.Fatalf("checks in an unknown project: %+v", res)
	}
}

// projectsGH gives each project a bare origin to push to and names it in its git settings
// (test.name), and puts a gh on the PATH that answers for the project it runs in: pull request #7 at
// https://github.com/o/<project>/pull/7, `pr view` from <project>.json in the state folder when the
// test wrote one, `pr merge` replacing that with <project>.merged.json. The bodies of `pr create` and
// `pr edit` are kept in <project>.create and <project>.edit; every call is logged as "<project>: args".
func projectsGH(t *testing.T, w *buildersHarness, projects map[string]string) (state string) {
	t.Helper()
	state = t.TempDir()
	for name, dir := range projects {
		origin := filepath.Join(t.TempDir(), name+".git")
		gitIn(t, "", "init", "-q", "--bare", "-b", "main", origin)
		gitIn(t, dir, "remote", "add", "origin", origin)
		gitIn(t, dir, "push", "-q", "-u", "origin", "main")
		gitIn(t, dir, "config", "test.name", name)
	}
	script := "#!/bin/sh\nR=$(git config --get test.name)\necho \"$R: $@\" >> '" + w.ghLog + "'\nS='" + state + "'\n" +
		"case \"$1 $2\" in\n" +
		"\"pr create\") printf '%s' \"$8\" > \"$S/$R.create\"; echo https://github.com/o/$R/pull/7;;\n" +
		"\"pr list\") echo '[]';;\n" +
		"\"pr view\") if [ -f \"$S/$R.json\" ]; then cat \"$S/$R.json\"; else echo '{\"number\":7,\"url\":\"https://github.com/o/'$R'/pull/7\",\"state\":\"OPEN\",\"title\":\"T\",\"baseRefName\":\"main\",\"headRefName\":\"x\"}'; fi;;\n" +
		"\"pr edit\") printf '%s' \"$5\" > \"$S/$R.edit\";;\n" +
		"\"pr merge\") if [ -f \"$S/$R.merged.json\" ]; then cp \"$S/$R.merged.json\" \"$S/$R.json\"; fi;;\n" +
		"\"repo view\") echo '{\"squashMergeAllowed\":true,\"mergeCommitAllowed\":true,\"rebaseMergeAllowed\":true}';;\n" +
		"\"run list\"|\"issue list\") echo '[]';;\n" +
		"api*) echo '[]';;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(w.home, "bin", "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return state
}

// setProjectPR makes gh's `pr view` in project answer p (`pr merge` answers merged, when given).
func setProjectPR(t *testing.T, w *buildersHarness, state, project string, p fakePR, merged *fakePR) {
	t.Helper()
	h := &prHarness{buildersHarness: w, head: w.work(w.workID()).IntegrationBranch}
	write := func(name string, p fakePR) {
		raw := strings.ReplaceAll(h.prJSON(p), "https://github.com/o/r/pull/7", "https://github.com/o/"+project+"/pull/7")
		if err := os.WriteFile(filepath.Join(state, name), []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(project+".json", p)
	if merged != nil {
		write(project+".merged.json", *merged)
	}
}

// workID is the harness's one commission.
func (w *buildersHarness) workID() string {
	w.t.Helper()
	items, err := w.srv.store.ListWork(true)
	if err != nil || len(items) != 1 {
		w.t.Fatalf("want one commission: %d, %v", len(items), err)
	}
	return items[0].ID
}

// ghLogOf are the gh calls made in a project.
func (w *buildersHarness) ghLogOf(project string) []string {
	var out []string
	for _, l := range w.logLines("gh.log") {
		if rest, ok := strings.CutPrefix(l, project+": "); ok {
			out = append(out, rest)
		}
	}
	return out
}

// buildPiece builds, reviews, accepts and merges a piece that is building.
func (w *buildersHarness) buildPiece(t *testing.T, id, mgr, piece string) {
	t.Helper()
	p := w.waitPiece(id, piece, "building")
	w.commitBuilder(t, p, "pkg/"+piece+"/"+piece+".txt", piece+"\n")
	w.mustTool(p.Session, "report_done", map[string]any{"summary": "built " + piece}, "")
	w.reviewPiece(id, piece, true)
	w.mustTool(mgr, "accept_piece", map[string]any{"piece": piece}, "")
	w.waitPiece(id, piece, "merged")
}

// completeWork has the whole change reviewed (with more than one piece) and the master complete it,
// then waits until the commission's pull requests are open.
func (w *buildersHarness) completeWork(t *testing.T, id, mgr string, prs int) {
	t.Helper()
	if pieces := w.detail(id).PieceCounts.Merged; pieces > 1 {
		var rv string
		w.pump("the whole-change reviewer", func() bool {
			wk := w.work(id)
			rec, err := w.srv.store.GetSession(wk.IntegrationReviewer)
			rv = wk.IntegrationReviewer
			return rv != "" && err == nil && rec.Worktree != ""
		})
		plan := w.mustTool(rv, "get_plan", nil, "")
		w.submitReviewWith(rv, plan["items"].([]any), true)
	}
	w.mustTool(mgr, "complete_work", map[string]any{"type": "feature", "report": "Both projects verified."}, "")
	w.pump("the pull requests are open", func() bool {
		d := w.detail(id)
		return d.Work.Phase == work.PhasePROpen && len(d.Deliverables) == prs
	})
}

// prsOf is GET /v1/work/{id}/prs.
func (w *buildersHarness) prsOf(id string) map[string]WorkPRReply {
	w.t.Helper()
	var got WorkPRsReply
	w.want(http.StatusOK, "GET", "/v1/work/"+id+"/prs", nil, &got)
	out := map[string]WorkPRReply{}
	for _, pr := range got.PRs {
		out[pr.Project] = pr
	}
	return out
}

// A commission in app and mobile, whose mobile piece depends on the app piece, opens one draft pull
// request in each project (cloud, with no piece, gets none). The primary project's deliverable keeps
// the key it had before projects. Each body lists its own piece, links the other pull request and
// says app's merges first. Both are listed by the detail and by /prs, though both are #7.
func TestACommissionInTwoProjectsOpensAPullRequestInEach(t *testing.T) {
	a, m := testPiece("a", 1, "pkg/a/**"), testPiece("m", 1, "pkg/m/**", "a")
	m.Repo = "mobile"
	w, id, mgr, app, mobile, cloud := commissionWithPieces(t, a, m)
	state := projectsGH(t, w, map[string]string{"app": app, "mobile": mobile, "cloud": cloud})
	w.buildPiece(t, id, mgr, "a")
	w.buildPiece(t, id, mgr, "m")
	w.completeWork(t, id, mgr, 2)

	for _, project := range []string{"app", "mobile"} {
		creates := 0
		for _, l := range w.ghLogOf(project) {
			if strings.HasPrefix(l, "pr create") {
				creates++
			}
		}
		if creates != 1 {
			t.Fatalf("%s: %d pull requests opened, want 1: %q", project, creates, w.ghLogOf(project))
		}
	}
	if slices.ContainsFunc(w.ghLogOf("cloud"), func(l string) bool { return strings.HasPrefix(l, "pr ") }) {
		t.Fatalf("cloud has no piece, so no pull request: %q", w.ghLogOf("cloud"))
	}
	primary, ok, _ := w.srv.store.EntryByIdem("deliverable:pr:" + id)
	extra, ok2, _ := w.srv.store.EntryByIdem("deliverable:pr:" + id + ":mobile")
	if !ok || !ok2 || primary.Data["repo"] != nil || extra.Data["repo"] != "mobile" || extra.Data["url"] != "https://github.com/o/mobile/pull/7" {
		t.Fatalf("the deliverables: %+v %+v", primary.Data, extra.Data)
	}
	for project, want := range map[string]struct{ own, other, link string }{
		"app":    {"**a: ", "**m: ", "- mobile: #7 https://github.com/o/mobile/pull/7\n"},
		"mobile": {"**m: ", "**a: ", "- app: #7 https://github.com/o/app/pull/7\n"},
	} {
		raw, err := os.ReadFile(filepath.Join(state, project+".edit"))
		body := string(raw)
		if err != nil || !strings.Contains(body, want.own) || strings.Contains(body, want.other) || !strings.Contains(body, want.link) ||
			!strings.Contains(body, "Merge app's #7 before mobile's #7: pieces of mobile build on pieces of app.") {
			t.Fatalf("%s's body lists its own piece, links the other and says which merges first (%v):\n%s", project, err, body)
		}
	}

	d := w.detail(id)
	if len(d.Deliverables) != 2 || d.Deliverables[0].Repo != "" || d.Deliverables[1].Repo != "mobile" {
		t.Fatalf("the deliverables, told apart by repository though both are #7: %+v", d.Deliverables)
	}
	integ := w.work(id).IntegrationBranch
	if len(d.Repos) != 3 || d.Repos[0].Repo != "app" || d.Repos[0].PR == nil || d.Repos[0].IntegrationBranch != integ ||
		d.Repos[1].Repo != "mobile" || d.Repos[1].PR == nil || d.Repos[1].PR.URL != "https://github.com/o/mobile/pull/7" ||
		d.Repos[2].Repo != "cloud" || d.Repos[2].PR != nil || d.Repos[2].IntegrationBranch != "" {
		t.Fatalf("repos: %+v", d.Repos)
	}
	prs := w.prsOf(id)
	if len(prs) != 2 || prs["app"].URL != "https://github.com/o/app/pull/7" || prs["mobile"].URL != "https://github.com/o/mobile/pull/7" {
		t.Fatalf("/prs: %+v", prs)
	}
	var one WorkPRReply
	w.want(http.StatusOK, "GET", "/v1/work/"+id+"/pr", nil, &one)
	if one.Project != "app" || one.URL != "https://github.com/o/app/pull/7" {
		t.Fatalf("/pr is the primary project's: %+v", one)
	}
	w.want(http.StatusOK, "GET", "/v1/work/"+id+"/pr?repo=mobile", nil, &one)
	if one.Project != "mobile" {
		t.Fatalf("/pr?repo=mobile: %+v", one)
	}
	if code := w.call("GET", "/v1/work/"+id+"/pr?repo=elsewhere", nil, nil); code != http.StatusBadRequest {
		t.Fatalf("a project the commission does not change: %d %s", code, w.lastBody)
	}
}

// The watcher polls both pull requests. The commission's phase is the least advanced open one's;
// ready and merge act on the pull request repo names and are refused for an unknown project or a
// pull request that is not in review. Merging one leaves the commission open; it ends merged with
// the other.
func TestTheWatcherDrivesEachPullRequestOfACommissionAcrossProjects(t *testing.T) {
	w, id, mgr, app, mobile, _ := commissionInProjects(t, map[string]string{"a": "", "m": "mobile"})
	state := projectsGH(t, w, map[string]string{"app": app, "mobile": mobile})
	w.buildPiece(t, id, mgr, "a")
	w.buildPiece(t, id, mgr, "m")
	w.completeWork(t, id, mgr, 2)
	poll := func() { w.srv.pollDuePRs(time.Now().Add(time.Hour)) }
	views := func(project string) int {
		n := 0
		for _, l := range w.ghLogOf(project) {
			if strings.HasPrefix(l, "pr view 7") {
				n++
			}
		}
		return n
	}

	setProjectPR(t, w, state, "app", fakePR{State: "OPEN", Draft: true, SHA: "a1", CI: "passing"}, nil)
	setProjectPR(t, w, state, "mobile", fakePR{State: "OPEN", Draft: true, SHA: "m1", CI: "pending"}, nil)
	appViews, mobileViews := views("app"), views("mobile")
	poll()
	if views("app") <= appViews || views("mobile") <= mobileViews {
		t.Fatal("the watcher reads both pull requests")
	}
	prs := w.prsOf(id)
	if p := w.work(id).Phase; p != work.PhasePROpen || prs["app"].PRPhase != work.PhaseDraftReady || prs["mobile"].PRPhase != work.PhasePROpen {
		t.Fatalf("phase %s, app %s, mobile %s: the least advanced sets it", p, prs["app"].PRPhase, prs["mobile"].PRPhase)
	}
	setProjectPR(t, w, state, "mobile", fakePR{State: "OPEN", Draft: true, SHA: "m1", CI: "passing"}, nil)
	poll()
	if p := w.work(id).Phase; p != work.PhaseDraftReady {
		t.Fatalf("both green drafts: %s", p)
	}

	if code := w.call("POST", "/v1/work/"+id+"/pr/ready?repo=elsewhere", nil, nil); code != http.StatusBadRequest {
		t.Fatalf("ready in an unknown project: %d %s", code, w.lastBody)
	}
	var reply WorkPRReply
	w.want(http.StatusOK, "POST", "/v1/work/"+id+"/pr/ready?repo=mobile", nil, &reply)
	if !slices.Contains(w.ghLogOf("mobile"), "pr ready 7") || slices.Contains(w.ghLogOf("app"), "pr ready 7") || reply.Project != "mobile" {
		t.Fatalf("ready marks mobile's pull request only: app %q, mobile %q", w.ghLogOf("app"), w.ghLogOf("mobile"))
	}
	setProjectPR(t, w, state, "mobile", fakePR{State: "OPEN", SHA: "m1", CI: "passing", MergeState: "CLEAN"},
		&fakePR{State: "MERGED", SHA: "m1", CI: "passing"})
	poll()
	if p := w.work(id).Phase; p != work.PhaseDraftReady || w.prsOf(id)["mobile"].PRPhase != work.PhaseInReview {
		t.Fatalf("app's draft holds the phase at draft_ready while mobile is in review: %s", p)
	}
	if code := w.call("POST", "/v1/work/"+id+"/pr/merge", nil, nil); code != http.StatusConflict {
		t.Fatalf("app's pull request is a draft, so it is not merged: %d %s", code, w.lastBody)
	}
	if code := w.call("POST", "/v1/work/"+id+"/pr/merge?repo=elsewhere", nil, nil); code != http.StatusBadRequest {
		t.Fatalf("a merge in an unknown project: %d %s", code, w.lastBody)
	}
	w.want(http.StatusOK, "POST", "/v1/work/"+id+"/pr/merge?repo=mobile", nil, &reply)
	if !slices.ContainsFunc(w.ghLogOf("mobile"), func(l string) bool { return strings.HasPrefix(l, "pr merge 7") }) ||
		slices.ContainsFunc(w.ghLogOf("app"), func(l string) bool { return strings.HasPrefix(l, "pr merge") }) {
		t.Fatalf("only mobile's pull request is merged: app %q", w.ghLogOf("app"))
	}
	if wk := w.work(id); wk.Closed || wk.Phase != work.PhaseDraftReady || reply.PRPhase != work.PhaseMerged {
		t.Fatalf("with app's pull request open the commission stays open: %s closed=%v, mobile %s", wk.Phase, wk.Closed, reply.PRPhase)
	}

	setProjectPR(t, w, state, "app", fakePR{State: "MERGED", SHA: "a1", CI: "passing"}, nil)
	poll()
	if wk := w.work(id); !wk.Closed || wk.Phase != work.PhaseMerged {
		t.Fatalf("both merged: %s closed=%v", wk.Phase, wk.Closed)
	}
}

// A commission whose pieces all change the extra project opens one pull request, in that project;
// the primary project's integration branch, which got no piece, is removed with its worktree. The
// commission ends when that pull request does.
func TestACommissionInTheExtraProjectOnlyOpensOnePullRequestThere(t *testing.T) {
	w, id, mgr, app, mobile, _ := commissionInProjects(t, map[string]string{"m": "mobile"})
	state := projectsGH(t, w, map[string]string{"app": app, "mobile": mobile})
	w.buildPiece(t, id, mgr, "m")
	integ := w.work(id).IntegrationBranch
	if gitx.BranchTip(app, integ) == "" {
		t.Fatal("setup: the primary project has its integration branch while building")
	}
	appInteg := w.work(id).IntegrationWorktree
	w.completeWork(t, id, mgr, 1)

	if slices.ContainsFunc(w.ghLogOf("app"), func(l string) bool { return strings.HasPrefix(l, "pr ") }) {
		t.Fatalf("app got no piece, so no pull request: %q", w.ghLogOf("app"))
	}
	d := w.detail(id)
	if len(d.Deliverables) != 1 || d.Deliverables[0].Repo != "mobile" || d.Deliverables[0].URL != "https://github.com/o/mobile/pull/7" {
		t.Fatalf("one pull request, in mobile: %+v", d.Deliverables)
	}
	if gitx.BranchTip(app, integ) != "" {
		t.Fatal("the primary project's empty integration branch is deleted")
	}
	if _, err := os.Stat(appInteg); err == nil {
		t.Fatal("the primary project's integration worktree is removed")
	}
	if gitx.BranchTip(mobile, integ) == "" {
		t.Fatal("mobile's integration branch, which its pull request is from, stays")
	}
	var one WorkPRReply
	w.want(http.StatusOK, "GET", "/v1/work/"+id+"/pr", nil, &one)
	if one.Project != "mobile" {
		t.Fatalf("/pr without a repo is the one pull request there is: %+v", one)
	}

	setProjectPR(t, w, state, "mobile", fakePR{State: "MERGED", SHA: "m1", CI: "passing"}, nil)
	w.srv.pollDuePRs(time.Now().Add(time.Hour))
	if wk := w.work(id); !wk.Closed || wk.Phase != work.PhaseMerged {
		t.Fatalf("the commission ends with its one pull request: %s closed=%v", wk.Phase, wk.Closed)
	}
}

// Deliverables are told apart by repository and number: #5 of two repositories is two pull
// requests, #5 twice of one is one.
func TestDeliverableKeyIsTheRepositoryAndNumber(t *testing.T) {
	app, mobile := deliverableKey("https://github.com/o/app/pull/5", 5), deliverableKey("https://github.com/o/mobile/pull/5", 5)
	if app == mobile || app != deliverableKey("https://github.com/O/App/pull/5", 5) {
		t.Fatalf("keys %q %q", app, mobile)
	}
	if deliverableKey("https://example.test/x", 0) != "https://example.test/x" {
		t.Fatal("without a number the link tells it apart")
	}
}
