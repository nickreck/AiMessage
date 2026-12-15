package daemon

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/nickreck/aimessage/internal/github"
	"github.com/nickreck/aimessage/internal/id"
	"github.com/nickreck/aimessage/internal/sessions"
	"github.com/nickreck/aimessage/internal/store"
)

// issuePollEvery is how often GitHub issues are pulled into to-dos while the daemon runs.
const issuePollEvery = 5 * time.Minute

// notesMax caps the issue text copied into a to-do's notes.
const notesMax = 4000

// listIssues reads a repo's issues; tests replace it.
var listIssues = github.Issues

// IssueSyncResult is what POST /v1/todos/sync reports.
type IssueSyncResult struct {
	Created int `json:"created"`
	Updated int `json:"updated"`
	// Errors names repos whose issues could not be read (no GitHub remote, gh signed out).
	Errors []string `json:"errors,omitempty"`
}

// syncIssues pulls every known repo's GitHub issues into to-dos. An open issue
// becomes a to-do; closing it on GitHub finishes the to-do and reopening it
// reopens the to-do. Edits made in aimessage are kept: the title, notes and
// priority are only filled in when the to-do is created, and labels are only added.
func (s *Server) syncIssues() IssueSyncResult {
	s.issueMu.Lock()
	defer s.issueMu.Unlock()
	var res IssueSyncResult
	cfg, _ := s.store.LoadConfig()
	for _, repo := range sessions.Repos(cfg) {
		issues, err := listIssues(repo.Path)
		if err != nil {
			slog.Debug("listing issues", "repo", repo.Name, "err", err)
			res.Errors = append(res.Errors, repo.Name)
			continue
		}
		c, u := s.applyIssues(repo.Name, issues)
		res.Created += c
		res.Updated += u
	}
	return res
}

func (s *Server) applyIssues(repo string, issues []github.Issue) (created, updated int) {
	todos, err := s.store.ListTodos(repo)
	if err != nil {
		return 0, 0
	}
	byIssue := map[int]store.Todo{}
	for _, td := range todos {
		if td.IssueNumber > 0 {
			byIssue[td.IssueNumber] = td
		}
	}
	dismissed, _ := s.store.DismissedIssues(repo)
	for _, is := range issues {
		td, ok := byIssue[is.Number]
		if !ok {
			if is.State != "OPEN" || dismissed[is.Number] {
				continue
			}
			notes := strings.TrimSpace(is.Body)
			if len(notes) > notesMax {
				notes = notes[:notesMax] + "…"
			}
			td = store.Todo{
				ID: id.New(), Repo: repo, Title: is.Title, Notes: notes, Tags: store.NormalizeTags(is.Labels),
				IssueNumber: is.Number, IssueURL: is.URL, IssueState: is.State, CreatedAt: time.Now(),
			}
			if s.store.SaveTodo(td) == nil {
				created++
			}
			continue
		}
		next := td
		next.IssueURL, next.IssueState = is.URL, is.State
		next.Tags = store.NormalizeTags(append(append([]string(nil), td.Tags...), is.Labels...))
		if td.IssueState != is.State {
			switch {
			case is.State == "CLOSED" && !td.Done:
				next.Done, next.DoneAt = true, time.Now()
			case is.State == "OPEN" && td.Done:
				next.Done, next.DoneAt = false, time.Time{}
			}
		}
		if next.IssueURL == td.IssueURL && next.IssueState == td.IssueState && next.Done == td.Done && len(next.Tags) == len(td.Tags) {
			continue
		}
		if s.store.SaveTodo(next) == nil {
			updated++
		}
	}
	return created, updated
}

// issueLoop keeps to-dos in step with GitHub issues in the background.
func (s *Server) issueLoop(every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		s.syncIssues()
		select {
		case <-s.quit:
			return
		case <-t.C:
		}
	}
}

func (s *Server) syncTodos(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.syncIssues())
}
