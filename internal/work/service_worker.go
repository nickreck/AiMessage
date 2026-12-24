package work

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// DefaultConsultWait is how long consult_manager waits for an answer: under the 100 seconds that
// an MCP tool call is known to survive.
const DefaultConsultWait = 95 * time.Second

// consultPoll is how often a waiting consult looks at the ledger when nothing woke it (an answer
// written by another process would not).
const consultPoll = 250 * time.Millisecond

// ConsultKinds are what a worker may consult the manager about.
var ConsultKinds = []string{"ambiguity", "wrong_assumption", "plan_gap", "improvement", "blocker", "approach_change"}

const pendingConsultText = "pending: continue with work that does not depend on this, or end your turn; the answer will arrive as a message"

func pendingConsult(id int64) map[string]any {
	return map[string]any{"status": "pending", "consult": id, "note": pendingConsultText}
}

func (s *Service) consultWait() time.Duration {
	if s.ConsultWait > 0 {
		return s.ConsultWait
	}
	return DefaultConsultWait
}

func (s *Service) addWaiter(id int64) chan struct{} {
	ch := make(chan struct{}, 1)
	s.mu.Lock()
	if s.waiters == nil {
		s.waiters = map[int64][]chan struct{}{}
	}
	s.waiters[id] = append(s.waiters[id], ch)
	s.mu.Unlock()
	return ch
}

func (s *Service) dropWaiter(id int64, ch chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.waiters[id]
	for i, c := range list {
		if c == ch {
			list = append(list[:i:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(s.waiters, id)
	} else {
		s.waiters[id] = list
	}
}

func (s *Service) isWaiting(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.waiters[id]) > 0
}

func (s *Service) wakeWaiters(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ch := range s.waiters[id] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func inbandReply(ans store.WorkEntry) map[string]any {
	return map[string]any{"status": "answered", "consult": ans.ReplyTo, "answer": ans.Body, "from": "manager"}
}

// consultManager records a worker's consult and waits for the manager's answer. The answer is
// delivered exactly one way: returned here (the wait ended with the answer, store.ClaimInband) or,
// when the wait ended first, as a message by the orchestrator. Calling again with the same
// idempotency key (a retry after a restart) finds the same consult.
func (s *Service) consultManager(workID string, args map[string]any, idem string) (any, error) {
	unlock := s.lock(workID)
	released := false
	release := func() {
		if !released {
			released = true
			unlock()
		}
	}
	defer release()
	w, err := s.open(workID)
	if err != nil {
		return nil, err
	}
	if !buildPhase(w.Phase) {
		return nil, errors.New("there is nothing to consult about: the implementation is not running")
	}
	kind, question, context := str(args, "kind"), str(args, "question"), str(args, "context")
	valid := false
	for _, k := range ConsultKinds {
		valid = valid || k == kind
	}
	if !valid {
		return nil, fmt.Errorf("kind must be one of %s", strings.Join(ConsultKinds, ", "))
	}
	if question == "" {
		return nil, errors.New("question is required")
	}
	data := map[string]any{"kind": kind, "question": question, "context": context, "answer_facts": RubricsOf(w).Question.FactIDs()}
	if piece := str(args, pieceArg); piece != "" {
		data["piece"] = piece // the consult belongs to that piece's builder, and counts against its limit
	}
	from := RoleWorker
	if str(args, roleArg) == RoleReviewer {
		// A reviewer's consult is recorded with its role and session; it is never counted against the
		// builder's consult limit, and its answer goes to the reviewer.
		from = RoleReviewer
		data["role"], data["session"] = RoleReviewer, str(args, sessionArg)
		if str(args, integrationArg) != "" {
			data["integration"], data["piece"] = true, ""
		}
	}
	c, created, err := s.appendEntry(w, store.WorkEntry{Kind: KindConsult, FromRole: from, ToRole: RoleManager,
		Title: store.Excerpt(question, 140), Body: question, Data: data,
		IdemKey: key(workID, idem, "")})
	if err != nil {
		return nil, err
	}
	if created {
		s.changed(workID)
		s.wake(workID)
	} else {
		// A retry of a consult that exists. What it finds depends on how far it got.
		ans, answered, _ := s.Store.AnswerOf(c.ID)
		switch {
		case answered && ans.DeliveredAt != nil:
			return inbandReply(ans), nil
		case c.ResolvedAt != nil:
			return pendingConsult(c.ID), nil // the wait ended: the answer (if any) comes as a message
		}
	}
	ch := s.addWaiter(c.ID) // registered before the lock is released, so the orchestrator sees a live wait
	defer s.dropWaiter(c.ID, ch)
	release()
	return s.await(c, ch), nil
}

// await waits for the answer to a consult until the answer arrives, the wait runs out or the
// service quits.
func (s *Service) await(c store.WorkEntry, ch chan struct{}) any {
	timer := time.NewTimer(s.consultWait())
	defer timer.Stop()
	poll := time.NewTicker(consultPoll)
	defer poll.Stop()
	for {
		if reply, done := s.tryInband(c); done {
			return reply
		}
		select {
		case <-ch:
		case <-poll.C:
		case <-s.Quit:
			return pendingText
		case <-timer.C:
			if reply, done := s.tryInband(c); done {
				return reply
			}
			// From here the answer can only come as a message.
			_, _ = s.Store.AbandonWait(c.ID, s.now())
			s.wake(c.WorkID)
			return pendingConsult(c.ID)
		}
	}
}

// pendingText is what a consult returns when the daemon is going away: the same call made again
// finds the same consult.
const pendingText = "pending, retry: the guild daemon is stopping. Make the same call again in a moment; it will not be recorded twice."

// tryInband returns the in-band reply when the consult has an answer and this wait wins the claim.
// When the claim is lost (the wait was already ended) the reply is "pending": the answer is a message.
func (s *Service) tryInband(c store.WorkEntry) (any, bool) {
	ans, ok, err := s.Store.AnswerOf(c.ID)
	if err != nil || !ok {
		return nil, false
	}
	won, err := s.Store.ClaimInband(c.ID, ans.ID, s.now())
	if err != nil {
		return nil, false
	}
	if !won {
		return pendingConsult(c.ID), true
	}
	s.changed(c.WorkID)
	return inbandReply(ans), true
}

// Deliverable reports whether the orchestrator may send an entry to its session as a message. All
// entries are, except a consult's answer while the worker's call is still waiting for it, and any
// entry that was already delivered (in-band). When the wait has no live caller (the daemon
// restarted) it is ended here, so the answer goes as a message.
func (s *Service) Deliverable(e store.WorkEntry) bool {
	if e.Kind == KindPlannerReply {
		return false // for the owner only
	}
	if e.Kind == KindConsultAnswer {
		c, err := s.Store.GetEntry(e.ReplyTo)
		if err == nil && c.ResolvedAt == nil {
			if s.isWaiting(c.ID) {
				return false
			}
			_, _ = s.Store.AbandonWait(c.ID, s.now())
		}
	}
	cur, err := s.Store.GetEntry(e.ID)
	return err == nil && cur.DeliveredAt == nil
}

func (s *Service) getPlan(workID, pieceID string) (any, error) {
	w, err := s.Store.GetWork(workID)
	if err != nil {
		return nil, err
	}
	if pieceID != "" {
		out, err := s.getPlan(workID, "")
		if err != nil {
			return nil, err
		}
		gx, row, perr := s.pieceOf(w, pieceID)
		if perr != nil {
			return nil, perr
		}
		m := out.(map[string]any)
		m["piece"] = s.pieceBrief(w, gx, row)
		return m, nil
	}
	cur, ok, err := s.Store.PlanInState(workID, store.PlanCurrent)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("there is no plan")
	}
	out := planBrief(cur)
	out["title"], out["objective"] = w.Title, w.Objective
	return out, nil
}

func (s *Service) reportProgress(workID string, args map[string]any, idem string) (any, error) {
	w, err := s.open(workID)
	if err != nil {
		return nil, err
	}
	milestone, summary := str(args, "milestone"), str(args, "summary")
	if milestone == "" {
		return nil, errors.New("milestone is required")
	}
	who, data := "The worker", map[string]any{"milestone": milestone, "summary": summary}
	if piece := str(args, pieceArg); piece != "" {
		who, data["piece"] = fmt.Sprintf("The builder of piece %s", piece), piece
	}
	e, created, err := s.appendEntry(w, store.WorkEntry{Kind: KindProgress, FromRole: RoleWorker, ToRole: RoleManager,
		Title: milestone, Body: who + " reports progress: " + milestone + "\n" + summary, Data: data,
		IdemKey: key(workID, idem, "")})
	if err != nil {
		return nil, err
	}
	if created {
		s.changed(workID)
		s.wake(workID)
	}
	return map[string]any{"status": "recorded", "entry": e.ID}, nil
}

func (s *Service) reportDone(workID string, args map[string]any, idem string) (any, error) {
	w, err := s.open(workID)
	if err != nil {
		return nil, err
	}
	if piece := str(args, pieceArg); piece != "" {
		return s.reportDonePiece(w, piece, args, idem)
	}
	summary, verification := str(args, "summary"), str(args, "verification")
	if summary == "" {
		return nil, errors.New("summary is required")
	}
	switch w.Phase {
	case PhaseVerifying:
		return map[string]any{"status": "reported", "note": "Already reported; the manager is verifying. End your turn: if it needs more it will send instructions as a message."}, nil
	case PhaseImplementing:
	default:
		return nil, errors.New("the implementation is not running")
	}
	if err := s.setPhase(&w, PhaseVerifying, "the worker reported done"); err != nil {
		return nil, err
	}
	body := "The worker reports it is done.\n\nSummary:\n" + summary
	if verification != "" {
		body += "\n\nHow it was verified:\n" + verification
	}
	body += "\n\nVerify this against the plan's acceptance criteria: read the worker's tree with read-only git (git -C <worktree> diff, log), run what you can. Then either instruct_worker with exactly what is missing, or complete_work with your report to the owner."
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindProgress, FromRole: RoleWorker, ToRole: RoleManager, Title: "The worker reports done", Body: body,
		Data: map[string]any{"done": true, "summary": summary, "verification": verification}, IdemKey: key(workID, idem, "")}); err != nil {
		return nil, err
	}
	s.changed(workID)
	s.wake(workID)
	return map[string]any{"status": "reported", "note": "The manager will verify your work. End your turn; if it needs more it sends instructions as a message."}, nil
}

func (s *Service) instructWorker(workID string, args map[string]any, idem string) (any, error) {
	w, err := s.open(workID)
	if err != nil {
		return nil, err
	}
	msg := str(args, "message")
	if msg == "" {
		return nil, errors.New("message is required")
	}
	if w.IntegrationBranch != "" {
		return s.instructPiece(w, args, idem)
	}
	if w.WorkerSession == "" || (w.Phase != PhaseImplementing && w.Phase != PhaseVerifying) {
		return nil, errors.New("there is no running worker to instruct")
	}
	if w.Phase == PhaseVerifying {
		if err := s.setPhase(&w, PhaseImplementing, "the manager sent the worker back with instructions"); err != nil {
			return nil, err
		}
	}
	e, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindDirective, FromRole: RoleManager, ToRole: RoleWorker, Title: store.Excerpt(msg, 80), Body: msg,
		IdemKey: key(workID, idem, "")})
	if err != nil {
		return nil, err
	}
	s.changed(workID)
	s.wake(workID)
	return map[string]any{"status": "sent", "entry": e.ID}, nil
}

func (s *Service) completeWork(workID string, args map[string]any, idem string) (any, error) {
	w, err := s.open(workID)
	if err != nil {
		return nil, err
	}
	report := str(args, "report")
	if report == "" {
		return nil, errors.New("report is required: what was done, how it was verified, what the owner should know")
	}
	typ := str(args, "type")
	if !store.ValidWorkType(typ) {
		return nil, fmt.Errorf("type is required: one of %s, judged from what was actually delivered", strings.Join(store.WorkTypeKeys, ", "))
	}
	labels, err := prLabels(args["labels"])
	if err != nil {
		return nil, err
	}
	round, inRound, err := s.openRound(workID)
	if err != nil {
		return nil, err
	}
	if inRound && w.Phase == PhaseDone {
		return nil, fmt.Errorf("tweak round %d is being pushed to pull request %s, so its report cannot change now; you are told when it is on the pull request", round.Number, prRefs(w, s.OpenPRs(workID)))
	}
	waive, waived := str(args, "waive"), false
	var unverified []string
	unverifiedNote := str(args, "unverified_note")
	if w.IntegrationBranch != "" {
		gx, err := s.ExecGraph(w)
		if err != nil {
			return nil, err
		}
		if gx == nil || (w.Phase != PhaseDone && !gx.AllDone()) {
			var open []string
			if gx != nil {
				for _, r := range gx.Rows {
					if !factory.Done(r.Status) {
						open = append(open, r.ID+" ("+r.Status+")")
					}
				}
			}
			return nil, fmt.Errorf("the work cannot be completed yet: these pieces are not merged: %s", strings.Join(open, ", "))
		}
		if w.Phase != PhaseDone && needsIntegrationReview(gx) {
			tip := s.IntegrationTarget(w)
			rv, ok := s.integrationReviewOf(w.ID, tip)
			if !ok {
				return nil, errors.New("the work cannot be completed yet: the whole integrated change has not been reviewed. The reviewer's verdict arrives as a message; then you complete the work")
			}
			if rv.Verdict == factory.VerdictChangesRequested {
				if waive == "" {
					return nil, errors.New("the review of the whole change asked for changes: put what is wrong to the owner with ask_owner, or complete with waive=<why you complete the work anyway>")
				}
				waived = true
			}
			if unverified = rv.Unverified; len(rv.UnverifiedRequired) > 0 && strings.TrimSpace(unverifiedNote) == "" {
				return nil, fmt.Errorf("the reviewer of the whole change could not check required items (%s): complete with unverified_note=<how you covered them>; it may say you rely on the builders' reported output", strings.Join(rv.UnverifiedRequired, ", "))
			}
		}
	} else if w.WorkerSession == "" || (w.Phase != PhaseImplementing && w.Phase != PhaseVerifying && w.Phase != PhaseDone) {
		return nil, errors.New("the work cannot be completed in this phase")
	}
	if w, err = s.Store.UpdateWork(workID, func(x *store.Work) error {
		x.Type, x.TypeSource, x.TypeReason = typ, store.TypeSourcePlanner, store.Excerpt(str(args, "type_reason"), 200)
		return nil
	}); err != nil {
		return nil, err
	}
	if err := s.setPhase(&w, PhaseDone, "completed by the manager"); err != nil {
		return nil, err
	}
	completeKey := key(workID, idem, "") + "complete:" + workID
	if inRound {
		completeKey += fmt.Sprintf(":round:%d", round.Number)
	}
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindCheckpoint, FromRole: RoleManager, ToRole: RoleOwner, Title: "Work complete: " + w.Title, Body: report,
		Data: completionData(waived, waive, unverified, unverifiedNote, labels), IdemKey: completeKey}); err != nil {
		return nil, err
	}
	s.changed(workID)
	s.wake(workID)
	if inRound {
		return map[string]any{"status": "done", "note": fmt.Sprintf("The report went to the owner. The daemon now pushes the integration branch to the existing pull request %s and rewrites its description from your report%s. %s", prRefs(w, s.OpenPRs(workID)), labelsNote(labels), afterDoneText)}, nil
	}
	branch, prs := "the worker's branch", "ONE draft pull request for the whole request"
	if w.IntegrationBranch != "" {
		branch = "the integration branch"
	}
	if len(w.ExtraRepos) > 0 {
		branch, prs = "the integration branch of each project with merged pieces", "one draft pull request in each of those projects, each linking the others"
	}
	return map[string]any{"status": "done", "note": "The report went to the owner. The daemon now pushes " + branch + " and opens " + prs + ", with your report in it" + labelsNote(labels) + ". " + afterDoneText}, nil
}

// afterDoneText tells the master what it does once the work is complete.
const afterDoneText = "The builders are closed; you stay open until the pull request is merged or closed. You are told about each pull request event (CI results, Mend runs, new comments, the merge) and you answer the owner with reply_owner, or ask them with ask_owner. " +
	"When the owner asks for a change to the pull request, start a tweak round: update_plan with a \"Tweak round N\" section added (what changes and why, keeping the earlier text), submit_plan_graph with the merged pieces kept under their ids and new pieces for the change only, then submit_plan. " +
	"Builders make the new pieces on the pull request's branch; supervise them as before, then complete_work with a report that covers the whole pull request, and the branch is pushed to the same pull request. A small question needs no round: answer it in chat."

func labelsNote(labels []string) string {
	if len(labels) == 0 {
		return ""
	}
	return ", labelled " + strings.Join(labels, ", ")
}

// prLabels reads complete_work's labels: label names, trimmed, each once (GitHub labels ignore case);
// omitted means none.
func prLabels(v any) ([]string, error) {
	if v == nil {
		return nil, nil
	}
	list, ok := v.([]any)
	if !ok {
		return nil, errors.New("labels must be a list of label names")
	}
	seen := map[string]bool{}
	var out []string
	for _, x := range list {
		l, ok := x.(string)
		if !ok {
			return nil, fmt.Errorf("labels must be label names (strings), not %v", x)
		}
		l = strings.TrimSpace(l)
		switch {
		case l == "":
			return nil, errors.New("a label is empty")
		case strings.Contains(l, ","):
			return nil, fmt.Errorf("label %q contains a comma, which GitHub's label list cannot carry", l)
		}
		if k := strings.ToLower(l); !seen[k] {
			seen[k] = true
			out = append(out, l)
		}
	}
	return out, nil
}

// tellWorkerPlan queues the message that tells the worker the plan changed. Nothing is queued
// before there is a worker (it reads the plan when it starts).
func (s *Service) tellWorkerPlan(w store.Work, p store.WorkPlan) error {
	if w.WorkerSession == "" {
		return nil
	}
	_, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindDirective, FromRole: RoleSystem, ToRole: RoleWorker,
		Title: fmt.Sprintf("Plan version %d", p.Version), Body: PlanChangedText(p.Version, p.ChangeNote),
		Data: map[string]any{"plan_version": p.Version}, IdemKey: fmt.Sprintf("planbump:%s:%d", w.ID, p.Version)})
	return err
}

// ClaimWorker is the one place the worker of a ready work item is decided on: under the work
// item's lock it records sessionID as the worker and moves the phase to implementing. It reports
// claimed false, changing nothing, when a worker was claimed already or the work is not ready, so
// two triggers (the owner's approval and a reconcile) start exactly one worker.
func (s *Service) ClaimWorker(workID, sessionID string) (w store.Work, claimed bool, err error) {
	defer s.lock(workID)()
	w, err = s.open(workID)
	if err != nil {
		return w, false, err
	}
	if w.WorkerSession != "" || w.Phase != PhaseReady {
		return w, false, nil
	}
	w, err = s.Store.UpdateWork(workID, func(x *store.Work) error { x.WorkerSession = sessionID; return nil })
	if err != nil {
		return w, false, err
	}
	if err := s.setPhase(&w, PhaseImplementing, "the worker is being started on the approved plan"); err != nil {
		return w, false, err
	}
	s.changed(workID)
	return w, true, nil
}

// BudgetKey is the idempotency key of a work item's budget approval request.
func BudgetKey(workID string) string { return "budget:" + workID }

// BudgetGate decides whether the worker may start given the budget warning ("" when there is
// none). With a warning it raises an open approval_request of kind budget (once) and reports
// false until the owner approves it. The owner's approval is remembered: it is not asked again.
func (s *Service) BudgetGate(w store.Work, warning string) bool {
	if warning == "" {
		return true
	}
	req, ok, _ := s.Store.EntryByIdem(BudgetKey(w.ID))
	if !ok {
		_, _, _ = s.Record(w.ID, store.WorkEntry{Kind: KindApprovalRequest, FromRole: RoleSystem, ToRole: RoleOwner,
			Title: "Approve starting the worker over the budget warning", Body: warning,
			Data: map[string]any{"kind": "budget", "version": w.ApprovedVersion, "warning": warning}, IdemKey: BudgetKey(w.ID)})
		return false
	}
	ap, ok, _ := s.Store.EntryByIdem(fmt.Sprintf("approval:%d", req.ID))
	if !ok {
		return false
	}
	approved, _ := ap.Data["approved"].(bool)
	return approved
}

// SessionClosed records that a session of the work item was closed by hand: the work is paused and
// the owner gets an open item (an owner_question with data.kind "session_closed") to resume,
// restart the session or close the work. Calling it again while the item is open does nothing.
func (s *Service) SessionClosed(workID, role, sessionID string) error {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return err
	}
	items, _ := s.Store.OwnerItems(workID)
	for _, it := range items {
		if it.Data["kind"] == "session_closed" && it.Data["session"] == sessionID {
			return nil
		}
	}
	if !w.Paused {
		if w, err = s.Store.UpdateWork(workID, func(x *store.Work) error { x.Paused = true; return nil }); err != nil {
			return err
		}
		s.note(w, store.WorkEntry{Kind: KindPhase, FromRole: RoleSystem, Title: "Paused", Body: "The " + role + " session was closed.", Data: map[string]any{"paused": true}})
	}
	q := "A session was closed. Resume, restart it, or close the work?"
	_, _, err = s.appendEntry(w, store.WorkEntry{Kind: KindOwnerQuestion, FromRole: RoleSystem, ToRole: RoleOwner, Title: q,
		Body: fmt.Sprintf("The %s session of this work item was closed, so the work is paused.", role),
		Data: map[string]any{"kind": "session_closed", "role": role, "session": sessionID, "context": fmt.Sprintf("The %s session was closed.", role),
			"questions": []any{map[string]any{"question": q, "header": "Session closed", "options": []any{
				map[string]any{"label": "Resume", "description": "Reopen the session on its conversation and carry on."},
				map[string]any{"label": "Restart the session", "description": "Start it again on a fresh conversation built from the plan and the ledger."},
				map[string]any{"label": "Close the work", "description": "End the work item; branches and pull requests stay."},
			}}}}})
	if err == nil {
		s.changed(workID)
	}
	return err
}

// resolveSessionClosed withdraws the open "a session was closed" items.
func (s *Service) resolveSessionClosed(workID string) {
	items, _ := s.Store.OwnerItems(workID)
	for _, it := range items {
		if it.Data["kind"] == "session_closed" {
			_, _ = s.Store.ResolveEntry(it.ID, s.now())
		}
	}
}

// ResolveSessionClosed is resolveSessionClosed for callers outside the package (the restart route).
func (s *Service) ResolveSessionClosed(workID string) {
	defer s.lock(workID)()
	s.resolveSessionClosed(workID)
	s.changed(workID)
}

// PRMerged is the orchestrator's input when the worker's pull request was merged or closed before
// the work was complete: it is written to the ledger and told to the manager, and an implementing
// work item moves to verifying. The sessions are not closed: that is the manager's complete_work.
// After done it does nothing.
func (s *Service) PRMerged(workID, sessionID string, prs []int) error {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return err
	}
	if w.WorkerSession != sessionID || PostDone(w.Phase) {
		return nil // after done the work's own pull request is watched (ObservePR)
	}
	nums := make([]string, len(prs))
	for i, n := range prs {
		nums[i] = fmt.Sprintf("#%d", n)
	}
	list := strings.Join(nums, ", ")
	if _, created, err := s.appendEntry(w, store.WorkEntry{Kind: KindProgress, FromRole: RoleSystem, ToRole: RoleManager,
		Title: "The worker's pull request ended", Body: "The worker's pull request (" + list + ") was merged or closed. The sessions are left open for you: verify the result against the acceptance criteria, then complete_work, or instruct_worker if more is needed.",
		Data: map[string]any{"pr_ended": true, "prs": prs}, IdemKey: fmt.Sprintf("prended:%s:%s", sessionID, list)}); err != nil || !created {
		return err
	}
	if w.Phase == PhaseImplementing {
		if err := s.setPhase(&w, PhaseVerifying, "the worker's pull request ended"); err != nil {
			return err
		}
	}
	s.changed(workID)
	s.wake(workID)
	return nil
}

// completionData is the data of the completion checkpoint; a completion that waived the review of
// the whole change says so.
func completionData(waived bool, reason string, unverified []string, unverifiedNote string, labels []string) map[string]any {
	d := map[string]any{"checkpoint_kind": "completion", "completion": true}
	if len(labels) > 0 {
		d["labels"] = labels
	}
	if waived {
		d["waived"], d["waive_reason"] = true, reason
	}
	if len(unverified) > 0 {
		d["unverified"] = unverified
	}
	if unverifiedNote != "" {
		d["unverified_note"] = unverifiedNote
	}
	return d
}
