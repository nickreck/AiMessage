package daemon

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

func (s *Server) todos(w http.ResponseWriter, r *http.Request) {
	list, err := s.todoViews(r.URL.Query().Get("repo"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if tag := strings.TrimSpace(r.URL.Query().Get("tag")); tag != "" {
		kept := list[:0]
		for _, td := range list {
			for _, t := range td.Tags {
				if strings.EqualFold(t, tag) {
					kept = append(kept, td)
					break
				}
			}
		}
		list = kept
	}
	writeJSON(w, http.StatusOK, map[string]any{"todos": list})
}

// todoViews lists todos with their linked session. A todo whose pull request
// merged is finished here, so linking a session is all the bookkeeping needed.
func (s *Server) todoViews(repo string) ([]TodoView, error) {
	list, err := s.store.ListTodos(repo)
	if err != nil {
		return nil, err
	}
	rows, _ := s.sess.List()
	bySession := make(map[string]sessions.Row, len(rows))
	for _, row := range rows {
		bySession[row.ID] = row
	}
	changed := false
	out := make([]TodoView, 0, len(list))
	for _, td := range list {
		view := TodoView{Todo: td}
		if row, ok := bySession[td.SessionID]; ok {
			view.Link = linkFor(row)
			if !td.Done && strings.EqualFold(row.PRState, "merged") {
				view.Done, view.DoneAt = true, time.Now()
				if s.store.SaveTodo(view.Todo) == nil {
					s.followIssue(view.Todo)
				}
				changed = true
			}
		}
		if td.WorkID != "" {
			if wk, err := s.store.GetWork(td.WorkID); err == nil {
				view.WorkLink = &TodoWorkLink{WorkID: wk.ID, Title: wk.Title, Phase: wk.Phase, Closed: wk.Closed}
			}
		}
		out = append(out, view)
	}
	if changed {
		// Newly finished todos belong at the bottom.
		return s.todoViews(repo)
	}
	return out, nil
}

// setTodosDone finishes (or reopens) every to-do linked to a session, so closing
// a session completes its to-do and reopening the session reopens it.
func (s *Server) setTodosDone(sessionID string, done bool) {
	list, err := s.store.ListTodos("")
	if err != nil {
		return
	}
	for _, td := range list {
		if td.SessionID != sessionID || td.Done == done {
			continue
		}
		td.Done = done
		td.DoneAt = time.Time{}
		if done {
			td.DoneAt = time.Now()
		}
		if s.store.SaveTodo(td) == nil {
			s.followIssue(td)
		}
	}
}

// workTodoSync finishes the to-dos planned as a work item once it is done or closed. Cancelling
// leaves them open: the work did not happen. It runs from workChanged, so every way a work item
// ends (the owner's close, the manager completing it, the worker's merged PR) takes the same path,
// as closing a session does through setTodosDone.
func (s *Server) workTodoSync(workID string) {
	wk, err := s.store.GetWork(workID)
	if err != nil || wk.Phase == work.PhaseCancelled || (wk.Phase != work.PhaseDone && !wk.Closed) {
		return
	}
	list, err := s.store.ListTodos("")
	if err != nil {
		return
	}
	for _, td := range list {
		if td.WorkID != workID || td.Done {
			continue
		}
		td.Done = true
		if s.store.SaveTodo(td) == nil {
			s.followIssue(td)
		}
	}
}

func linkFor(row sessions.Row) *TodoLink {
	link := &TodoLink{
		SessionID: row.ID, Name: row.Name, Status: row.Status, Branch: row.Branch,
		PRNumber: row.PRNumber, PRURL: row.PRURL, PRState: row.PRState,
	}
	if row.Worktree != "" {
		link.Commit, link.CommitSubject = gitx.LastCommit(row.Worktree)
	}
	return link
}

func (s *Server) todoTags(w http.ResponseWriter, r *http.Request) {
	tags, err := s.store.TodoTags()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, TagList{Tags: tags})
}

func (s *Server) saveTodo(w http.ResponseWriter, r *http.Request) {
	var td store.Todo
	if err := readJSON(r, &td); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if td.ID == "" {
		td.ID = id.New()
	}
	if td.CreatedAt.IsZero() {
		td.CreatedAt = time.Now()
	}
	describe, err := placeholderTitle(&td)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.SaveTodo(td); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if describe != "" {
		go s.nameTodo(td.ID, td.Title, describe)
	}
	writeJSON(w, http.StatusOK, td)
}

// placeholderTitle gives a to-do with no title the first words of its description (the prompt,
// else the notes) and returns that description for the model to name it from. It returns "" when
// the to-do has a title, and an error when it has neither a title nor a description.
func placeholderTitle(td *store.Todo) (string, error) {
	td.Title = strings.TrimSpace(td.Title)
	if td.Title != "" {
		return "", nil
	}
	describe := strings.TrimSpace(firstNonEmptyStr(strings.TrimSpace(td.Prompt), td.Notes))
	if describe == "" {
		return "", errors.New("a to-do needs a title or a description")
	}
	td.Title = firstWordsOf(describe, 6)
	return describe, nil
}

func (s *Server) deleteTodo(w http.ResponseWriter, r *http.Request) {
	s.act(w, s.store.DeleteTodo(r.PathValue("id")))
}

func (s *Server) findTodo(id string) (store.Todo, bool, error) {
	list, err := s.store.ListTodos("")
	if err != nil {
		return store.Todo{}, false, err
	}
	for _, td := range list {
		if td.ID == id {
			return td, true, nil
		}
	}
	return store.Todo{}, false, nil
}

// updateTodo changes only the fields present in the body.
func (s *Server) updateTodo(w http.ResponseWriter, r *http.Request) {
	var body TodoChange
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	td, ok, err := s.findTodo(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "no todo "+id)
		return
	}
	if body.Title != nil {
		td.Title = *body.Title
	}
	if body.Notes != nil {
		td.Notes = *body.Notes
	}
	if body.Repo != nil {
		td.Repo = *body.Repo
	}
	if body.Prompt != nil {
		td.Prompt = *body.Prompt
	}
	if body.Tags != nil {
		td.Tags = store.NormalizeTags(*body.Tags)
	}
	if body.Priority != nil {
		td.Priority = max(0, min(*body.Priority, 3))
	}
	if body.SessionID != nil {
		td.SessionID = *body.SessionID
		// Linking a session to a to-do with no repo adopts the session's repo.
		if td.Repo == "" && td.SessionID != "" && (body.Repo == nil || *body.Repo == "") {
			if row, err := s.sess.Get(td.SessionID); err == nil {
				td.Repo = row.Repo
			}
		}
	}
	if body.WorkID != nil {
		td.WorkID = *body.WorkID
		if td.WorkID != "" {
			wk, err := s.store.GetWork(td.WorkID)
			if err != nil {
				writeErr(w, http.StatusBadRequest, "no work item "+td.WorkID)
				return
			}
			if td.Repo == "" {
				td.Repo = wk.Repo
			}
		}
	}
	if body.Done != nil {
		if !*body.Done {
			td.DoneAt = time.Time{}
		}
		td.Done = *body.Done
	}
	describe := ""
	if body.Title != nil {
		if describe, err = placeholderTitle(&td); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if err := s.store.SaveTodo(td); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if describe != "" {
		go s.nameTodo(td.ID, td.Title, describe)
	}
	if body.Done != nil {
		s.followIssue(td)
	}
	writeJSON(w, http.StatusOK, td)
}

// todoPrompt is what an agent is asked to do for a to-do: its prompt, else its title and notes,
// naming the GitHub issue it comes from.
func todoPrompt(td store.Todo) string {
	prompt := strings.TrimSpace(td.Prompt)
	if prompt == "" {
		prompt = strings.TrimSpace(td.Title + "\n\n" + td.Notes)
	}
	if td.IssueNumber > 0 {
		prompt += fmt.Sprintf("\n\nThis is GitHub issue #%d (%s). Reference it in the pull request, e.g. \"Closes #%d\".", td.IssueNumber, td.IssueURL, td.IssueNumber)
	}
	return prompt
}

// runTodo starts a session on the todo's prompt and links it, so the todo
// shows the session's branch, commit and pull request from then on.
func (s *Server) runTodo(w http.ResponseWriter, r *http.Request) {
	var body TodoRunRequest
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	td, ok, err := s.findTodo(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "no todo "+r.PathValue("id"))
		return
	}
	req := sessions.CreateRequest{
		Name: td.Title, Repo: td.Repo, NoRepo: td.Repo == "", NewBranch: true, Prompt: todoPrompt(td),
		Model: body.Model, Tool: body.Tool, Effort: body.Effort, ConfirmBudget: body.ConfirmBudget,
		Role: sessions.RoleQuick,
	}
	if warning := s.budgetWarning(); warning != "" && !req.ConfirmBudget {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "budget warning: " + warning, "budget_warning": warning})
		return
	}
	row, err := s.startSession(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	td.SessionID = row.ID
	if err := s.store.SaveTodo(td); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, row)
}
