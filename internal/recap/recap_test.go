package recap

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/aimessage/internal/github"
	"github.com/nickreck/aimessage/internal/status"
	"github.com/nickreck/aimessage/internal/store"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// stubBin puts an executable script named name first on PATH and returns its path.
func stubBin(t *testing.T, name, script string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return path
}

const prView = `{"number":7,"url":"https://github.com/o/r/pull/7","state":"OPEN","title":"Speed up CI","baseRefName":"main","headRefName":"feature","isDraft":false,"reviewDecision":"CHANGES_REQUESTED",
"statusCheckRollup":[{"__typename":"CheckRun","name":"build","status":"COMPLETED","conclusion":"SUCCESS","detailsUrl":"d1"},
{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"FAILURE","detailsUrl":"d2"},
{"__typename":"StatusContext","context":"lint","state":"PENDING","targetUrl":"d3"}],
"comments":[{"id":"c1","author":{"login":"ann"},"body":"please rebase","url":"cu","createdAt":"2026-01-02T00:00:00Z"}],
"reviews":[{"id":"r1","author":{"login":"bob"},"body":"","state":"COMMENTED","submittedAt":"2026-01-01T00:00:00Z"},
{"id":"r2","author":{"login":"bob"},"body":"needs tests","state":"CHANGES_REQUESTED","submittedAt":"2026-01-03T00:00:00Z"}]}`

func stubGH(t *testing.T) {
	t.Helper()
	stubBin(t, "gh", `case "$1 $2" in
"pr list") echo '[{"number":7,"url":"https://github.com/o/r/pull/7","state":"OPEN","title":"Speed up CI","baseRefName":"main","headRefName":"feature"},{"number":3,"url":"https://github.com/o/r/pull/3","state":"MERGED","title":"Earlier","baseRefName":"main","headRefName":"feature"}]';;
"pr view") if [ "${3##*/}" = 7 ]; then echo '`+strings.ReplaceAll(prView, "\n", "")+`'; else echo '{"number":3,"url":"https://github.com/o/r/pull/3","state":"MERGED","title":"Earlier","baseRefName":"main","headRefName":"feature","statusCheckRollup":[],"comments":[],"reviews":[]}'; fi;;
"api repos/o/r/pulls/7/comments") echo '[{"id":99,"user":{"login":"cy"},"body":"nit here","path":"a.go","html_url":"iu","created_at":"2026-01-02T12:00:00Z"}]';;
*) echo '[]';;
esac`)
}

func repo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	git(t, dir, "init", "-b", "main")
	git(t, dir, "config", "user.email", "t@example.com")
	git(t, dir, "config", "user.name", "Test")
	git(t, dir, "commit", "--allow-empty", "-m", "init")
	git(t, dir, "checkout", "-b", "feature")
	git(t, dir, "commit", "--allow-empty", "-m", "first change")
	git(t, dir, "commit", "--allow-empty", "-m", "second change")
	return dir
}

func session() store.Session {
	return store.Session{ID: "s1", Name: "speed up ci", Branch: "feature", BaseBranch: "main", Status: "idle", Prompt: "make CI faster"}
}

func TestRefreshRecordsCommitsPRsChecksAndComments(t *testing.T) {
	stubGH(t)
	dir := repo(t)
	st := openStore(t)
	a, err := Refresh(st, session(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if a.Error != "" {
		t.Fatalf("unexpected error %q", a.Error)
	}
	if len(a.Commits) != 2 {
		t.Fatalf("commits ahead of main: %+v", a.Commits)
	}
	if len(a.PRs) != 2 || a.PRs[0].Number != 7 || a.PRs[1].State != "MERGED" {
		t.Fatalf("both PRs on the branch, open and merged: %+v", a.PRs)
	}
	pr := a.PRs[0]
	if pr.CI != "failing" || len(pr.Checks) != 3 || pr.Review != "CHANGES_REQUESTED" {
		t.Fatalf("CI rolls up to failing: %+v", pr)
	}
	// Comment, bare COMMENTED review dropped, review with text, inline comment.
	if len(pr.Comments) != 3 {
		t.Fatalf("comments: %+v", pr.Comments)
	}
	if pr.Comments[0].Body != "please rebase" || pr.Comments[1].Kind != "inline" || !strings.Contains(pr.Comments[2].Body, "needs tests") {
		t.Fatalf("comments must be ordered oldest first: %+v", pr.Comments)
	}
	if !strings.Contains(a.Line, "2 commits") || !strings.Contains(a.Line, "CI failing on #7") || !strings.Contains(a.Line, "3 comments") {
		t.Fatalf("line %q", a.Line)
	}
}

func TestRefreshKeepsRecordWhenGitHubFails(t *testing.T) {
	stubGH(t)
	dir := repo(t)
	st := openStore(t)
	if _, err := Refresh(st, session(), dir); err != nil {
		t.Fatal(err)
	}
	stubBin(t, "gh", `echo "gh: not logged in" >&2; exit 1`)
	a, err := Refresh(st, session(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if a.Error == "" || len(a.PRs) != 2 || len(a.Commits) != 2 {
		t.Fatalf("a gh failure must be reported and the record kept: %+v", a)
	}
}

func TestRecordPRKeepsChecksAndComments(t *testing.T) {
	stubGH(t)
	dir := repo(t)
	st := openStore(t)
	if _, err := Refresh(st, session(), dir); err != nil {
		t.Fatal(err)
	}
	tr, err := RecordPR(st, "s1", github.PR{Number: 7, URL: "https://github.com/o/r/pull/7", State: "OPEN"}, status.PREvent{Kind: status.PRMergedHere})
	if err != nil || tr.To != status.PRMerged || !tr.Ended {
		t.Fatalf("%+v %v", tr, err)
	}
	prs, _ := st.ListPRs("s1")
	if prs[0].State != "MERGED" || prs[0].Title != "Speed up CI" || len(prs[0].Comments) != 3 || prs[0].CI != "failing" {
		t.Fatalf("a state update must not lose the title, checks or comments: %+v", prs[0])
	}
}

func TestSummarizeUsesCheapestModelOnceThenCache(t *testing.T) {
	stubGH(t)
	dir := repo(t)
	st := openStore(t)
	sess := session()
	a, _ := Refresh(st, sess, dir)
	log := filepath.Join(t.TempDir(), "claude.log")
	bin := stubBin(t, "claude", `echo run >> '`+log+`.runs'; echo "$@" >> '`+log+`'; echo "Two PRs, CI failing on #7."`)

	got, err := Summarize(st, sess, a, bin, 5*time.Second)
	if err != nil || got.Source != "model" || got.Model != "haiku" || got.Text != "Two PRs, CI failing on #7." {
		t.Fatalf("%+v %v", got, err)
	}
	raw, _ := os.ReadFile(log)
	if !strings.Contains(string(raw), "--model haiku") || !strings.Contains(string(raw), "make CI faster") || strings.Contains(string(raw), "diff --git") {
		t.Fatalf("must ask haiku about the short digest: %s", raw)
	}
	again, _ := Summarize(st, sess, a, bin, 5*time.Second)
	if again.Source != "cache" || again.Text != got.Text {
		t.Fatalf("unchanged activity must reuse the summary: %+v", again)
	}
	if n := strings.Count(string(mustRead(t, log+".runs")), "run"); n != 1 {
		t.Fatalf("claude ran %d times, want 1", n)
	}
	if _, ok, stale := Cached(st, sess, a); !ok || stale {
		t.Fatalf("cached summary should be fresh: ok=%v stale=%v", ok, stale)
	}
	a.Commits = append(a.Commits, store.SessionCommit{SHA: "z", Subject: "third change"})
	if _, ok, stale := Cached(st, sess, a); !ok || !stale {
		t.Fatalf("new activity must mark the summary stale: ok=%v stale=%v", ok, stale)
	}
}

func TestSummarizeFallsBackToFreeLine(t *testing.T) {
	st := openStore(t)
	sess := session()
	empty := Activity{Line: Line(nil, nil)}
	if got, _ := Summarize(st, sess, empty, "/nonexistent/claude", time.Second); got.Source != "local" || got.Text != "No commits or pull requests yet" {
		t.Fatalf("nothing recorded must not call a model: %+v", got)
	}
	a := Activity{PRs: []store.SessionPR{{Number: 1, State: "OPEN", CI: "passing"}}}
	a.Line = Line(a.PRs, nil)
	if got, _ := Summarize(st, sess, a, "", time.Second); got.Source != "local" || !strings.Contains(got.Text, "CI green") {
		t.Fatalf("no claude must give the local line: %+v", got)
	}
	bin := stubBin(t, "claude", `echo boom >&2; exit 1`)
	if got, _ := Summarize(st, sess, a, bin, time.Second); got.Source != "local" {
		t.Fatalf("a failing model must fall back to the local line: %+v", got)
	}
	if _, ok, _ := Cached(st, sess, a); ok {
		t.Fatal("a local fallback must not be cached as a model summary")
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// stubPR makes gh report one PR on the branch whose state is read from a file,
// so a test can close it between refreshes.
func stubPR(t *testing.T, state string) (setState func(string)) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "state")
	setState = func(s string) {
		if err := os.WriteFile(file, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	setState(state)
	stubBin(t, "gh", `S=$(cat '`+file+`')
case "$1 $2" in
"pr list") echo '[{"number":5,"url":"u","state":"'$S'","title":"T","baseRefName":"main","headRefName":"feature"}]';;
"pr view") echo '{"number":5,"url":"u","state":"'$S'","title":"T","baseRefName":"main","headRefName":"feature","statusCheckRollup":[],"comments":[],"reviews":[]}';;
*) echo '[]';;
esac`)
	return setState
}

func TestClosingAnOpenPRMarksSessionFinished(t *testing.T) {
	set := stubPR(t, "OPEN")
	dir := repo(t)
	st := openStore(t)
	a, err := Refresh(st, session(), dir)
	if err != nil || ShouldClose(a) {
		t.Fatalf("an open PR must not close the session: %v %+v", err, a.NewlyClosed)
	}
	if !HasOpenPR(st, "s1") {
		t.Fatal("the open PR must be recorded so it gets polled")
	}
	set("CLOSED")
	a, _ = Refresh(st, session(), dir)
	if !ShouldClose(a) || len(a.NewlyClosed) != 1 || a.NewlyClosed[0] != 5 {
		t.Fatalf("an open PR that closed must close the session: %+v", a.NewlyClosed)
	}
	again, _ := Refresh(st, session(), dir)
	if ShouldClose(again) {
		t.Fatal("the close must be seen once, so reopening the session is not undone")
	}
	if HasOpenPR(st, "s1") {
		t.Fatal("a closed PR must stop being polled")
	}
}

func TestPRFirstSeenClosedDoesNotCloseButMergeAfterOpenDoes(t *testing.T) {
	set := stubPR(t, "CLOSED")
	dir := repo(t)
	st := openStore(t)
	if a, _ := Refresh(st, session(), dir); ShouldClose(a) {
		t.Fatal("an old closed PR found for the first time is history")
	}
	st2 := openStore(t)
	set("OPEN")
	_, _ = Refresh(st2, session(), dir)
	set("MERGED")
	if a, _ := Refresh(st2, session(), dir); !ShouldClose(a) {
		t.Fatal("an open PR that merged must close the session")
	}
}

func TestSessionRowPRCountsAsPreviouslyOpen(t *testing.T) {
	stubPR(t, "CLOSED")
	dir := repo(t)
	st := openStore(t)
	sess := session()
	sess.PRNumber, sess.PRState = 5, "OPEN" // shipped before PRs were recorded separately
	if a, _ := Refresh(st, sess, dir); !ShouldClose(a) {
		t.Fatal("the session's own open PR going closed must close it")
	}
}

func TestOtherOpenPRKeepsSessionOpen(t *testing.T) {
	a := Activity{NewlyClosed: []int{5}, PRs: []store.SessionPR{{Number: 5, State: "CLOSED"}, {Number: 6, State: "OPEN"}}}
	if ShouldClose(a) {
		t.Fatal("a session with another open PR is not finished")
	}
}

// A session can open PRs from more than one branch: the one it started on and
// whichever its worktree has checked out later. All of them are recorded.
func TestRefreshFindsPRsOnEveryBranchOfTheSession(t *testing.T) {
	stubBin(t, "gh", `case "$1 $2" in
"pr list") case "$4" in
  feature) echo '[{"number":7,"url":"u7","state":"OPEN","title":"First","baseRefName":"main","headRefName":"feature"}]';;
  second) echo '[{"number":8,"url":"u8","state":"OPEN","title":"Second","baseRefName":"main","headRefName":"second"}]';;
  *) echo '[]';;
esac;;
"pr view") echo '{"number":'$3',"url":"u'$3'","state":"OPEN","title":"PR '$3'","baseRefName":"main","headRefName":"b","statusCheckRollup":[],"comments":[],"reviews":[]}';;
*) echo '[]';;
esac`)
	dir := repo(t)
	git(t, dir, "checkout", "-b", "second")
	st := openStore(t)
	a, err := Refresh(st, session(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if a.Error != "" || len(a.PRs) != 2 {
		t.Fatalf("PRs from both branches expected, got %+v (error %q)", a.PRs, a.Error)
	}
}

// A merge made here ends a PR the store has never seen; a PR already merged is not ended twice.
func TestRecordPRMergeHere(t *testing.T) {
	st := openStore(t)
	pr := github.PR{Number: 9, URL: "https://github.com/o/r/pull/9", State: "OPEN"}
	tr, err := RecordPR(st, "s1", pr, status.PREvent{Kind: status.PRMergedHere})
	if err != nil || tr.From != status.PRNone || tr.To != status.PRMerged || !tr.Ended {
		t.Fatalf("%+v %v", tr, err)
	}
	tr, _ = RecordPR(st, "s1", pr, status.PREvent{Kind: status.PRSeenOpen})
	if !tr.Rejected || tr.To != status.PRMerged {
		t.Fatalf("a lagging view must not reopen a merged PR: %+v", tr)
	}
	prs, _ := st.ListPRs("s1")
	if len(prs) != 1 || prs[0].State != "MERGED" {
		t.Fatalf("%+v", prs)
	}
	if tr, err := RecordPR(st, "s1", github.PR{}, status.PREvent{Kind: status.PRCreated}); err != nil || tr != (status.PRTransition{}) {
		t.Fatalf("a PR without a number records nothing: %+v %v", tr, err)
	}
}

// The session row says MERGED but a lagging view still says OPEN: the PR stays merged and nothing closes.
func TestRefreshRejectsAStaleOpenReport(t *testing.T) {
	stubPR(t, "OPEN")
	dir := repo(t)
	st := openStore(t)
	sess := session()
	sess.PRNumber, sess.PRState = 5, "MERGED"
	a, err := Refresh(st, sess, dir)
	if err != nil || ShouldClose(a) {
		t.Fatalf("%v %+v", err, a.NewlyClosed)
	}
	prs, _ := st.ListPRs("s1")
	if len(prs) != 1 || prs[0].State != "MERGED" {
		t.Fatalf("stored %+v", prs)
	}
}

func TestPREventFor(t *testing.T) {
	for in, want := range map[string]status.PRKind{"OPEN": status.PRSeenOpen, "merged": status.PRSeenMerged, "CLOSED": status.PRSeenClosed} {
		if ev, ok := PREventFor(in); !ok || ev.Kind != want {
			t.Errorf("%s: %+v %v", in, ev, ok)
		}
	}
	for _, in := range []string{"", "DRAFT"} {
		if _, ok := PREventFor(in); ok {
			t.Errorf("%q is not an event", in)
		}
	}
}
