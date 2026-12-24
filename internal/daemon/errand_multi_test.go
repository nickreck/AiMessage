//go:build integration

package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/recap"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/ship"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// errandWithOrigins is errandInTwo with GitHub origins o/app and o/mobile, set after the create,
// which fetches origin, so nothing reaches the network.
func errandWithOrigins(t *testing.T, h *harness) sessions.Row {
	t.Helper()
	app, mobile := twoProjects(t, h)
	row := errandInTwo(t, h)
	h.waitLaunches(1)
	gitIn(t, app, "remote", "add", "origin", "https://github.com/o/app.git")
	gitIn(t, mobile, "remote", "add", "origin", "https://github.com/o/mobile.git")
	return row
}

// commitIn makes a commit in dir, beyond the branch's base.
func commitIn(t *testing.T, dir string) {
	t.Helper()
	gitIn(t, dir, "commit", "-q", "--allow-empty", "-m", "change")
}

// savePRs records pull request #5 of the session in each repository with its state.
func savePRs(t *testing.T, h *harness, id string, states map[string]string) {
	t.Helper()
	for repo, state := range states {
		if err := h.srv.store.SavePR(id, store.SessionPR{Number: 5, URL: "https://github.com/" + repo + "/pull/5", State: state}, nil); err != nil {
			t.Fatal(err)
		}
	}
}

// closeAfterPR5Ended runs the close check as a refresh that just saw PR #5 end does.
func closeAfterPR5Ended(t *testing.T, h *harness, id string) bool {
	t.Helper()
	row, err := h.srv.sess.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	a, err := recap.Load(h.srv.store, id)
	if err != nil {
		t.Fatal(err)
	}
	a.NewlyClosed = []int{5}
	h.srv.closeIfDone(row.Session, a)
	stored, err := h.srv.store.GetSession(id)
	if err != nil {
		t.Fatal(err)
	}
	return stored.Closed
}

func TestSessionJSONCarriesExtraWorktrees(t *testing.T) {
	h := newHarness(t)
	twoProjects(t, h)
	row := errandInTwo(t, h)
	var raw map[string]json.RawMessage
	h.want(200, "GET", "/v1/sessions/"+row.ID, nil, &raw)
	var trees []store.SessionWorktree
	if err := json.Unmarshal(raw["extra_worktrees"], &trees); err != nil || len(trees) != 1 || trees[0].Repo != "mobile" {
		t.Fatalf("extra_worktrees = %s (%v)", raw["extra_worktrees"], err)
	}
}

func TestQuickErrandInTwoProjectsGetsThePromptForEach(t *testing.T) {
	srv := &Server{}
	one := store.Session{Role: sessions.RoleQuick, Repo: "app", Worktree: "/w/app", Branch: "agent/x"}
	if got := srv.roleProfile(one).AppendSystemPrompt; got != work.QuickPrompt() {
		t.Fatalf("a quick errand in one project must keep the quick prompt, got:\n%s", got)
	}
	two := one
	two.ExtraWorktrees = []store.SessionWorktree{{Repo: "mobile", Worktree: "/w/mobile", Branch: "agent/x"}}
	if got := srv.roleProfile(two).AppendSystemPrompt; !strings.Contains(got, "- mobile: /w/mobile, branch agent/x") {
		t.Fatalf("a quick errand in two projects must be told about each:\n%s", got)
	}
}

func TestErrandInTwoProjectsStaysOpenWhileAProjectWithCommitsHasNoPR(t *testing.T) {
	h := newHarness(t)
	row := errandWithOrigins(t, h)
	commitIn(t, row.Worktree)
	commitIn(t, row.ExtraWorktrees[0].Worktree)
	savePRs(t, h, row.ID, map[string]string{"o/app": "MERGED"})
	if closeAfterPR5Ended(t, h, row.ID) {
		t.Fatal("mobile has commits and no pull request: the errand is not finished")
	}
}

func TestErrandInTwoProjectsStaysOpenWhileAProjectsPRIsOpen(t *testing.T) {
	h := newHarness(t)
	row := errandWithOrigins(t, h)
	commitIn(t, row.Worktree)
	commitIn(t, row.ExtraWorktrees[0].Worktree)
	savePRs(t, h, row.ID, map[string]string{"o/app": "MERGED", "o/mobile": "OPEN"})
	if closeAfterPR5Ended(t, h, row.ID) {
		t.Fatal("mobile's pull request is open: the errand is not finished")
	}
}

func TestErrandInTwoProjectsClosesOnceEveryPRHasEnded(t *testing.T) {
	h := newHarness(t)
	row := errandWithOrigins(t, h)
	commitIn(t, row.Worktree)
	commitIn(t, row.ExtraWorktrees[0].Worktree)
	savePRs(t, h, row.ID, map[string]string{"o/app": "MERGED", "o/mobile": "CLOSED"})
	if !closeAfterPR5Ended(t, h, row.ID) {
		t.Fatal("every project's pull request ended: the errand is finished")
	}
}

func TestErrandInTwoProjectsIsNotHeldByAProjectWithoutCommits(t *testing.T) {
	h := newHarness(t)
	row := errandWithOrigins(t, h)
	commitIn(t, row.Worktree)
	savePRs(t, h, row.ID, map[string]string{"o/app": "MERGED"})
	if !closeAfterPR5Ended(t, h, row.ID) {
		t.Fatal("mobile was not changed, so app's merged pull request finishes the errand")
	}
}

// A session in one project closes when its PR ends, as before, even with commits no PR names.
func TestErrandInOneProjectClosesWhenItsPREnds(t *testing.T) {
	h := newHarness(t)
	twoProjects(t, h)
	row := h.create(sessions.CreateRequest{Repo: "app", Tool: "claude", Model: "opus", Name: "one", Prompt: "p"})
	h.waitLaunches(1)
	commitIn(t, row.Worktree)
	savePRs(t, h, row.ID, map[string]string{"o/fork": "MERGED"})
	if !closeAfterPR5Ended(t, h, row.ID) {
		t.Fatal("a session in one project closes when its pull request ends")
	}
}

// stubGHLoggingDir is a gh that logs the folder it runs in with its arguments, and views PR N as
// an open PR of the folder's origin repository.
func stubGHLoggingDir(t *testing.T, h *harness) string {
	t.Helper()
	log := filepath.Join(h.home, "gh.log")
	stubGHInPath(t, h, `echo "$(pwd -P) $*" >> '`+log+`'
R=$(git remote get-url origin | sed 's#.*github.com/##; s#\.git$##')
case "$1 $2" in
"pr view") echo '{"number":'$3',"url":"https://github.com/'$R'/pull/'$3'","state":"OPEN","title":"T","baseRefName":"main","headRefName":"x"}';;
esac`)
	return log
}

// ghRanIn reports whether the logged gh calls include one with args run in dir.
func ghRanIn(t *testing.T, log, dir, args string) bool {
	t.Helper()
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(string(raw), realPath(dir)+" "+args)
}

// prStates are the session's recorded pull requests by repository and number.
func prStates(t *testing.T, h *harness, id string) map[string]string {
	t.Helper()
	prs, err := h.srv.store.ListPRs(id)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, p := range prs {
		out[p.Repo] = p.State
	}
	return out
}

func TestShipInAnExtraProjectCommitsThere(t *testing.T) {
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@x")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@x")
	h := newHarness(t)
	twoProjects(t, h)
	row := errandInTwo(t, h)
	mobile := row.ExtraWorktrees[0].Worktree
	if err := os.WriteFile(filepath.Join(mobile, "m.txt"), []byte("m\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/ship", ShipRequest{Repo: "mobile", Request: shipCommit("mobile change")}, nil)
	if got := gitIn(t, mobile, "log", "-1", "--format=%s"); got != "mobile change" {
		t.Fatalf("mobile's last commit is %q", got)
	}
	if got := gitIn(t, row.Worktree, "log", "-1", "--format=%s"); got == "mobile change" {
		t.Fatal("the commit landed in app")
	}
	h.want(400, "POST", "/v1/sessions/"+row.ID+"/ship", ShipRequest{Repo: "nope", Request: shipCommit("x")}, nil)
	h.want(400, "POST", "/v1/sessions/"+row.ID+"/ship/text?repo=nope", nil, nil)
}

func TestMergeAndAttachInAnExtraProjectUseItsFolder(t *testing.T) {
	h := newHarness(t)
	row := errandWithOrigins(t, h)
	log := stubGHLoggingDir(t, h)
	mobile := row.ExtraWorktrees[0].Worktree
	commitIn(t, row.Worktree) // app's change has no PR yet, so the merge below must not close the errand

	var pr struct {
		URL string `json:"url"`
	}
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/pr", SessionPRRequest{Number: 5, Repo: "mobile"}, &pr)
	if !ghRanIn(t, log, mobile, "pr view 5") || pr.URL != "https://github.com/o/mobile/pull/5" {
		t.Fatalf("the PR must be looked up in mobile's folder: %+v", pr)
	}
	if got := prStates(t, h, row.ID); got["o/mobile"] != "OPEN" {
		t.Fatalf("recorded %v", got)
	}

	h.want(200, "POST", "/v1/sessions/"+row.ID+"/merge", SessionMergeRequest{Repo: "mobile"}, nil)
	if !ghRanIn(t, log, mobile, "pr merge 5") {
		t.Fatal("merge without a number must merge mobile's open PR in mobile's folder")
	}
	if got := prStates(t, h, row.ID); got["o/mobile"] != "MERGED" {
		t.Fatalf("recorded %v", got)
	}
	stored, err := h.srv.store.GetSession(row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Closed || stored.PRNumber != 0 {
		t.Fatalf("the errand must stay open, without mobile's PR as its own: closed %v, PR %d", stored.Closed, stored.PRNumber)
	}

	h.want(400, "POST", "/v1/sessions/"+row.ID+"/merge", SessionMergeRequest{Repo: "mobile"}, nil)
	h.want(400, "POST", "/v1/sessions/"+row.ID+"/pr", SessionPRRequest{Detach: true, Repo: "mobile"}, nil)
	for _, path := range []string{"/merge", "/pr"} {
		h.want(400, "POST", "/v1/sessions/"+row.ID+path, map[string]any{"number": 5, "repo": "nope"}, nil)
	}
}

func TestAttachWithoutARepoUsesThePrimaryProject(t *testing.T) {
	h := newHarness(t)
	row := errandWithOrigins(t, h)
	log := stubGHLoggingDir(t, h)
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/pr", SessionPRRequest{Number: 7}, nil)
	if !ghRanIn(t, log, row.Worktree, "pr view 7") {
		t.Fatal("the PR must be looked up in app's folder")
	}
	stored, err := h.srv.store.GetSession(row.ID)
	if err != nil || stored.PRNumber != 7 {
		t.Fatalf("the primary project's PR is the session's own: %d %v", stored.PRNumber, err)
	}
}

// shipCommit is a ship request that only commits, with message.
func shipCommit(message string) ship.Request {
	return ship.Request{Commit: true, Message: message}
}
