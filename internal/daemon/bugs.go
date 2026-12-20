package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/github"
	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/naming"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// Bugs found in a delivered commission. The owner files one (described, or a GitHub issue of the
// repo), the cheap model triages it, and the owner starts its fix as an errand (a quick session with
// the commission's work id) or as a new commission. The fix's pull request merging marks it fixed; a
// fix that ends any other way returns it to open. The bug's own tables hold its audit trail, and the
// commission's ledger points at it.

// Ledger kinds the daemon writes for bugs and the quality metrics.
const (
	// kindBug points a commission's ledger at one of its bugs (data.bug_id, data.event), or a fix
	// commission's ledger at the bug it fixes (data.fixes_work_id).
	kindBug = "bug"
	// kindPRSize is the size of a commission's pull request when it was merged (data.additions,
	// data.deletions, data.changed_files): the denominator of bugs per changed line.
	kindPRSize = "pr_size"
)

// triageTimeout bounds the cheap model's triage of a bug, which runs after filing replies.
const triageTimeout = 45 * time.Second

// maxBugText caps a bug's description, so a pasted log cannot swell every reply, and maxBugTitle its
// title.
const (
	maxBugText  = 20000
	maxBugTitle = 200
)

// BugFileRequest is POST /v1/work/{id}/bugs: a bug described by the owner, or an issue of the repo.
type BugFileRequest struct {
	Description string `json:"description,omitempty"`
	// IssueNumber files the repository's GitHub issue of that number.
	IssueNumber int `json:"issue_number,omitempty"`
}

// BugPatchRequest is PATCH /v1/bugs/{id}: each field present changes that.
type BugPatchRequest struct {
	Title *string `json:"title,omitempty"`
	// Severity is low, medium, high or critical; it becomes the owner's.
	Severity *string `json:"severity,omitempty"`
	// Status is wont_fix or duplicate (with DuplicateOf, another bug's id).
	Status      *string `json:"status,omitempty"`
	DuplicateOf *string `json:"duplicate_of,omitempty"`
}

// BugStartRequest is POST /v1/bugs/{id}/start.
type BugStartRequest struct {
	// As is errand or commission.
	As string `json:"as"`
	// Model runs the errand (default the work_worker_model setting) or plans the commission (default
	// the planner setting).
	Model         string `json:"model,omitempty"`
	ConfirmBudget bool   `json:"confirm_budget,omitempty"`
}

// BugView is a bug with its audit trail, oldest event first.
type BugView struct {
	store.Bug
	Events []store.BugEvent `json:"events"`
}

// BugList is a list of bugs, newest first.
type BugList struct {
	Bugs []BugView `json:"bugs"`
}

// errBugConflict is an action the bug's status does not allow: the API answers it with 409.
var errBugConflict = errors.New("not allowed now")

func bugConflict(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errBugConflict, fmt.Sprintf(format, args...))
}

// bugErr answers a failed bug action: 404 for a missing bug, 409 for one its status refuses, else 500.
func bugErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNoBug):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, errBugConflict), errors.Is(err, store.ErrIssueFiled):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

// bugsChanged tells the app to reload a commission's bugs.
func (s *Server) bugsChanged(b store.Bug) {
	s.bus.Publish(events.Event{Type: "bugs", Data: map[string]string{"id": b.ID, "work_id": b.WorkID}})
}

// bugViews are the bugs with their events.
func (s *Server) bugViews(bugs []store.Bug) ([]BugView, error) {
	ids := make([]string, len(bugs))
	for i, b := range bugs {
		ids[i] = b.ID
	}
	byBug := map[string][]store.BugEvent{}
	if len(ids) > 0 {
		evs, err := s.store.BugEvents(ids...)
		if err != nil {
			return nil, err
		}
		for _, e := range evs {
			byBug[e.BugID] = append(byBug[e.BugID], e)
		}
	}
	out := make([]BugView, len(bugs))
	for i, b := range bugs {
		out[i] = BugView{Bug: b, Events: byBug[b.ID]}
		if out[i].Events == nil {
			out[i].Events = []store.BugEvent{}
		}
	}
	return out, nil
}

func (s *Server) replyBug(w http.ResponseWriter, b store.Bug) {
	views, err := s.bugViews([]store.Bug{b})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, views[0])
}

func (s *Server) replyBugs(w http.ResponseWriter, q store.BugQuery) {
	bugs, err := s.store.ListBugs(q)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	views, err := s.bugViews(bugs)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, BugList{Bugs: views})
}

// --- endpoints ---

func (s *Server) workBugs(w http.ResponseWriter, r *http.Request) {
	wk, ok := s.getWorkOr404(w, r)
	if !ok {
		return
	}
	s.replyBugs(w, store.BugQuery{WorkID: wk.ID})
}

func (s *Server) listBugs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	status := q.Get("status")
	if status != "" && !store.ValidBugStatus(status) {
		writeErr(w, http.StatusBadRequest, "status must be open, fixing, fixed, wont_fix or duplicate")
		return
	}
	s.replyBugs(w, store.BugQuery{Repo: q.Get("repo"), Status: status})
}

// fileBug records a bug in a commission (open or closed), points the commission's ledger at it and
// replies at once; triage runs in the background and publishes the bugs event when it is done.
func (s *Server) fileBug(w http.ResponseWriter, r *http.Request) {
	wk, ok := s.getWorkOr404(w, r)
	if !ok {
		return
	}
	var req BugFileRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	desc := strings.TrimSpace(req.Description)
	switch {
	case (desc == "") == (req.IssueNumber == 0):
		writeErr(w, http.StatusBadRequest, "give either a description or an issue_number")
		return
	case req.IssueNumber < 0:
		writeErr(w, http.StatusBadRequest, "issue_number must be a positive number")
		return
	case len([]rune(desc)) > maxBugText:
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("the description is longer than %d characters", maxBugText))
		return
	}
	b := store.Bug{ID: id.New(), WorkID: wk.ID, Repo: wk.Repo, Description: desc, Title: bugPlaceholder(desc), Source: store.BugSourceOwner}
	if req.IssueNumber > 0 {
		issue, code, err := s.repoIssue(wk, req.IssueNumber)
		if err != nil {
			writeErr(w, code, err.Error())
			return
		}
		b.Source, b.IssueNumber, b.IssueURL = store.BugSourceIssue, issue.Number, issue.URL
		b.Title, b.Description = issue.Title, issue.Body
	}
	if err := s.copyFeature(wk, &b); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	b, err := s.store.FileBug(b)
	if errors.Is(err, store.ErrIssueFiled) {
		if other, gerr := s.store.BugByIssue(wk.Repo, req.IssueNumber); gerr == nil {
			err = fmt.Errorf("%w: it is bug %q (%s)", err, other.Title, other.ID)
		}
	}
	if err != nil {
		bugErr(w, err)
		return
	}
	s.pointLedgerAt(b, store.BugEventFiled, "A bug was filed: "+b.Title, store.Excerpt(b.Description, 500), nil)
	s.triages.run(func(ctx context.Context) { s.triageBug(ctx, b, wk.Objective) })
	s.bugsChanged(b)
	s.replyBug(w, b)
}

// repoIssue is issue n of the commission's repo, with the status a failure answers.
func (s *Server) repoIssue(wk store.Work, n int) (github.Issue, int, error) {
	dir, err := s.workRepoPath(wk)
	if err != nil {
		return github.Issue{}, http.StatusBadRequest, err
	}
	list, err := github.Issues(dir)
	if err != nil {
		return github.Issue{}, http.StatusBadGateway, fmt.Errorf("reading the issues on GitHub: %w", err)
	}
	for _, is := range list {
		if is.Number == n {
			return is, 0, nil
		}
	}
	return github.Issue{}, http.StatusNotFound, fmt.Errorf("%s has no issue #%d", wk.Repo, n)
}

// copyFeature copies onto a new bug what the feature was when it was filed: when its pull request was
// merged, the pull request, its size and the commission's cost. What is not known stays absent; a
// ledger that cannot be read is an error.
func (s *Server) copyFeature(wk store.Work, b *store.Bug) error {
	at, merged, err := s.mergedAt(wk)
	if err != nil {
		return err
	}
	if merged {
		b.FeatureMergedAt = &at
	}
	if d, ok := s.workPRDeliverable(wk.ID); ok {
		b.FeaturePRNumber, b.FeaturePRURL = d.Number, d.URL
		if b.FeatureChangedLines, err = s.prLines(wk, d.Number); err != nil {
			return err
		}
	}
	b.FeatureCostMicros = s.workCost(s.workSessions(wk.ID)).CostMicros
	return nil
}

// mergedAt is when the commission's pull request was merged, from its ledger.
func (s *Server) mergedAt(wk store.Work) (time.Time, bool, error) {
	var es []store.WorkEntry
	for _, kind := range []string{work.KindDeliverableState, work.KindPRMerged} {
		got, err := s.store.EntriesOfKind(wk.ID, kind)
		if err != nil {
			return time.Time{}, false, fmt.Errorf("reading the commission's ledger: %w", err)
		}
		es = append(es, got...)
	}
	for _, e := range es {
		if state, _ := e.Data["state"].(string); e.Kind == work.KindPRMerged || strings.EqualFold(state, work.PRStateMerged) {
			return e.At, true, nil
		}
	}
	if wk.Phase == work.PhaseMerged {
		return wk.UpdatedAt, true, nil
	}
	return time.Time{}, false, nil
}

// prLines is the size (additions plus deletions) of the commission's pull request n: as recorded when
// it was merged, else as last read, else as GitHub says now. nil when none of them knows; an error
// only when the ledger cannot be read.
func (s *Server) prLines(wk store.Work, n int) (*int, error) {
	es, err := s.store.EntriesOfKind(wk.ID, kindPRSize)
	if err != nil {
		return nil, fmt.Errorf("reading the commission's ledger: %w", err)
	}
	if len(es) > 0 {
		add, _ := es[len(es)-1].Data["additions"].(float64)
		del, _ := es[len(es)-1].Data["deletions"].(float64)
		lines := int(add + del)
		return &lines, nil
	}
	last, _ := s.prWatch.poll(wk.ID)
	d := last.detail
	if d.Number != n {
		dir, err := s.workRepoPath(wk)
		if err != nil {
			return nil, nil
		}
		if d, err = github.ViewDetailRef(dir, strconv.Itoa(n)); err != nil {
			return nil, nil // GitHub cannot say now: the size stays unknown
		}
	}
	if d.Additions+d.Deletions == 0 {
		return nil, nil // GitHub did not say
	}
	lines := d.Additions + d.Deletions
	return &lines, nil
}

// recordPRSize notes the size of a commission's pull request GitHub just reported merged.
func (s *Server) recordPRSize(workID string, d github.Detail) {
	if d.Additions+d.Deletions == 0 {
		return
	}
	_, _, err := s.workSvc().Record(workID, store.WorkEntry{Kind: kindPRSize, FromRole: work.RoleSystem, ToRole: work.RoleOwner,
		Title:   fmt.Sprintf("Pull request #%d changed %d lines", d.Number, d.Additions+d.Deletions),
		Data:    map[string]any{"number": d.Number, "additions": d.Additions, "deletions": d.Deletions, "changed_files": d.ChangedFiles},
		IdemKey: fmt.Sprintf("prsize:%s:%d", workID, d.Number)})
	if err != nil {
		slog.Warn("work: recording the size of a merged pull request", "work", workID, "err", err)
	}
}

// pointLedgerAt writes the commission's ledger entry for an event of one of its bugs, for the audit:
// from the owner, or from the system for a fix that ended.
func (s *Server) pointLedgerAt(b store.Bug, event, title, body string, data map[string]any) {
	from := work.RoleOwner
	if event == store.BugEventFixed || event == store.BugEventFixAbandoned {
		from = work.RoleSystem
	}
	d := map[string]any{"bug_id": b.ID, "event": event}
	for k, v := range data {
		d[k] = v
	}
	if _, _, err := s.workSvc().Record(b.WorkID, store.WorkEntry{Kind: kindBug, FromRole: from, ToRole: work.RoleOwner,
		Title: title, Body: body, Data: d}); err != nil {
		slog.Warn("bugs: pointing the commission's ledger at a bug", "bug", b.ID, "work", b.WorkID, "err", err)
	}
}

// bugPlaceholder is the title a described bug has until triage names it: its first words.
func bugPlaceholder(description string) string { return firstWordsOf(description, 8) }

// triageReport is what triage reads of a bug: the owner's words, or the issue's title and body.
func triageReport(b store.Bug) string {
	if b.Source == store.BugSourceIssue {
		return strings.TrimSpace(b.Title + "\n\n" + b.Description)
	}
	return b.Description
}

// triageBug asks the cheap model how to fix the bug and how bad it is, and records the suggestion, or
// that triage failed, with a triaged event; then it tells the app. The owner's severity, a title the
// owner gave and an issue's title are kept. A triage cut short by ctx (the daemon quits) writes
// nothing: the bug stays pending and is triaged when the daemon starts again.
func (s *Server) triageBug(ctx context.Context, b store.Bug, objective string) {
	t, terr := naming.TriageBug(ctx, s.bin("claude"), naming.BugReport{Report: triageReport(b), Feature: objective}, triageTimeout)
	if ctx.Err() != nil {
		return
	}
	data := map[string]any{"model": naming.CheapModel}
	if terr != nil {
		data["failed"], data["error"] = true, terr.Error()
	} else {
		data["kind"], data["severity"] = t.Kind, t.Severity
	}
	got, err := s.store.UpdateBug(b.ID, []store.BugNote{{Kind: store.BugEventTriaged, Data: data}}, func(x *store.Bug) error {
		if x.TriageState != store.TriageStatePending {
			return errBugConflict // triaged meanwhile
		}
		x.TriageModel = naming.CheapModel
		if terr != nil {
			x.TriageFailed = true
			return nil
		}
		x.TriageKind, x.TriageReason, x.SuggestedSeverity = t.Kind, t.Reason, t.Severity
		if x.SeveritySource != store.SeverityByOwner {
			x.Severity, x.SeveritySource = t.Severity, store.SeverityByTriage
		}
		if x.Source == store.BugSourceOwner && x.Title == bugPlaceholder(x.Description) {
			x.Title = t.Title
		}
		return nil
	})
	if errors.Is(err, errBugConflict) {
		return
	}
	if err != nil {
		slog.Warn("bugs: recording triage", "bug", b.ID, "err", err)
		return
	}
	s.bugsChanged(got)
}

// retriagePending triages, one after another in the background, the bugs whose triage a quit cut
// short. The daemon runs it once when it starts.
func (s *Server) retriagePending() {
	s.triages.run(func(ctx context.Context) {
		bugs, err := s.store.ListBugs(store.BugQuery{})
		if err != nil {
			slog.Warn("bugs: finding bugs waiting for triage", "err", err)
			return
		}
		for _, b := range bugs {
			if ctx.Err() != nil {
				return
			}
			if b.TriageState != store.TriageStatePending {
				continue
			}
			wk, err := s.store.GetWork(b.WorkID)
			if err != nil {
				slog.Warn("bugs: the commission of a bug waiting for triage", "bug", b.ID, "err", err)
				continue
			}
			s.triageBug(ctx, b, wk.Objective)
		}
	})
}

// bgTasks runs background work that stops when the daemon quits: stop cancels every task's context
// and waits for them to end, and no task starts after it.
type bgTasks struct {
	mu      sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	stopped bool
	wg      sync.WaitGroup
}

// run starts f, unless stop was called; it reports whether f started.
func (b *bgTasks) run(f func(ctx context.Context)) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stopped {
		return false
	}
	if b.ctx == nil {
		b.ctx, b.cancel = context.WithCancel(context.Background())
	}
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		f(b.ctx)
	}()
	return true
}

// stop cancels the tasks and waits for them to end. Stopping twice is fine.
func (b *bgTasks) stop() {
	b.mu.Lock()
	b.stopped = true
	if b.cancel != nil {
		b.cancel()
	}
	b.mu.Unlock()
	b.wg.Wait()
}

// patchBug renames a bug, sets its severity (the owner's from then on), or ends it as won't fix or a
// duplicate, all in one change: every field is checked first, and a refusal changes nothing.
func (s *Server) patchBug(w http.ResponseWriter, r *http.Request) {
	b, err := s.store.GetBug(r.PathValue("id"))
	if err != nil {
		bugErr(w, err)
		return
	}
	var req BugPatchRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if msg := s.checkBugPatch(b, req); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	notes := patchNotes(req)
	b, err = s.store.UpdateBug(b.ID, notes, func(x *store.Bug) error { return applyBugPatch(x, req, notes) })
	if err != nil {
		bugErr(w, err)
		return
	}
	s.bugsChanged(b)
	s.replyBug(w, b)
}

// checkBugPatch says what is wrong with a patch of b, "" when nothing is.
func (s *Server) checkBugPatch(b store.Bug, req BugPatchRequest) string {
	if req.Title == nil && req.Severity == nil && req.Status == nil && req.DuplicateOf == nil {
		return "nothing to change: give a title, severity, status or duplicate_of"
	}
	if req.Title != nil {
		switch n := len([]rune(strings.TrimSpace(*req.Title))); {
		case n == 0:
			return "title must not be empty"
		case n > maxBugTitle:
			return fmt.Sprintf("title is longer than %d characters", maxBugTitle)
		}
	}
	if req.Severity != nil && !store.ValidSeverity(*req.Severity) {
		return "severity must be low, medium, high or critical"
	}
	dup := req.Status != nil && *req.Status == store.BugDuplicate
	switch {
	case req.Status != nil && *req.Status != store.BugWontFix && !dup:
		return "status must be wont_fix or duplicate (reopen a bug with POST /v1/bugs/{id}/reopen)"
	case dup != (req.DuplicateOf != nil):
		return "duplicate_of goes with status duplicate, and status duplicate needs duplicate_of"
	case dup && *req.DuplicateOf == b.ID:
		return "a bug cannot duplicate itself"
	}
	if dup {
		target, err := s.store.GetBug(*req.DuplicateOf)
		if err != nil {
			return fmt.Sprintf("duplicate_of: there is no bug %q", *req.DuplicateOf)
		}
		if target.Status == store.BugDuplicate { // so a chain never forms a cycle
			return fmt.Sprintf("duplicate_of: bug %s is itself a duplicate of %s; mark this one a duplicate of %s", target.ID, target.DuplicateOf, target.DuplicateOf)
		}
	}
	return ""
}

// patchNotes are the events of a patch: a severity change, then the status change. The severity
// event's "from" is filled in by applyBugPatch, which sees the severity inside the transaction.
func patchNotes(req BugPatchRequest) []store.BugNote {
	var notes []store.BugNote
	if req.Severity != nil {
		notes = append(notes, store.BugNote{Kind: store.BugEventSeverityChanged, Data: map[string]any{"to": *req.Severity}})
	}
	switch {
	case req.Status == nil:
	case *req.Status == store.BugDuplicate:
		notes = append(notes, store.BugNote{Kind: store.BugEventDuplicate, Data: map[string]any{"duplicate_of": *req.DuplicateOf}})
	default:
		notes = append(notes, store.BugNote{Kind: store.BugEventWontFix})
	}
	return notes
}

// applyBugPatch makes a checked patch's changes to x. Ending a bug that is no longer open or being
// fixed is a conflict, and changes nothing.
func applyBugPatch(x *store.Bug, req BugPatchRequest, notes []store.BugNote) error {
	if req.Status != nil && !endable(x.Status) {
		return bugConflict("the bug is %s; reopen it first", x.Status)
	}
	if req.Title != nil {
		x.Title = strings.TrimSpace(*req.Title)
	}
	if req.Severity != nil {
		notes[0].Data["from"] = x.Severity
		x.Severity, x.SeveritySource = *req.Severity, store.SeverityByOwner
	}
	if req.Status != nil {
		now := time.Now()
		x.Status, x.ClosedAt = *req.Status, &now
		if req.DuplicateOf != nil {
			x.DuplicateOf = *req.DuplicateOf
		}
	}
	return nil
}

// endable reports whether a bug in status may end as won't fix or a duplicate: it is open or being fixed.
func endable(status string) bool { return status == store.BugOpen || status == store.BugFixing }

// reopenBug opens a bug that was fixed, won't be fixed or was a duplicate again, and counts it.
func (s *Server) reopenBug(w http.ResponseWriter, r *http.Request) {
	b, err := s.store.UpdateBug(r.PathValue("id"), []store.BugNote{{Kind: store.BugEventReopened}}, func(x *store.Bug) error {
		if endable(x.Status) {
			return bugConflict("the bug is %s already", x.Status)
		}
		x.Status, x.ReopenCount, x.ClosedAt, x.DuplicateOf = store.BugOpen, x.ReopenCount+1, nil, ""
		x.FixSessionID, x.FixWorkID, x.FixPRNumber, x.FixPRURL = "", "", 0, ""
		return nil
	})
	if err != nil {
		bugErr(w, err)
		return
	}
	s.pointLedgerAt(b, store.BugEventReopened, "A bug was reopened: "+b.Title, "", map[string]any{"reopen_count": b.ReopenCount})
	s.bugsChanged(b)
	s.replyBug(w, b)
}

// startBugFix starts the fix of an open bug as the owner chose: an errand or a new commission.
func (s *Server) startBugFix(w http.ResponseWriter, r *http.Request) {
	b, err := s.store.GetBug(r.PathValue("id"))
	if err != nil {
		bugErr(w, err)
		return
	}
	var req BugStartRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.As != store.BugFixErrand && req.As != store.BugFixCommission {
		writeErr(w, http.StatusBadRequest, "as must be errand or commission")
		return
	}
	if b.Status != store.BugOpen {
		bugErr(w, bugConflict("only an open bug's fix can start; the bug is %s", b.Status))
		return
	}
	if s.budgetHeld(w, req.ConfirmBudget) {
		return
	}
	wk, err := s.store.GetWork(b.WorkID)
	if err != nil {
		workErr(w, err)
		return
	}
	brief := s.bugFixBrief(b, wk)
	if req.As == store.BugFixErrand {
		b, err = s.startFixErrand(b, wk, brief, req.Model)
	} else {
		b, err = s.startFixCommission(b, wk, brief, req.Model)
	}
	if err != nil {
		code := http.StatusBadRequest // the session or commission could not start
		if errors.Is(err, errBugConflict) {
			code = http.StatusConflict
		}
		writeErr(w, code, err.Error())
		return
	}
	s.bugsChanged(b)
	s.replyBug(w, b)
}

// fixStarted marks an open bug fixing with its fix. It is refused when the bug is no longer open (a
// fix started twice at once): the caller then ends the fix it started.
func (s *Server) fixStarted(b store.Bug, as, sessionID, workID, model string) (store.Bug, error) {
	data := map[string]any{"as": as, "model": model}
	if sessionID != "" {
		data["session_id"] = sessionID
	}
	if workID != "" {
		data["work_id"] = workID
	}
	return s.store.UpdateBug(b.ID, []store.BugNote{{Kind: store.BugEventFixStarted, Data: data}}, func(x *store.Bug) error {
		if x.Status != store.BugOpen {
			return bugConflict("only an open bug's fix can start; the bug is %s", x.Status)
		}
		x.Status, x.FixKind, x.FixSessionID, x.FixWorkID = store.BugFixing, as, sessionID, workID
		if x.FixingAt == nil {
			now := time.Now()
			x.FixingAt = &now
		}
		return nil
	})
}

// startFixErrand starts a quick session in the commission's repo (work id set, so its cost counts
// with the commission) whose prompt is the fix's brief.
func (s *Server) startFixErrand(b store.Bug, wk store.Work, brief, model string) (store.Bug, error) {
	row, err := s.startSession(sessions.CreateRequest{Name: "Fix: " + b.Title, Repo: wk.Repo, Base: wk.Base, Tool: agents.Claude,
		Model: firstNonEmptyStr(model, configOf(s.store).WorkWorkerModel), Role: sessions.RoleQuick, WorkID: wk.ID, Prompt: brief})
	if err != nil {
		return b, err
	}
	got, err := s.fixStarted(b, store.BugFixErrand, row.ID, "", row.Model)
	if err != nil {
		_ = workAgents{m: s.sess, srv: s}.Close(row.ID)
		return b, err
	}
	s.pointLedgerAt(got, store.BugEventFixStarted, "An errand started fixing a bug: "+got.Title,
		fmt.Sprintf("Session %q fixes the bug.", row.Name), map[string]any{"fix_session_id": row.ID})
	return got, nil
}

// startFixCommission creates a new commission whose objective is the fix's brief, and links the two
// commissions in their ledgers.
func (s *Server) startFixCommission(b store.Bug, wk store.Work, brief, model string) (store.Bug, error) {
	fix, err := s.newWork(WorkCreateRequest{Title: "Fix: " + b.Title, Repo: wk.Repo, Base: wk.Base, Objective: brief, PlannerModel: model}, "")
	if err != nil {
		return b, err
	}
	got, err := s.fixStarted(b, store.BugFixCommission, "", fix.ID, model)
	if err != nil {
		if _, ferr := s.finishWork(fix.ID, true); ferr != nil {
			slog.Warn("bugs: cancelling a fix commission that could not be recorded", "work", fix.ID, "err", ferr)
		}
		return b, err
	}
	s.pointLedgerAt(got, store.BugEventFixStarted, "A commission started fixing a bug: "+got.Title,
		fmt.Sprintf("Commission %q fixes the bug.", fix.Title), map[string]any{"fix_work_id": fix.ID})
	if _, _, err := s.workSvc().Record(fix.ID, store.WorkEntry{Kind: kindBug, FromRole: work.RoleOwner, ToRole: work.RoleOwner,
		Title: "This commission fixes a bug: " + got.Title, Body: fmt.Sprintf("The bug was found in commission %q.", wk.Title),
		Data: map[string]any{"bug_id": got.ID, "event": store.BugEventFixStarted, "fixes_work_id": wk.ID}}); err != nil {
		slog.Warn("bugs: linking a fix commission to its bug", "work", fix.ID, "bug", got.ID, "err", err)
	}
	s.workChanged(fix.ID)
	return got, nil
}

// bugFixBrief is what the fix is asked to do: the errand's prompt, or the fix commission's objective.
// It carries the bug, the feature's objective, its pull request and branch, and for a GitHub issue the
// words that close the issue when the fix merges.
func (s *Server) bugFixBrief(b store.Bug, wk store.Work) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Fix a bug found in a feature that was already built.\n\nThe bug: %s\n", b.Title)
	if b.Severity != "" {
		fmt.Fprintf(&sb, "Severity: %s.\n", b.Severity)
	}
	if desc := strings.TrimSpace(b.Description); desc != "" {
		fmt.Fprintf(&sb, "\n%s\n", desc)
	}
	fmt.Fprintf(&sb, "\nThe feature it was found in, %q, had this objective:\n%s\n", wk.Title, store.Excerpt(wk.Objective, 3000))
	if b.FeaturePRURL != "" {
		fmt.Fprintf(&sb, "\nThe feature's pull request: #%d %s", b.FeaturePRNumber, b.FeaturePRURL)
		if branch := s.featureBranch(wk); branch != "" {
			fmt.Fprintf(&sb, " (branch %s)", branch)
		}
		sb.WriteString(".\n")
	}
	sb.WriteString("\nFind the cause, fix it, and add a test that fails without the fix. Then commit, push your branch and open a pull request for the fix.")
	if b.IssueNumber > 0 {
		fmt.Fprintf(&sb, " The bug is GitHub issue #%d (%s): end the pull request's description with \"Fixes #%d\", so GitHub closes the issue when the fix is merged.", b.IssueNumber, b.IssueURL, b.IssueNumber)
	}
	return sb.String()
}

// featureBranch is the branch of the commission's pull request: as GitHub last reported it, else the
// integration branch, else the single builder's branch. "" when none is known.
func (s *Server) featureBranch(wk store.Work) string {
	if last, _ := s.prWatch.poll(wk.ID); last.detail.Head != "" {
		return last.detail.Head
	}
	if wk.IntegrationBranch != "" {
		return wk.IntegrationBranch
	}
	if wk.WorkerSession != "" {
		if row, err := s.sess.Get(wk.WorkerSession); err == nil {
			return row.Branch
		}
	}
	return ""
}

// --- the fix's end ---

// fixedBy is the pull request that fixed a bug.
type fixedBy struct {
	number int
	url    string
}

// settleFix ends a bug's fix: fixed by pr, or (pr nil) abandoned, which returns the bug to open. A bug
// no longer fixing (the owner ended it meanwhile) is left alone.
func (s *Server) settleFix(b store.Bug, pr *fixedBy) {
	kind, data := store.BugEventFixAbandoned, map[string]any{}
	if b.FixSessionID != "" {
		data["session_id"] = b.FixSessionID
	}
	if b.FixWorkID != "" {
		data["work_id"] = b.FixWorkID
	}
	if pr != nil {
		kind, data["pr_number"], data["pr_url"] = store.BugEventFixed, pr.number, pr.url
	}
	got, err := s.store.UpdateBug(b.ID, []store.BugNote{{Kind: kind, Data: data}}, func(x *store.Bug) error {
		if x.Status != store.BugFixing || x.FixSessionID != b.FixSessionID || x.FixWorkID != b.FixWorkID {
			return errBugConflict
		}
		if pr == nil {
			x.Status, x.FixSessionID, x.FixWorkID = store.BugOpen, "", ""
			return nil
		}
		now := time.Now()
		x.Status, x.FixedAt, x.ClosedAt, x.FixPRNumber, x.FixPRURL = store.BugFixed, &now, &now, pr.number, pr.url
		return nil
	})
	if errors.Is(err, errBugConflict) {
		return
	}
	if err != nil {
		slog.Warn("bugs: recording the end of a fix", "bug", b.ID, "err", err)
		return
	}
	title := "A bug's fix ended without merging; the bug is open again: " + got.Title
	if pr != nil {
		title = fmt.Sprintf("A bug was fixed by pull request #%d: %s", pr.number, got.Title)
	}
	s.pointLedgerAt(got, kind, title, "", data)
	s.bugsChanged(got)
}

// settleErrandBugs ends the fixes a session made, once it ended: a bug is fixed when one of the
// session's pull requests was merged, else its fix is abandoned.
func (s *Server) settleErrandBugs(sessionID string) {
	bugs, err := s.store.ListBugs(store.BugQuery{FixSessionID: sessionID, Status: store.BugFixing})
	if err != nil || len(bugs) == 0 {
		return
	}
	pr := s.mergedSessionPR(sessionID)
	for _, b := range bugs {
		s.settleFix(b, pr)
	}
}

// mergedSessionPR is the session's merged pull request (its own one first); nil when none was merged.
func (s *Server) mergedSessionPR(sessionID string) *fixedBy {
	if row, err := s.sess.Get(sessionID); err == nil && row.PRNumber > 0 && strings.EqualFold(row.PRState, work.PRStateMerged) {
		return &fixedBy{number: row.PRNumber, url: row.PRURL}
	}
	prs, _ := s.store.ListPRs(sessionID)
	for _, p := range prs {
		if strings.EqualFold(p.State, work.PRStateMerged) {
			return &fixedBy{number: p.Number, url: p.URL}
		}
	}
	return nil
}

// settleCommissionBugs ends the fixes a commission made, once it closed: a bug is fixed when the
// commission's pull request was merged, else (cancelled, closed, or its pull request closed without
// merging) its fix is abandoned. It runs on every change of a work item, so nothing that closes one
// is missed.
func (s *Server) settleCommissionBugs(workID string) {
	wk, err := s.store.GetWork(workID)
	if err != nil || !wk.Closed {
		return
	}
	bugs, err := s.store.ListBugs(store.BugQuery{FixWorkID: workID, Status: store.BugFixing})
	if err != nil || len(bugs) == 0 {
		return
	}
	_, merged, err := s.mergedAt(wk)
	if err != nil {
		slog.Warn("bugs: settling the fixes of a closed commission", "work", workID, "err", err)
		return
	}
	var pr *fixedBy
	if merged {
		pr = &fixedBy{}
		if d, ok := s.workPRDeliverable(workID); ok {
			pr.number, pr.url = d.Number, d.URL
		}
	}
	for _, b := range bugs {
		s.settleFix(b, pr)
	}
}
