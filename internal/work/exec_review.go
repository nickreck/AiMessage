package work

import (
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/store"
)

// The orchestrator's side of independent review: one reviewer session per piece, claimed
// crash-safely before it is created, started once and reused for every round, its checkout
// refreshed to the branch tip before each round, relaunched when it exits and closed when the piece
// is done. The whole integrated change has one more reviewer of its own.

// integrationKey is the key of the whole-change reviewer in the run state.
const integrationKey = "~integration"

// reviewTarget is what one reviewer session reviews.
type reviewTarget struct {
	// piece is the piece id; integration is true for the review of the whole change.
	piece       string
	integration bool
	session     string
	// ref is the branch the reviewer's checkout is refreshed to; builder the builder session whose
	// uncommitted work is saved first (empty for the whole change).
	ref     string
	builder string
	title   string
	// repos are the projects the reviewer checks ref out in, as pieces name them (ReviewerSpec.Repos).
	repos []string
}

func (t reviewTarget) key() string {
	if t.integration {
		return integrationKey
	}
	return t.piece
}

// match says whether a ledger entry is addressed to this reviewer's review.
func (t reviewTarget) match(e store.WorkEntry) bool {
	in, _ := e.Data["integration"].(bool)
	if t.integration {
		return in
	}
	p, _ := e.Data["piece"].(string)
	return !in && p == t.piece
}

// reviewerSessions are the reviewer sessions of the work item that are recorded: every piece's and
// the whole change's.
func (o *Orchestrator) reviewerSessions(w store.Work) []string {
	var out []string
	if w.IntegrationBranch == "" || o.o.Service == nil {
		return nil
	}
	rows, _ := o.o.Service.PieceRows(w)
	for _, r := range rows {
		if r.ReviewerSession != "" {
			out = append(out, r.ReviewerSession)
		}
	}
	if w.IntegrationReviewer != "" {
		out = append(out, w.IntegrationReviewer)
	}
	return out
}

// reviewerRoute is the model and effort of the built-in reviewers.
func (o *Orchestrator) reviewerRoute() (model, effort string) {
	if o.o.Reviewer != nil {
		model, effort = o.o.Reviewer()
	}
	if model == "" {
		model = "sonnet"
	}
	if effort == "" {
		effort = "medium"
	}
	return model, effort
}

// reviewerChoice is the model and effort a reviewer of t runs on. A piece's reviewer runs on the
// model its routing script or its planner chose when that can run (factory.ChooseReviewer), else on
// the setting; the whole change's reviewer always runs on the setting. When the piece or what is
// available cannot be read, a choice cannot be checked: the setting is used and the reason says so.
// The effort is the one a routing script chose, else the setting's.
func (o *Orchestrator) reviewerChoice(w store.Work, gx *ExecGraph, t reviewTarget) (factory.ReviewerChoice, string) {
	model, effort := o.reviewerRoute()
	if t.integration {
		return factory.ReviewerSetting(model), effort
	}
	var p factory.Piece
	found := false
	if gx != nil {
		p, found = gx.Graph.Piece(t.piece)
	}
	if !found {
		slog.Warn("work: a reviewer's piece is not in the graph that runs; it gets the built-in reviewer", "work", w.ID, "piece", t.piece)
		return factory.ReviewerUnchecked(model), effort
	}
	env, err := o.o.Service.routingEnv(w)
	if err != nil {
		slog.Warn("work: a reviewer's model cannot be checked; a chosen one gives way to the built-in reviewer", "work", w.ID, "piece", t.piece, "err", err)
		return factory.ChooseReviewer(p, model, nil, nil), effort
	}
	choice := factory.ChooseReviewer(p, model, env.Avail, env.Prices)
	if choice.Effort != "" {
		effort = choice.Effort
	}
	return choice, effort
}

// recoveredReviewer is what a reviewer session that was created, but not recorded before the
// daemon stopped, runs on. The session's own model is the truth; the choice made now keeps its
// reason only when it names that model (availability may have changed since the launch).
func (o *Orchestrator) recoveredReviewer(w store.Work, gx *ExecGraph, t reviewTarget) (factory.ReviewerChoice, string) {
	choice, effort := o.reviewerChoice(w, gx, t)
	if running := o.o.Agents.SessionModel(t.session); running != "" && running != choice.Model {
		return factory.ReviewerRecovered(running), effort
	}
	return choice, effort
}

// driveReviewer looks after the reviewer of a piece that is under review.
func (o *Orchestrator) driveReviewer(w store.Work, gx *ExecGraph, row store.WorkPiece, st *runState) {
	svc := o.o.Service
	if !svc.EnsureReviewRequest(w, gx, row) {
		return // the owner's rubric checks are running; the request follows
	}
	if row.ReviewerSession == "" {
		got, won, err := svc.ClaimReviewer(w.ID, row.ID, id.New())
		if err != nil || !won {
			return
		}
		row = got
	}
	piece, _ := gx.Graph.Piece(row.ID)
	o.driveReviewSession(w, gx, st, reviewTarget{piece: row.ID, session: row.ReviewerSession, ref: row.Branch, builder: row.SessionID, title: piece.Title, repos: []string{row.Repo}})
}

// driveIntegrationReviewer looks after the review of the whole integrated change, once every piece
// is merged: a reviewer is claimed on the work row, started once, and asked about the current tip.
func (o *Orchestrator) driveIntegrationReviewer(w store.Work, gx *ExecGraph, st *runState) {
	svc := o.o.Service
	tips := svc.IntegrationTips(w)
	tip := integrationTarget(w, tips)
	if tip == "" {
		return
	}
	if _, done := svc.integrationReviewOf(w.ID, tip); done {
		return
	}
	if w.IntegrationReviewer == "" {
		nw, _, err := svc.ClaimIntegrationReviewer(w.ID, id.New())
		if err != nil || nw.IntegrationReviewer == "" {
			return
		}
		w = nw
	}
	if _, err := svc.RequestIntegrationReview(w, gx, tips); errors.Is(err, errChecksRunning) {
		return
	} else if err != nil {
		slog.Warn("work: requesting the review of the whole change", "work", w.ID, "err", err)
		return
	}
	o.driveReviewSession(w, gx, st, reviewTarget{integration: true, session: w.IntegrationReviewer, ref: w.IntegrationBranch, title: w.Title, repos: tipRepos(tips)})
}

// driveReviewSession is the common part: make sure the session exists, is alive, has its checkout at
// the tip and gets what is addressed to it.
func (o *Orchestrator) driveReviewSession(w store.Work, gx *ExecGraph, st *runState, t reviewTarget) {
	pr := st.piece(t.key())
	sid := t.session
	info := o.o.Agents.Info(sid)
	if !info.Exists {
		if _, started, _ := o.o.Store.EntryByIdem("reviewstarted:" + sid); started {
			o.sessionClosed(w, RoleReviewer, sid) // it ran and was removed: not ours to recreate
			return
		}
		o.startReviewer(w, gx, st, pr, t)
		return
	}
	if info.Closed {
		o.sessionClosed(w, RoleReviewer, sid)
		return
	}
	if _, started, _ := o.o.Store.EntryByIdem("reviewstarted:" + sid); !started {
		// Created, then the daemon stopped before it was recorded.
		choice, effort := o.recoveredReviewer(w, gx, t)
		_ = o.o.Service.ReviewerStarted(w.ID, t.piece, sid, "", choice, effort)
	}
	if info.Exited {
		o.handleExit(w, RoleReviewer, sid, &pr.rv)
		return
	}
	if info.Settled {
		pr.rv.failures, pr.rv.retried, pr.rv.gaveUp = 0, false, false
	}
	if pr.rv.resumedFor != info.ChatID {
		pr.rv.resumedFor = info.ChatID
		for k, sm := range pr.rv.sent {
			if sm.chat != info.ChatID {
				delete(pr.rv.sent, k)
			}
		}
		if pr.rv.skipResumed {
			pr.rv.skipResumed = false
		} else if o.o.Agents.CutOff(sid) {
			if _, err := o.o.Agents.Send(sid, ReviewerResumedMessage(true), RoleSystem); err != nil {
				slog.Debug("work: resumed message not sent to a reviewer", "work", w.ID, "session", sid, "err", err)
			}
		}
	}
	if !o.refreshForRound(w, pr, t, info) {
		return
	}
	o.deliverTo(w, RoleReviewer, sid, info, &pr.rv, t.match)
	o.reviewerIdle(w, t, info)
}

// openRequest is the newest review request addressed to the target that is still undelivered.
func (o *Orchestrator) pendingRequests(w store.Work, t reviewTarget) []store.WorkEntry {
	pending, _ := o.o.Store.PendingDelivery(w.ID, RoleReviewer)
	var out []store.WorkEntry
	for _, e := range pending {
		if e.Kind == KindReviewRequested && t.match(e) {
			out = append(out, e)
		}
	}
	return out
}

// refreshForRound saves what the builder left uncommitted and checks the branch tip out into the
// reviewer's scratch checkout, before a review request is sent. It is idempotent. It reports
// whether the requests may be sent now.
func (o *Orchestrator) refreshForRound(w store.Work, pr *pieceRun, t reviewTarget, info SessionInfo) bool {
	for _, e := range o.pendingRequests(w, t) {
		if sm, ok := pr.rv.sent[e.ID]; ok && sm.chat == info.ChatID {
			continue // already in flight: its checkout was refreshed before it was sent
		}
		if o.o.Now().Before(pr.rvRefreshNext) {
			return false
		}
		o.salvageForReview(w, t, e)
		sha, err := o.o.Agents.RefreshReviewer(t.session, t.ref)
		if err != nil {
			slog.Warn("work: refreshing a reviewer's checkout", "work", w.ID, "session", t.session, "err", err)
			pr.rvRefreshFails++
			pr.rvRefreshNext = o.o.Now().Add(o.backoff(pr.rvRefreshFails))
			if pr.rvRefreshFails == maxFailures {
				_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindStalled, FromRole: RoleSystem, ToRole: RoleOwner, Title: "A reviewer's checkout could not be refreshed",
					Body:    fmt.Sprintf("Checking %s out for the reviewer of %s failed %d times: %s. The daemon keeps trying.", t.ref, t.title, pr.rvRefreshFails, err.Error()),
					IdemKey: fmt.Sprintf("stalled:reviewrefresh:%s:%d", w.ID, e.ID)})
			}
			return false
		}
		pr.rvRefreshFails = 0
		if err := o.o.Store.MergeEntryData(e.ID, map[string]any{"sha": sha}); err != nil {
			slog.Debug("work: recording a reviewer's checkout", "work", w.ID, "err", err)
		}
	}
	return true
}

// salvageForReview commits what the piece's builder left uncommitted, so the reviewer sees all of it.
func (o *Orchestrator) salvageForReview(w store.Work, t reviewTarget, req store.WorkEntry) {
	if t.builder == "" {
		return
	}
	note, err := o.o.Agents.Salvage(t.builder)
	if err != nil {
		slog.Warn("work: saving a builder's uncommitted work before its review", "work", w.ID, "session", t.builder, "err", err)
		return
	}
	if note != "" {
		_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindProgress, FromRole: RoleSystem, ToRole: RoleOwner, Title: "Saved a builder's uncommitted work for its review", Body: note,
			IdemKey: fmt.Sprintf("reviewsalvage:%d", req.ID)})
	}
}

// startReviewer creates the session a piece (or the whole change) claimed. The first review request
// is its first message. It is retried each reconcile and, after maxFailures in a row, reported to
// the owner.
func (o *Orchestrator) startReviewer(w store.Work, gx *ExecGraph, st *runState, pr *pieceRun, t reviewTarget) {
	if pr.rvStartGaveUp || o.o.Now().Before(pr.rvStartNext) || !o.runnableNow(w.ID) {
		return
	}
	reqs := o.pendingRequests(w, t)
	if len(reqs) == 0 {
		return // nothing to review: nothing to start
	}
	req := reqs[len(reqs)-1]
	o.salvageForReview(w, t, req)
	choice, effort := o.reviewerChoice(w, gx, t)
	name := "Review " + t.piece + ": " + t.title
	if t.integration {
		name = "Review the whole change: " + t.title
	}
	var rvSkills []string // the read-only subset of the piece's skills, never more
	if gx != nil && !t.integration {
		rvSkills = o.o.Service.ReviewerSkills(w, gx, t.piece)
	}
	worktree, err := o.o.Agents.StartReviewer(w, ReviewerSpec{Piece: t.piece, SessionID: t.session, Name: name, Model: choice.Model, Effort: effort, Kickoff: EntryText(req), Ref: t.ref, Repos: t.repos, Skills: rvSkills})
	if err != nil {
		slog.Warn("work: starting a reviewer", "work", w.ID, "piece", t.piece, "err", err)
		pr.rvStartFails++
		pr.rvStartNext = o.o.Now().Add(o.backoff(pr.rvStartFails))
		if pr.rvStartFails >= maxFailures && !pr.rvStartGaveUp {
			pr.rvStartGaveUp = true
			_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindStalled, FromRole: RoleSystem, ToRole: RoleOwner, Title: "A reviewer could not be started",
				Body:    fmt.Sprintf("Starting the reviewer of %s failed %d times: %s", t.title, pr.rvStartFails, err.Error()),
				IdemKey: fmt.Sprintf("stalled:reviewstart:%s:%s", w.ID, t.session)})
		}
		return
	}
	pr.rvStartFails = 0
	pr.rv.skipResumed = true // its first message is the request
	pr.rv.sent = map[int64]sentMsg{}
	if err := o.o.Service.ReviewerStarted(w.ID, t.piece, t.session, worktree, choice, effort); errors.Is(err, ErrClosed) {
		o.closeSpawned(w, t.session)
		return
	}
	_, _ = o.o.Store.ClaimDelivery(req.ID, o.o.Now())
	if o.o.Service != nil {
		o.o.Service.changed(w.ID)
	}
}

// relaunchReviewer starts a reviewer's session again on a fresh conversation: the open review
// request is the task and the earlier rounds are the context.
func (o *Orchestrator) relaunchReviewer(w store.Work, session string, as *agentState, reason string) error {
	t, ok := o.targetOf(w, session)
	if !ok {
		return fmt.Errorf("session %s reviews nothing of work %s", session, w.ID)
	}
	// Its checkout may be behind: bring it to the tip first (best effort, the request says what to read).
	if _, err := o.o.Agents.RefreshReviewer(session, t.ref); err != nil {
		slog.Debug("work: refreshing a relaunched reviewer's checkout", "work", w.ID, "session", session, "err", err)
	}
	request := ""
	if o.reviewOpen(w, t) {
		reqs, _ := o.o.Store.EntriesOfKind(w.ID, KindReviewRequested)
		for _, e := range reqs {
			if t.match(e) {
				request = EntryText(e)
			}
		}
	}
	var history []ReviewView
	if o.o.Service != nil {
		history = o.o.Service.Reviews(w.ID, t.piece)
	}
	err := o.o.Agents.Restart(session, ReviewerBootstrapPrompt(w, request, history))
	o.relaunched(w, RoleReviewer, session, RelaunchRestart, reason, err)
	if err != nil {
		return err
	}
	for _, e := range o.pendingRequests(w, t) {
		_, _ = o.o.Store.ClaimDelivery(e.ID, o.o.Now()) // it is in the bootstrap
	}
	as.sent = map[int64]sentMsg{}
	as.skipResumed = true
	return nil
}

// targetOf finds what a reviewer session reviews.
func (o *Orchestrator) targetOf(w store.Work, session string) (reviewTarget, bool) {
	if p, ok, _ := o.o.Store.PieceByReviewer(w.ID, session); ok {
		return reviewTarget{piece: p.ID, session: session, ref: p.Branch, builder: p.SessionID}, true
	}
	if session != "" && w.IntegrationReviewer == session {
		return reviewTarget{integration: true, session: session, ref: w.IntegrationBranch}, true
	}
	return reviewTarget{}, false
}

// reviewOpen says whether the target has a review still to be reported.
func (o *Orchestrator) reviewOpen(w store.Work, t reviewTarget) bool {
	svc := o.o.Service
	if t.integration {
		_, done := svc.integrationReviewOf(w.ID, svc.IntegrationTarget(w))
		return !done && (w.Phase == PhaseVerifying || w.Phase == PhaseTweaking)
	}
	row, ok, _ := o.o.Store.PieceByReviewer(w.ID, t.session)
	return ok && row.Status == store.PieceStatusReviewing
}

// RestartReviewer relaunches a reviewer on a fresh conversation (the owner's "restart the session").
func (o *Orchestrator) RestartReviewer(workID, piece, session string) error {
	st := o.stateFor(workID)
	st.run.Lock()
	defer st.run.Unlock()
	w, err := o.o.Store.GetWork(workID)
	if err != nil {
		return err
	}
	key := piece
	if piece == "" {
		key = integrationKey
	}
	pr := st.piece(key)
	pr.rv.failures, pr.rv.retried, pr.rv.gaveUp, pr.rv.nextTry = 0, false, false, time.Time{}
	if err := o.relaunchReviewer(w, session, &pr.rv, RelaunchOwner); err != nil {
		return err
	}
	st.count(&st.restarts)
	return nil
}

// reviewerIdle reminds a reviewer that ended its turn without submit_review, at most twice for a
// request; after that the owner is told.
func (o *Orchestrator) reviewerIdle(w store.Work, t reviewTarget, info SessionInfo) {
	if !info.Settled || o.o.Service == nil || !o.reviewOpen(w, t) {
		return
	}
	if pending, _ := o.o.Store.PendingDelivery(w.ID, RoleReviewer); len(pending) > 0 {
		for _, e := range pending {
			if t.match(e) {
				return
			}
		}
	}
	cs, _ := o.o.Store.OpenConsults(w.ID)
	for _, c := range cs {
		if s, _ := c.Data["session"].(string); s == t.session {
			return // it is waiting for the planner
		}
	}
	msgID, _ := o.o.Agents.LastAssistant(t.session)
	if msgID == "" {
		return
	}
	var req store.WorkEntry
	reqs, _ := o.o.Store.EntriesOfKind(w.ID, KindReviewRequested)
	for _, e := range reqs {
		if t.match(e) && e.ID > req.ID {
			req = e
		}
	}
	if req.ID == 0 {
		return
	}
	for n := 0; n < 2; n++ {
		key := fmt.Sprintf("reviewnudge:%s:%d:%d", w.ID, req.ID, n)
		nudge, ok, _ := o.o.Store.EntryByIdem(key)
		if !ok {
			data := map[string]any{"piece": t.piece, "after": msgID}
			if t.integration {
				data["integration"] = true
			}
			_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindDirective, FromRole: RoleSystem, ToRole: RoleReviewer, Title: "Reminder: report the review with submit_review",
				Body: ReviewerNudgeText(), Data: data, IdemKey: key})
			return
		}
		if nudge.DeliveredAt == nil {
			return
		}
		if after, _ := nudge.Data["after"].(string); after == msgID {
			return // it has not answered since
		}
	}
	_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindStalled, FromRole: RoleSystem, ToRole: RoleOwner, Title: "A reviewer is not reporting",
		Body:    fmt.Sprintf("The reviewer of %s ended three turns without calling submit_review. Restart its session, or tell the planner to decide without the review.", t.title),
		Data:    map[string]any{"cause": "reviewer", "session": t.session},
		IdemKey: fmt.Sprintf("stalled:reviewer:%s:%d", w.ID, req.ID)})
}
