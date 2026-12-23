//go:build integration

package daemon

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/github"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// fakeIssueGH stands in for the GitHub issue writes (createIssue and setIssueState) and records
// every call. Each new issue gets the next number, starting at 41.
type fakeIssueGH struct {
	mu        sync.Mutex
	creates   []string // "dir|title|body"
	states    []string // "close N" or "reopen N"
	createErr error
	stateErr  error
	// onCreate, when set, runs before createIssue returns its issue.
	onCreate func()
	// hold, when set, makes the next setIssueState call record itself, send on entered and wait
	// on hold before it returns.
	hold, entered chan struct{}
}

// stubIssueGH replaces the GitHub issue writes for this test. Its cleanup waits for srv's
// background issue work first, so nothing calls the fake after it is gone.
func stubIssueGH(t *testing.T, srv *Server) *fakeIssueGH {
	t.Helper()
	f := &fakeIssueGH{}
	oldCreate, oldState := createIssue, setIssueState
	createIssue = func(dir, title, body string) (github.Issue, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.createErr != nil {
			return github.Issue{}, f.createErr
		}
		f.creates = append(f.creates, dir+"|"+title+"|"+body)
		n := 40 + len(f.creates)
		if f.onCreate != nil {
			f.onCreate()
		}
		return github.Issue{Number: n, Title: title, Body: body, URL: fmt.Sprintf("https://github.com/o/r/issues/%d", n), State: "OPEN"}, nil
	}
	setIssueState = func(dir string, number int, open bool) error {
		verb := "close"
		if open {
			verb = "reopen"
		}
		f.mu.Lock()
		f.states = append(f.states, fmt.Sprintf("%s %d", verb, number))
		hold, entered, err := f.hold, f.entered, f.stateErr
		f.hold, f.entered = nil, nil
		f.mu.Unlock()
		if hold != nil {
			entered <- struct{}{}
			<-hold
		}
		return err
	}
	t.Cleanup(func() {
		srv.issueTasks.stop()
		createIssue, setIssueState = oldCreate, oldState
	})
	return f
}

func (f *fakeIssueGH) calls() (creates, states []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.creates), slices.Clone(f.states)
}

// addIssueRepo registers a repo named proj (at a temp dir) and returns its path.
func addIssueRepo(t *testing.T, h *harness) string {
	t.Helper()
	dir := t.TempDir()
	cfg, err := h.srv.store.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Repos = append(cfg.Repos, config.Repo{Name: "proj", Path: dir})
	if err := h.srv.store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	return dir
}

// todoNow is the to-do id as GET /v1/todos shows it.
func (h *harness) todoNow(id string) TodoView {
	h.t.Helper()
	var list struct {
		Todos []TodoView `json:"todos"`
	}
	h.want(200, "GET", "/v1/todos", nil, &list)
	for _, td := range list.Todos {
		if td.ID == id {
			return td
		}
	}
	h.t.Fatalf("no todo %s", id)
	return TodoView{}
}

// linkedTodo is an open to-do in proj with GitHub issue 41 created through the API.
func linkedTodo(t *testing.T, h *harness) store.Todo {
	t.Helper()
	var td store.Todo
	h.want(200, "POST", "/v1/todos", store.Todo{Title: "Fix the login", Notes: "Safari only", Repo: "proj"}, &td)
	h.want(200, "POST", "/v1/todos/"+td.ID+"/issue", nil, &td)
	if td.IssueNumber != 41 {
		t.Fatalf("%+v", td)
	}
	return td
}

// waitIssueState polls until the to-do's recorded issue state is want.
func waitIssueState(t *testing.T, h *harness, id, want string) {
	t.Helper()
	waitFor(t, "issue_state "+want, func() bool { return h.todoNow(id).IssueState == want })
}

func TestCreatingAnIssueLinksItToTheTodo(t *testing.T) {
	h := newHarness(t)
	gh := stubIssueGH(t, h.srv)
	dir := addIssueRepo(t, h)
	var td store.Todo
	h.want(200, "POST", "/v1/todos", store.Todo{Title: "Fix the login", Notes: "Safari only", Repo: "proj"}, &td)
	var got store.Todo
	h.want(200, "POST", "/v1/todos/"+td.ID+"/issue", nil, &got)
	if got.ID != td.ID || got.IssueNumber != 41 || got.IssueURL != "https://github.com/o/r/issues/41" || got.IssueState != "OPEN" || got.Title != "Fix the login" {
		t.Fatalf("%+v", got)
	}
	if creates, _ := gh.calls(); len(creates) != 1 || creates[0] != dir+"|Fix the login|Safari only" {
		t.Fatalf("the issue is made in the repo from the title and notes: %q", creates)
	}
	if v := h.todoNow(td.ID); v.IssueNumber != 41 || v.IssueURL != got.IssueURL || v.IssueState != "OPEN" || v.Done {
		t.Fatalf("the link was not saved: %+v", v)
	}
	// A second press does not make a second issue.
	h.want(409, "POST", "/v1/todos/"+td.ID+"/issue", nil, nil)
	if creates, _ := gh.calls(); len(creates) != 1 {
		t.Fatalf("%q", creates)
	}
}

func TestCreatingAnIssueIsRefusedWhenItCannotBeMade(t *testing.T) {
	h := newHarness(t)
	gh := stubIssueGH(t, h.srv)
	addIssueRepo(t, h)
	var noRepo, done, unknownRepo store.Todo
	h.want(200, "POST", "/v1/todos", store.Todo{Title: "no repo"}, &noRepo)
	h.want(200, "POST", "/v1/todos", store.Todo{Title: "done", Repo: "proj", Done: true}, &done)
	h.want(200, "POST", "/v1/todos", store.Todo{Title: "gone repo", Repo: "ghost"}, &unknownRepo)
	h.want(404, "POST", "/v1/todos/nope/issue", nil, nil)
	h.want(400, "POST", "/v1/todos/"+noRepo.ID+"/issue", nil, nil)
	h.want(400, "POST", "/v1/todos/"+done.ID+"/issue", nil, nil)
	h.want(400, "POST", "/v1/todos/"+unknownRepo.ID+"/issue", nil, nil)
	if creates, _ := gh.calls(); len(creates) != 0 {
		t.Fatalf("nothing may reach GitHub: %q", creates)
	}
}

func TestCreatingAnIssueGitHubRefusesLeavesTheTodoAlone(t *testing.T) {
	h := newHarness(t)
	gh := stubIssueGH(t, h.srv)
	addIssueRepo(t, h)
	gh.createErr = errors.New("gh issue: HTTP 410: Issues are disabled for this repo")
	var td store.Todo
	h.want(200, "POST", "/v1/todos", store.Todo{Title: "Fix the login", Repo: "proj"}, &td)
	h.want(502, "POST", "/v1/todos/"+td.ID+"/issue", nil, nil)
	if !strings.Contains(h.lastBody, "Issues are disabled") {
		t.Fatalf("the reply must carry gh's message: %s", h.lastBody)
	}
	if v := h.todoNow(td.ID); v.IssueNumber != 0 || v.IssueURL != "" || v.IssueState != "" {
		t.Fatalf("the to-do changed: %+v", v)
	}
}

func TestATodoDeletedWhileItsIssueIsCreatedSaysWhichIssue(t *testing.T) {
	h := newHarness(t)
	gh := stubIssueGH(t, h.srv)
	addIssueRepo(t, h)
	var td store.Todo
	h.want(200, "POST", "/v1/todos", store.Todo{Title: "Fix the login", Repo: "proj"}, &td)
	gh.onCreate = func() {
		if err := h.srv.store.DeleteTodo(td.ID); err != nil {
			t.Error(err)
		}
	}
	h.want(404, "POST", "/v1/todos/"+td.ID+"/issue", nil, nil)
	if !strings.Contains(h.lastBody, "#41") || !strings.Contains(h.lastBody, "https://github.com/o/r/issues/41") {
		t.Fatalf("the reply must name the new issue: %s", h.lastBody)
	}
}

func TestFinishingATodoClosesItsIssueAndReopeningReopensIt(t *testing.T) {
	h := newHarness(t)
	gh := stubIssueGH(t, h.srv)
	addIssueRepo(t, h)
	td := linkedTodo(t, h)

	h.want(200, "POST", "/v1/todos/"+td.ID, map[string]any{"done": true}, nil)
	waitIssueState(t, h, td.ID, "CLOSED")
	if _, states := gh.calls(); !slices.Equal(states, []string{"close 41"}) {
		t.Fatalf("want one close, got %q", states)
	}

	h.want(200, "POST", "/v1/todos/"+td.ID, map[string]any{"done": false}, nil)
	waitIssueState(t, h, td.ID, "OPEN")
	h.srv.issueTasks.stop() // every queued change has run
	if _, states := gh.calls(); !slices.Equal(states, []string{"close 41", "reopen 41"}) {
		t.Fatalf("got %q", states)
	}
}

// A reopen saved while the close is still at GitHub sees issue_state OPEN, which matches it, so
// it queues nothing; the close must notice the to-do moved on and reopen the issue.
func TestReopeningWhileTheIssueClosesReopensIt(t *testing.T) {
	h := newHarness(t)
	gh := stubIssueGH(t, h.srv)
	addIssueRepo(t, h)
	td := linkedTodo(t, h)
	hold, entered := make(chan struct{}), make(chan struct{})
	gh.mu.Lock()
	gh.hold, gh.entered = hold, entered
	gh.mu.Unlock()

	h.want(200, "POST", "/v1/todos/"+td.ID, map[string]any{"done": true}, nil)
	select {
	case <-entered:
	case <-time.After(15 * time.Second):
		t.Fatal("the issue was never closed")
	}
	h.want(200, "POST", "/v1/todos/"+td.ID, map[string]any{"done": false}, nil)
	close(hold)
	waitFor(t, "the issue reopened", func() bool {
		_, states := gh.calls()
		return slices.Equal(states, []string{"close 41", "reopen 41"}) && h.todoNow(td.ID).IssueState == "OPEN"
	})
	h.srv.issueTasks.stop()
	if _, states := gh.calls(); !slices.Equal(states, []string{"close 41", "reopen 41"}) {
		t.Fatalf("got %q", states)
	}
	if v := h.todoNow(td.ID); v.Done || v.IssueState != "OPEN" {
		t.Fatalf("%+v", v)
	}
}

func TestEditingATodoWithoutFinishingItLeavesItsIssueAlone(t *testing.T) {
	h := newHarness(t)
	gh := stubIssueGH(t, h.srv)
	addIssueRepo(t, h)
	td := linkedTodo(t, h)
	h.want(200, "POST", "/v1/todos/"+td.ID, map[string]any{"title": "Fix the login page", "priority": 2}, nil)
	h.srv.issueTasks.stop()
	if _, states := gh.calls(); len(states) != 0 {
		t.Fatalf("got %q", states)
	}
}

func TestClosingTheLinkedSessionClosesTheIssue(t *testing.T) {
	h := newHarness(t)
	gh := stubIssueGH(t, h.srv)
	addIssueRepo(t, h)
	td := linkedTodo(t, h)
	row := h.newSession("fix the login")
	h.want(200, "POST", "/v1/todos/"+td.ID, TodoChange{SessionID: &row.ID}, nil)

	h.want(200, "POST", "/v1/sessions/"+row.ID+"/close", nil, nil)
	waitIssueState(t, h, td.ID, "CLOSED")
	h.want(200, "POST", "/v1/history/"+row.ID+"/reopen", nil, nil)
	waitIssueState(t, h, td.ID, "OPEN")
	h.srv.issueTasks.stop()
	if _, states := gh.calls(); !slices.Equal(states, []string{"close 41", "reopen 41"}) {
		t.Fatalf("got %q", states)
	}
}

func TestAMergedPullRequestClosesTheIssue(t *testing.T) {
	h := newHarness(t)
	gh := stubIssueGH(t, h.srv)
	addIssueRepo(t, h)
	td := linkedTodo(t, h)
	row := h.newSession("fix the login")
	h.want(200, "POST", "/v1/todos/"+td.ID, TodoChange{SessionID: &row.ID}, nil)
	if err := h.srv.sess.SetPR(row.ID, github.PR{Number: 7, URL: "https://github.com/o/r/pull/7", State: "MERGED"}); err != nil {
		t.Fatal(err)
	}
	waitIssueState(t, h, td.ID, "CLOSED") // GET /v1/todos sees the merge
	h.srv.issueTasks.stop()
	if _, states := gh.calls(); !slices.Equal(states, []string{"close 41"}) {
		t.Fatalf("got %q", states)
	}
}

func TestADoneWorkItemClosesTheIssue(t *testing.T) {
	w := newWorkHarness(t)
	gh := stubIssueGH(t, w.srv)
	d := w.createWork()
	td := store.Todo{ID: "td-work", Title: "speed up search", Repo: w.repo, WorkID: d.Work.ID,
		IssueNumber: 41, IssueURL: "https://github.com/o/r/issues/41", IssueState: "OPEN"}
	if err := w.srv.store.SaveTodo(td); err != nil {
		t.Fatal(err)
	}
	w.want(200, "POST", "/v1/work/"+d.Work.ID+"/close", nil, nil)
	waitIssueState(t, w.harness, td.ID, "CLOSED")
	w.srv.issueTasks.stop()
	if _, states := gh.calls(); !slices.Equal(states, []string{"close 41"}) {
		t.Fatalf("got %q", states)
	}
}

// The issue sync reacts to GitHub, so it never writes back: a to-do it finishes or reopens
// already matches its issue.
func TestAnIssueClosedOnGitHubIsNotClosedAgain(t *testing.T) {
	h := newHarness(t)
	gh := stubIssueGH(t, h.srv)
	dir := addIssueRepo(t, h)
	issues := []github.Issue{{Number: 5, Title: "from GitHub", URL: "https://github.com/o/r/issues/5", State: "OPEN"}}
	old := listIssues
	listIssues = func(repo string) ([]github.Issue, error) {
		if repo != dir {
			return nil, errors.New("unknown repo")
		}
		return issues, nil
	}
	t.Cleanup(func() { listIssues = old })

	h.want(200, "POST", "/v1/todos/sync", nil, nil)
	issues[0].State = "CLOSED"
	h.want(200, "POST", "/v1/todos/sync", nil, nil)
	var list struct {
		Todos []TodoView `json:"todos"`
	}
	h.want(200, "GET", "/v1/todos", nil, &list)
	if len(list.Todos) != 1 || !list.Todos[0].Done || list.Todos[0].IssueState != "CLOSED" {
		t.Fatalf("%+v", list.Todos)
	}
	issues[0].State = "OPEN"
	h.want(200, "POST", "/v1/todos/sync", nil, nil)
	if v := h.todoNow(list.Todos[0].ID); v.Done || v.IssueState != "OPEN" {
		t.Fatalf("%+v", v)
	}
	h.srv.issueTasks.stop()
	if _, states := gh.calls(); len(states) != 0 {
		t.Fatalf("the sync wrote to GitHub: %q", states)
	}
}

func TestATodoWithoutAnIssueNeverTouchesGitHub(t *testing.T) {
	h := newHarness(t)
	gh := stubIssueGH(t, h.srv)
	addIssueRepo(t, h)
	var td store.Todo
	h.want(200, "POST", "/v1/todos", store.Todo{Title: "local only", Repo: "proj"}, &td)
	h.want(200, "POST", "/v1/todos/"+td.ID, map[string]any{"done": true}, nil)
	h.want(200, "POST", "/v1/todos/"+td.ID, map[string]any{"done": false}, nil)
	h.srv.issueTasks.stop()
	if _, states := gh.calls(); len(states) != 0 {
		t.Fatalf("got %q", states)
	}
}

func TestAFailedIssueCloseLeavesTheIssueStateAsItWas(t *testing.T) {
	h := newHarness(t)
	gh := stubIssueGH(t, h.srv)
	addIssueRepo(t, h)
	td := linkedTodo(t, h)
	gh.mu.Lock()
	gh.stateErr = errors.New("gh issue: HTTP 403: Resource not accessible")
	gh.mu.Unlock()
	h.want(200, "POST", "/v1/todos/"+td.ID, map[string]any{"done": true}, nil)
	h.srv.issueTasks.stop() // the close has been tried
	if _, states := gh.calls(); !slices.Equal(states, []string{"close 41"}) {
		t.Fatalf("got %q", states)
	}
	if v := h.todoNow(td.ID); !v.Done || v.IssueState != "OPEN" {
		t.Fatalf("a failed close must keep issue_state OPEN: %+v", v)
	}
}

func TestRunningATodoWithACustomPromptNamesItsIssue(t *testing.T) {
	h := newHarness(t)
	td := store.Todo{ID: "td-run", Title: "Fix the login", Prompt: "make Safari log in",
		IssueNumber: 41, IssueURL: "https://github.com/o/r/issues/41", IssueState: "OPEN"}
	if err := h.srv.store.SaveTodo(td); err != nil {
		t.Fatal(err)
	}
	var row sessions.Row
	h.want(200, "POST", "/v1/todos/"+td.ID+"/run", TodoRunRequest{Tool: "claude", Model: "opus"}, &row)
	if !strings.HasPrefix(row.Prompt, "make Safari log in") || !strings.Contains(row.Prompt, `"Closes #41"`) {
		t.Fatalf("the prompt must keep the custom text and name the issue: %q", row.Prompt)
	}
}

// prGH puts a gh on the PATH (dir bin) that answers like GitHub for opening a pull request and
// writes the body it was given to the returned file.
func prGH(t *testing.T, bin string) string {
	t.Helper()
	body := filepath.Join(t.TempDir(), "body.txt")
	script := `#!/bin/sh
case "$1 $2" in
"pr list") echo '[]';;
"pr create")
  while [ $# -gt 0 ]; do
    if [ "$1" = "--body" ]; then printf '%s' "$2" > '` + body + `'; fi
    shift
  done
  echo https://github.com/o/r/pull/9;;
"pr view") echo '{"number":9,"url":"https://github.com/o/r/pull/9","state":"OPEN","title":"T","baseRefName":"main","headRefName":"agent/x"}';;
*) echo "unexpected gh $*" >&2; exit 1;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return body
}

func readBody(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestShippingASessionOfATodoNamesItsIssue(t *testing.T) {
	h := newHarness(t)
	body := prGH(t, filepath.Join(h.home, "bin"))
	row := h.newSession("fix the login")
	other := h.newSession("unrelated")
	td := store.Todo{ID: "td-ship", Title: "Fix the login", SessionID: row.ID,
		IssueNumber: 41, IssueURL: "https://github.com/o/r/issues/41", IssueState: "OPEN"}
	if err := h.srv.store.SaveTodo(td); err != nil {
		t.Fatal(err)
	}
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/ship", map[string]any{"open_pr": true, "title": "Fix the login", "body": "Safari logs in again.", "base": "main"}, nil)
	if got := readBody(t, body); got != "Safari logs in again.\n\nCloses #41" {
		t.Fatalf("body %q", got)
	}
	// A session no to-do with an issue points at ships its body as written.
	h.want(200, "POST", "/v1/sessions/"+other.ID+"/ship", map[string]any{"open_pr": true, "title": "Other", "body": "Other work.", "base": "main"}, nil)
	if got := readBody(t, body); got != "Other work." {
		t.Fatalf("body %q", got)
	}
}

func TestACommissionPullRequestNamesTheIssuesOfItsTodos(t *testing.T) {
	h := newHarness(t)
	body := prGH(t, filepath.Join(h.home, "bin"))
	repo := gitRepo(t)
	remote := filepath.Join(t.TempDir(), "remote.git")
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@x", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@x")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	git(repo, "init", "-q", "--bare", remote)
	git(repo, "remote", "add", "origin", remote)
	git(repo, "checkout", "-q", "-b", "agent/x")
	for _, td := range []store.Todo{
		{ID: "td-a", Title: "a", WorkID: "w-linked", IssueNumber: 41, IssueState: "OPEN"},
		{ID: "td-b", Title: "b", WorkID: "w-linked", IssueNumber: 42, IssueState: "OPEN"},
		{ID: "td-c", Title: "c", WorkID: "w-named", IssueNumber: 41, IssueState: "OPEN"},
		{ID: "td-d", Title: "d", WorkID: "w-plain"},
	} {
		if err := h.srv.store.SaveTodo(td); err != nil {
			t.Fatal(err)
		}
	}
	agents := workAgents{m: h.srv.sess, srv: h.srv}
	open := func(workID, text string) string {
		t.Helper()
		pr, err := agents.OpenPR(store.Work{ID: workID, Repo: repo, Base: "main"}, work.PRRequest{Dir: repo, Branch: "agent/x", Title: "T", Body: text})
		if err != nil || pr.Number != 9 {
			t.Fatalf("%+v %v", pr, err)
		}
		return readBody(t, body)
	}
	if got := open("w-linked", "Speeds up search."); got != "Speeds up search.\n\nCloses #41\nCloses #42" {
		t.Fatalf("body %q", got)
	}
	if got := open("w-named", "Speeds up search. Fixes #41."); got != "Speeds up search. Fixes #41." {
		t.Fatalf("an issue the body names is not added again: %q", got)
	}
	if got := open("w-plain", "Speeds up search."); got != "Speeds up search." {
		t.Fatalf("no linked issue, nothing added: %q", got)
	}
}

func TestWithIssueRefs(t *testing.T) {
	cases := []struct {
		body    string
		numbers []int
		want    string
	}{
		{"Adds X.", nil, "Adds X."},
		{"Adds X.", []int{7}, "Adds X.\n\nCloses #7"},
		{"Adds X.\n\n", []int{7, 8}, "Adds X.\n\nCloses #7\nCloses #8"},
		{"", []int{7}, "Closes #7"},
		{"  \n", []int{7}, "Closes #7"},
		{"Fixes #7", []int{7}, "Fixes #7"},
		{"#7 is fixed", []int{7}, "#7 is fixed"},
		{"Fixes (#7).", []int{7}, "Fixes (#7)."},
		{"Fixes #8, #7", []int{7}, "Fixes #8, #7"},
		{"See o/r#7.", []int{7}, "See o/r#7.\n\nCloses #7"},
		{"abc#7", []int{7}, "abc#7\n\nCloses #7"},
		{"Part of #70", []int{7}, "Part of #70\n\nCloses #7"},
		{"Adds X.", []int{7, 7}, "Adds X.\n\nCloses #7"},
	}
	for _, c := range cases {
		if got := withIssueRefs(c.body, c.numbers); got != c.want {
			t.Errorf("withIssueRefs(%q, %v) = %q, want %q", c.body, c.numbers, got, c.want)
		}
	}
}
