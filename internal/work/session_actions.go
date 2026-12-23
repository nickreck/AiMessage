package work

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// The planner owns its builders and reviewers: it created them, so it can nudge a reviewer
// (message_reviewer), restart or replace either kind of session (manage_session) and run a failed
// piece again (retry_piece). Skipping a piece stays with the owner. The tools only check the call,
// ask the owner when the autonomy policy says so, and record a session_action entry; the
// orchestrator carries it out on its next pass (runSessionActions), because a tool call holds the
// work item's lock and the restart paths take the run lock.

// KindSessionAction is a request of the planner to restart or replace a builder or a reviewer, or
// to retry a piece. It is open until the orchestrator has carried it out (data.action: restart,
// replace or retry; role: builder or reviewer; piece; integration; model; effort; reason).
const KindSessionAction = "session_action"

// sessionActionClass is the decision class of every session action: a choice between ways to the
// same outcome, since the branch and the review rounds are kept. The autonomy policy decides alone
// at the loose levels, tells the owner in the middle and asks at the strict ones.
const sessionActionClass = ClassApproach

// Actions of manage_session and retry_piece.
const (
	actionRestart = "restart"
	actionReplace = "replace"
	actionRetry   = "retry"
)

// Labels of the owner's two answers when an action needs them.
const (
	sessionActionGo   = "Go ahead"
	sessionActionStop = "Don't"
)

// messageReviewer sends the planner's words to the reviewer of a piece (or of the whole change)
// while its review is open.
func (s *Service) messageReviewer(workID string, args map[string]any, idem string) (any, error) {
	w, err := s.open(workID)
	if err != nil {
		return nil, err
	}
	msg := str(args, "message")
	if msg == "" {
		return nil, errors.New("message is required")
	}
	integration, _ := args["integration"].(bool)
	data := map[string]any{"piece": ""}
	what := "the whole change"
	if integration {
		if w.IntegrationReviewer == "" || !(w.Phase == PhaseVerifying || w.Phase == PhaseTweaking) {
			return nil, errors.New("the whole change has no reviewer working now")
		}
		data["integration"] = true
	} else {
		pieceID := str(args, "piece")
		if pieceID == "" {
			return nil, errors.New("piece is required (or integration=true for the reviewer of the whole change)")
		}
		_, row, err := s.pieceOf(w, pieceID)
		if err != nil {
			return nil, err
		}
		if row.Status != store.PieceStatusReviewing || row.ReviewerSession == "" {
			return nil, fmt.Errorf("piece %q is %s: its reviewer only reads messages while the piece is under review, and it has none yet if its session was not claimed; use manage_session to start or replace it", pieceID, row.Status)
		}
		data["piece"], what = pieceID, "piece "+pieceID
	}
	e, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindDirective, FromRole: RoleManager, ToRole: RoleReviewer, Title: store.Excerpt(msg, 80), Body: msg, Data: data, IdemKey: key(w.ID, idem, "")})
	if err != nil {
		return nil, err
	}
	s.changed(w.ID)
	s.wake(w.ID)
	return map[string]any{"status": "sent", "entry": e.ID, "to": "the reviewer of " + what}, nil
}

// manageSession records the planner's request to restart or replace a builder or a reviewer.
func (s *Service) manageSession(workID string, args map[string]any, idem string) (any, error) {
	w, err := s.open(workID)
	if err != nil {
		return nil, err
	}
	action, role := str(args, "action"), str(args, "role")
	if action != actionRestart && action != actionReplace {
		return nil, errors.New("action must be restart or replace")
	}
	if role != "builder" && role != "reviewer" {
		return nil, errors.New("role must be builder or reviewer")
	}
	reason := str(args, "reason")
	if reason == "" {
		return nil, errors.New("reason is required: say what is wrong, the owner reads it")
	}
	integration, _ := args["integration"].(bool)
	pieceID := str(args, "piece")
	if integration && role == "builder" {
		return nil, errors.New("the whole change has no builder: use role reviewer, or name a piece")
	}
	model, effort := str(args, "model"), str(args, "effort")
	if model != "" && action != actionReplace {
		return nil, errors.New("model and effort choose the new session: they go with action replace")
	}
	if err := s.checkRoute(w, model, effort); err != nil {
		return nil, err
	}
	what, err := s.checkSessionTarget(w, action, role, pieceID, integration)
	if err != nil {
		return nil, err
	}
	data := map[string]any{"action": action, "role": role, "piece": pieceID, "integration": integration, "model": model, "effort": effort, "reason": reason}
	verb := map[string]string{actionRestart: "restart", actionReplace: "replace"}[action]
	return s.requestSessionAction(w, data, fmt.Sprintf("Planner wants to %s the %s of %s", verb, role, what), idem)
}

// retryPieceTool records the planner's request to run a failed or blocked piece again.
func (s *Service) retryPieceTool(workID string, args map[string]any, idem string) (any, error) {
	w, err := s.open(workID)
	if err != nil {
		return nil, err
	}
	pieceID, reason := str(args, "piece"), str(args, "reason")
	if pieceID == "" {
		return nil, errors.New("piece is required")
	}
	if reason == "" {
		return nil, errors.New("reason is required: say what is wrong, the owner reads it")
	}
	model, effort := str(args, "model"), str(args, "effort")
	if err := s.checkRoute(w, model, effort); err != nil {
		return nil, err
	}
	_, row, err := s.pieceOf(w, pieceID)
	if err != nil {
		return nil, err
	}
	if row.Status != store.PieceStatusFailed && row.Status != store.PieceStatusBlocked {
		return nil, fmt.Errorf("piece %q is %s: only a failed or blocked piece can be retried", pieceID, row.Status)
	}
	data := map[string]any{"action": actionRetry, "role": "builder", "piece": pieceID, "model": model, "effort": effort, "reason": reason}
	return s.requestSessionAction(w, data, "Planner wants to run piece "+pieceID+" again", idem)
}

// checkRoute refuses a model or effort that cannot be used (nothing is checked when neither is given).
func (s *Service) checkRoute(w store.Work, model, effort string) error {
	if model == "" && effort == "" {
		return nil
	}
	if model == "" {
		return errors.New("effort goes with a model: name the model too")
	}
	if effort != "" && !factory.ValidEffort(effort) {
		return fmt.Errorf("effort %q is not one of %s", effort, strings.Join(factory.Efforts, ", "))
	}
	env, err := s.routingEnv(w)
	if err != nil {
		return err
	}
	if _, ok := env.Prices.Cost(model, pricingProbe, 1); !ok {
		return fmt.Errorf("unknown model %q (no price is known for it)", model)
	}
	return nil
}

// checkSessionTarget says what the session is (for the text) or why it cannot be acted on now.
func (s *Service) checkSessionTarget(w store.Work, action, role, pieceID string, integration bool) (string, error) {
	if role == "reviewer" && integration {
		if w.IntegrationReviewer == "" {
			return "", errors.New("the whole change has no reviewer yet")
		}
		return "the whole change", nil
	}
	if pieceID == "" {
		return "", errors.New("piece is required")
	}
	_, row, err := s.pieceOf(w, pieceID)
	if err != nil {
		return "", err
	}
	what := "piece " + pieceID
	if role == "reviewer" {
		if row.ReviewerSession == "" {
			return "", fmt.Errorf("piece %q has no reviewer claimed: the daemon starts one when the builder reports done", pieceID)
		}
		return what, nil
	}
	switch {
	case row.SessionID == "":
		return "", fmt.Errorf("piece %q is %s and has no builder session", pieceID, row.Status)
	case row.Accepted:
		return "", fmt.Errorf("piece %q was accepted and is being merged: wait for the merge", pieceID)
	case action == actionReplace && row.Status != store.PieceStatusBuilding && row.Status != store.PieceStatusVerifying:
		return "", fmt.Errorf("piece %q is %s: only a piece being built (or waiting for the planner) can have its builder replaced", pieceID, row.Status)
	case action == actionRestart && row.Status != store.PieceStatusBuilding && row.Status != store.PieceStatusVerifying && row.Status != store.PieceStatusReviewing:
		return "", fmt.Errorf("piece %q is %s: it has no live builder to restart", pieceID, row.Status)
	}
	return what, nil
}

// requestSessionAction asks the owner when the policy says so for sessionActionClass, and
// otherwise records the action for the orchestrator.
func (s *Service) requestSessionAction(w store.Work, data map[string]any, title, idem string) (any, error) {
	ck := sessionActionKey(w.ID, data)
	open, _ := s.sessionActions(w.ID, ck)
	if open != nil {
		return map[string]any{"status": "queued", "entry": open.ID, "note": "This is queued already; the daemon carries it out on its next pass and tells you."}, nil
	}
	if ParsePolicy(w.PolicyJSON, w.Autonomy).Disposition(sessionActionClass) == Ask {
		approved, reply, err := s.sessionActionApproval(w, ck, title, data)
		if err != nil || !approved {
			return reply, err
		}
		data["question"] = reply.(int64)
	}
	e, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindSessionAction, FromRole: RoleManager, ToRole: RoleOwner, Title: title + ": " + str(data, "reason"),
		Body: str(data, "reason"), Class: string(sessionActionClass), Data: withKey(data, ck), IdemKey: key(w.ID, idem, "")})
	if err != nil {
		return nil, err
	}
	s.changed(w.ID)
	s.wake(w.ID)
	return map[string]any{"status": "queued", "entry": e.ID, "note": "The daemon carries it out on its next pass and tells you the result as a message."}, nil
}

func withKey(data map[string]any, ck string) map[string]any {
	out := make(map[string]any, len(data)+1)
	for k, v := range data {
		out[k] = v
	}
	out["key"] = ck
	return out
}

// sessionActionKey names an action by what it does, so asking twice for the same thing is one request.
func sessionActionKey(workID string, data map[string]any) string {
	return fmt.Sprintf("%s|%s|%s|%s|%v|%s|%s", workID, str(data, "action"), str(data, "role"), str(data, "piece"), data["integration"], str(data, "model"), str(data, "effort"))
}

// sessionActions are the recorded actions with this key: the first still open (nil if none) and how
// many were made so far.
func (s *Service) sessionActions(workID, ck string) (open *store.WorkEntry, made int) {
	es, _ := s.Store.EntriesOfKind(workID, KindSessionAction)
	for i, e := range es {
		if k, _ := e.Data["key"].(string); k != ck {
			continue
		}
		made++
		if e.ResolvedAt == nil && open == nil {
			open = &es[i]
		}
	}
	return open, made
}

// sessionActionApproval puts an action to the owner and reads their answer. It reports approved
// with the question's id (as reply); when it is not approved, reply is what the planner is told:
// held while the owner has not answered, an error when they said no.
func (s *Service) sessionActionApproval(w store.Work, ck, title string, data map[string]any) (approved bool, reply any, err error) {
	var last *store.WorkEntry
	n := 0
	for ; ; n++ {
		q, ok, _ := s.Store.EntryByIdem(fmt.Sprintf("sessionactionq:%s:%d", ck, n))
		if !ok {
			break
		}
		last = &q
	}
	if last != nil {
		consumed := false
		es, _ := s.Store.EntriesOfKind(w.ID, KindSessionAction)
		for _, e := range es {
			if q, _ := e.Data["question"].(float64); int64(q) == last.ID {
				consumed = true
			}
			if q, _ := e.Data["question"].(int64); q == last.ID {
				consumed = true
			}
		}
		switch {
		case last.ResolvedAt == nil:
			return false, heldAction(last.ID), nil
		case !consumed && s.ownerApprovedAction(w.ID, last.ID):
			return true, last.ID, nil
		}
	}
	body := fmt.Sprintf("%s.\n\nWhy: %s\n\nThe %s of %s: a new session starts from the plan and the ledger; the conversation of the old one is not kept.",
		title, str(data, "reason"), str(data, "role"), firstNonEmpty(str(data, "piece"), "the whole change"))
	q, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindOwnerQuestion, FromRole: RoleManager, ToRole: RoleOwner, Title: title + "?", Body: body, Class: string(sessionActionClass),
		Data: map[string]any{"kind": "session_action", "piece": str(data, "piece"), "context": body, "questions": []any{map[string]any{"question": title + "?", "header": "Planner action", "options": []any{
			map[string]any{"label": sessionActionGo, "description": "The planner may do it."},
			map[string]any{"label": sessionActionStop, "description": "Leave things as they are."},
		}}}},
		IdemKey: fmt.Sprintf("sessionactionq:%s:%d", ck, n)})
	if err != nil {
		return false, nil, err
	}
	s.changed(w.ID)
	return false, heldAction(q.ID), nil
}

func heldAction(question int64) map[string]any {
	return map[string]any{"status": "held", "question": question, "note": "The owner's policy asks them first. It is put to them as a question; when they answer you get it as a message. If they said go ahead, call this tool again with the same arguments and it is queued. If they said no, do not."}
}

// ownerApprovedAction reads the owner's answer to the question: the "Go ahead" option, or leaving
// the decision to the planner, or a text that starts with yes, ok or go ahead.
func (s *Service) ownerApprovedAction(workID string, questionID int64) bool {
	as, _ := s.Store.EntriesOfKind(workID, KindOwnerAnswer)
	for _, a := range as {
		if a.ReplyTo != questionID {
			continue
		}
		if y, _ := a.Data["you_decide"].(bool); y {
			return true
		}
		if m, ok := a.Data["answers"].(map[string]any); ok {
			for _, v := range m {
				if strings.EqualFold(strings.TrimSpace(fmt.Sprint(v)), sessionActionGo) {
					return true
				}
			}
			return false
		}
		t := strings.ToLower(strings.TrimSpace(a.Body))
		for _, yes := range []string{"yes", "ok", "go ahead", "approve"} {
			if strings.HasPrefix(t, yes) {
				return true
			}
		}
	}
	return false
}

// ReplaceBuilder takes the builder off a piece that is being built so a new one starts on the same
// branch, and returns the session to close. The branch, the review round and the send-backs stay;
// model and effort, when given, choose the new builder.
func (s *Service) ReplaceBuilder(workID, pieceID, model, effort string) (oldSession string, err error) {
	oldSession, err = s.releaseBuilder(workID, pieceID)
	if err != nil || model == "" {
		return oldSession, err
	}
	_, err = s.RoutePiece(workID, pieceID, model, effort)
	return oldSession, err
}

func (s *Service) releaseBuilder(workID, pieceID string) (string, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return "", err
	}
	gx, row, err := s.pieceOf(w, pieceID)
	if err != nil {
		return "", err
	}
	if row.Accepted || (row.Status != store.PieceStatusBuilding && row.Status != store.PieceStatusVerifying) {
		return "", conflict("piece %q is %s: its builder cannot be replaced now", pieceID, row.Status)
	}
	old := row.SessionID
	if _, _, err := s.changePiece(w, gx, pieceID, []string{store.PieceStatusBuilding, store.PieceStatusVerifying}, func(p *store.WorkPiece) bool {
		p.Status, p.SessionID, p.Worktree = store.PieceStatusPlanned, "", ""
		return true
	}); err != nil {
		return "", err
	}
	s.note(w, store.WorkEntry{Kind: KindProgress, FromRole: RoleSystem, ToRole: RoleOwner, Title: "The builder of " + pieceID + " is replaced",
		Body: "The planner replaced the builder of piece " + pieceID + ". Its branch and what it committed stay; a new builder continues on them.", Data: map[string]any{"piece": pieceID, "replaced": old}})
	s.changed(workID)
	s.wake(workID)
	return old, nil
}

// ReplaceReviewer takes the reviewer off a piece (or the whole change) and returns the session to
// close. While its review is open the request is written again, so the reviewer the daemon claims
// next starts on it.
func (s *Service) ReplaceReviewer(workID, pieceID string, integration bool, tag string) (string, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return "", err
	}
	var old string
	open := false
	if integration {
		if w.IntegrationReviewer == "" {
			return "", conflict("the whole change has no reviewer")
		}
		old = w.IntegrationReviewer
		tip := s.IntegrationTip(workID)
		_, done := s.integrationReviewOf(workID, tip)
		open = tip != "" && !done && (w.Phase == PhaseVerifying || w.Phase == PhaseTweaking)
		if _, err := s.Store.UpdateWork(workID, func(x *store.Work) error { x.IntegrationReviewer = ""; return nil }); err != nil {
			return "", err
		}
	} else {
		gx, row, err := s.pieceOf(w, pieceID)
		if err != nil {
			return "", err
		}
		if row.ReviewerSession == "" {
			return "", conflict("piece %q has no reviewer", pieceID)
		}
		old, open = row.ReviewerSession, row.Status == store.PieceStatusReviewing
		if _, _, err := s.changePiece(w, gx, pieceID, nil, func(p *store.WorkPiece) bool { p.ReviewerSession = ""; return true }); err != nil {
			return "", err
		}
	}
	if open {
		s.rerequestReview(w, pieceID, integration, tag)
	}
	what := "piece " + pieceID
	if integration {
		what = "the whole change"
	}
	s.note(w, store.WorkEntry{Kind: KindProgress, FromRole: RoleSystem, ToRole: RoleOwner, Title: "The reviewer of " + what + " is replaced",
		Body: "The planner replaced the reviewer of " + what + ". A new reviewer starts on the open review request.", Data: map[string]any{"piece": pieceID, "replaced": old}})
	s.changed(workID)
	s.wake(workID)
	return old, nil
}

// rerequestReview writes the newest review request of the target again under a new key, so a
// reviewer started now finds it undelivered. The caller holds the work item's lock.
func (s *Service) rerequestReview(w store.Work, pieceID string, integration bool, tag string) {
	reqs, _ := s.Store.EntriesOfKind(w.ID, KindReviewRequested)
	var last *store.WorkEntry
	for i, e := range reqs {
		in, _ := e.Data["integration"].(bool)
		p, _ := e.Data["piece"].(string)
		if in == integration && (integration || p == pieceID) {
			last = &reqs[i]
		}
	}
	if last == nil {
		return // none written yet: EnsureReviewRequest writes it
	}
	data := make(map[string]any, len(last.Data))
	for k, v := range last.Data {
		data[k] = v
	}
	data["again"] = tag
	s.note(w, store.WorkEntry{Kind: KindReviewRequested, FromRole: RoleSystem, ToRole: RoleReviewer, Title: last.Title, Body: last.Body, Data: data,
		IdemKey: fmt.Sprintf("%s:again:%s", firstNonEmpty(last.IdemKey, fmt.Sprintf("reviewreq:%s:%d", w.ID, last.ID)), tag)})
}

// runSessionActions carries out the planner's open session actions. It reports whether it did any,
// so the caller reloads. Each action is resolved before it runs (at most once: a crash in between
// leaves the planner without an outcome message, and it asks again) and the planner is told how it
// went.
func (o *Orchestrator) runSessionActions(w store.Work, gx *ExecGraph, st *runState) bool {
	svc := o.o.Service
	es, _ := o.o.Store.EntriesOfKind(w.ID, KindSessionAction)
	did := false
	for _, e := range es {
		if e.ResolvedAt != nil {
			continue
		}
		if _, err := o.o.Store.ResolveEntry(e.ID, o.o.Now()); err != nil {
			continue
		}
		did = true
		outcome, err := o.doSessionAction(w, gx, st, e)
		title, body := "Done: "+outcome, outcome
		if err != nil {
			slog.Warn("work: a session action of the planner failed", "work", w.ID, "entry", e.ID, "err", err)
			title, body = "Could not: "+outcome, outcome+": "+err.Error()
		}
		_, _, _ = svc.Record(w.ID, store.WorkEntry{Kind: KindDirective, FromRole: RoleSystem, ToRole: RoleManager, Title: title, Body: body,
			Data: map[string]any{"session_action": e.ID, "piece": e.Data["piece"]}, IdemKey: fmt.Sprintf("sessionactiondone:%d", e.ID)})
		gx2, gerr := svc.ExecGraph(w)
		if gerr == nil && gx2 != nil {
			*gx = *gx2
		}
	}
	return did
}

func (o *Orchestrator) doSessionAction(w store.Work, gx *ExecGraph, st *runState, e store.WorkEntry) (string, error) {
	action, _ := e.Data["action"].(string)
	role, _ := e.Data["role"].(string)
	pieceID, _ := e.Data["piece"].(string)
	integration, _ := e.Data["integration"].(bool)
	model, _ := e.Data["model"].(string)
	effort, _ := e.Data["effort"].(string)
	tag := fmt.Sprintf("%d", e.ID)
	svc := o.o.Service
	switch {
	case action == actionRetry:
		out := "ran piece " + pieceID + " again"
		if _, err := svc.RetryPiece(w.ID, pieceID); err != nil {
			return out, err
		}
		if model != "" {
			if _, err := svc.RoutePiece(w.ID, pieceID, model, effort); err != nil {
				return out + " but could not choose its model", err
			}
		}
		delete(st.pieces, pieceID)
		return out, nil
	case role == "builder" && action == actionRestart:
		out := "restarted the builder of " + pieceID
		row, ok := gx.Row(pieceID)
		if !ok || row.SessionID == "" {
			return out, fmt.Errorf("piece %q has no builder session", pieceID)
		}
		pr := st.piece(pieceID)
		pr.as.failures, pr.as.retried, pr.as.gaveUp, pr.as.nextTry = 0, false, false, time.Time{}
		if err := o.relaunchPiece(w, row.SessionID, &pr.as, RelaunchManager); err != nil {
			return out, err
		}
		st.count(&st.restarts)
		return out, nil
	case role == "builder":
		out := "replaced the builder of " + pieceID
		old, err := svc.ReplaceBuilder(w.ID, pieceID, model, effort)
		if err != nil {
			return out, err
		}
		delete(st.pieces, pieceID) // a fresh attempt starts with a fresh memory
		if old != "" {
			o.closeBuilder(w, old, true, st)
		}
		st.count(&st.restarts)
		return out, nil
	}
	// A reviewer.
	key, what := pieceID, "piece "+pieceID
	if integration {
		key, what = integrationKey, "the whole change"
	}
	pr := st.piece(key)
	var session string
	if integration {
		session = w.IntegrationReviewer
	} else if row, ok := gx.Row(pieceID); ok {
		session = row.ReviewerSession
	}
	if action == actionRestart && session != "" {
		if info := o.o.Agents.Info(session); info.Exists && !info.Closed {
			out := "restarted the reviewer of " + what
			pr.rv.failures, pr.rv.retried, pr.rv.gaveUp, pr.rv.nextTry = 0, false, false, time.Time{}
			if err := o.relaunchReviewer(w, session, &pr.rv, RelaunchManager); err != nil {
				return out, err
			}
			st.count(&st.restarts)
			return out, nil
		}
		// The session was never created, or ran and was removed: a new one starts in its place.
	}
	out := "replaced the reviewer of " + what
	old, err := svc.ReplaceReviewer(w.ID, pieceID, integration, tag)
	if err != nil {
		return out, err
	}
	pr.rv = agentState{}
	pr.rvStartFails, pr.rvStartNext, pr.rvStartGaveUp = 0, time.Time{}, false
	pr.rvRefreshFails, pr.rvRefreshNext = 0, time.Time{}
	if old != "" {
		if info := o.o.Agents.Info(old); info.Exists && !info.Closed {
			if err := o.o.Agents.Close(old); err != nil {
				slog.Debug("work: closing a replaced reviewer", "work", w.ID, "session", old, "err", err)
			}
		}
	}
	st.count(&st.restarts)
	return out, nil
}
