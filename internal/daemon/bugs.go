package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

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
// repo) in a commission, or on its own in a project (bug_link.go: the cheap model links it to the
// commission or errand it came from, or to nothing). The cheap model triages it, and the owner starts
// its fix as an errand (a quick session, with the commission's work id when it has one) or as a new
// commission. The fix's pull request merging marks it fixed, or for a deployment bug starts its wait
// for a successful deploy (bug_deploy.go); a fix that ends any other way returns it to open. The bug's
// own tables hold its audit trail, and the commission's ledger (when it has one)
// points at it.

// Ledger kinds the daemon writes for bugs and the quality metrics.
const (
	// kindBug points a commission's ledger at one of its bugs (data.bug_id, data.event), or a fix
	// commission's ledger at the bug it fixes (data.fixes_work_id).
	kindBug = "bug"
	// kindPRSize is the size of a commission's pull request when it was merged (data.additions,
	// data.deletions, data.changed_files): the denominator of bugs per changed line.
	kindPRSize = "pr_size"
	// kindLinksSuggested is what the cheap model suggested a new commission links to (data.model,
	// data.links: the suggested links' ids; data.failed and data.error when it could not).
	kindLinksSuggested = "links_suggested"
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
	// Category is user_facing, deployment, data, security, performance or developer; it becomes the
	// owner's.
	Category *string `json:"category,omitempty"`
	// Impact is one, some or everyone; it becomes the owner's.
	Impact *string `json:"impact,omitempty"`
	// Area is where in the product the bug is, 1 to 60 characters once its spaces are tidied; it
	// becomes the owner's.
	Area *string `json:"area,omitempty"`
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

// bugsChanged tells the app to reload the bugs: the commission's or errand's the bug was found in
// (both empty for a bug on its own).
func (s *Server) bugsChanged(b store.Bug) {
	s.bus.Publish(events.Event{Type: "bugs", Data: map[string]string{"id": b.ID, "work_id": b.WorkID, "session_id": b.SessionID}})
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
	status, category := q.Get("status"), q.Get("category")
	switch {
	case status != "" && !store.ValidBugStatus(status):
		writeErr(w, http.StatusBadRequest, "status must be "+orList(store.BugStatuses))
		return
	case category != "" && !store.ValidCategory(category):
		writeErr(w, http.StatusBadRequest, "category must be "+orList(store.Categories))
		return
	}
	s.replyBugs(w, store.BugQuery{Repo: q.Get("repo"), Status: status, Category: category})
}

// orList is the words as a list a sentence can end with: "a, b or c".
func orList(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " or " + words[len(words)-1]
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

// systemBugEvents are the bug events the daemon writes on its own, not on the owner's word: a fix
// that ended, and a deployment bug's wait.
var systemBugEvents = []string{store.BugEventFixed, store.BugEventFixAbandoned, store.BugEventMergedAwaitingDeploy,
	store.BugEventDeployFailed, store.BugEventDeployed}

// pointLedgerAt writes the commission's ledger entry for an event of one of its bugs, for the audit:
// from the system for an event it saw (systemBugEvents, unless data says by owner), else from the
// owner. A bug of no commission has no ledger to point at.
func (s *Server) pointLedgerAt(b store.Bug, event, title, body string, data map[string]any) {
	if b.WorkID == "" {
		return
	}
	from := work.RoleOwner
	if slices.Contains(systemBugEvents, event) && data["by"] != store.SetByOwner {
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

// triageBug asks the cheap model how to fix the bug, how bad it is, what kind of bug it is, how far it
// reaches and where it is, and records the suggestion, or that triage failed, with a triaged event;
// then it tells the app. What the owner set (severity, category, impact, area), a title the owner gave
// and an issue's title are kept. A triage cut short by ctx (the daemon quits) writes nothing: the bug
// stays pending and is triaged when the daemon starts again.
func (s *Server) triageBug(ctx context.Context, b store.Bug, objective string) {
	t, terr := naming.TriageBug(ctx, s.bin("claude"), naming.BugReport{Report: triageReport(b), Feature: objective}, triageTimeout)
	if ctx.Err() != nil {
		return
	}
	data := map[string]any{"model": naming.CheapModel}
	if terr != nil {
		data["failed"], data["error"] = true, terr.Error()
	} else {
		data["kind"], data["severity"], data["category"], data["impact"], data["area"] = t.Kind, t.Severity, t.Category, t.Impact, t.Area
	}
	triaged := []store.BugNote{{Kind: store.BugEventTriaged, Data: data}}
	got, err := s.store.UpdateBug(b.ID, func(x *store.Bug) ([]store.BugNote, error) {
		if x.TriageState != store.TriageStatePending {
			return nil, errBugConflict // triaged meanwhile
		}
		x.TriageModel = naming.CheapModel
		if terr != nil {
			x.TriageFailed = true
			return triaged, nil
		}
		x.TriageKind, x.TriageReason = t.Kind, t.Reason
		x.SuggestedSeverity, x.SuggestedCategory, x.SuggestedImpact, x.SuggestedArea = t.Severity, t.Category, t.Impact, t.Area
		for _, f := range triagedFields(x, BugPatchRequest{}) {
			if *f.source != store.SetByOwner {
				*f.value, *f.source = f.suggested, store.SetByTriage
			}
		}
		if x.Source == store.BugSourceOwner && x.Title == bugPlaceholder(x.Description) {
			x.Title = t.Title
		}
		return triaged, nil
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

// retriagePending links and triages, one after another in the background, the bugs whose linking or
// triage a quit cut short. The daemon runs it once when it starts.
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
			if b.LinkState == store.LinkStatePending {
				s.linkAndTriage(ctx, b)
				continue
			}
			if b.TriageState != store.TriageStatePending {
				continue
			}
			feature, err := s.bugFeature(b)
			if err != nil {
				slog.Warn("bugs: the work of a bug waiting for triage", "bug", b.ID, "err", err)
				continue
			}
			s.triageBug(ctx, b, feature)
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

// triagedField is a field of a bug that triage suggests and the owner may set: its value, who set it
// and triage's suggestion; the value a patch gives it (nil when the patch leaves it), and the event
// that change writes.
type triagedField struct {
	value, source *string
	suggested     string
	patched       *string
	changed       string
}

// triagedFields are x's severity, category, impact and area, with what req gives them.
func triagedFields(x *store.Bug, req BugPatchRequest) []triagedField {
	return []triagedField{
		{&x.Severity, &x.SeveritySource, x.SuggestedSeverity, req.Severity, store.BugEventSeverityChanged},
		{&x.Category, &x.CategorySource, x.SuggestedCategory, req.Category, store.BugEventCategoryChanged},
		{&x.Impact, &x.ImpactSource, x.SuggestedImpact, req.Impact, store.BugEventImpactChanged},
		{&x.Area, &x.AreaSource, x.SuggestedArea, req.Area, store.BugEventAreaChanged},
	}
}

// patchBug renames a bug, sets its severity, category, impact or area (the owner's from then on), or
// ends it as won't fix or a duplicate, all in one change: every field is checked first, and a
// refusal changes nothing.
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
	if req.Area != nil {
		area := cleanBugArea(*req.Area)
		req.Area = &area
	}
	if msg := s.checkBugPatch(b, req); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	b, err = s.store.UpdateBug(b.ID, func(x *store.Bug) ([]store.BugNote, error) { return applyBugPatch(x, req) })
	if err != nil {
		bugErr(w, err)
		return
	}
	s.bugsChanged(b)
	s.replyBug(w, b)
}

// checkBugPatch says what is wrong with a patch of b (its area already cleaned), "" when nothing is.
func (s *Server) checkBugPatch(b store.Bug, req BugPatchRequest) string {
	if req == (BugPatchRequest{}) {
		return "nothing to change: give a title, severity, category, impact, area, status or duplicate_of"
	}
	if req.Title != nil {
		if msg := textProblem("title", strings.TrimSpace(*req.Title), maxBugTitle); msg != "" {
			return msg
		}
	}
	if req.Area != nil {
		if msg := textProblem("area", *req.Area, store.MaxBugArea); msg != "" {
			return msg
		}
	}
	for _, f := range []struct {
		name    string
		value   *string
		valid   func(string) bool
		allowed []string
	}{
		{"severity", req.Severity, store.ValidSeverity, store.Severities},
		{"category", req.Category, store.ValidCategory, store.Categories},
		{"impact", req.Impact, store.ValidImpact, store.Impacts},
	} {
		if f.value != nil && !f.valid(*f.value) {
			return f.name + " must be " + orList(f.allowed)
		}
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

// textProblem says what is wrong with a required text field of at most limit characters, "" when
// nothing is.
func textProblem(field, text string, limit int) string {
	switch n := utf8.RuneCountInString(text); {
	case n == 0:
		return field + " must not be empty"
	case n > limit:
		return fmt.Sprintf("%s is longer than %d characters", field, limit)
	}
	return ""
}

// cleanBugArea is an area as the owner typed it, trimmed with its spaces collapsed, so one area is
// counted as one in the analytics however it was typed.
func cleanBugArea(area string) string { return strings.Join(strings.Fields(area), " ") }

// applyBugPatch makes a checked patch's changes to x, the bug as loaded in the change's transaction,
// and returns its events: a change each of severity, category, impact and area (from x's value), then
// the status change. Ending a bug that is no longer open, being fixed or waiting for a deploy is a
// conflict, and changes nothing. A category change leaves a deploy wait alone.
func applyBugPatch(x *store.Bug, req BugPatchRequest) ([]store.BugNote, error) {
	if req.Status != nil && !endable(x.Status) {
		return nil, bugConflict("the bug is %s; reopen it first", x.Status)
	}
	var notes []store.BugNote
	if req.Title != nil {
		x.Title = strings.TrimSpace(*req.Title)
	}
	for _, f := range triagedFields(x, req) {
		if f.patched == nil {
			continue
		}
		notes = append(notes, store.BugNote{Kind: f.changed, Data: map[string]any{"from": *f.value, "to": *f.patched}})
		*f.value, *f.source = *f.patched, store.SetByOwner
	}
	if req.Status != nil {
		now := time.Now()
		x.Status, x.ClosedAt = *req.Status, &now
		if *req.Status == store.BugDuplicate {
			x.DuplicateOf = *req.DuplicateOf
			notes = append(notes, store.BugNote{Kind: store.BugEventDuplicate, Data: map[string]any{"duplicate_of": x.DuplicateOf}})
		} else {
			notes = append(notes, store.BugNote{Kind: store.BugEventWontFix})
		}
	}
	return notes, nil
}

// endable reports whether a bug in status may end as won't fix or a duplicate: it is open, being fixed
// or waiting for its fix to deploy.
func endable(status string) bool {
	return status == store.BugOpen || status == store.BugFixing || status == store.BugAwaitingDeploy
}

// reopenable reports whether a bug in status may be reopened: it ended, or its fix waits for a deploy.
func reopenable(status string) bool { return status != store.BugOpen && status != store.BugFixing }

// reopenBug opens a bug that was fixed, won't be fixed, was a duplicate or waits for its fix to deploy
// again, and counts it. The fix and its deploy wait are cleared; the events keep them.
func (s *Server) reopenBug(w http.ResponseWriter, r *http.Request) {
	b, err := s.store.UpdateBug(r.PathValue("id"), func(x *store.Bug) ([]store.BugNote, error) {
		if !reopenable(x.Status) {
			return nil, bugConflict("the bug is %s already", x.Status)
		}
		x.Status, x.ReopenCount, x.ClosedAt, x.DuplicateOf = store.BugOpen, x.ReopenCount+1, nil, ""
		x.FixSessionID, x.FixWorkID, x.FixPRNumber, x.FixPRURL = "", "", 0, ""
		x.DeploySHA, x.DeployWaitingAt, x.DeployedAt, x.DeployRunURL, x.DeployFailures = "", nil, nil, "", 0
		return []store.BugNote{{Kind: store.BugEventReopened}}, nil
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
	o, err := s.bugOrigin(b)
	if err != nil {
		workErr(w, err)
		return
	}
	brief := s.bugFixBrief(b, o)
	if req.As == store.BugFixErrand {
		b, err = s.startFixErrand(b, o, brief, req.Model)
	} else {
		b, err = s.startFixCommission(b, o, brief, req.Model)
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
	return s.store.UpdateBug(b.ID, func(x *store.Bug) ([]store.BugNote, error) {
		if x.Status != store.BugOpen {
			return nil, bugConflict("only an open bug's fix can start; the bug is %s", x.Status)
		}
		x.Status, x.FixKind, x.FixSessionID, x.FixWorkID = store.BugFixing, as, sessionID, workID
		if x.FixingAt == nil {
			now := time.Now()
			x.FixingAt = &now
		}
		return []store.BugNote{{Kind: store.BugEventFixStarted, Data: data}}, nil
	})
}

// startFixErrand starts a quick session in the bug's repo whose prompt is the fix's brief. A bug of a
// commission gives it the commission's work id, so its cost counts with the commission.
func (s *Server) startFixErrand(b store.Bug, o bugOrigin, brief, model string) (store.Bug, error) {
	row, err := s.startSession(sessions.CreateRequest{Name: "Fix: " + b.Title, Repo: o.repo, Base: o.base, Tool: agents.Claude,
		Model: firstNonEmptyStr(model, configOf(s.store).WorkWorkerModel), Role: sessions.RoleQuick, WorkID: b.WorkID, Prompt: brief})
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

// startFixCommission creates a new commission whose objective is the fix's brief. Its ledger points at
// the bug, and for a bug of a commission the two commissions are linked in their ledgers.
func (s *Server) startFixCommission(b store.Bug, o bugOrigin, brief, model string) (store.Bug, error) {
	fix, err := s.newWork(WorkCreateRequest{Title: "Fix: " + b.Title, Repo: o.repo, Base: o.base, Objective: brief, PlannerModel: model}, "")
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
	body, data := "The bug was not linked to a commission or errand.", map[string]any{"bug_id": got.ID, "event": store.BugEventFixStarted}
	switch {
	case o.work != nil:
		body, data["fixes_work_id"] = fmt.Sprintf("The bug was found in commission %q.", o.work.Title), o.work.ID
	case o.errand != nil:
		body, data["fixes_session_id"] = fmt.Sprintf("The bug was found in errand %q.", o.errand.Name), o.errand.ID
	}
	if _, _, err := s.workSvc().Record(fix.ID, store.WorkEntry{Kind: kindBug, FromRole: work.RoleOwner, ToRole: work.RoleOwner,
		Title: "This commission fixes a bug: " + got.Title, Body: body, Data: data}); err != nil {
		slog.Warn("bugs: linking a fix commission to its bug", "work", fix.ID, "bug", got.ID, "err", err)
	}
	s.workChanged(fix.ID)
	return got, nil
}

// bugFixBrief is what the fix is asked to do: the errand's prompt, or the fix commission's objective.
// It carries the bug; what the commission or errand it was found in was asked to do, with its pull
// request and branch; and for a GitHub issue the words that close the issue when the fix merges.
func (s *Server) bugFixBrief(b store.Bug, o bugOrigin) string {
	var sb strings.Builder
	if o.work != nil || o.errand != nil {
		sb.WriteString("Fix a bug found in a feature that was already built.")
	} else {
		sb.WriteString("Fix a bug found in the project.")
	}
	fmt.Fprintf(&sb, "\n\nThe bug: %s\n", b.Title)
	for _, f := range []struct{ label, value string }{
		{"Severity", b.Severity}, {"Category", b.Category}, {"Impact (how far it reaches)", b.Impact}, {"Area", b.Area},
	} {
		if f.value != "" {
			fmt.Fprintf(&sb, "%s: %s.\n", f.label, f.value)
		}
	}
	if desc := strings.TrimSpace(b.Description); desc != "" {
		fmt.Fprintf(&sb, "\n%s\n", desc)
	}
	switch {
	case o.work != nil:
		fmt.Fprintf(&sb, "\nThe feature it was found in, %q, had this objective:\n%s\n", o.work.Title, store.Excerpt(o.work.Objective, 3000))
		if b.FeaturePRURL != "" {
			writeFeaturePR(&sb, b, s.featureBranch(*o.work))
		}
	case o.errand != nil:
		fmt.Fprintf(&sb, "\nIt was found in what the errand %q changed. The errand was asked:\n%s\n", o.errand.Name, store.Excerpt(o.errand.Prompt, 3000))
		branch := firstNonEmptyStr(o.errand.PRHead, o.errand.Branch)
		if b.FeaturePRURL != "" {
			writeFeaturePR(&sb, b, branch)
		} else if branch != "" {
			fmt.Fprintf(&sb, "\nThe errand worked on branch %s.\n", branch)
		}
	}
	sb.WriteString("\nFind the cause, fix it, and add a test that fails without the fix. Then commit, push your branch and open a pull request for the fix.")
	if b.IssueNumber > 0 {
		fmt.Fprintf(&sb, " The bug is GitHub issue #%d (%s): end the pull request's description with \"Fixes #%d\", so GitHub closes the issue when the fix is merged.", b.IssueNumber, b.IssueURL, b.IssueNumber)
	}
	return sb.String()
}

// writeFeaturePR adds the feature's pull request, with its branch when known, to a fix's brief.
func writeFeaturePR(sb *strings.Builder, b store.Bug, branch string) {
	fmt.Fprintf(sb, "\nThe feature's pull request: #%d %s", b.FeaturePRNumber, b.FeaturePRURL)
	if branch != "" {
		fmt.Fprintf(sb, " (branch %s)", branch)
	}
	sb.WriteString(".\n")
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

// fixedBy is the pull request that fixed a bug, with its merge commit ("" until known).
type fixedBy struct {
	number int
	url    string
	sha    string
}

// settleFix ends a bug's fix: fixed by pr, or (pr nil) abandoned, which returns the bug to open. A
// deployment bug fixed by pr waits for pr's merge commit to deploy instead (withMergeCommit looks it
// up). A bug no longer fixing (the owner ended it meanwhile) is left alone.
func (s *Server) settleFix(b store.Bug, pr *fixedBy) {
	data := map[string]any{}
	if b.FixSessionID != "" {
		data["session_id"] = b.FixSessionID
	}
	if b.FixWorkID != "" {
		data["work_id"] = b.FixWorkID
	}
	if pr != nil {
		data["pr_number"], data["pr_url"] = pr.number, pr.url
	}
	var kind string
	got, err := s.store.UpdateBug(b.ID, func(x *store.Bug) ([]store.BugNote, error) {
		if x.Status != store.BugFixing || x.FixSessionID != b.FixSessionID || x.FixWorkID != b.FixWorkID {
			return nil, errBugConflict
		}
		kind = settleOutcome(x, pr, time.Now())
		if kind == store.BugEventMergedAwaitingDeploy {
			data["sha"] = pr.sha
		}
		return []store.BugNote{{Kind: kind, Data: data}}, nil
	})
	if errors.Is(err, errBugConflict) {
		return
	}
	if err != nil {
		slog.Warn("bugs: recording the end of a fix", "bug", b.ID, "err", err)
		return
	}
	title := "A bug's fix ended without merging; the bug is open again: " + got.Title
	switch kind {
	case store.BugEventFixed:
		title = fmt.Sprintf("A bug was fixed by pull request #%d: %s", pr.number, got.Title)
	case store.BugEventMergedAwaitingDeploy:
		title = fmt.Sprintf("A deployment bug's fix merged in pull request #%d and waits for a deploy: %s", pr.number, got.Title)
		if pr.sha == "" {
			slog.Warn("bugs: a deployment bug's fix merged but its merge commit is unknown, so only Mark deployed ends its wait", "bug", b.ID)
		}
	}
	s.pointLedgerAt(got, kind, title, "", data)
	s.bugsChanged(got)
}

// settleOutcome makes the end of x's fix at now and returns its event: abandoned (pr nil) returns it
// to open; fixed by pr makes it fixed, or for a deployment bug starts its wait for a deploy.
func settleOutcome(x *store.Bug, pr *fixedBy, now time.Time) string {
	if pr == nil {
		x.Status, x.FixSessionID, x.FixWorkID = store.BugOpen, "", ""
		return store.BugEventFixAbandoned
	}
	x.FixPRNumber, x.FixPRURL = pr.number, pr.url
	if x.Category == store.CategoryDeployment {
		x.Status, x.DeploySHA, x.DeployWaitingAt = store.BugAwaitingDeploy, pr.sha, &now
		return store.BugEventMergedAwaitingDeploy
	}
	x.Status, x.FixedAt, x.ClosedAt = store.BugFixed, &now, &now
	return store.BugEventFixed
}

// settleErrandBugs ends the fixes a session made, once it ended: a bug is fixed when one of the
// session's pull requests was merged, else its fix is abandoned.
func (s *Server) settleErrandBugs(sessionID string) {
	bugs, err := s.store.ListBugs(store.BugQuery{FixSessionID: sessionID, Status: store.BugFixing})
	if err != nil || len(bugs) == 0 {
		return
	}
	pr := s.withMergeCommit(s.mergedSessionPR(sessionID), bugs)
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
		if last, _ := s.prWatch.poll(workID); pr.number > 0 && last.detail.Number == pr.number {
			pr.sha = last.detail.MergeSHA
		}
	}
	pr = s.withMergeCommit(pr, bugs)
	for _, b := range bugs {
		s.settleFix(b, pr)
	}
}
