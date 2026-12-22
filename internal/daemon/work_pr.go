package daemon

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nickreck/guild/internal/github"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// The pull request of a completed commission: the watcher polls it on GitHub and hands each snapshot to
// work.Service.ObservePR, which moves the phase; the daemon carries out what ObservePR asks (start an
// automatic Mend run, merge). The owner's actions (ready for review, merge, Mend) are endpoints here.

// PR watch cadence.
const (
	// prWatchTick is how often the watcher looks for a pull request that is due a poll.
	prWatchTick = 10 * time.Second
	// prWatchFast is the poll interval while CI is pending or failing (pr_open), a merge waits, or the
	// commission is on screen.
	prWatchFast = 30 * time.Second
	// prWatchSlow is the poll interval otherwise.
	prWatchSlow = 2 * time.Minute
	// prViewedFor is how long a commission counts as on screen after the app last said so (it says so
	// every 2 seconds).
	prViewedFor = 10 * time.Second
)

// errNoWorkPR is a commission with no pull request recorded yet.
var errNoWorkPR = errors.New("this commission has no pull request yet")

// errGitHubRead wraps a failed read of a pull request on GitHub: the owner's actions answer it with 502.
var errGitHubRead = errors.New("reading the pull request on GitHub")

// prPoll is the latest read of a commission's pull request.
type prPoll struct {
	detail github.Detail
	at     time.Time
	// err says why the last read failed; detail is then the one before.
	err string
}

// prWatcher is the watcher's memory: the latest poll of each commission, the commissions on screen,
// and the merges already sent to GitHub.
type prWatcher struct {
	// pollMu serializes polls and the owner's actions that read and change the pull request (ready,
	// Mend), so a merge is never decided twice at once and no read comes between a change and its record.
	pollMu sync.Mutex

	mu     sync.Mutex
	polls  map[string]prPoll
	viewed map[string]time.Time
	// merged holds the merge requests (ledger entry ids) GitHub merged, with their commission: a
	// snapshot that still shows the pull request open must not merge it again. It is memory only, so
	// after a restart a merge can be sent twice; mergeWorkPR reads the pull request again when GitHub
	// refuses one, which is what keeps that from being taken for a failure.
	merged map[int64]string
}

func (p *prWatcher) poll(workID string) (prPoll, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	got, ok := p.polls[workID]
	return got, ok
}

// record keeps a poll; a failed one keeps the detail of the one before.
func (p *prWatcher) record(workID string, got prPoll) prPoll {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.polls == nil {
		p.polls = map[string]prPoll{}
	}
	if got.err != "" {
		got.detail = p.polls[workID].detail
	}
	p.polls[workID] = got
	return got
}

// setViewed notes the commissions on screen at now, and forgets those off screen for a while.
func (p *prWatcher) setViewed(ids []string, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.viewed == nil {
		p.viewed = map[string]time.Time{}
	}
	for id, at := range p.viewed {
		if now.Sub(at) >= prViewedFor {
			delete(p.viewed, id)
		}
	}
	for _, id := range ids {
		p.viewed[id] = now
	}
}

func (p *prWatcher) onScreen(workID string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return now.Sub(p.viewed[workID]) < prViewedFor
}

func (p *prWatcher) markMerged(workID string, request int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.merged == nil {
		p.merged = map[int64]string{}
	}
	p.merged[request] = workID
}

func (p *prWatcher) wasMerged(request int64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, ok := p.merged[request]
	return ok
}

// pruneMerged forgets the merges whose request no longer waits: the pull request was seen merged (or
// the commission closed), so no snapshot can ask for them again. pending says whether a request of a
// commission still waits.
func (p *prWatcher) pruneMerged(pending func(workID string, request int64) bool) {
	p.mu.Lock()
	sent := maps.Clone(p.merged)
	p.mu.Unlock()
	for req, workID := range sent {
		if !pending(workID, req) {
			p.mu.Lock()
			delete(p.merged, req)
			p.mu.Unlock()
		}
	}
}

// prWatchLoop polls the pull requests that are due, until the daemon quits.
func (s *Server) prWatchLoop() {
	t := time.NewTicker(prWatchTick)
	defer t.Stop()
	for {
		select {
		case <-s.quit:
			return
		case now := <-t.C:
			s.pollDuePRs(now)
		}
	}
}

// pollDuePRs polls every watched pull request whose interval has passed at now.
func (s *Server) pollDuePRs(now time.Time) {
	s.prWatch.pruneMerged(func(workID string, request int64) bool {
		req, waiting := s.workSvc().PendingMerge(workID)
		return waiting && req.EntryID == request
	})
	items, err := s.store.ListWork(false)
	if err != nil {
		return
	}
	for _, wk := range items {
		select {
		case <-s.quit:
			return
		default:
		}
		if !watchesPR(wk) || !s.prDue(wk, now) {
			continue
		}
		if _, err := s.pollWorkPR(wk); err != nil && !errors.Is(err, errNoWorkPR) {
			slog.Debug("work: polling the pull request", "work", wk.ID, "err", err)
		}
	}
}

// watchesPR reports whether the commission's pull request is watched: it is open and complete (a
// tweak round building on it included).
func watchesPR(wk store.Work) bool { return !wk.Closed && work.PostDone(wk.Phase) }

// prDue reports whether the commission's pull request is due a poll at now.
func (s *Server) prDue(wk store.Work, now time.Time) bool {
	every := prWatchSlow
	_, waiting := s.workSvc().PendingMerge(wk.ID)
	if wk.Phase == work.PhasePROpen || waiting || s.prWatch.onScreen(wk.ID, now) {
		every = prWatchFast
	}
	last, ok := s.prWatch.poll(wk.ID)
	return !ok || now.Sub(last.at) >= every
}

// workPRDeliverable is the commission's pull request as its ledger recorded it.
func (s *Server) workPRDeliverable(workID string) (work.Deliverable, bool) {
	for _, d := range s.workSvc().Deliverables(workID) {
		if d.Kind == "pr" && d.Number > 0 {
			return d, true
		}
	}
	return work.Deliverable{}, false
}

// pollWorkPR reads the commission's pull request on GitHub, keeps the read for the API and, while the
// commission is watched, hands it to ObservePR and does what that asks. It also finishes the Mend runs
// whose session ended. A merge GitHub accepted is read again at once, so the phase follows promptly.
func (s *Server) pollWorkPR(wk store.Work) (prPoll, error) {
	s.prWatch.pollMu.Lock()
	defer s.prWatch.pollMu.Unlock()
	return s.pollWorkPRLocked(wk)
}

// pollWorkPRLocked is pollWorkPR for a caller that holds pollMu.
func (s *Server) pollWorkPRLocked(wk store.Work) (prPoll, error) {
	s.settleMendRuns(wk.ID)
	d, ok := s.workPRDeliverable(wk.ID)
	if !ok {
		return prPoll{}, errNoWorkPR
	}
	dir, err := s.workRepoPath(wk)
	if err != nil {
		return s.prWatch.record(wk.ID, prPoll{at: time.Now(), err: err.Error()}), err
	}
	got, merged, err := s.observeWorkPR(wk, dir, d.Number)
	if err == nil && merged {
		got, _, err = s.observeWorkPR(wk, dir, d.Number)
	}
	return got, err
}

// observeWorkPR is one read of pull request n and what follows from it; merged says GitHub accepted a
// merge just now.
func (s *Server) observeWorkPR(wk store.Work, dir string, n int) (prPoll, bool, error) {
	detail, err := github.ViewDetailRef(dir, strconv.Itoa(n))
	if err != nil {
		return s.prWatch.record(wk.ID, prPoll{at: time.Now(), err: err.Error()}), false, fmt.Errorf("%w: %w", errGitHubRead, err)
	}
	if detail.HeadSHA != "" && (detail.CI == "passing" || detail.CI == "none") {
		// Jobs that wait on others are not in the rollup yet, so green is only believed once no run is left.
		active, err := github.ActiveRuns(dir, detail.HeadSHA)
		switch {
		case err != nil:
			slog.Warn("work: listing the Actions runs of a pull request", "work", wk.ID, "err", err)
		case active > 0:
			detail.CI = "pending"
		}
	}
	got := s.prWatch.record(wk.ID, prPoll{detail: detail, at: time.Now()})
	if !watchesPR(wk) {
		return got, false, nil
	}
	obs, err := s.workSvc().ObservePR(wk.ID, prSnapshot(detail))
	if err != nil {
		return got, false, err
	}
	if obs.AutoMend {
		auto := mendRequest{
			Model: configOf(s.store).WorkWorkerModel,
			Fix:   work.MendFixCI,
			Auto:  true,
		}
		if _, err := s.startWorkMend(wk, detail, auto); err != nil {
			slog.Warn("work: starting an automatic Mend run", "work", wk.ID, "err", err)
		}
	}
	// ObservePR closes the commission when the pull request ended and wakes the orchestrator, which
	// closes the master.
	if obs.Ended && strings.EqualFold(detail.State, work.PRStateMerged) {
		s.recordPRSize(wk.ID, detail)
	}
	merged := false
	if obs.Merge {
		merged = s.mergeWorkPR(wk.ID, dir, n)
	}
	return got, merged, nil
}

// prSnapshot is what the work package reads of a pull request.
func prSnapshot(d github.Detail) work.PRSnapshot {
	snap := work.PRSnapshot{
		Number:     d.Number,
		URL:        d.URL,
		State:      d.State,
		Draft:      d.Draft,
		HeadSHA:    d.HeadSHA,
		CI:         d.CI,
		MergeState: d.MergeState,
	}
	for _, c := range d.Checks {
		if c.State == work.CIFailing {
			snap.FailingChecks = append(snap.FailingChecks, c.Name)
		}
	}
	for _, c := range d.Comments {
		snap.Comments = append(snap.Comments, work.PRComment{
			ID:     c.ID,
			Author: c.Author,
			Kind:   c.Kind,
			Body:   c.Body,
			Path:   c.Path,
			URL:    c.URL,
		})
	}
	return snap
}

// mergeWorkPR merges pull request n for the owner's waiting merge, with the method the repository
// prefers. It reports whether the pull request is merged now. A refusal is first checked against
// GitHub: a pull request that is merged already (a merge sent before a restart, or a read that lagged
// behind) counts as merged, and the next read hands it to ObservePR. Only one still open is recorded
// with MergeFailed.
func (s *Server) mergeWorkPR(workID, dir string, n int) bool {
	req, waiting := s.workSvc().PendingMerge(workID)
	if !waiting || s.prWatch.wasMerged(req.EntryID) {
		return false
	}
	method, err := github.MergeMethods(dir)
	if err == nil {
		err = github.Merge(dir, n, method)
	}
	if err != nil {
		if d, verr := github.ViewDetailRef(dir, strconv.Itoa(n)); verr != nil || !strings.EqualFold(d.State, work.PRStateMerged) {
			if ferr := s.workSvc().MergeFailed(workID, err); ferr != nil {
				slog.Warn("work: recording a failed merge", "work", workID, "err", ferr)
			}
			return false
		}
	}
	s.prWatch.markMerged(workID, req.EntryID)
	return true
}

// --- Mend runs of a commission ---

// mendRequest is a Mend run to start.
type mendRequest struct {
	Model string
	Fix   string
	Note  string
	// Auto says red CI starts it, not the owner.
	Auto bool
}

// startMendSession starts the quick session of a Mend run on t's head branch; workID links it to a
// commission ("" for the standalone panel).
func (s *Server) startMendSession(repo, workID string, t mendTarget, req mendRequest) (sessions.Row, error) {
	return s.startSession(sessions.CreateRequest{
		Name:   mendName(t.Number, t.Title),
		Repo:   repo,
		Branch: t.Head,
		Base:   t.Base,
		Model:  req.Model,
		Role:   sessions.RoleQuick,
		WorkID: workID,
		Prompt: mendPrompt(t, req.Fix, req.Note),
	})
}

// mendTargetOf is the pull request a read of GitHub describes.
func mendTargetOf(d github.Detail) mendTarget {
	return mendTarget{
		Number: d.Number,
		Title:  d.Title,
		URL:    d.URL,
		Head:   d.Head,
		Base:   d.Base,
	}
}

// startWorkMend starts a Mend run on the commission's open pull request d and records it with the
// commit it starts from. A run that cannot be recorded is closed again: an unrecorded run would work
// unseen by the commission.
func (s *Server) startWorkMend(wk store.Work, d github.Detail, req mendRequest) (sessions.Row, error) {
	if !strings.EqualFold(d.State, work.PRStateOpen) {
		return sessions.Row{}, fmt.Errorf("%w: pull request #%d is %s", work.ErrConflict, d.Number, strings.ToLower(d.State))
	}
	if d.HeadSHA == "" || d.Head == "" {
		return sessions.Row{}, fmt.Errorf("GitHub did not say which branch and commit pull request #%d is at; try again", d.Number)
	}
	row, err := s.startMendSession(wk.Repo, wk.ID, mendTargetOf(d), req)
	if err != nil {
		return row, err
	}
	run := work.MendRun{
		Session: row.ID,
		Auto:    req.Auto,
		Fix:     req.Fix,
		Model:   row.Model,
		Note:    req.Note,
		HeadSHA: d.HeadSHA,
	}
	if err := s.workSvc().MendStarted(wk.ID, run); err != nil {
		_ = workAgents{m: s.sess, srv: s}.Close(row.ID)
		return sessions.Row{}, err
	}
	return row, nil
}

// settleMendRuns records MendFinished for every open Mend run of the commission whose session is gone,
// closed or exited for good: an open run holds back every automatic one.
func (s *Server) settleMendRuns(workID string) {
	for _, run := range s.workSvc().MendRuns(workID) {
		if run.FinishedAt != nil {
			continue
		}
		if l := s.sess.Liveness(run.Session); l.Exists && !l.Closed && !l.Exited {
			continue
		}
		if err := s.workSvc().MendFinished(workID, run.Session); err != nil {
			slog.Warn("work: recording a finished Mend run", "work", workID, "session", run.Session, "err", err)
		}
	}
}

// endMendRun finishes the Mend run of a session that just closed, if it was one.
func (s *Server) endMendRun(sess store.Session) {
	if sess.WorkID != "" && sess.Role == sessions.RoleQuick {
		s.settleMendRuns(sess.WorkID)
	}
}

// settleAllMendRuns finishes, when the daemon starts, the Mend runs whose session ended while it was
// down. Closed commissions are included: a run is recorded for the audit either way.
func (s *Server) settleAllMendRuns() {
	items, err := s.store.ListWork(true)
	if err != nil {
		return
	}
	for _, wk := range items {
		s.settleMendRuns(wk.ID)
	}
}

// --- endpoints ---

// WorkPRReply is GET /v1/work/{id}/pr: the commission's pull request as last read from GitHub, with
// the owner's waiting merge and the Mend runs.
type WorkPRReply struct {
	store.SessionPR
	// Body is the description, as markdown.
	Body string `json:"body"`
	// HeadSHA is the commit the branch is at.
	HeadSHA string `json:"head_sha,omitempty"`
	// MergeState is GitHub's mergeStateStatus: CLEAN, HAS_HOOKS, BLOCKED, BEHIND, UNSTABLE, DIRTY or
	// UNKNOWN.
	MergeState string `json:"merge_state,omitempty"`
	// Phase is the commission's phase.
	Phase string `json:"phase"`
	// Merge is the owner's waiting merge; absent when none waits.
	Merge *WorkPRMerge `json:"merge,omitempty"`
	// MendRuns are the commission's Mend runs, oldest first.
	MendRuns []work.MendRun `json:"mend_runs"`
	// PolledAt is when GitHub was last asked; absent before the first read.
	PolledAt *time.Time `json:"polled_at,omitempty"`
	// Error says why the last read failed; the fields are then from the read before, or from the
	// ledger.
	Error string `json:"error,omitempty"`
}

// WorkPRMerge is the owner's waiting merge.
type WorkPRMerge struct {
	work.MergeRequest
	// Reason says in plain words why GitHub holds it; empty before a read showed it held.
	Reason string `json:"reason,omitempty"`
}

// WorkMendRequest is POST /v1/work/{id}/mend.
type WorkMendRequest struct {
	// Model runs the Mend agent; empty uses the work_worker_model setting.
	Model string `json:"model,omitempty"`
	// Fix is both (default), ci or comments.
	Fix string `json:"fix,omitempty"`
	// Note is the owner's words for the agent.
	Note          string `json:"note,omitempty"`
	ConfirmBudget bool   `json:"confirm_budget,omitempty"`
}

// MendRequest is POST /v1/mend: a Mend run on any open pull request of a known repo.
type MendRequest struct {
	Repo string `json:"repo"`
	// PR is the pull request's number.
	PR int `json:"pr"`
	WorkMendRequest
}

func (s *Server) workPR(w http.ResponseWriter, r *http.Request) {
	wk, ok := s.getWorkOr404(w, r)
	if !ok {
		return
	}
	got, polled := s.prWatch.poll(wk.ID)
	if r.URL.Query().Get("refresh") == "1" || !polled {
		var err error
		if got, err = s.pollWorkPR(wk); errors.Is(err, errNoWorkPR) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
	}
	s.replyWorkPR(w, wk.ID, got)
}

// replyWorkPR answers with the commission's pull request: got, filled in from the ledger where GitHub
// was not read.
func (s *Server) replyWorkPR(w http.ResponseWriter, workID string, got prPoll) {
	wk, err := s.store.GetWork(workID)
	if err != nil {
		workErr(w, err)
		return
	}
	svc := s.workSvc()
	d := got.detail
	reply := WorkPRReply{
		SessionPR:  prRecord(d),
		Body:       d.Body,
		HeadSHA:    d.HeadSHA,
		MergeState: d.MergeState,
		Phase:      wk.Phase,
		MendRuns:   svc.MendRuns(workID),
		Error:      got.err,
	}
	if del, ok := s.workPRDeliverable(workID); ok && reply.Number == 0 {
		reply.Number, reply.URL, reply.Title, reply.State = del.Number, del.URL, del.Title, del.State
	}
	if !got.at.IsZero() {
		reply.PolledAt = &got.at
	}
	if req, waiting := svc.PendingMerge(workID); waiting {
		reply.Merge = &WorkPRMerge{MergeRequest: req}
		if req.State != "" {
			reply.Merge.Reason = work.MergeStateText(req.State)
		}
	}
	writeJSON(w, http.StatusOK, reply)
}

// prRecord is a read pull request in the shape sessions' pull requests are shown in.
func prRecord(d github.Detail) store.SessionPR {
	pr := store.SessionPR{
		Number:       d.Number,
		URL:          d.URL,
		Title:        d.Title,
		State:        d.State,
		Base:         d.Base,
		Head:         d.Head,
		Draft:        d.Draft,
		Review:       d.Review,
		CI:           d.CI,
		Checks:       []store.Check{},
		Comments:     []store.PRComment{},
		CreatedAt:    d.CreatedAt,
		MergedAt:     d.MergedAt,
		ClosedAt:     d.ClosedAt,
		Additions:    d.Additions,
		Deletions:    d.Deletions,
		ChangedFiles: d.ChangedFiles,
		CommitCount:  d.CommitCount,
		Author:       d.Author,
		Labels:       d.Labels,
	}
	for _, c := range d.Checks {
		pr.Checks = append(pr.Checks, store.Check{
			Name:  c.Name,
			State: c.State,
			URL:   c.URL,
		})
	}
	for _, c := range d.Comments {
		pr.Comments = append(pr.Comments, store.PRComment{
			ID:     c.ID,
			Author: c.Author,
			Kind:   c.Kind,
			Body:   c.Body,
			Path:   c.Path,
			URL:    c.URL,
			At:     c.At,
		})
	}
	return pr
}

// workPRReady marks the draft pull request ready for review on GitHub, records it, and reads the pull
// request again so the phase follows.
func (s *Server) workPRReady(w http.ResponseWriter, r *http.Request) {
	wk, ok := s.getWorkOr404(w, r)
	if !ok {
		return
	}
	// Under the poll lock, so no read of the pull request comes between GitHub's change and its record.
	s.prWatch.pollMu.Lock()
	defer s.prWatch.pollMu.Unlock()
	svc := s.workSvc()
	if err := svc.CheckReady(wk.ID); err != nil {
		workErr(w, err)
		return
	}
	d, dir, ok := s.workPROn(w, wk)
	if !ok {
		return
	}
	if err := github.Ready(dir, d.Number); err != nil {
		writeErr(w, http.StatusBadGateway, "GitHub did not mark the pull request ready: "+err.Error())
		return
	}
	if err := svc.RecordReady(wk.ID); err != nil {
		workErr(w, err)
		return
	}
	got, _ := s.pollWorkPRLocked(wk)
	s.replyWorkPR(w, wk.ID, got)
}

// workPROn is the commission's pull request and the checkout gh runs in; it answers the request itself
// when there is none.
func (s *Server) workPROn(w http.ResponseWriter, wk store.Work) (work.Deliverable, string, bool) {
	d, ok := s.workPRDeliverable(wk.ID)
	if !ok {
		writeErr(w, http.StatusConflict, errNoWorkPR.Error())
		return d, "", false
	}
	dir, err := s.workRepoPath(wk)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return d, "", false
	}
	return d, dir, true
}

// workPRMerge records the owner's merge and reads the pull request at once: it merges now when GitHub
// allows, else it waits for a later read.
func (s *Server) workPRMerge(w http.ResponseWriter, r *http.Request) {
	wk, ok := s.getWorkOr404(w, r)
	if !ok {
		return
	}
	if _, err := s.workSvc().RequestMerge(wk.ID); err != nil {
		workErr(w, err)
		return
	}
	got, _ := s.pollWorkPR(wk)
	s.replyWorkPR(w, wk.ID, got)
}

func (s *Server) workPRMergeCancel(w http.ResponseWriter, r *http.Request) {
	wk, ok := s.getWorkOr404(w, r)
	if !ok {
		return
	}
	if err := s.workSvc().CancelMerge(wk.ID); err != nil {
		workErr(w, err)
		return
	}
	got, _ := s.prWatch.poll(wk.ID)
	s.replyWorkPR(w, wk.ID, got)
}

// workMend starts the owner's Mend run on the commission's pull request, on its head as GitHub says
// now.
func (s *Server) workMend(w http.ResponseWriter, r *http.Request) {
	wk, ok := s.getWorkOr404(w, r)
	if !ok {
		return
	}
	var req WorkMendRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	fix, err := mendFix(req.Fix)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.budgetHeld(w, req.ConfirmBudget) {
		return
	}
	row, err := s.mendWorkPR(wk, mendRequest{
		Model: req.Model,
		Fix:   fix,
		Note:  req.Note,
	})
	switch {
	case errors.Is(err, errGitHubRead):
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	case err != nil:
		workErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, row)
}

// mendWorkPR starts the owner's Mend run on the commission's pull request, from its head as GitHub says
// now; an empty model is the work_worker_model setting. Only one run works on the branch at a time.
func (s *Server) mendWorkPR(wk store.Work, req mendRequest) (sessions.Row, error) {
	if !watchesPR(wk) {
		return sessions.Row{}, fmt.Errorf("%w: Mend runs work on an open pull request; the phase is %s", work.ErrConflict, wk.Phase)
	}
	if wk.Phase == work.PhaseTweaking {
		return sessions.Row{}, fmt.Errorf("%w: a tweak round is building on the pull request; start Mend once its changes are pushed", work.ErrConflict)
	}
	s.prWatch.pollMu.Lock()
	defer s.prWatch.pollMu.Unlock()
	got, err := s.pollWorkPRLocked(wk)
	if errors.Is(err, errNoWorkPR) {
		return sessions.Row{}, fmt.Errorf("%w: %w", work.ErrConflict, err)
	}
	if err != nil {
		return sessions.Row{}, err
	}
	for _, run := range s.workSvc().MendRuns(wk.ID) {
		if run.FinishedAt == nil {
			return sessions.Row{}, fmt.Errorf("%w: a Mend run is already working on the pull request (session %s)", work.ErrConflict, run.Session)
		}
	}
	req.Model = firstNonEmptyStr(req.Model, configOf(s.store).WorkWorkerModel)
	return s.startWorkMend(wk, got.detail, req)
}

// mend starts a Mend run on an open pull request of a known repo, for the standalone panel.
func (s *Server) mend(w http.ResponseWriter, r *http.Request) {
	var req MendRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	fix, err := mendFix(req.Fix)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.PR <= 0 {
		writeErr(w, http.StatusBadRequest, "pr must be a pull request number")
		return
	}
	dir, err := s.repoPath(req.Repo)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.budgetHeld(w, req.ConfirmBudget) {
		return
	}
	d, err := github.ViewDetailRef(dir, strconv.Itoa(req.PR))
	if err != nil {
		writeErr(w, http.StatusBadGateway, "reading the pull request on GitHub: "+err.Error())
		return
	}
	if !strings.EqualFold(d.State, work.PRStateOpen) || d.Head == "" {
		writeErr(w, http.StatusConflict, fmt.Sprintf("pull request #%d is %s; Mend works on an open one", req.PR, strings.ToLower(d.State)))
		return
	}
	row, err := s.startMendSession(req.Repo, "", mendTargetOf(d), mendRequest{
		Model: req.Model,
		Fix:   fix,
		Note:  req.Note,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, row)
}

// budgetHeld answers 409 with the budget warning, unless the owner confirmed it, and reports whether
// it did.
func (s *Server) budgetHeld(w http.ResponseWriter, confirmed bool) bool {
	warning := s.budgetWarning()
	if warning == "" || confirmed {
		return false
	}
	writeJSON(w, http.StatusConflict, map[string]any{"error": "budget warning: " + warning, "budget_warning": warning})
	return true
}

// --- the owner's answers to the pull request's questions ---

// prQuestion reports whether an owner question is one the pull request flow raised, which the daemon
// answers by acting: start a Mend run, or merge again.
func prQuestion(q store.WorkEntry) bool {
	switch q.Data["kind"] {
	case "mend_offer", "merge_failed":
		return true
	case work.KindMergeConflict:
		return q.Data["piece"] == "" // a piece's merge conflict is the orchestrator's
	}
	return false
}

// answerPRQuestion carries out the owner's answer to a question of the pull request flow, then records
// the answer (which tells the master). "Start Mend" on a red CI offer or a conflict starts a Mend run;
// "retry" or "merge" after a refused merge asks for the merge again. Any other answer is only recorded.
// When the action fails the question stays open.
func (s *Server) answerPRQuestion(id string, q store.WorkEntry, req WorkAnswerRequest) error {
	if q.ResolvedAt != nil {
		return fmt.Errorf("%w: question #%d is already answered", work.ErrConflict, q.ID)
	}
	choice := answerChoice(req)
	switch kind := q.Data["kind"]; {
	case kind != "merge_failed" && strings.Contains(choice, "start mend"):
		wk, err := s.store.GetWork(id)
		if err != nil {
			return err
		}
		req := mendRequest{Fix: work.MendFixCI}
		if kind != "mend_offer" {
			req.Fix, req.Note = work.MendFixBoth, "The pull request conflicts with its base branch. Merge the base branch into it, resolve the conflicts, and push."
		}
		if _, err := s.mendWorkPR(wk, req); err != nil {
			return err
		}
	case kind == "merge_failed" && (strings.Contains(choice, "retry") || strings.Contains(choice, "merge")):
		if _, err := s.workSvc().RequestMerge(id); err != nil {
			return err
		}
	}
	_, err := s.workSvc().AnswerQuestion(id, q.ID, work.Answer{
		Answers:   req.Answers,
		Text:      req.Text,
		YouDecide: req.YouDecide,
	})
	return err
}

// answerChoice is the owner's answer as one lowercase string, for matching an option.
func answerChoice(req WorkAnswerRequest) string {
	choice := strings.ToLower(req.Text)
	for _, v := range req.Answers {
		choice += " " + strings.ToLower(v)
	}
	return choice
}
