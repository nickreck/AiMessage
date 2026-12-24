package daemon

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/github"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/grokaccess"
	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/naming"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/readonly"
	"github.com/nickreck/guild/internal/recap"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/ship"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/usage"
	"github.com/nickreck/guild/internal/work"
)

// Closed task listing limits: how many GET /v1/sessions?closed=1 returns by default and at most.
const (
	closedTasksDefault = 200
	closedTasksMax     = 1000
)

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if closed := q.Get("closed"); closed != "" && closed != "0" && closed != "false" {
		s.listClosedTasks(w, q.Get("limit"))
		return
	}
	rows, err := s.sess.List()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, SessionList{Sessions: rows})
}

// listClosedTasks answers GET /v1/sessions?closed=1: closed task sessions (no work item, not a
// manager, worker or reviewer), newest first, so a finished task stays listed as done.
func (s *Server) listClosedTasks(w http.ResponseWriter, limitParam string) {
	limit := closedTasksDefault
	if limitParam != "" {
		n, err := strconv.Atoi(limitParam)
		if err != nil || n < 1 {
			writeErr(w, http.StatusBadRequest, "limit must be a positive number")
			return
		}
		limit = min(n, closedTasksMax)
	}
	recs, err := s.store.ListClosedTasks(limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	rows := make([]sessions.Row, 0, len(recs))
	for _, rec := range recs {
		rows = append(rows, sessions.Row{Session: rec, Actions: []string{}})
	}
	writeJSON(w, http.StatusOK, SessionList{Sessions: rows})
}

func (s *Server) createSession(w http.ResponseWriter, r *http.Request) {
	var req sessions.CreateRequest
	// A quick session's screenshots and recording frames travel in this body, like a chat send's.
	if err := readJSONLimit(r, &req, maxChatSendBytes); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if warning := s.budgetWarning(); warning != "" && !req.ConfirmBudget {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "budget warning: " + warning, "budget_warning": warning})
		return
	}
	unnamed := strings.TrimSpace(req.Name) == "" && req.WorkID == ""
	row, err := s.startSession(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if unnamed {
		go s.nameSession(row.ID, row.Name, req.Prompt)
	}
	if suggestsLinks(row.Session, req.Prompt) {
		subject := row.Name + "\n\n" + req.Prompt
		if unnamed { // the name is only the prompt's first words
			subject = req.Prompt
		}
		s.suggestLinksSoon(LinkItem{Kind: naming.LinkErrand, ID: row.ID, Title: row.Name, Repo: row.Repo},
			repoKey{name: row.Repo, path: canonPath(row.RepoPath)}, subject)
	}
	writeJSON(w, http.StatusOK, row)
}

// startSession creates a session with memory rules attached; the caller has
// already checked the budget.
func (s *Server) startSession(req sessions.CreateRequest) (sessions.Row, error) {
	cfg, _ := s.store.LoadConfig()
	if s.mem != nil && cfg.MemoryEnabled && req.Rules == "" && req.Prompt != "" {
		if text, err := s.mem.Context(req.Repo, req.Prompt); err == nil {
			req.Rules = text
		}
	}
	if len(req.Attachments) > 0 {
		// The files live under the session's folder, so its id is chosen first.
		req.ID = id.New()
		in := make([]ChatAttachment, len(req.Attachments))
		for i, a := range req.Attachments {
			in[i] = ChatAttachment(a)
		}
		files, err := saveAttachments(req.ID, in)
		if err != nil {
			removeAttachments(req.ID)
			return sessions.Row{}, err
		}
		req.Files = files
		req.Attachments = nil
	}
	row, err := s.sess.Create(req)
	if err != nil {
		removeAttachments(req.ID)
		return row, err
	}
	s.cancelIdleQuit("new session")
	if req.SetDefault {
		s.rememberDefaultModel(row.Model)
	}
	return row, nil
}

// rememberDefaultModel makes model the default for new sessions. The session it was started with
// already runs, so a failure is logged rather than returned.
func (s *Server) rememberDefaultModel(model string) {
	if _, err := s.updateConfig(func(c *config.Config) error {
		c.Model = model
		return nil
	}); err != nil {
		slog.Warn("the session started, but its model could not be made the default", "model", model, "err", err)
	}
}

func (s *Server) preflight(w http.ResponseWriter, r *http.Request) {
	var req sessions.CreateRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	out, err := s.sess.Preflight(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	out.BudgetWarning = s.budgetWarning()
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request) {
	row, err := s.sess.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "session not found")
		return
	}
	writeJSON(w, http.StatusOK, row)
}

func (s *Server) sessionState(w http.ResponseWriter, r *http.Request) {
	var body struct {
		State    string `json:"state"`
		Prompted bool   `json:"prompted"`
		// Inflight counts work that is still running: "tool+"/"tool-" for a
		// tool starting/ending, "subagent+"/"subagent-" likewise, and
		// "turn-end" when the Stop hook fires (it clears running tools).
		Inflight string `json:"inflight"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.State == "" && body.Inflight == "" {
		writeErr(w, http.StatusBadRequest, "state or inflight is required")
		return
	}
	id := r.PathValue("id")
	evs, err := sessions.HookEvents(body.State, body.Inflight, body.Prompted)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.sess.Report(id, evs...); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Prompted {
		_ = s.sess.NoteHookPrompt(id)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) rename(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.sess.Rename(r.PathValue("id"), body.Name); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) pin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Pinned bool `json:"pinned"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.sess.SetPinned(r.PathValue("id"), body.Pinned); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// PrivateRequest is POST /v1/sessions/{id}/private.
type PrivateRequest struct {
	Private bool `json:"private"`
}

// setPrivate marks a session private or shared, and runs a cloud sync pass at once so a session
// made private leaves the cloud straight away.
func (s *Server) setPrivate(w http.ResponseWriter, r *http.Request) {
	var body PrivateRequest
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	row, err := s.sess.SetPrivate(r.PathValue("id"), body.Private)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "no such session")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.cloud != nil {
		s.cloud.Kick()
	}
	writeJSON(w, http.StatusOK, row)
}

func (s *Server) kill(w http.ResponseWriter, r *http.Request) {
	s.act(w, s.sess.Kill(r.PathValue("id")))
}
func (s *Server) close(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	err := s.sess.Close(id)
	if err == nil {
		s.setTodosDone(id, true)
		if row, gerr := s.sess.Get(id); gerr == nil {
			s.cleanupClosed(row.Session)
			s.endMendRun(row.Session)
			s.settleErrandBugs(id)
			if row.WorkID != "" {
				s.wakeWork(row.WorkID) // a closed work session pauses the work and asks the owner
			}
		}
	}
	s.act(w, err)
}
func (s *Server) remove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	workID := ""
	if row, err := s.sess.Get(id); err == nil {
		workID = row.WorkID
	}
	err := s.sess.Remove(id)
	if err == nil && workID != "" {
		s.wakeWork(workID)
	}
	s.act(w, err)
}

func (s *Server) act(w http.ResponseWriter, err error) {
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) git(w http.ResponseWriter, r *http.Request) {
	row, err := s.sess.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "session not found")
		return
	}
	dir := sessions.Workdir(row.Session)
	sum, err := gitx.Status(dir)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) diff(w http.ResponseWriter, r *http.Request) {
	row, err := s.sess.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "session not found")
		return
	}
	text, err := gitx.Diff(sessions.Workdir(row.Session), 200000)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"diff": text})
}

func (s *Server) shipText(w http.ResponseWriter, r *http.Request) {
	row, err := s.sess.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "session not found")
		return
	}
	tree, _, err := projectTree(row.Session, r.URL.Query().Get("repo"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	dir := tree.Worktree
	cfg, _ := s.store.LoadConfig()
	var ask func(prompt string) (string, error)
	if cfg.PrSummary && s.bin(row.Tool) != "" {
		ask = func(prompt string) (string, error) {
			return grokaccess.AskTool(r.Context(), s.sess.GrokAccess, cfg, row.Tool, prompt, 0)
		}
	}
	text, err := ship.DraftText(ask, dir, ship.ResolveBase(dir, "", tree.BaseBranch))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, text)
}

func (s *Server) ship(w http.ResponseWriter, r *http.Request) {
	row, err := s.sess.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "session not found")
		return
	}
	var req ShipRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	tree, primary, err := projectTree(row.Session, req.Repo)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	dir := tree.Worktree
	req.Base = ship.ResolveBase(dir, req.Base, tree.BaseBranch)
	if req.OpenPR && primary {
		// The to-do's issues live in the primary project's repository.
		req.Body = withIssueRefs(req.Body, s.linkedIssues(func(td store.Todo) bool { return td.SessionID == row.ID }))
	}
	res, err := ship.Run(dir, tree.Branch, req.Request)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if res.PR.Number != 0 {
		s.notePR(row.Session, primary, res.PR)
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) merge(w http.ResponseWriter, r *http.Request) {
	row, err := s.sess.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "session not found")
		return
	}
	var body SessionMergeRequest
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	tree, primary, err := projectTree(row.Session, body.Repo)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	n := body.Number
	if n == 0 && primary {
		n = row.PRNumber
	}
	if n == 0 && !primary {
		open, ok := s.recordedPR(row.Session, tree, primary, func(p store.SessionPR) bool { return p.State == "OPEN" })
		if !ok {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("there is no open pull request in %s to merge", tree.Repo))
			return
		}
		n = open.Number
	}
	if err := github.Merge(tree.Worktree, n, body.Method); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	pr, err := github.View(tree.Worktree, n)
	if err != nil {
		known, _ := s.recordedPR(row.Session, tree, primary, func(p store.SessionPR) bool { return p.Number == n })
		pr = github.PR{Number: n, URL: known.URL}
	}
	pr.State = "MERGED" // gh pr merge succeeded, whatever a lagging view says
	s.notePR(row.Session, primary, pr)
	// The merge was seen here, so a later refresh finds the PR already merged
	// and would not notice the change: close the session now.
	if a, err := recap.Load(s.store, row.ID); err == nil {
		a.NewlyClosed = []int{n}
		s.closeIfDone(row.Session, a)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) pr(w http.ResponseWriter, r *http.Request) {
	row, err := s.sess.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "session not found")
		return
	}
	var body SessionPRRequest
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	tree, primary, err := projectTree(row.Session, body.Repo)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Detach {
		if !primary {
			writeErr(w, http.StatusBadRequest, "only the main project's pull request can be detached")
			return
		}
		_ = s.sess.SetPR(row.ID, github.PR{})
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	pr, err := github.View(tree.Worktree, body.Number)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.notePR(row.Session, primary, pr)
	writeJSON(w, http.StatusOK, pr)
}

// projectTree is the folder of the session's project named repo, the primary project when repo
// is empty, and whether that is the primary one. Its Worktree is where git and gh run for it. An
// unknown project is an error.
func projectTree(sess store.Session, repo string) (store.SessionWorktree, bool, error) {
	trees := sessions.Trees(sess)
	if repo == "" || repo == sess.Repo {
		primary := trees[0]
		primary.Worktree = sessions.Workdir(sess)
		return primary, true, nil
	}
	for _, t := range trees[1:] {
		if t.Repo == repo {
			return t, false, nil
		}
	}
	return store.SessionWorktree{}, false, fmt.Errorf("the session does not work in project %q", repo)
}

// recordedPR is the first pull request recorded for the session in tree's project that keep accepts.
func (s *Server) recordedPR(sess store.Session, tree store.SessionWorktree, primary bool, keep func(store.SessionPR) bool) (store.SessionPR, bool) {
	prs, err := s.store.ListPRs(sess.ID)
	if err != nil {
		slog.Warn("reading a session's pull requests", "session", sess.ID, "err", err)
		return store.SessionPR{}, false
	}
	if len(sess.ExtraWorktrees) > 0 {
		prs = prsInRepo(prs, tree, primary)
	}
	i := slices.IndexFunc(prs, keep)
	if i < 0 {
		return store.SessionPR{}, false
	}
	return prs[i], true
}

// notePR records a pull request the session just opened, attached or merged. The session row
// carries its primary project's pull request; one in another project is recorded only with the
// session's pull requests.
func (s *Server) notePR(sess store.Session, primary bool, pr github.PR) {
	if primary {
		if err := s.sess.SetPR(sess.ID, pr); err != nil {
			slog.Warn("setting the session's pull request; the next sync records it", "session", sess.ID, "pr", pr.Number, "err", err)
		}
	}
	if err := recap.RecordPR(s.store, sess.ID, pr); err != nil {
		slog.Warn("recording a pull request; the next sync records it", "session", sess.ID, "pr", pr.Number, "err", err)
	}
}

func (s *Server) changeModel(w http.ResponseWriter, r *http.Request) {
	var body ChangeModelRequest
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	session := r.PathValue("id")
	// An unknown session is left to ChangeModel, which reports it as it always has; any other
	// failure to read the session is the daemon's, not the caller's.
	before, getErr := s.sess.Get(session)
	if getErr != nil && !errors.Is(getErr, sql.ErrNoRows) {
		writeErr(w, http.StatusInternalServerError, getErr.Error())
		return
	}
	planner := getErr == nil && before.WorkID != "" && before.Role == sessions.RoleManager
	if planner {
		if status, msg := s.plannerModelRefusal(before.WorkID, session); status != 0 {
			writeErr(w, status, msg)
			return
		}
	}
	row, err := s.sess.ChangeModel(session, body.Model, body.Tool, body.Confirm, body.Summary)
	if err != nil {
		if sn, ok := err.(*sessions.SummaryNeeded); ok {
			writeJSON(w, http.StatusConflict, map[string]any{"error": sn.Error(), "summary": sn.Preview})
			return
		}
		if errors.Is(err, sessions.ErrRestricted) {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if planner {
		// The ledger entry publishes the work event itself. A relaunch gives the planner a new
		// conversation id, so the orchestrator is woken to tell it and re-deliver what it missed.
		s.workSvc().ModelChanged(before.WorkID, session, work.RoleManager, before.Model, row.Model)
		s.wakeWork(before.WorkID)
	}
	writeJSON(w, http.StatusOK, row)
}

// plannerModelRefusal says why a commission's planner cannot change model now: its commission is
// closed or cancelled, or the planner itself was closed. It returns a zero status when it can.
func (s *Server) plannerModelRefusal(workID, session string) (int, string) {
	wk, err := s.store.GetWork(workID)
	if errors.Is(err, store.ErrNoWork) {
		return http.StatusNotFound, err.Error()
	}
	if err != nil {
		return http.StatusInternalServerError, err.Error()
	}
	if wk.Closed || wk.Phase == work.PhaseCancelled {
		return http.StatusConflict, "this commission is closed, so its planner's model can't change"
	}
	if s.sess.Liveness(session).Closed {
		return http.StatusConflict, "the planner was closed; reopen or restart it first"
	}
	return 0, ""
}

func (s *Server) retry(w http.ResponseWriter, r *http.Request) {
	row, err := s.sess.Retry(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.cancelIdleQuit("retry")
	writeJSON(w, http.StatusOK, row)
}

func (s *Server) history(w http.ResponseWriter, r *http.Request) {
	rows, err := s.store.ListSessions(true)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": rows})
}

func (s *Server) reopen(w http.ResponseWriter, r *http.Request) {
	row, err := s.sess.Reopen(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.cancelIdleQuit("reopen")
	s.setTodosDone(row.ID, false)
	writeJSON(w, http.StatusOK, row)
}

func (s *Server) forget(w http.ResponseWriter, r *http.Request) {
	s.act(w, s.store.DeleteSession(r.PathValue("id")))
}

func (s *Server) bin(tool string) string {
	cfg, err := s.store.LoadConfig()
	if err != nil {
		return ""
	}
	info, err := agents.FindAny(tool, cfg.ClaudePath, cfg.GrokPath)
	if err != nil {
		return ""
	}
	return info.Path
}

func (s *Server) budgetWarning() string {
	rep := s.month()
	return usage.Check(rep)
}

func (s *Server) month() usage.MonthReport {
	cfg, _ := s.store.LoadConfig()
	now := time.Now()
	events, err := s.store.ListUsage("", usage.SummarizeFrom(now))
	if err != nil {
		slog.Warn("the month's usage is left out of the budget: it cannot be read", "err", err)
	}
	rep := usage.Summarize(events, cfg, now)
	usage.ApplyLimits(&rep, s.limits.get(), now)
	return rep
}

func (s *Server) budget(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.month())
}

func (s *Server) repos(w http.ResponseWriter, r *http.Request) {
	cfg, _ := s.store.LoadConfig()
	list := sessions.Repos(cfg)
	if list == nil {
		list = []config.Repo{}
	}
	writeJSON(w, http.StatusOK, RepoList{Repos: list, Active: cfg.ActiveRepo})
}

func (s *Server) addRepo(w http.ResponseWriter, r *http.Request) {
	var body RepoAddRequest
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	title, terr := config.CleanRepoTitle(body.Title)
	if terr != nil {
		writeErr(w, http.StatusBadRequest, terr.Error())
		return
	}
	cfg, ok := s.loadSettings(w)
	if !ok {
		return
	}
	path := body.Path
	if body.URL != "" {
		root := cfg.ReposDir
		if root == "" {
			home, _ := os.UserHomeDir()
			root = filepath.Join(home, "src")
		}
		name := body.Name
		if name == "" {
			name = strings.TrimSuffix(filepath.Base(body.URL), ".git")
		}
		path = filepath.Join(root, name)
		cmd := exec.Command("git", "clone", body.URL, path)
		if out, err := cmd.CombinedOutput(); err != nil {
			writeErr(w, http.StatusBadRequest, string(out))
			return
		}
		body.Name = name
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if !gitx.IsRepo(path) {
		writeErr(w, http.StatusBadRequest, path+" is not a git repository")
		return
	}
	if body.Name == "" {
		body.Name = filepath.Base(path)
	}
	var added config.Repo
	if _, ok := s.saveConfigWith(w, func(c *config.Config) error {
		for _, repo := range c.Repos {
			if repo.Path == path { // already listed, perhaps by an add that saved while this one cloned
				added = repo
				return nil
			}
		}
		added = config.Repo{Name: body.Name, Path: path, Title: title}
		for i := 2; repoNamed(c.Repos, added.Name); i++ {
			added.Name = body.Name + "-" + strconv.Itoa(i)
		}
		c.Repos = append(c.Repos, added)
		return nil
	}); ok {
		writeJSON(w, http.StatusOK, RepoAddReply{Name: added.Name, Path: added.Path, Title: added.Title})
	}
}

// patchRepo sets or clears a repo's display name.
func (s *Server) patchRepo(w http.ResponseWriter, r *http.Request) {
	var body RepoPatchRequest
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	title, err := config.CleanRepoTitle(body.Title)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.changeRepo(w, r.PathValue("name"), func(repo *config.Repo) { repo.Title = title })
}

// changeRepo makes change to the repo named name, saves the settings and replies with the repo. A
// repo found under repos_dir is saved to the list the first time it is changed.
func (s *Server) changeRepo(w http.ResponseWriter, name string, change func(*config.Repo)) {
	var changed config.Repo
	if _, ok := s.saveConfigWith(w, func(c *config.Config) error {
		found := -1
		for i := range c.Repos {
			if c.Repos[i].Name == name {
				found = i
			}
		}
		if found < 0 {
			for _, repo := range sessions.Repos(*c) {
				if repo.Name == name {
					c.Repos = append(c.Repos, repo)
					found = len(c.Repos) - 1
				}
			}
		}
		if found < 0 {
			return &httpErr{http.StatusNotFound, "unknown repo " + name + " (GET /v1/repos lists them)"}
		}
		change(&c.Repos[found])
		changed = c.Repos[found]
		return nil
	}); ok {
		writeJSON(w, http.StatusOK, changed)
	}
}

func repoNamed(repos []config.Repo, name string) bool {
	for _, r := range repos {
		if r.Name == name {
			return true
		}
	}
	return false
}

func (s *Server) removeRepo(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if _, ok := s.saveConfigWith(w, func(c *config.Config) error {
		var next []config.Repo
		for _, repo := range c.Repos {
			if repo.Name != name {
				next = append(next, repo)
			}
		}
		c.Repos = next
		if c.ActiveRepo == name {
			c.ActiveRepo = ""
		}
		return nil
	}); ok {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

func (s *Server) branches(w http.ResponseWriter, r *http.Request) {
	cfg, _ := s.store.LoadConfig()
	var path string
	for _, repo := range sessions.Repos(cfg) {
		if repo.Name == r.PathValue("name") {
			path = repo.Path
			break
		}
	}
	if path == "" {
		writeErr(w, http.StatusNotFound, "repo not found")
		return
	}
	// Refresh origin first so the picker shows the latest branches (best effort).
	if gitx.FetchOrigin(path) == nil {
		_ = gitx.UpdateLocalBase(path, gitx.DefaultBranch(path))
	}
	list, err := gitx.BranchesWithOrigin(path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"branches": list, "default": gitx.DefaultBranch(path)})
}

// repoPRs lists a repo's open pull requests with their CI and review state, for
// the new-session wizard and the Mend panel. A repo gh cannot read (no remote,
// not signed in) still answers 200 with an empty list, plus an error saying
// why, so the app can tell "no open pull requests" from "could not ask GitHub".
func (s *Server) repoPRs(w http.ResponseWriter, r *http.Request) {
	cfg, _ := s.store.LoadConfig()
	var path string
	for _, repo := range sessions.Repos(cfg) {
		if repo.Name == r.PathValue("name") {
			path = repo.Path
			break
		}
	}
	if path == "" {
		writeErr(w, http.StatusNotFound, "repo not found")
		return
	}
	// Fetch first so a PR's branch can be checked out locally (best effort).
	_ = gitx.FetchOrigin(path)
	writeJSON(w, http.StatusOK, repoPRList(github.ListOpen(path)))
}

// maxPRListError caps the reason shown to the user; gh's stderr can be long.
const maxPRListError = 200

// repoPRList builds the reply for ListOpen's result: never a null list, and the
// failure, shortened, in Error.
func repoPRList(prs []github.OpenPR, err error) RepoPRList {
	if err != nil {
		reason := strings.TrimSpace(err.Error())
		if r := []rune(reason); len(r) > maxPRListError {
			reason = string(r[:maxPRListError]) + "…"
		}
		return RepoPRList{PRs: []github.OpenPR{}, Error: reason}
	}
	if prs == nil {
		prs = []github.OpenPR{}
	}
	return RepoPRList{PRs: prs}
}

// allModels is the models of every installed agent CLI.
func (s *Server) allModels(cfg config.Config) []agents.Model {
	var models []agents.Model
	if info, err := agents.FindCached(agents.Claude, cfg.ClaudePath); err == nil {
		if list, err := agents.ClaudeModelsCached(info.Path); err == nil {
			models = append(models, list...)
		}
	}
	models = append(models, s.grokModels(cfg)...)
	if models == nil {
		models = []agents.Model{}
	}
	return models
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		agents.ForgetModels()
	}
	cfg, _ := s.store.LoadConfig()
	writeJSON(w, http.StatusOK, ModelList{Models: s.allModels(cfg)})
}

func (s *Server) prompts(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListPrompts()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"prompts": list})
}

func (s *Server) savePrompt(w http.ResponseWriter, r *http.Request) {
	var p store.Prompt
	if err := readJSON(r, &p); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if p.ID == "" {
		p.ID = id.New()
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = time.Now()
	}
	if err := s.store.SavePrompt(p); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) deletePrompt(w http.ResponseWriter, r *http.Request) {
	s.act(w, s.store.DeletePrompt(r.PathValue("id")))
}

func (s *Server) shellHistory(w http.ResponseWriter, r *http.Request) {
	lines, err := s.store.History(200)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": lines})
}

func (s *Server) addShellHistory(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Line string `json:"line"`
	}
	if err := readJSON(r, &body); err != nil || strings.TrimSpace(body.Line) == "" {
		writeErr(w, http.StatusBadRequest, "line is required")
		return
	}
	s.act(w, s.store.AddHistory(strings.TrimSpace(body.Line)))
}

// ActivityReply is GET /v1/sessions/{id}/activity: the commits and pull
// requests recorded for the session, and the last summary if there is one.
type ActivityReply struct {
	recap.Activity
	Summary      *recap.Summary `json:"summary,omitempty"`
	SummaryStale bool           `json:"summary_stale,omitempty"`
}

func (s *Server) activity(w http.ResponseWriter, r *http.Request) {
	row, err := s.sess.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "session not found")
		return
	}
	var a recap.Activity
	if r.URL.Query().Get("refresh") == "1" {
		a, err = s.syncPRs(row.Session)
	} else {
		a, err = recap.Load(s.store, row.ID)
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	reply := ActivityReply{Activity: a}
	if sum, ok, stale := recap.Cached(s.store, row.Session, a); ok {
		reply.Summary, reply.SummaryStale = &sum, stale
	}
	writeJSON(w, http.StatusOK, reply)
}

func (s *Server) sessionSummary(w http.ResponseWriter, r *http.Request) {
	row, err := s.sess.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "session not found")
		return
	}
	a, err := s.syncPRs(row.Session)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	sum, err := recap.Summarize(s.store, row.Session, a, s.bin("claude"), 45*time.Second)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

// syncPRs refreshes a session's recorded commits and PRs, and closes the
// session when its PR was closed or merged.
func (s *Server) syncPRs(sess store.Session) (recap.Activity, error) {
	a, err := recap.Refresh(s.store, sess, sessions.Workdir(sess))
	if err != nil {
		return a, err
	}
	s.closeIfDone(sess, a)
	return a, nil
}

// closeIfDone closes the session when its PR was closed or merged and it has no other open PR.
func (s *Server) closeIfDone(sess store.Session, a recap.Activity) {
	if sess.Policy == sessions.PolicyReadOnly {
		// A read-only session never opens a PR; one it merely read about ending is no reason to close it.
		return
	}
	if (sess.Role == sessions.RoleManager || sess.Role == sessions.RoleWorker) && sess.WorkID != "" && !sess.Closed {
		// A work item owns its sessions: a pull request that ended is an input to its orchestrator
		// (verify, then complete), never a reason to close the session and delete its worktree.
		if recap.ShouldClose(a) && sess.Role == sessions.RoleWorker {
			if err := s.workSvc().PRMerged(sess.WorkID, sess.ID, a.NewlyClosed); err != nil {
				slog.Debug("work: recording an ended pull request", "session", sess.ID, "err", err)
			}
			s.wakeWork(sess.WorkID)
		}
		return
	}
	if !recap.ShouldClose(a) || unshippedProject(sess, a.PRs) {
		return
	}
	if sess.Closed {
		// Already closed by hand: its to-do should still finish when the PR ends.
		s.recordFinalPR(sess, a)
		s.settleErrandBugs(sess.ID)
		s.setTodosDone(sess.ID, true)
		s.cleanupClosed(sess)
		s.endMendRun(sess)
		return
	}
	s.recordFinalPR(sess, a)
	s.settleErrandBugs(sess.ID)
	if err := s.sess.Close(sess.ID); err != nil {
		slog.Warn("closing session after its PR ended", "session", sess.ID, "err", err)
		return
	}
	s.setTodosDone(sess.ID, true)
	if row, err := s.sess.Get(sess.ID); err == nil {
		s.cleanupClosed(row.Session)
	}
	s.endMendRun(sess)
	slog.Info("closed session: its pull request was closed or merged", "session", sess.ID, "pr", a.NewlyClosed)
}

// unshippedProject reports whether a session in several projects has commits in one of them that
// no pull request carries yet, so the session is not finished when its other pull requests end.
// A session in one project is never held back this way.
func unshippedProject(sess store.Session, prs []store.SessionPR) bool {
	if len(sess.ExtraWorktrees) == 0 {
		return false
	}
	for i, tree := range sessions.Trees(sess) {
		if i == 0 {
			tree.Worktree = sessions.Workdir(sess)
		}
		if tree.Branch != "" && len(recap.Commits(tree.Worktree, tree.BaseBranch)) > 0 && len(prsInRepo(prs, tree, i == 0)) == 0 {
			return true
		}
	}
	return false
}

// recordFinalPR writes the ended pull request's final state (MERGED or CLOSED) onto the session
// row before it closes, so a closed task shows whether its work was merged. recap.Refresh keeps
// the session's PRs in their own table, so the row's pr_state would otherwise stay OPEN. The PR
// chosen is the session's own one, else one that just ended, a merged one before a closed one.
func (s *Server) recordFinalPR(sess store.Session, a recap.Activity) {
	ended := map[int]bool{}
	for _, n := range a.NewlyClosed {
		ended[n] = true
	}
	rank := func(p store.SessionPR) int {
		if p.State != "MERGED" && p.State != "CLOSED" {
			return 0
		}
		r := 1
		if p.State == "MERGED" {
			r++
		}
		if ended[p.Number] {
			r += 2
		}
		if sess.PRNumber > 0 && p.Number == sess.PRNumber {
			r += 4
		}
		return r
	}
	var pick store.SessionPR
	best := 0
	for _, p := range a.PRs {
		if r := rank(p); r > best {
			pick, best = p, r
		}
	}
	if best == 0 {
		return
	}
	pr := github.PR{Number: pick.Number, URL: pick.URL, State: pick.State, Base: pick.Base, Head: pick.Head}
	if pick.Number == 0 || pick.Number == sess.PRNumber {
		// The row's own PR (or one known only by its state) keeps the details already recorded.
		pr.Number = sess.PRNumber
		pr.URL = cmp.Or(pr.URL, sess.PRURL)
		pr.Base = cmp.Or(pr.Base, sess.PRBase)
		pr.Head = cmp.Or(pr.Head, sess.PRHead)
	}
	if err := s.sess.SetPR(sess.ID, pr); err != nil {
		slog.Debug("recording a session's final pull request state", "session", sess.ID, "err", err)
	}
}

// prLoop polls GitHub for sessions that have an open PR, so a PR closed on
// github.com closes its session even when nobody has the session open.
func (s *Server) prLoop(every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	s.sweepClosed()
	for {
		select {
		case <-s.quit:
			return
		case <-t.C:
		}
		rows, err := s.sess.List()
		if err != nil {
			continue
		}
		for _, row := range rows {
			select {
			case <-s.quit:
				return
			default:
			}
			if row.Closed || !s.worthPolling(row.Session) {
				continue
			}
			_, _ = s.syncPRs(row.Session)
		}
	}
}

// worthPolling reports whether asking GitHub about the session can matter: it
// has an open PR, or it works on its own branch and no PR is recorded yet (a PR
// made with plain `gh pr create` is only found by looking for it).
func (s *Server) worthPolling(sess store.Session) bool {
	if sess.Policy == sessions.PolicyReadOnly {
		return false
	}
	if recap.HasOpenPR(s.store, sess.ID) || (sess.PRNumber > 0 && sess.PRState == "OPEN") {
		return true
	}
	if sess.Branch == "" || sess.Branch == sess.BaseBranch {
		return false
	}
	prs, err := s.store.ListPRs(sess.ID)
	return err == nil && len(prs) == 0 && sess.PRNumber == 0
}

func (s *Server) chatGet(w http.ResponseWriter, r *http.Request) {
	ch, err := s.sess.Chat(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	limit, err := windowLimit(r.URL.Query().Get("limit"), false)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ch.Snapshot().Windowed(limit))
}

// windowLimit reads a limit query value: at most chat.MaxWindow, and when required, at least 1.
func windowLimit(v string, required bool) (int, error) {
	if v == "" {
		if required {
			return 0, fmt.Errorf("limit is required")
		}
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("limit must be a positive number")
	}
	return min(n, chat.MaxWindow), nil
}

func (s *Server) chatMessages(w http.ResponseWriter, r *http.Request) {
	ch, err := s.sess.Chat(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	q := r.URL.Query()
	before, after := q.Get("before"), q.Get("after")
	if (before == "") == (after == "") {
		writeErr(w, http.StatusBadRequest, "give exactly one of before and after")
		return
	}
	limit, err := windowLimit(q.Get("limit"), true)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	id := after
	if before != "" {
		id = before
	}
	page, ok := ch.Snapshot().Page(id, before != "", limit)
	if !ok {
		writeErr(w, http.StatusNotFound, "no such message")
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) chatSend(w http.ResponseWriter, r *http.Request) {
	var body ChatSendRequest
	if err := readJSONLimit(r, &body, maxChatSendBytes); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	text := strings.TrimSpace(body.Text)
	if text == "" && len(body.Attachments) == 0 {
		writeErr(w, http.StatusBadRequest, "message is empty")
		return
	}
	id := r.PathValue("id")
	ch, err := s.sess.Chat(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	atts, err := saveAttachments(id, body.Attachments)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := ch.SendAttached(text, atts); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	s.sess.NoteInput(id)
	_ = s.sess.NotePrompt(id)
	s.mirrorToManager(id, text, len(atts))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// mirrorToManager tells a work item's manager what the owner typed into the worker's chat, so the
// manager stays aligned. Only this path (the owner's own chat/send) mirrors: the daemon's and the
// agents' messages are sent with a source and never come through here.
func (s *Server) mirrorToManager(sessionID, text string, attachments int) {
	rec, err := s.store.GetSession(sessionID)
	if err != nil || rec.Role != sessions.RoleWorker || rec.WorkID == "" {
		return
	}
	if _, err := s.workSvc().MirrorOwnerToWorker(rec.WorkID, sessionID, text, attachments); err != nil {
		slog.Debug("mirroring the owner's message to the manager", "work", rec.WorkID, "err", err)
	}
}

func (s *Server) chatPermissionMode(w http.ResponseWriter, r *http.Request) {
	var body ChatPermissionModeRequest
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if row, err := s.sess.Get(r.PathValue("id")); err == nil && sessions.Restricted(row.Session) {
		writeErr(w, http.StatusConflict, "the permission mode is fixed for this session by its role or policy")
		return
	}
	ch, err := s.sess.Chat(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if err := ch.SetPermissionMode(body.Mode); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) chatInterrupt(w http.ResponseWriter, r *http.Request) {
	ch, err := s.sess.Chat(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if err := ch.Interrupt(); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) chatPermission(w http.ResponseWriter, r *http.Request) {
	var body ChatPermissionRequest
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ch, err := s.sess.Chat(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if len(body.Answers) > 0 {
		err = ch.Answer(body.ID, body.Answers)
	} else {
		err = ch.Respond(body.ID, body.Allow, body.Reason)
	}
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) setChrome(w http.ResponseWriter, r *http.Request) {
	var body ChromeRequest
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	row, err := s.sess.SetChrome(r.PathValue("id"), body.On)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, row)
}

func (s *Server) setMode(w http.ResponseWriter, r *http.Request) {
	var body ModeRequest
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	row, err := s.sess.SetMode(r.PathValue("id"), body.Mode)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, row)
}

// SessionListStat is what the session list shows under a name: the session's
// current pull request with its CI roll-up, and what the session has cost.
type SessionListStat struct {
	PRNumber int    `json:"pr_number,omitempty"`
	PRState  string `json:"pr_state,omitempty"`
	// CI is passing, failing, pending, none or empty when unknown.
	CI           string `json:"ci,omitempty"`
	ChecksPassed int    `json:"checks_passed"`
	ChecksTotal  int    `json:"checks_total"`
	// CostMicros is nil when nothing was priced.
	CostMicros *int64 `json:"cost_micros,omitempty"`
	Tokens     int64  `json:"tokens"`
}

// SessionListStats is GET /v1/sessions/stats, keyed by session id.
type SessionListStats struct {
	Sessions map[string]SessionListStat `json:"sessions"`
}

// currentPR picks the PR a session is about: the newest open one, else the newest.
func currentPR(prs []store.SessionPR) (store.SessionPR, bool) {
	for _, p := range prs {
		if strings.EqualFold(p.State, "OPEN") {
			return p, true
		}
	}
	if len(prs) > 0 {
		return prs[0], true
	}
	return store.SessionPR{}, false
}

func (s *Server) sessionListStats(w http.ResponseWriter, r *http.Request) {
	rows, err := s.sess.List()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	byID, err := s.usageOf(rowIDs(rows))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	prs := s.prsOf(rowIDs(rows))
	out := SessionListStats{Sessions: map[string]SessionListStat{}}
	for _, row := range rows {
		var st SessionListStat
		if pr, ok := currentPR(prs[row.ID]); ok {
			st.PRNumber, st.PRState, st.CI, st.ChecksTotal = pr.Number, pr.State, pr.CI, len(pr.Checks)
			for _, c := range pr.Checks {
				if c.State == "passing" {
					st.ChecksPassed++
				}
			}
		}
		if ev := byID[row.ID]; len(ev) > 0 {
			c := usage.Session(row.ID, ev)
			st.CostMicros, st.Tokens = c.CostMicros, c.Tokens.Total
		}
		out.Sessions[row.ID] = st
	}
	writeJSON(w, http.StatusOK, out)
}

// cleanupClosed removes the worktrees of a closed session, one per project, and the local branch
// in a project too when every PR the session made there merged. It only touches worktrees under
// guild's own folder and never forces: a worktree with uncommitted changes stays. The branch stays
// when it is not merged or holds commits that were never pushed. Reopening the session recreates
// the worktrees from the branch.
func (s *Server) cleanupClosed(sess store.Session) {
	trees := sessions.Trees(sess)
	scratchesGone := true
	for i, tree := range trees {
		if tree.Worktree == "" || tree.RepoPath == "" {
			continue
		}
		if sessions.ScratchTree(sess, tree) {
			scratchesGone = s.removeClosedScratch(sess, tree) && scratchesGone
			continue
		}
		s.cleanupClosedTree(sess, i)
	}
	if sessions.IsScratch(sess) && scratchesGone {
		readonly.RemoveBaseline(sess.ID)
	}
}

// removeClosedScratch removes a scratch tree of a closed session whole, even when it is dirty: it
// holds build output and has no branch. Reopening makes a fresh one. It is never treated as a
// branch worktree. It reports whether the tree is gone.
func (s *Server) removeClosedScratch(sess store.Session, tree store.SessionWorktree) bool {
	if err := readonly.RemoveScratch(tree.RepoPath, tree.Worktree); err != nil {
		slog.Warn("removing scratch worktree of closed session", "session", sess.ID, "worktree", tree.Worktree, "err", err)
		return false
	}
	slog.Info("removed scratch worktree of closed session", "session", sess.ID, "worktree", tree.Worktree)
	return true
}

// cleanupClosedTree removes the branch worktree of a closed session's folder number i (of
// sessions.Trees), and its branch when every PR the session made in that project merged. A
// session in one project counts all its PRs, as before there could be more.
func (s *Server) cleanupClosedTree(sess store.Session, i int) {
	trees := sessions.Trees(sess)
	tree := trees[i]
	root := realPath(paths.Worktrees()) + string(filepath.Separator)
	if !strings.HasPrefix(realPath(tree.Worktree)+string(filepath.Separator), root) {
		return
	}
	if _, err := os.Stat(tree.Worktree); err == nil {
		if err := gitx.RemoveWorktree(tree.RepoPath, tree.Worktree, false); err != nil {
			slog.Info("kept worktree of closed session", "session", sess.ID, "worktree", tree.Worktree, "err", err)
			return
		}
		slog.Info("removed worktree of closed session", "session", sess.ID, "worktree", tree.Worktree)
	} else {
		_ = gitx.PruneWorktrees(tree.RepoPath)
	}
	if tree.Branch == "" || tree.Branch == tree.BaseBranch {
		return
	}
	prs, err := s.store.ListPRs(sess.ID)
	if err != nil {
		return
	}
	if len(trees) > 1 {
		prs = prsInRepo(prs, tree, i == 0)
	}
	if !allEndedOneMerged(prs) {
		return
	}
	tip := gitx.BranchTip(tree.RepoPath, tree.Branch)
	if tip == "" {
		return
	}
	// If the remote still has the branch, it must match: a newer local commit was never pushed.
	if remote, err := gitx.Run(tree.RepoPath, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+tree.Branch); err == nil && remote != tip {
		slog.Info("kept branch of merged session: it has unpushed commits", "session", sess.ID, "branch", tree.Branch)
		return
	}
	if err := gitx.DeleteBranch(tree.RepoPath, tree.Branch); err != nil {
		slog.Warn("deleting branch of merged session", "session", sess.ID, "err", err)
		return
	}
	slog.Info("removed branch of merged session", "session", sess.ID, "branch", tree.Branch)
}

// prsInRepo keeps the PRs made in tree's GitHub repository, read from its origin. primary also
// keeps PRs whose repository could not be read from their URL, as a session in one project did.
func prsInRepo(prs []store.SessionPR, tree store.SessionWorktree, primary bool) []store.SessionPR {
	slug, err := cloudsync.RepoSlug(tree.RepoPath)
	if err != nil {
		slug = ""
	}
	var out []store.SessionPR
	for _, p := range prs {
		if (slug != "" && p.Repo == slug) || (primary && p.Repo == "") {
			out = append(out, p)
		}
	}
	return out
}

// allEndedOneMerged reports whether none of prs is open and at least one merged: the rule for
// deleting a closed session's branch.
func allEndedOneMerged(prs []store.SessionPR) bool {
	merged := false
	for _, p := range prs {
		switch p.State {
		case "MERGED":
			merged = true
		case "OPEN":
			return false
		}
	}
	return merged
}

// sweepClosed cleans up sessions that were closed before this ran.
func (s *Server) sweepClosed() {
	rows, err := s.sess.List()
	if err != nil {
		return
	}
	for _, row := range rows {
		if row.Closed {
			s.cleanupClosed(row.Session)
		}
	}
}
