package work

import (
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/store"
)

// The execution engine of a work item with a plan graph: instead of one worker, one builder per
// piece, started by the scheduler as their dependencies are merged, each in its own worktree and
// branch cut from the integration branch, merged into it by the daemon when the planner accepts
// them. Everything here reads the database and git and does what is still undone, so a reconcile
// after a restart picks up exactly where the last one stopped.

const (
	defaultMaxBuilders  = 3
	defaultConsultLimit = 4
	// maxMergeErrors is how many failed merge attempts (git errors, not conflicts) in a row are
	// retried before the owner is told once.
	maxMergeErrors = 5
)

func (o *Orchestrator) maxBuilders() int {
	if o.o.MaxBuilders != nil {
		if n := o.o.MaxBuilders(); n > 0 {
			return n
		}
	}
	return defaultMaxBuilders
}

// reviewRounds is how many send-backs a piece's builder gets after a review before the piece fails
// for the owner to decide: the work item's own review_rounds, or else 3.
func (o *Orchestrator) reviewRounds(w store.Work) int {
	if w.ReviewRounds > 0 {
		return w.ReviewRounds
	}
	if o.o.ReviewRounds != nil {
		if n := o.o.ReviewRounds(); n > 0 {
			return n
		}
	}
	return o.o.Service.reviewRounds(w)
}

// consultLimit is how many consults one piece's builder may send before the piece fails for the
// owner to decide: the work item's own consult_limit, or else work_consult_limit.
func (o *Orchestrator) consultLimit(w store.Work) int {
	if w.ConsultLimit > 0 {
		return w.ConsultLimit
	}
	if o.o.ConsultLimit != nil {
		if n := o.o.ConsultLimit(); n > 0 {
			return n
		}
	}
	return defaultConsultLimit
}

// builderSessions are the sessions of the work item's pieces that have a builder now.
func (o *Orchestrator) builderSessions(w store.Work) []string {
	if w.IntegrationBranch == "" || o.o.Service == nil {
		return nil
	}
	rows, _ := o.o.Service.PieceRows(w)
	var out []string
	for _, r := range rows {
		if r.SessionID != "" && r.Status != store.PieceStatusMerged && r.Status != store.PieceStatusSkipped && r.Status != store.PieceStatusFailed {
			out = append(out, r.SessionID)
		}
	}
	return out
}

// combinedFingerprint is the loop guard's view of all builders at once: it changes when any
// builder's tree changes.
func (o *Orchestrator) combinedFingerprint(w store.Work) string {
	var parts []string
	rows, _ := o.o.Service.PieceRows(w)
	for _, r := range rows {
		if r.SessionID == "" || !factory.Running(r.Status) {
			continue
		}
		if fp := o.o.Agents.Fingerprint(r.SessionID); fp != "" {
			parts = append(parts, r.ID+":"+fp)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	sort.Strings(parts)
	return Fingerprint(strings.Join(parts, "|"), "", "")
}

// reconcileGraph drives a work item that has a plan graph. It reports false when the work item has
// none (or runs the single worker of V1a), which reconcileWorker then handles.
func (o *Orchestrator) reconcileGraph(w store.Work, st *runState) bool {
	svc := o.o.Service
	if svc == nil {
		return false
	}
	gx, err := svc.ExecGraph(w)
	if err != nil {
		slog.Warn("work: reading the plan graph", "work", w.ID, "err", err)
		return false
	}
	if gx == nil {
		return false
	}
	if w.Phase != PhaseReady && !buildPhase(w.Phase) {
		return true
	}
	if w.Phase == PhaseReady {
		if !svc.BudgetGate(w, o.o.Agents.BudgetWarning()) {
			return true // the owner is asked; their approval wakes this again
		}
		nw, _, err := svc.BeginBuilding(w.ID)
		if err != nil {
			return true
		}
		w = nw
	}
	if err := svc.ActivateGraph(w.ID, gx.Version); err != nil {
		slog.Warn("work: carrying the pieces over to the new graph", "work", w.ID, "err", err)
		return true
	}
	if x, err := svc.ExecGraph(w); err == nil && x != nil {
		gx = x
	}
	if !o.ensureIntegration(&w, gx, st) || !o.syncRound(&w, st) {
		return true
	}
	reload := func() *ExecGraph {
		if x, err := svc.ExecGraph(w); err == nil && x != nil {
			return x
		}
		return gx
	}
	_, _ = svc.PromoteReady(w.ID)
	gx = reload()
	if o.runSessionActions(w, gx, st) {
		gx = reload()
	}
	kick := st.kickWrk
	for _, row := range gx.Rows {
		if row.Status == store.PieceStatusBuilding || row.Status == store.PieceStatusReviewing || row.Status == store.PieceStatusVerifying {
			o.driveBuilder(w, gx, row, st, kick)
		}
	}
	for _, row := range gx.Rows {
		if row.Status == store.PieceStatusReviewing {
			o.driveReviewer(w, gx, row, st)
		}
	}
	st.kickWrk = false
	gx = reload()
	for _, row := range gx.Rows {
		if row.Status == store.PieceStatusVerifying && row.Accepted {
			o.mergePiece(w, row, st)
		}
	}
	_, _ = svc.PromoteReady(w.ID)
	gx = reload()
	o.schedule(w, gx, st)
	gx = reload()
	o.sweepSessions(w, gx, st)
	o.checkInvariants(w, gx, st)
	_ = svc.CheckIntegrationReady(w.ID)
	if nw, err := o.o.Store.GetWork(w.ID); err == nil && (nw.Phase == PhaseVerifying || nw.Phase == PhaseTweaking) {
		if gx = reload(); gx.AllDone() && needsIntegrationReview(gx) {
			o.driveIntegrationReviewer(nw, gx, st)
		}
	}
	return true
}

// ensureIntegration makes sure the work item has its integration branch and worktree: in its
// primary project always, and in each extra project once a piece of the graph changes it. The
// branch name is recorded before anything is created, so a crash in between is repaired, not
// repeated.
func (o *Orchestrator) ensureIntegration(w *store.Work, gx *ExecGraph, st *runState) bool {
	if w.IntegrationBranch == "" {
		name := "agent/" + gitx.Slug(w.Title) + "-" + gitx.ShortID()
		nw, _, err := o.o.Store.SetIntegration(w.ID, name, "")
		if err != nil {
			return false
		}
		*w = nw
	}
	if !st.intReady || w.IntegrationWorktree == "" {
		if !o.preparePrimaryIntegration(w, st) {
			return false
		}
	}
	return o.prepareExtraIntegrations(*w, gx, st)
}

// preparePrimaryIntegration makes the primary project's integration worktree and records it.
func (o *Orchestrator) preparePrimaryIntegration(w *store.Work, st *runState) bool {
	if o.o.Now().Before(st.intNext) {
		return false
	}
	wt, err := o.o.Agents.PrepareIntegration(*w, "")
	if err != nil {
		o.integrationFailed(*w, st, err)
		return false
	}
	st.intFails = 0
	nw, _, err := o.o.Store.SetIntegration(w.ID, "", wt)
	if err != nil {
		return false
	}
	*w = nw
	st.intReady = true
	_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindProgress, FromRole: RoleSystem, ToRole: RoleOwner, Title: "Integration branch ready",
		Body: fmt.Sprintf("Pieces are merged into %s as they are accepted; one pull request is opened for it when the work is complete.", w.IntegrationBranch),
		Data: map[string]any{"integration_branch": w.IntegrationBranch, "integration_worktree": wt}, IdemKey: "integration:" + w.ID})
	return true
}

// prepareExtraIntegrations makes the integration worktree of each extra project a piece changes,
// once per daemon start. A project no piece changes gets no branch.
func (o *Orchestrator) prepareExtraIntegrations(w store.Work, gx *ExecGraph, st *runState) bool {
	for _, repo := range reposWithPieces(w, gx) {
		if repo == "" || st.extraReady[repo] {
			continue
		}
		if o.o.Now().Before(st.intNext) {
			return false
		}
		wt, err := o.o.Agents.PrepareIntegration(w, repo)
		if err != nil {
			o.integrationFailed(w, st, err)
			return false
		}
		st.intFails = 0
		if st.extraReady == nil {
			st.extraReady = map[string]bool{}
		}
		st.extraReady[repo] = true
		_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindProgress, FromRole: RoleSystem, ToRole: RoleOwner, Title: "Integration branch ready in " + repo,
			Body: fmt.Sprintf("Pieces that change %s are merged into its %s as they are accepted.", repo, w.IntegrationBranch),
			Data: map[string]any{"integration_branch": w.IntegrationBranch, "integration_worktree": wt, "repo": repo}, IdemKey: "integration:" + w.ID + ":" + repo})
	}
	return true
}

// integrationFailed counts a failure to prepare an integration worktree, waits longer before the
// next try, and tells the owner once it keeps failing.
func (o *Orchestrator) integrationFailed(w store.Work, st *runState, err error) {
	slog.Warn("work: preparing the integration branch", "work", w.ID, "err", err)
	st.intFails++
	st.intNext = o.o.Now().Add(o.backoff(st.intFails))
	if st.intFails == maxFailures {
		_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindStalled, FromRole: RoleSystem, ToRole: RoleOwner, Title: "The integration branch could not be prepared",
			Body: "Creating the integration branch " + w.IntegrationBranch + " failed " + fmt.Sprint(st.intFails) + " times: " + err.Error() + ". The daemon keeps trying.", IdemKey: "stalled:integration:" + w.ID})
	}
}

// reposWithPieces are the projects the graph's pieces change, as pieces name them ("" for the
// primary one), in the work item's order.
func reposWithPieces(w store.Work, gx *ExecGraph) []string {
	has := map[string]bool{}
	for _, p := range gx.Graph.Pieces {
		has[p.Repo] = true
	}
	var out []string
	for _, repo := range PieceRepoNames(w) {
		if has[repo] {
			out = append(out, repo)
		}
	}
	return out
}

// driveBuilder looks after one running piece: its session (created, relaunched, resumed), what is
// addressed to it, whether it went quiet, and whether it should move to a stronger builder.
func (o *Orchestrator) driveBuilder(w store.Work, gx *ExecGraph, row store.WorkPiece, st *runState, kick bool) {
	pr := st.piece(row.ID)
	sid := row.SessionID
	if sid == "" {
		return
	}
	wi := o.o.Agents.Info(sid)
	if !wi.Exists {
		if _, started, _ := o.o.Store.EntryByIdem("piecestarted:" + sid); started {
			o.sessionClosed(w, RoleWorker, sid) // it ran and was removed: not ours to recreate
			return
		}
		o.startBuilder(w, gx, row, st)
		return
	}
	if wi.Closed {
		o.sessionClosed(w, RoleWorker, sid)
		return
	}
	o.recordBuilder(w, row)
	if !row.Accepted && row.Status != store.PieceStatusReviewing {
		if row.Rejections >= o.reviewRounds(w) {
			o.escalate(w, row, st, fmt.Sprintf("the planner sent it back %d times after a review", row.Rejections))
			return
		}
		if n, limit := o.o.Service.PieceConsults(w.ID, row.ID), o.consultLimit(w); n > limit {
			o.escalate(w, row, st, fmt.Sprintf("the builder sent %d consults, over the limit of %d", n, limit))
			return
		}
	}
	if wi.Exited {
		if pr.as.failures >= maxFailures {
			o.escalate(w, row, st, "the builder's session kept ending")
			return
		}
		o.handleExit(w, RoleWorker, sid, &pr.as)
		return
	}
	if wi.Settled {
		pr.as.failures, pr.as.retried, pr.as.gaveUp = 0, false, false
	}
	if pr.as.resumedFor != wi.ChatID {
		pr.as.resumedFor = wi.ChatID
		for k, sm := range pr.as.sent {
			if sm.chat != wi.ChatID {
				delete(pr.as.sent, k)
			}
		}
		if pr.as.skipResumed {
			pr.as.skipResumed = false
		} else {
			o.sendPieceResumed(w, gx, row, false)
			kick = false
		}
	}
	if kick {
		o.sendPieceResumed(w, gx, row, true)
	}
	o.deliver(w, RoleWorker, sid, wi, &pr.as, row.ID)
	o.idlePiece(w, row, wi)
}

// recordBuilder repairs a builder that was created but whose record was not written (the daemon
// stopped between creating the session and recording it): the piece gets the worktree and branch
// the session holds and the piece_started entry its cost is attributed through. Both writes are
// idempotent, so it is safe to run on every reconcile; it does nothing once the piece is recorded.
func (o *Orchestrator) recordBuilder(w store.Work, row store.WorkPiece) {
	if row.Worktree != "" && row.Branch != "" {
		if _, ok, _ := o.o.Store.EntryByIdem("piecestarted:" + row.SessionID); ok {
			return
		}
	}
	worktree, branch, ok := o.o.Agents.SessionPlace(row.SessionID)
	if !ok || branch == "" {
		return
	}
	if err := o.o.Service.PieceStarted(w.ID, row.ID, row.SessionID, worktree, branch); err != nil {
		slog.Warn("work: recording a builder that was created earlier", "work", w.ID, "piece", row.ID, "err", err)
	}
}

// sendPieceResumed tells a live builder the daemon restarted (or the owner resumed the work).
func (o *Orchestrator) sendPieceResumed(w store.Work, gx *ExecGraph, row store.WorkPiece, afterPaused bool) {
	var open []int64
	cs, _ := o.o.Store.OpenConsults(w.ID)
	for _, c := range cs {
		if p, _ := c.Data["piece"].(string); p == row.ID {
			open = append(open, c.ID)
		}
	}
	version := w.ApprovedVersion
	var plan *store.WorkPlan
	if p, ok, _ := o.o.Store.PlanInState(w.ID, store.PlanCurrent); ok {
		version, plan = p.Version, &p
	}
	text := BuilderResumedMessage(row.ID, open, o.o.Agents.CutOff(row.SessionID), version)
	if afterPaused {
		text = afterPause(text)
	}
	text += "\n\n" + WorkerStateText(w, plan)
	if _, err := o.o.Agents.Send(row.SessionID, text, RoleSystem); err != nil {
		slog.Debug("work: resumed message not sent to a builder", "work", w.ID, "piece", row.ID, "err", err)
	}
}

// idlePiece tells the manager, once per builder turn, that a builder stopped without reporting
// done and without a consult waiting.
func (o *Orchestrator) idlePiece(w store.Work, row store.WorkPiece, wi SessionInfo) {
	if !wi.Settled || row.Status != store.PieceStatusBuilding {
		return
	}
	pending, _ := o.o.Store.PendingDelivery(w.ID, RoleWorker)
	for _, e := range pending {
		if p, _ := e.Data["piece"].(string); p == row.ID {
			return
		}
	}
	cs, _ := o.o.Store.OpenConsults(w.ID)
	for _, c := range cs {
		if p, _ := c.Data["piece"].(string); p == row.ID {
			return
		}
	}
	msgID, text := o.o.Agents.LastAssistant(row.SessionID)
	if msgID == "" {
		return
	}
	_, created, err := o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindWorkerIdle, FromRole: RoleSystem, ToRole: RoleManager,
		Title: "The builder of " + row.ID + " stopped",
		Body: fmt.Sprintf("The builder of piece %q ended its turn without reporting done and without a consult waiting. Its last words: %s\nLook at what it did (git -C %s log, diff), then instruct_worker(piece=%q, message=...) with what to do next.",
			row.ID, store.Excerpt(text, 400), row.Worktree, row.ID),
		Data: map[string]any{"message": msgID, "piece": row.ID}, IdemKey: fmt.Sprintf("idle:%s:%s", w.ID, msgID)})
	if err == nil && created {
		o.o.Service.wake(w.ID)
	}
}

// startBuilder creates the session the piece claimed. It is retried each reconcile and, after
// maxFailures in a row, reported to the owner.
func (o *Orchestrator) startBuilder(w store.Work, gx *ExecGraph, row store.WorkPiece, st *runState) {
	pr := st.piece(row.ID)
	if pr.startGaveUp || o.o.Now().Before(pr.startNext) || !o.runnableNow(w.ID) {
		return
	}
	plan, ok, _ := o.o.Store.PlanInState(w.ID, store.PlanCurrent)
	if !ok {
		return
	}
	o.sweepSessions(w, gx, st) // a replaced builder is gone before its branch is used again
	piece, _ := gx.Graph.Piece(row.ID)
	bp := o.o.Service.BuilderPieceFor(w, gx, row)
	spec := BuilderSpec{Piece: row.ID, Repo: row.Repo, SessionID: row.SessionID, Name: fmt.Sprintf("Build %s: %s", row.ID, piece.Title), Model: row.Model, Effort: row.Effort, Base: w.IntegrationBranch, Skills: o.o.Service.BuilderSkills(w, gx, row.ID)}
	if row.Branch != "" {
		// An earlier builder worked on this branch (escalation or retry): the new one continues on it.
		spec.Branch = row.Branch
		reason := "The previous builder of this piece was replaced by a stronger one."
		if row.Escalations == 0 {
			reason = "This piece is being run again with a new builder (the owner or the planner asked for it)."
		}
		spec.Kickoff = BuilderBootstrapPrompt(w, plan, bp, o.o.Agents.BranchSummary(w, row.Repo, row.Branch), o.o.Service.PieceNotes(w.ID, row.ID), reason)
	} else {
		spec.Kickoff = BuilderKickoff(w, plan, bp)
	}
	worktree, branch, err := o.o.Agents.StartBuilder(w, spec)
	if err != nil {
		slog.Warn("work: starting a builder", "work", w.ID, "piece", row.ID, "err", err)
		pr.startFails++
		pr.startNext = o.o.Now().Add(o.backoff(pr.startFails))
		if pr.startFails >= maxFailures && !pr.startGaveUp {
			pr.startGaveUp = true
			_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindStalled, FromRole: RoleSystem, ToRole: RoleOwner, Title: "A builder could not be started",
				Body:    fmt.Sprintf("Starting the builder of piece %q failed %d times: %s", row.ID, pr.startFails, err.Error()),
				IdemKey: fmt.Sprintf("stalled:start:%s:%s:%d", w.ID, row.ID, row.Attempts)})
		}
		return
	}
	pr.startFails = 0
	pr.as.skipResumed = true // its first message is the kickoff
	pr.as.sent = map[int64]sentMsg{}
	if err := o.o.Service.PieceStarted(w.ID, row.ID, row.SessionID, worktree, branch); errors.Is(err, ErrClosed) {
		o.closeSpawned(w, row.SessionID)
	} else if err != nil {
		slog.Warn("work: recording a builder", "work", w.ID, "piece", row.ID, "err", err)
	}
}

// startPiece starts the builder of one ready piece: its route is decided now, with the budget as
// it is now; a piece nothing can take becomes blocked with a decision for the owner.
func (o *Orchestrator) startPiece(w store.Work, pieceID string, st *runState) {
	svc := o.o.Service
	gx, err := svc.ExecGraph(w)
	if err != nil || gx == nil {
		return
	}
	row, ok := gx.Row(pieceID)
	if !ok || row.Status != store.PieceStatusReady {
		return
	}
	a, err := svc.RouteForStart(w, gx, row)
	if err != nil {
		slog.Warn("work: routing a piece", "work", w.ID, "piece", pieceID, "err", err)
		return
	}
	if a.Blocked() {
		if err := svc.BlockPiece(w.ID, pieceID, a); err != nil {
			slog.Warn("work: blocking a piece", "work", w.ID, "piece", pieceID, "err", err)
		}
		return
	}
	claimed, won, err := svc.ClaimPiece(w.ID, pieceID, a, id.New())
	if err != nil || !won {
		return
	}
	if gx2, err := svc.ExecGraph(w); err == nil && gx2 != nil {
		gx = gx2
	}
	delete(st.pieces, pieceID) // a fresh attempt starts with a fresh memory
	o.startBuilder(w, gx, claimed, st)
}

// schedule starts the pieces factory.Next picks.
func (o *Orchestrator) schedule(w store.Work, gx *ExecGraph, st *runState) {
	if w.Paused || (w.Phase != PhaseImplementing && w.Phase != PhaseTweaking) {
		return
	}
	var budget factory.Budget
	if env, err := o.o.Service.routingEnv(w); err == nil {
		budget = env.Budget
	}
	for _, pid := range factory.Next(gx.Graph, gx.States(), factory.Limits{MaxBuilders: o.maxBuilders(), Budget: budget}) {
		o.startPiece(w, pid, st)
	}
}

// escalate fails a piece whose builder was sent back or consulted too often, or kept ending, so the
// owner decides. The builder is closed by the normal path, after what it left uncommitted was saved
// on its branch.
func (o *Orchestrator) escalate(w store.Work, row store.WorkPiece, st *runState, reason string) {
	res, err := o.o.Service.EscalatePiece(w.ID, row.ID, reason)
	if err != nil {
		slog.Warn("work: escalating a piece", "work", w.ID, "piece", row.ID, "err", err)
		return
	}
	delete(st.pieces, row.ID)
	if res.OldSession != "" {
		o.closeBuilder(w, res.OldSession, true, st)
	}
}

// closeBuilder closes a builder session by the normal close path, committing its uncommitted work
// to its branch first when salvage is set.
func (o *Orchestrator) closeBuilder(w store.Work, session string, salvage bool, st *runState) {
	info := o.o.Agents.Info(session)
	if !info.Exists || info.Closed {
		if st.swept == nil {
			st.swept = map[string]bool{}
		}
		st.swept[session] = true
		return
	}
	if salvage {
		if note, err := o.o.Agents.Salvage(session); err != nil {
			slog.Warn("work: saving a builder's uncommitted work", "work", w.ID, "session", session, "err", err)
		} else if note != "" {
			_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindProgress, FromRole: RoleSystem, ToRole: RoleOwner, Title: "Saved a builder's uncommitted work", Body: note,
				IdemKey: "salvage:" + session})
		}
	}
	if err := o.o.Agents.Close(session); err != nil {
		slog.Debug("work: closing a builder", "work", w.ID, "session", session, "err", err)
		return
	}
	if st.swept == nil {
		st.swept = map[string]bool{}
	}
	st.swept[session] = true
}

// sweepSessions closes the builder sessions that no longer serve a piece: those of merged,
// skipped, failed and replaced builders. It is what makes escalation and merging crash safe.
func (o *Orchestrator) sweepSessions(w store.Work, gx *ExecGraph, st *runState) {
	all, err := o.o.Store.PieceSessionMap(w.ID)
	if err != nil {
		return
	}
	for _, row := range gx.Rows {
		for _, sid := range all[row.ID] {
			if st.swept[sid] || (sid == row.SessionID && row.Status != store.PieceStatusMerged && row.Status != store.PieceStatusSkipped && row.Status != store.PieceStatusFailed) {
				continue
			}
			o.closeBuilder(w, sid, row.Status != store.PieceStatusMerged, st)
		}
	}
	// A piece's reviewer goes when the piece is done with: merged, skipped or failed.
	revs, _ := o.o.Store.ReviewSessionMap(w.ID)
	// A whole-change reviewer the work item let go (a plan that adds pieces, a tweak round) goes too.
	if cur, err := o.o.Store.GetWork(w.ID); err == nil {
		for _, sid := range revs[""] {
			if sid != cur.IntegrationReviewer && !st.swept[sid] {
				o.closeBuilder(w, sid, false, st)
			}
		}
	}
	for _, row := range gx.Rows {
		if row.Status != store.PieceStatusMerged && row.Status != store.PieceStatusSkipped && row.Status != store.PieceStatusFailed {
			continue
		}
		for _, sid := range append(revs[row.ID], row.ReviewerSession) {
			if sid != "" && !st.swept[sid] {
				o.closeBuilder(w, sid, false, st)
			}
		}
	}
}

// mergePiece merges an accepted piece into the integration branch. The orchestrator is the only
// caller and runs once per work item at a time, which is the per-work lock on merges. A conflict
// is handed to the builder (then the owner); a merge commit that is already there counts as done.
func (o *Orchestrator) mergePiece(w store.Work, row store.WorkPiece, st *runState) {
	pr := st.piece(row.ID)
	if o.o.Now().Before(pr.mergeNext) || o.closedNow(w.ID) {
		return
	}
	svc := o.o.Service
	title := row.ID
	if gx, _ := svc.ExecGraph(w); gx != nil {
		if p, ok := gx.Graph.Piece(row.ID); ok {
			title = p.Title
		}
	}
	out, err := o.o.Agents.MergePiece(w, row, fmt.Sprintf("Merge piece %s: %s", row.ID, title))
	if err != nil {
		slog.Warn("work: merging a piece", "work", w.ID, "piece", row.ID, "err", err)
		pr.mergeFails++
		pr.mergeNext = o.o.Now().Add(o.backoff(pr.mergeFails))
		if pr.mergeFails >= maxMergeErrors && !pr.mergeStall {
			pr.mergeStall = true
			_, _, _ = svc.Record(w.ID, store.WorkEntry{Kind: KindStalled, FromRole: RoleSystem, ToRole: RoleOwner, Title: "A piece could not be merged",
				Body:    fmt.Sprintf("Merging piece %q into %s failed %d times: %s. The daemon keeps trying.", row.ID, w.IntegrationBranch, pr.mergeFails, err.Error()),
				IdemKey: fmt.Sprintf("stalled:merge:%s:%s", w.ID, row.ID)})
		}
		return
	}
	pr.mergeFails = 0
	if out.Reset != "" {
		_, _, _ = svc.Record(w.ID, store.WorkEntry{Kind: KindProgress, FromRole: RoleSystem, ToRole: RoleOwner, Title: "The integration worktree was reset",
			Body: "Before merging piece " + row.ID + " the integration worktree held " + out.Reset + ", which was discarded: only the daemon writes there.",
			Data: map[string]any{"piece": row.ID, "found": out.Reset}, IdemKey: fmt.Sprintf("integrationreset:%s:%s:%d", w.ID, row.ID, row.MergeAttempts)})
	}
	if out.Conflict {
		if _, err := svc.MergeConflict(w.ID, row.ID, out.Files); err != nil {
			slog.Warn("work: recording a merge conflict", "work", w.ID, "piece", row.ID, "err", err)
		}
		return
	}
	if err := svc.PieceMerged(w.ID, row.ID, out.SHA); err != nil {
		slog.Warn("work: recording a merge", "work", w.ID, "piece", row.ID, "err", err)
		return
	}
	if row.SessionID != "" {
		o.closeBuilder(w, row.SessionID, false, st)
	}
}

// relaunchPiece starts a builder's session again on a fresh conversation built from its piece, the
// plan, what its branch holds and what the planner said so far.
func (o *Orchestrator) relaunchPiece(w store.Work, session string, as *agentState, reason string) error {
	svc := o.o.Service
	row, ok, _ := o.o.Store.PieceBySession(w.ID, session)
	if !ok {
		return fmt.Errorf("session %s serves no piece of work %s", session, w.ID)
	}
	gx, err := svc.ExecGraph(w)
	if err != nil || gx == nil {
		return fmt.Errorf("work %s has no plan graph to bootstrap a builder from", w.ID)
	}
	plan, found, _ := o.o.Store.PlanInState(w.ID, store.PlanCurrent)
	if !found {
		return fmt.Errorf("work %s has no current plan to bootstrap a builder from", w.ID)
	}
	prompt := BuilderBootstrapPrompt(w, plan, svc.BuilderPieceFor(w, gx, row), o.o.Agents.Summary(session), svc.PieceNotes(w.ID, row.ID), "")
	err = o.o.Agents.Restart(session, prompt)
	o.relaunched(w, RoleWorker, session, RelaunchRestart, reason, err)
	if err != nil {
		return err
	}
	pending, _ := o.o.Store.PendingDelivery(w.ID, RoleWorker)
	for _, e := range pending {
		if p, _ := e.Data["piece"].(string); p != row.ID || e.Kind == KindConsultAnswer {
			continue // another piece's, or an answer only handed over in full by staying pending
		}
		_, _ = o.o.Store.ClaimDelivery(e.ID, o.o.Now())
	}
	as.sent = map[int64]sentMsg{}
	as.skipResumed = true
	return nil
}

// RestartPiece relaunches the builder of a piece on a fresh conversation (the owner's "restart the
// session"). It works for a session that was closed by hand too.
func (o *Orchestrator) RestartPiece(workID, pieceID string) error {
	st := o.stateFor(workID)
	st.run.Lock()
	defer st.run.Unlock()
	w, err := o.o.Store.GetWork(workID)
	if err != nil {
		return err
	}
	gx, err := o.o.Service.ExecGraph(w)
	if err != nil {
		return err
	}
	if gx == nil {
		return conflict("this work item has no plan graph")
	}
	row, ok := gx.Row(pieceID)
	if !ok || row.SessionID == "" {
		return conflict("piece %q has no builder session", pieceID)
	}
	pr := st.piece(pieceID)
	pr.as.failures, pr.as.retried, pr.as.gaveUp, pr.as.nextTry = 0, false, false, time.Time{}
	if err := o.relaunchPiece(w, row.SessionID, &pr.as, RelaunchOwner); err != nil {
		return err
	}
	st.count(&st.restarts)
	return nil
}

// RestartSession relaunches the session of a work item by id, whichever role it has: the manager,
// the single worker or a builder.
func (o *Orchestrator) RestartSession(workID, session string) error {
	w, err := o.o.Store.GetWork(workID)
	if err != nil {
		return err
	}
	switch {
	case session == w.ManagerSession:
		return o.RestartRole(workID, RoleManager)
	case session == w.WorkerSession:
		return o.RestartRole(workID, RoleWorker)
	case session != "" && session == w.IntegrationReviewer:
		return o.RestartReviewer(workID, "", session)
	}
	if p, ok, _ := o.o.Store.PieceByReviewer(workID, session); ok {
		return o.RestartReviewer(workID, p.ID, session)
	}
	if p, ok, _ := o.o.Store.PieceBySession(workID, session); ok {
		return o.RestartPiece(workID, p.ID)
	}
	return conflict("session %s does not belong to this work item", session)
}

// shipGate says whether a completed work item's draft pull requests are open and recorded: one in
// each project with a merged piece (PRRepos). It opens each missing one (once; a failure raises a
// decision and waits for the owner's retry) from that project's integration branch, or from the
// single worker's branch, and never touches a branch otherwise. Several pull requests are then
// linked to each other (linkPRs).
func (o *Orchestrator) shipGate(w store.Work) bool {
	svc := o.o.Service
	if svc == nil {
		return true
	}
	if missing := svc.missingPRs(w.ID, svc.PRRepos(w)); len(missing) > 0 {
		if _, open := svc.openPRDecision(w.ID); open {
			return false
		}
		if o.closedNow(w.ID) {
			return false
		}
		for _, repo := range missing {
			if !o.openPR(w, repo) {
				return false
			}
		}
	}
	o.linkPRs(w)
	return true
}

// openPR opens and records the draft pull request of a project (repo as pieces name it, "" the
// primary one), and reports whether it did; a failure asks the owner.
func (o *Orchestrator) openPR(w store.Work, repo string) bool {
	svc := o.o.Service
	dir, branch, err := o.prHead(w, repo)
	if err != nil {
		slog.Warn("work: finding the branch of the pull request", "work", w.ID, "repo", repo, "err", err)
		svc.PRFailed(w.ID, branchIn(w, repo, branch), err)
		return false
	}
	title, body := o.prText(w, repo)
	labels := svc.CompletionLabels(w.ID)
	pr, err := o.o.Agents.OpenPR(w, PRRequest{Dir: dir, Branch: branch, Title: title, Body: body, Labels: labels})
	if err != nil {
		slog.Warn("work: opening the pull request", "work", w.ID, "repo", repo, "err", err)
		svc.PRFailed(w.ID, branchIn(w, repo, branch), err)
		return false
	}
	pr.Title, pr.State = firstNonEmpty(pr.Title, title), orDefault(pr.State, "OPEN")
	if err := svc.RecordDeliverable(w.ID, repo, branch, pr, labels); err != nil {
		slog.Warn("work: recording the pull request", "work", w.ID, "repo", repo, "err", err)
		return false
	}
	return true
}

// branchIn names a branch of a project in a message: with several projects, with the project's name.
func branchIn(w store.Work, repo, branch string) string {
	if branch == "" || len(w.ExtraRepos) == 0 {
		return branch
	}
	return branch + " in " + orDefault(repo, w.Repo)
}

// prText is the title and body of a project's pull request as the work item stands now, with the
// links to its other pull requests.
func (o *Orchestrator) prText(w store.Work, repo string) (title, body string) {
	svc := o.o.Service
	gx, _ := svc.ExecGraph(w)
	var plan *store.WorkPlan
	if p, ok, _ := o.o.Store.PlanInState(w.ID, store.PlanCurrent); ok {
		plan = &p
	}
	title, body = PRText(w, plan, gx, o.o.Agents.PieceCosts(w), svc.CompletionReport(w.ID), repo)
	return title, body + PRLinksText(w, gx, svc.PRDeliverables(w.ID), repo)
}

// updatePR pushes a project's integration branch to its open pull request d and rewrites the body
// from the work item as it stands now, adding labels.
func (o *Orchestrator) updatePR(w store.Work, d Deliverable, labels []string) error {
	dir, err := o.o.Agents.PrepareIntegration(w, d.Repo)
	if err != nil {
		return fmt.Errorf("preparing the integration worktree: %w", err)
	}
	_, body := o.prText(w, d.Repo)
	return o.o.Agents.UpdatePR(w, PRUpdate{Dir: dir, Branch: w.IntegrationBranch, Number: d.Number, Body: body, Labels: labels})
}

// linkPRs rewrites the body of each open pull request of the work item, once for each set of them,
// so each links the others and says which merges first. A failure is told to the owner: the pull
// requests stay open and a tweak round's push rewrites the bodies again.
func (o *Orchestrator) linkPRs(w store.Work) {
	svc := o.o.Service
	ds := svc.PRDeliverables(w.ID)
	if len(ds) < 2 {
		return
	}
	key := prLinksKey(w.ID, ds)
	if _, done, _ := o.o.Store.EntryByIdem(key); done {
		return
	}
	for _, d := range ds {
		if endedPhase(d.State) != "" {
			continue
		}
		if err := o.updatePR(w, d, nil); err != nil {
			slog.Warn("work: linking a pull request to the others", "work", w.ID, "repo", d.Repo, "number", d.Number, "err", err)
			_, _, _ = svc.Record(w.ID, store.WorkEntry{Kind: KindProgress, FromRole: RoleSystem, ToRole: RoleOwner, Title: "The pull requests could not be linked to each other",
				Body: fmt.Sprintf("Rewriting the description of pull request %s to link the others failed: %s. The pull requests are open: %s.", prRef(w, d.Repo, d.Number), store.Excerpt(err.Error(), 300), prURLs(ds)),
				Data: withRepo(map[string]any{"number": d.Number}, d.Repo), IdemKey: key + ":failed"})
			return
		}
	}
	_, _, _ = svc.Record(w.ID, store.WorkEntry{Kind: KindProgress, FromRole: RoleSystem, ToRole: RoleOwner, Title: "The pull requests link each other",
		Body: fmt.Sprintf("Each of the pull requests %s lists the others and the order to merge them in.", prRefs(w, ds)), IdemKey: key})
}

// prHead is the worktree and branch a project's pull request is opened from: its integration branch
// for work built by pieces, else the single worker's branch, with what the worker left uncommitted committed
// first so nothing is lost. branch is "" when it cannot be told.
func (o *Orchestrator) prHead(w store.Work, repo string) (dir, branch string, err error) {
	if w.IntegrationBranch != "" {
		dir, err = o.o.Agents.PrepareIntegration(w, repo)
		return dir, w.IntegrationBranch, err
	}
	if w.WorkerSession == "" {
		return "", "", errors.New("this work item has no worker, so there is no branch to open a pull request from")
	}
	dir, branch, ok := o.o.Agents.SessionPlace(w.WorkerSession)
	if !ok || dir == "" {
		return "", branch, fmt.Errorf("the worker session %s has no worktree and branch on record", w.WorkerSession)
	}
	note, err := o.o.Agents.Salvage(w.WorkerSession)
	if err != nil {
		return "", branch, fmt.Errorf("committing what the worker left uncommitted: %w", err)
	}
	if note != "" {
		_, _, _ = o.o.Service.Record(w.ID, store.WorkEntry{Kind: KindProgress, FromRole: RoleSystem, ToRole: RoleOwner, Title: "The worker's uncommitted work was saved",
			Body: note, Data: map[string]any{"session": w.WorkerSession, "branch": branch}, IdemKey: "prsalvage:" + w.ID + ":" + w.WorkerSession})
	}
	return dir, branch, nil
}
