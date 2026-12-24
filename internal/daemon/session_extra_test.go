//go:build integration

package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/readonly"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
)

// twoProjects adds two throwaway repositories to the project list, as app and mobile, and returns
// their folders.
func twoProjects(t *testing.T, h *harness) (app, mobile string) {
	t.Helper()
	app, mobile = gitRepo(t), gitRepo(t)
	cfg, err := h.srv.store.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Repos = append(cfg.Repos, config.Repo{Name: "app", Path: app}, config.Repo{Name: "mobile", Path: mobile})
	if err := h.srv.store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	return app, mobile
}

// errandInTwo starts an ordinary session in app with mobile as its extra project.
func errandInTwo(t *testing.T, h *harness) sessions.Row {
	t.Helper()
	return h.create(sessions.CreateRequest{Repo: "app", ExtraRepos: []sessions.RepoRef{{Repo: "mobile"}},
		Tool: "claude", Model: "opus", Name: "both", Prompt: "change both"})
}

// wantOnBranch fails unless dir is a worktree with branch checked out.
func wantOnBranch(t *testing.T, dir, branch string) {
	t.Helper()
	if got := gitIn(t, dir, "rev-parse", "--abbrev-ref", "HEAD"); got != branch {
		t.Fatalf("%s is on %q, want %q", dir, got, branch)
	}
}

// A session in two projects gets a worktree in each, on one branch name, keeps both on its record,
// and hands the extra one to the agent as --add-dir.
func TestSessionInTwoProjectsHasAWorktreeInEach(t *testing.T) {
	h := newHarness(t)
	_, mobile := twoProjects(t, h)
	row := errandInTwo(t, h)
	if row.Branch == "" || row.Worktree == "" || len(row.ExtraWorktrees) != 1 {
		t.Fatalf("row %+v", row.Session)
	}
	extra := row.ExtraWorktrees[0]
	if extra.Repo != "mobile" || extra.RepoPath != mobile || extra.Branch != row.Branch || extra.BaseBranch != "main" {
		t.Fatalf("extra worktree %+v, want mobile on %s from main", extra, row.Branch)
	}
	if extra.Worktree != filepath.Join(paths.Worktrees(), "mobile", gitx.Slug(row.Branch)) {
		t.Fatalf("extra worktree folder %s", extra.Worktree)
	}
	wantOnBranch(t, row.Worktree, row.Branch)
	wantOnBranch(t, extra.Worktree, row.Branch)
	if _, err := os.Stat(filepath.Join(extra.Worktree, ".env")); err != nil {
		t.Error("the extra worktree did not get the ignored files copied, as the primary does")
	}
	stored, err := h.srv.store.GetSession(row.ID)
	if err != nil || len(stored.ExtraWorktrees) != 1 || stored.ExtraWorktrees[0] != extra {
		t.Fatalf("stored %+v %v", stored.ExtraWorktrees, err)
	}
	argv := h.waitLaunches(1)[0]
	if !strings.Contains(argv, "--add-dir "+extra.Worktree) {
		t.Fatalf("argv lacks the extra folder:\n%s", argv)
	}
}

// The preflight reports a branch that is checked out elsewhere in an extra project, and the create
// is refused for it.
func TestPreflightReportsAConflictInAnExtraProject(t *testing.T) {
	h := newHarness(t)
	app, mobile := twoProjects(t, h)
	gitIn(t, app, "branch", "feature")
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	gitIn(t, mobile, "worktree", "add", "-q", "-b", "feature", elsewhere)
	req := sessions.CreateRequest{Repo: "app", Branch: "feature", ExtraRepos: []sessions.RepoRef{{Repo: "mobile"}}, Tool: "claude", Model: "opus", Prompt: "p"}
	var pre sessions.Preflight
	h.want(200, "POST", "/v1/sessions/preflight", req, &pre)
	if pre.OK || len(pre.Conflicts) != 1 || !strings.Contains(pre.Conflicts[0], "feature is already checked out at") || !strings.Contains(pre.Conflicts[0], "elsewhere") {
		t.Fatalf("preflight %+v, want one conflict naming the mobile checkout", pre)
	}
	if code := h.call("POST", "/v1/sessions", req, nil); code == 200 {
		t.Fatal("a create with a conflict in an extra project must fail")
	}
	if _, err := os.Stat(filepath.Join(paths.Worktrees(), "app", "feature")); err == nil {
		t.Fatal("the refused create left the primary worktree behind")
	}
}

// A restart brings back an extra worktree that was removed, from the branch, and gives it to the
// agent again.
func TestRestoreRecreatesAMissingExtraWorktree(t *testing.T) {
	h := newHarness(t)
	_, mobile := twoProjects(t, h)
	row := errandInTwo(t, h)
	h.waitLaunches(1)
	extra := row.ExtraWorktrees[0].Worktree
	gitIn(t, mobile, "worktree", "remove", "--force", extra)

	restarted := sessions.New(h.srv.store, events.New(), "guild")
	t.Cleanup(restarted.Shutdown)
	if err := restarted.Restore(); err != nil {
		t.Fatal(err)
	}
	wantOnBranch(t, extra, row.Branch)
	if argv := h.waitLaunches(2)[1]; !strings.Contains(argv, "--add-dir "+extra) {
		t.Fatalf("the restored launch lacks the extra folder:\n%s", argv)
	}
}

// Closing a session removes the worktree in every project, and reopening it brings them all back.
func TestCloseAndReopenCoverEveryProject(t *testing.T) {
	h := newHarness(t)
	twoProjects(t, h)
	row := errandInTwo(t, h)
	h.waitLaunches(1)
	extra := row.ExtraWorktrees[0].Worktree
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/close", nil, nil)
	for _, dir := range []string{row.Worktree, extra} {
		if _, err := os.Stat(dir); err == nil {
			t.Fatalf("closing left %s", dir)
		}
	}
	if _, err := h.srv.sess.Reopen(row.ID); err != nil {
		t.Fatal(err)
	}
	wantOnBranch(t, row.Worktree, row.Branch)
	wantOnBranch(t, extra, row.Branch)
}

// A closed session's branch in a project is deleted only when the PRs made in that project all
// ended and one merged; an open PR in another project keeps only that project's branch.
func TestClosedSessionDeletesEachProjectsBranchByItsOwnPRs(t *testing.T) {
	h := newHarness(t)
	app, mobile := twoProjects(t, h)
	row := errandInTwo(t, h)
	h.waitLaunches(1)
	// Set after the create, which fetches origin: nothing here may reach the network.
	gitIn(t, app, "remote", "add", "origin", "https://github.com/o/app.git")
	gitIn(t, mobile, "remote", "add", "origin", "git@github.com:o/Mobile.git")
	savePR := func(url, state string) {
		t.Helper()
		if err := h.srv.store.SavePR(row.ID, store.SessionPR{Number: 5, URL: url, State: state, Head: row.Branch}, nil); err != nil {
			t.Fatal(err)
		}
	}
	savePR("https://github.com/o/app/pull/5", "MERGED")
	savePR("https://github.com/o/mobile/pull/5", "OPEN")
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/close", nil, nil)
	if gitx.BranchTip(app, row.Branch) != "" {
		t.Error("the branch in app, whose PR merged, was kept")
	}
	if gitx.BranchTip(mobile, row.Branch) == "" {
		t.Fatal("the branch in mobile, whose PR is open, was deleted")
	}
	savePR("https://github.com/o/mobile/pull/5", "MERGED")
	if _, err := h.srv.sess.Reopen(row.ID); err != nil {
		t.Fatal(err)
	}
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/close", nil, nil)
	if gitx.BranchTip(mobile, row.Branch) != "" {
		t.Error("the branch in mobile was kept after its PR merged")
	}
}

// An extra project whose origin is not on GitHub cannot be matched to any PR, so its branch is
// kept on close even when every PR the session made merged; the primary's branch still goes.
func TestClosedSessionKeepsTheBranchOfAProjectWithoutAGitHubOrigin(t *testing.T) {
	h := newHarness(t)
	app, mobile := twoProjects(t, h)
	row := errandInTwo(t, h)
	h.waitLaunches(1)
	gitIn(t, app, "remote", "add", "origin", "https://github.com/o/app.git")
	for _, url := range []string{"https://github.com/o/app/pull/5", "https://github.com/o/mobile/pull/5"} {
		if err := h.srv.store.SavePR(row.ID, store.SessionPR{Number: 5, URL: url, State: "MERGED", Head: row.Branch}, nil); err != nil {
			t.Fatal(err)
		}
	}
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/close", nil, nil)
	if gitx.BranchTip(app, row.Branch) != "" {
		t.Error("the branch in app, whose PR merged, was kept")
	}
	if gitx.BranchTip(mobile, row.Branch) == "" {
		t.Error("the branch in mobile, which has no GitHub origin, was deleted")
	}
}

// A session in one project still counts every PR it made, whatever repository the URL names.
func TestClosedSessionInOneProjectCountsAllItsPRs(t *testing.T) {
	h := newHarness(t)
	app, _ := twoProjects(t, h)
	row := h.create(sessions.CreateRequest{Repo: "app", Tool: "claude", Model: "opus", Name: "one", Prompt: "p"})
	h.waitLaunches(1)
	if err := h.srv.store.SavePR(row.ID, store.SessionPR{Number: 7, URL: "https://github.com/o/fork/pull/7", State: "MERGED"}, nil); err != nil {
		t.Fatal(err)
	}
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/close", nil, nil)
	if gitx.BranchTip(app, row.Branch) != "" {
		t.Error("a merged PR must free the branch of a session in one project, as before")
	}
}

// A read-only session in two projects gets a scratch in each, a baseline of each, the sandbox
// keeps git out of both, and removing the session removes both scratches and baselines.
func TestReadonlySessionInTwoProjectsHasAScratchInEach(t *testing.T) {
	h, _ := readonlyHarness(t)
	_, mobile := twoProjects(t, h)
	row := h.createReadonly("app", func(r *sessions.CreateRequest) { r.ExtraRepos = []sessions.RepoRef{{Repo: "mobile"}} })
	if len(row.ExtraWorktrees) != 1 {
		t.Fatalf("extra worktrees %+v", row.ExtraWorktrees)
	}
	extra := row.ExtraWorktrees[0]
	if extra.Worktree != readonly.ScratchPath("mobile", row.ID) || extra.Branch != "" || !sessions.ScratchTree(row.Session, extra) {
		t.Fatalf("extra %+v is not a scratch", extra)
	}
	if st, err := gitx.Status(extra.Worktree); err != nil || st.Branch != "HEAD" {
		t.Fatalf("extra scratch is not detached: %v %v", st, err)
	}
	if branches, _ := gitx.Branches(mobile); len(branches) != 1 {
		t.Errorf("a read-only session must not make a branch in an extra project: %v", branches)
	}
	if _, ok := readonly.LoadBaseline(readonly.TreeKey(row.ID, 1)); !ok {
		t.Error("no baseline of the extra scratch")
	}
	argv := h.waitRoLaunches(1)[0]
	wantReadonlyArgv(t, "two projects", argv)
	if !strings.Contains(argv, "--add-dir "+extra.Worktree) {
		t.Errorf("argv lacks the extra scratch:\n%s", argv)
	}
	wantReadonlySettings(t, "two projects", row.ID, mobile)

	if err := h.srv.sess.Remove(row.ID); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{row.Worktree, extra.Worktree} {
		if _, err := os.Stat(dir); err == nil {
			t.Errorf("removing the session left %s", dir)
		}
	}
	if _, ok := readonly.LoadBaseline(readonly.TreeKey(row.ID, 1)); ok {
		t.Error("removing the session left the extra scratch's baseline")
	}
}

// Closing a read-only session in two projects removes both scratches and every baseline.
func TestClosingAReadonlySessionRemovesEveryScratch(t *testing.T) {
	h, _ := readonlyHarness(t)
	twoProjects(t, h)
	row := h.createReadonly("app", func(r *sessions.CreateRequest) { r.ExtraRepos = []sessions.RepoRef{{Repo: "mobile"}} })
	h.waitRoLaunches(1)
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/close", nil, nil)
	for _, dir := range []string{row.Worktree, row.ExtraWorktrees[0].Worktree} {
		if _, err := os.Stat(dir); err == nil {
			t.Errorf("closing left %s", dir)
		}
	}
	for i := range 2 {
		if _, ok := readonly.LoadBaseline(readonly.TreeKey(row.ID, i)); ok {
			t.Errorf("closing left the baseline of folder %d", i)
		}
	}
}
