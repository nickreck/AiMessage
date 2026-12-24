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
	var pieces []factory.Piece
	for _, pid := range slices.Sorted(maps.Keys(repoOf)) {
		p := testPiece(pid, 1, "pkg/"+pid+"/**")
		p.Repo = repoOf[pid]
		pieces = append(pieces, p)
	}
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
