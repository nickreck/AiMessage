//go:build integration

package recap

import (
	"sort"
	"testing"

	"github.com/nickreck/guild/internal/github"
	"github.com/nickreck/guild/internal/store"
)

// stubGHByOrigin is a gh whose pull requests live in the repository named by the folder's origin:
// a PR list on any branch finds PR #5 there, and viewing a URL answers with that PR in state.
func stubGHByOrigin(t *testing.T, state string) {
	t.Helper()
	stubBin(t, "gh", `R=$(git remote get-url origin | sed 's#.*github.com/##')
case "$1 $2" in
"pr list") echo '[{"number":5,"url":"https://github.com/'$R'/pull/5","state":"`+state+`","title":"T","baseRefName":"main","headRefName":"feature"}]';;
"pr view") echo '{"number":5,"url":"'$3'","state":"`+state+`","title":"T","baseRefName":"main","headRefName":"feature","statusCheckRollup":[],"comments":[],"reviews":[]}';;
*) echo '[]';;
esac`)
}

// twoProjects is a session on branch feature in two repositories, o/app (dir) and o/mobile (the
// extra worktree), each with a commit of its own beyond main.
func twoProjects(t *testing.T) (store.Session, string) {
	t.Helper()
	app := repo(t)
	git(t, app, "remote", "add", "origin", "https://github.com/o/app")
	git(t, app, "commit", "--allow-empty", "-m", "app change")
	mobile := repo(t)
	git(t, mobile, "remote", "add", "origin", "https://github.com/o/mobile")
	git(t, mobile, "commit", "--allow-empty", "-m", "mobile change")
	sess := session()
	sess.ExtraWorktrees = []store.SessionWorktree{{Repo: "mobile", RepoPath: mobile, Branch: "feature", BaseBranch: "main", Worktree: mobile}}
	return sess, app
}

func TestRefreshRecordsCommitsAndPRsOfEveryProject(t *testing.T) {
	stubGHByOrigin(t, "OPEN")
	sess, app := twoProjects(t)
	st := openStore(t)
	a, err := Refresh(st, sess, app)
	if err != nil || a.Error != "" {
		t.Fatalf("refresh: %v %q", err, a.Error)
	}
	var repos []string
	for _, p := range a.PRs {
		if p.Number != 5 {
			t.Fatalf("unexpected PR %+v", p)
		}
		repos = append(repos, p.Repo)
	}
	sort.Strings(repos)
	if len(repos) != 2 || repos[0] != "o/app" || repos[1] != "o/mobile" {
		t.Fatalf("PR #5 of both projects must be kept, got %v", repos)
	}
	subjects := map[string]bool{}
	for _, c := range a.Commits {
		subjects[c.Subject] = true
	}
	if !subjects["app change"] || !subjects["mobile change"] {
		t.Fatalf("the commits of both projects must be recorded, got %+v", a.Commits)
	}
}

func TestClosingThePRsOfEveryProjectIsSeenForEach(t *testing.T) {
	stubGHByOrigin(t, "OPEN")
	sess, app := twoProjects(t)
	st := openStore(t)
	if _, err := Refresh(st, sess, app); err != nil {
		t.Fatal(err)
	}
	stubGHByOrigin(t, "MERGED")
	a, err := Refresh(st, sess, app)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.NewlyClosed) != 2 || !ShouldClose(a) {
		t.Fatalf("both PR #5 went from open to merged: %+v", a.NewlyClosed)
	}
}

func TestRecordPRKeepsTheSameNumberInTwoRepositoriesApart(t *testing.T) {
	st := openStore(t)
	for _, url := range []string{"https://github.com/o/app/pull/5", "https://github.com/o/mobile/pull/5"} {
		if err := RecordPR(st, "s1", github.PR{Number: 5, URL: url, State: "OPEN"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := RecordPR(st, "s1", github.PR{Number: 5, URL: "https://github.com/o/mobile/pull/5", State: "MERGED"}); err != nil {
		t.Fatal(err)
	}
	prs, err := st.ListPRs("s1")
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]string{}
	for _, p := range prs {
		states[p.Repo] = p.State
	}
	if len(prs) != 2 || states["o/app"] != "OPEN" || states["o/mobile"] != "MERGED" {
		t.Fatalf("each repository's PR #5 is its own record: %+v", prs)
	}
}

func TestRecordPRWithoutAURLUpdatesTheRecordedPROfItsNumber(t *testing.T) {
	st := openStore(t)
	if err := RecordPR(st, "s1", github.PR{Number: 5, URL: "https://github.com/o/app/pull/5", State: "OPEN"}); err != nil {
		t.Fatal(err)
	}
	if err := RecordPR(st, "s1", github.PR{Number: 5, State: "MERGED"}); err != nil {
		t.Fatal(err)
	}
	prs, err := st.ListPRs("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(prs) != 1 || prs[0].State != "MERGED" || prs[0].URL != "https://github.com/o/app/pull/5" {
		t.Fatalf("a merge seen without its URL must update the one recorded PR: %+v", prs)
	}
}
