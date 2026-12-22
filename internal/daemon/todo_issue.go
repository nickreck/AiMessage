package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/github"
	"github.com/nickreck/guild/internal/store"
)

// A to-do can be tied to a GitHub issue: one the owner creates from it here, or one pulled in by
// POST /v1/todos/sync. Finishing such a to-do closes its issue and reopening it reopens the issue,
// and a pull request for it names the issue ("Closes #N"). Only the owner's create and the
// to-do's own finish or reopen write to GitHub: the issue sync, which reacts to GitHub, never does,
// and deleting a to-do leaves its issue alone.

// createIssue and setIssueState write to GitHub; tests replace them.
var (
	createIssue   = github.CreateIssue
	setIssueState = github.SetIssueState
)

// createTodoIssue opens a GitHub issue in the to-do's repo, titled and described like the to-do,
// and links it. It holds issueMu so an issue sync cannot pull the new issue in as a second to-do
// before the link is saved.
func (s *Server) createTodoIssue(w http.ResponseWriter, r *http.Request) {
	s.issueMu.Lock()
	defer s.issueMu.Unlock()
	id := r.PathValue("id")
	td, ok, err := s.findTodo(id)
	switch {
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	case !ok:
		writeErr(w, http.StatusNotFound, "no todo "+id)
		return
	case td.Repo == "":
		writeErr(w, http.StatusBadRequest, "this to-do has no repo to create the issue in")
		return
	case td.Done:
		writeErr(w, http.StatusBadRequest, "this to-do is done; reopen it first")
		return
	case td.IssueNumber > 0:
		writeErr(w, http.StatusConflict, fmt.Sprintf("this to-do already has GitHub issue #%d", td.IssueNumber))
		return
	}
	dir, err := s.repoPath(td.Repo)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	is, err := createIssue(dir, td.Title, td.Notes)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	// Read the to-do again so an edit made while gh ran is kept.
	td, ok, err = s.findTodo(id)
	if err != nil || !ok {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("the to-do was deleted while GitHub issue #%d was created: %s", is.Number, is.URL))
		return
	}
	td.IssueNumber, td.IssueURL, td.IssueState = is.Number, is.URL, is.State
	if err := s.store.SaveTodo(td); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, td)
}

// issueStateFor is the state a to-do's GitHub issue belongs in: closed once the to-do is done.
func issueStateFor(done bool) string {
	if done {
		return "CLOSED"
	}
	return "OPEN"
}

// followIssue brings td's GitHub issue in line with td, just saved finished or reopened. GitHub is
// asked in the background, so no request waits on it. A to-do without an issue, or whose issue is
// already in that state (a to-do the issue sync finished because its issue closed), needs nothing.
func (s *Server) followIssue(td store.Todo) {
	if td.IssueNumber <= 0 || td.IssueState == issueStateFor(td.Done) {
		return
	}
	s.issueTasks.run(func(ctx context.Context) { s.matchIssue(ctx, td.ID) })
}

// matchIssue closes or reopens the GitHub issue of to-do id to match the to-do as it is now, and
// records the issue's new state. When gh fails the failure is logged and the recorded state is
// left as it was.
func (s *Server) matchIssue(ctx context.Context, id string) {
	s.issueMu.Lock()
	defer s.issueMu.Unlock()
	if ctx.Err() != nil {
		return
	}
	td, ok, err := s.findTodo(id)
	if err != nil || !ok {
		return
	}
	want := issueStateFor(td.Done)
	if td.IssueNumber <= 0 || td.IssueState == want {
		return
	}
	dir, err := s.repoPath(td.Repo)
	if err == nil {
		err = setIssueState(dir, td.IssueNumber, !td.Done)
	}
	if err != nil {
		slog.Warn("updating a to-do's GitHub issue", "todo", id, "issue", td.IssueNumber, "want", want, "err", err)
		return
	}
	// Read the to-do again so an edit made while gh ran is kept.
	now, ok, err := s.findTodo(id)
	if err != nil || !ok || now.IssueNumber != td.IssueNumber {
		return
	}
	now.IssueState = want
	if err := s.store.SaveTodo(now); err != nil {
		slog.Warn("recording a to-do's GitHub issue state; GitHub already has it", "todo", id, "issue", td.IssueNumber, "state", want, "err", err)
		return
	}
	s.bus.Publish(events.Event{Type: "todos", Data: map[string]string{"id": id}})
	// A finish or reopen saved while gh ran saw the old state, which matched it, so it queued
	// nothing: match the issue to the to-do again, after this run lets go of issueMu.
	if issueStateFor(now.Done) != want {
		s.issueTasks.run(func(ctx context.Context) { s.matchIssue(ctx, id) })
	}
}

// linkedIssues is the GitHub issue numbers of the to-dos linked picks, in to-do order.
func (s *Server) linkedIssues(linked func(store.Todo) bool) []int {
	list, err := s.store.ListTodos("")
	if err != nil {
		return nil
	}
	var numbers []int
	for _, td := range list {
		if td.IssueNumber > 0 && linked(td) {
			numbers = append(numbers, td.IssueNumber)
		}
	}
	return numbers
}

// withIssueRefs ends a pull request body with a "Closes #N" line for each issue it does not
// already name, so GitHub links the pull request to the issue.
func withIssueRefs(body string, numbers []int) string {
	var refs []string
	for _, n := range numbers {
		ref := fmt.Sprintf("Closes #%d", n)
		if namesIssue(body, n) || slices.Contains(refs, ref) {
			continue
		}
		refs = append(refs, ref)
	}
	if len(refs) == 0 {
		return body
	}
	if strings.TrimSpace(body) == "" {
		return strings.Join(refs, "\n")
	}
	return strings.TrimRight(body, "\n") + "\n\n" + strings.Join(refs, "\n")
}

// issueRef is a reference to an issue of the same repository: #N on its own, not part of a
// longer word or of another repository's reference (owner/repo#N).
var issueRef = regexp.MustCompile(`(?:^|[^\w/])#(\d+)\b`)

// namesIssue reports whether text refers to issue n of the same repository.
func namesIssue(text string, n int) bool {
	for _, m := range issueRef.FindAllStringSubmatch(text, -1) {
		if got, err := strconv.Atoi(m[1]); err == nil && got == n {
			return true
		}
	}
	return false
}
