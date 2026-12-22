package work

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"github.com/nickreck/guild/internal/store"
)

// Answer is the owner's reply to an open question: answers keyed by question text, or free text,
// or YouDecide to hand that one decision to the manager.
type Answer struct {
	Answers   map[string]string
	Text      string
	YouDecide bool
}

// AnswerQuestion records the owner's answer to an open question, resolves the question and queues
// the answer for the manager. Answering twice is an error (the first answer stands).
func (s *Service) AnswerQuestion(workID string, entryID int64, a Answer) (store.WorkEntry, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return store.WorkEntry{}, err
	}
	q, err := s.Store.GetEntry(entryID)
	if err != nil || q.WorkID != workID || q.Kind != KindOwnerQuestion {
		return store.WorkEntry{}, fmt.Errorf("entry %d is not a question of this work item", entryID)
	}
	if q.ResolvedAt != nil {
		return store.WorkEntry{}, conflict("question #%d is already answered", entryID)
	}
	var body string
	data := map[string]any{}
	switch {
	case a.YouDecide:
		body = "The owner delegated this decision to you: you decide. State the assumption you make in a checkpoint and carry on."
		data["you_decide"] = true
	case len(a.Answers) > 0:
		keys := make([]string, 0, len(a.Answers))
		for k := range a.Answers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var b strings.Builder
		for _, k := range keys {
			fmt.Fprintf(&b, "%s\n  -> %s\n", k, a.Answers[k])
		}
		body = strings.TrimSpace(b.String())
		m := map[string]any{}
		for k, v := range a.Answers {
			m[k] = v
		}
		data["answers"] = m
	case strings.TrimSpace(a.Text) != "":
		body = strings.TrimSpace(a.Text)
		data["text"] = body
	default:
		return store.WorkEntry{}, errors.New("give answers, text or you_decide")
	}
	if cid, ok := q.Data["consult"]; ok {
		data["consult"] = cid // the question was a worker's consult: the manager answers it with answer_worker now
	}
	// The answer is recorded first and the question resolved second. The answer's idempotency key
	// makes a retry after a failure between the two steps record nothing twice, whereas resolving
	// first would leave a question that looks answered with no answer anywhere.
	e, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindOwnerAnswer, FromRole: RoleOwner, ToRole: RoleManager, Title: q.Title, Body: body,
		ReplyTo: entryID, Class: q.Class, Data: data, IdemKey: fmt.Sprintf("answer:%d", entryID)})
	if err != nil {
		return e, err
	}
	if _, err := s.Store.ResolveEntry(entryID, s.now()); err != nil {
		return e, err
	}
	s.changed(workID)
	s.wake(workID)
	return e, nil
}

// SendMessage queues the owner's words for the manager.
func (s *Service) SendMessage(workID, text string) (store.WorkEntry, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return store.WorkEntry{}, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return store.WorkEntry{}, errors.New("message is empty")
	}
	e, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindDirective, FromRole: RoleOwner, ToRole: RoleManager, Title: store.Excerpt(text, 80), Body: text})
	if err != nil {
		return e, err
	}
	s.changed(workID)
	s.wake(workID)
	return e, nil
}

// SetAutonomy moves the slider to a preset: it is SetPolicy without dials.
func (s *Service) SetAutonomy(workID string, level int) (store.Work, error) {
	return s.SetPolicy(workID, level, nil)
}

// SetPolicy re-resolves the policy for a slider position, fine-tuned by dials when given (a dial
// that is 0 takes the position's value; level 0 keeps the current position), records the change and
// queues the new policy for the manager. When the code review or test level changed, every live
// builder (or the single worker) is told the new quality bar; reviewers read it from the policy at
// their next round. Setting what is already in force changes nothing.
func (s *Service) SetPolicy(workID string, level int, d *Dials) (store.Work, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return w, err
	}
	if level == 0 && d != nil {
		level = clampLevel(w.Autonomy)
	}
	if !ValidLevel(level) {
		return w, fmt.Errorf("autonomy must be %d to %d", MinLevel, MaxLevel)
	}
	if d != nil {
		if err := d.ValidateAt(level); err != nil {
			return w, err
		}
	}
	old := ParsePolicy(w.PolicyJSON, w.Autonomy)
	pol := PolicyFor(level, d)
	if w.Autonomy == level && w.PolicyJSON != "" && old.Dials == pol.Dials && old.Custom == pol.Custom {
		return w, nil
	}
	prev := w.Autonomy
	w, err = s.Store.UpdateWork(workID, func(x *store.Work) error { x.Autonomy = level; x.PolicyJSON = pol.Marshal(); return nil })
	if err != nil {
		return w, err
	}
	changed := old.Dials.Changed(pol.Dials)
	title := fmt.Sprintf("Autonomy %d to %d (%s)", prev, level, pol.Name)
	if pol.Custom {
		title += ", fine-tuned"
	}
	data := map[string]any{"from": prev, "to": level, "name": pol.Name, "custom": pol.Custom, "dials": pol.Dials}
	if len(changed) > 0 {
		data["changed"] = changed
	}
	e, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindAutonomy, FromRole: RoleOwner, ToRole: RoleManager,
		Title: title, Body: PolicyMessage(pol), Data: data})
	if err != nil {
		return w, err
	}
	if old.Dials.CodeReview != pol.Dials.CodeReview || old.Dials.TestLevel != pol.Dials.TestLevel {
		if err := s.tellQualityBar(w, old, pol, e.ID); err != nil {
			return w, err
		}
	}
	s.changed(workID)
	s.wake(workID)
	return w, nil
}

// tellQualityBar queues the new quality bar to every builder that is at work on a piece, or to
// the single worker. rev (the autonomy entry) makes each change deliver once.
func (s *Service) tellQualityBar(w store.Work, from, to Policy, rev int64) error {
	body := QualityBarChangedText(from, to)
	if w.WorkerSession != "" {
		_, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindDirective, FromRole: RoleSystem, ToRole: RoleWorker, Title: "Quality bar changed",
			Body: body, Data: map[string]any{"quality_bar": true}, IdemKey: fmt.Sprintf("qualitybar:%s::%d", w.ID, rev)})
		return err
	}
	gx, err := s.ExecGraph(w)
	if err != nil || gx == nil {
		return nil // no builders yet: each reads the bar in its prompt when it starts
	}
	for _, p := range gx.Rows {
		if p.SessionID == "" || (p.Status != store.PieceStatusBuilding && p.Status != store.PieceStatusReviewing && p.Status != store.PieceStatusVerifying) {
			continue
		}
		if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindDirective, FromRole: RoleSystem, ToRole: RoleWorker, Title: "Quality bar changed",
			Body: body, Data: map[string]any{"piece": p.ID, "quality_bar": true}, IdemKey: fmt.Sprintf("qualitybar:%s:%s:%d", w.ID, p.ID, rev)}); err != nil {
			return err
		}
	}
	return nil
}

// RaiseQualityBars puts code review and testing at the strictest on every open work item whose
// stored policy has them lower, as every new item has them. Each raised item gets one autonomy
// entry for the manager, and its live builders (or its single worker) are told the new bar. The
// daemon calls it once at start; an item already at the strictest is left alone, so a second call
// changes nothing. A failure on one item is logged and does not stop the others.
func (s *Service) RaiseQualityBars() {
	items, err := s.Store.ListWork(false)
	if err != nil {
		slog.Warn("work: listing work to raise the quality bar", "err", err)
		return
	}
	for _, w := range items {
		if err := s.raiseQualityBar(w.ID); err != nil {
			slog.Warn("work: raising the quality bar", "work", w.ID, "err", err)
		}
	}
}

// qualityBarRaiseKey is the idempotency key of an item's one autonomy entry for the raise.
func qualityBarRaiseKey(workID string) string { return "qualitybar-raise:" + workID }

// raiseQualityBar is RaiseQualityBars for one item. It keeps the stored gates and texts, and only
// the two dials and Custom change.
func (s *Service) raiseQualityBar(workID string) error {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if errors.Is(err, ErrClosed) {
		return nil
	}
	if err != nil {
		return err
	}
	var stored struct {
		Dials Dials `json:"dials"`
	}
	if json.Unmarshal([]byte(w.PolicyJSON), &stored) != nil {
		return nil // nothing readable is stored: the policy resolves from the level, already at the strictest
	}
	old := ParsePolicy(w.PolicyJSON, w.Autonomy)
	// ParsePolicy gives a policy stored before the dials existed today's preset dials; the bar it
	// was built with is the stored one, where unset reads as the middle.
	bar := stored.Dials.normalized()
	old.Dials.CodeReview, old.Dials.TestLevel = bar.CodeReview, bar.TestLevel
	pol := old
	pol.Dials = old.Dials.withStrictQualityBar()
	if pol.Dials == old.Dials {
		return nil
	}
	pol.Custom = pol.Dials != PresetDials(pol.Level)
	// The entry and the directives go first, each under its own key, and the raised policy is
	// stored last: a run that fails partway leaves the old bar stored, so the next start does it
	// again and the keys stop anything from being written twice.
	e, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindAutonomy, FromRole: RoleSystem, ToRole: RoleManager,
		Title: "Code review and testing set to the strictest",
		Body: "Code review and testing are now always at the strictest, for every job. The builders and reviewers work to this quality bar from now on; " +
			"make the acceptance criteria match it:\n\n" + qualityBarLines(pol.QualityBarText()),
		Data:    map[string]any{"custom": pol.Custom, "dials": pol.Dials, "changed": old.Dials.Changed(pol.Dials)},
		IdemKey: qualityBarRaiseKey(workID)})
	if err != nil {
		return err
	}
	if err := s.tellQualityBar(w, old, pol, e.ID); err != nil {
		return err
	}
	if _, err := s.Store.UpdateWork(workID, func(x *store.Work) error { x.PolicyJSON = pol.Marshal(); return nil }); err != nil {
		return err
	}
	s.changed(workID)
	s.wake(workID)
	return nil
}

// Approve approves a plan version: the handoff the manager submitted, or a proposed revision.
// Approving what is already approved changes nothing.
func (s *Service) Approve(workID string, version int) (store.Work, error) {
	return s.settle(workID, version, true, "", 0)
}

// ApproveRaise is Approve with the owner's new cost cap in dollars, which only a cost cap request
// uses: 0 raises the cap by half. Any other request ignores it.
func (s *Service) ApproveRaise(workID string, version int, raiseTo float64) (store.Work, error) {
	return s.settle(workID, version, true, "", raiseTo)
}

// Reject declines a plan version with the owner's reason; the manager is told and revises.
func (s *Service) Reject(workID string, version int, reason string) (store.Work, error) {
	return s.settle(workID, version, false, reason, 0)
}

func (s *Service) settle(workID string, version int, approve bool, reason string, raiseTo float64) (store.Work, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return w, err
	}
	var plan store.WorkPlan
	if version > 0 { // a cost cap request raised before the handoff names version 0
		if plan, err = s.Store.GetPlan(workID, version); err != nil {
			return w, fmt.Errorf("%w: %v", ErrConflict, err)
		}
	}
	var req *store.WorkEntry
	items, _ := s.Store.OwnerItems(workID)
	for i := range items {
		if items[i].Kind != KindApprovalRequest {
			continue
		}
		if v, _ := items[i].Data["version"].(float64); int(v) == version {
			req = &items[i]
		}
	}
	if req == nil {
		if approve && (plan.State == store.PlanCurrent && w.ApprovedVersion == version) {
			return w, nil // already approved
		}
		return w, conflict("plan version %d is not waiting for approval", version)
	}
	kind, _ := req.Data["kind"].(string)
	if kind == "budget" && req.Data[costCapMarker] == true {
		if !approve {
			// The cap stays; the work stays paused until the owner raises it, resumes or cancels.
			if _, err := s.Store.ResolveEntry(req.ID, s.now()); err != nil {
				return w, err
			}
			_, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindApproval, FromRole: RoleOwner, ToRole: RoleSystem, ReplyTo: req.ID,
				Title: "keeping the cost cap", Body: strings.TrimSpace(reason), Data: map[string]any{"approved": false, "kind": kind, costCapMarker: true, "version": version, "reason": reason},
				IdemKey: fmt.Sprintf("approval:%d", req.ID)})
			s.changed(workID)
			return w, err
		}
		if w, err = s.raiseCap(w, *req, raiseTo); err != nil {
			return w, err
		}
		s.changed(workID)
		s.wake(workID)
		return w, nil
	}
	if kind == "budget" {
		// Starting the worker was held back by the budget warning. Approving lets the orchestrator
		// start it; declining pauses the work so nothing starts by itself.
		if !approve {
			w, err = s.Store.UpdateWork(workID, func(x *store.Work) error { x.Paused = true; return nil })
			if err != nil {
				return w, err
			}
		}
	} else if kind == "plan_revision" {
		if _, ok, err := s.Store.ResolveProposed(workID, version, approve); err != nil {
			return w, err
		} else if !ok {
			return w, conflict("plan version %d is no longer proposed", version)
		}
		if approve {
			w, err = s.Store.UpdateWork(workID, func(x *store.Work) error { x.ApprovedVersion = version; return nil })
			if err != nil {
				return w, err
			}
			if err := s.tellWorkerPlan(w, plan); err != nil { // the worker hears of it only now
				return w, err
			}
			if _, has, _ := s.Store.GetGraph(workID, version); has { // its graph runs from now on and takes over the pieces' state
				if err := s.activateGraphLocked(w, version); err != nil {
					return w, err
				}
			}
		}
	} else {
		cur, ok, _ := s.Store.PlanInState(workID, store.PlanCurrent)
		if !ok || cur.Version != version {
			return w, conflict("plan version %d is not the current plan any more", version)
		}
		if approve {
			if err := s.handoff(&w, version, fmt.Sprintf("plan version %d approved by the owner", version)); err != nil {
				return w, err
			}
		} else if !PRPhase(w.Phase) { // a declined tweak round leaves the open pull request as it is
			if err := s.setPhase(&w, PhasePlanning, fmt.Sprintf("plan version %d was not approved", version)); err != nil {
				return w, err
			}
		}
	}
	if _, err := s.Store.ResolveEntry(req.ID, s.now()); err != nil {
		return w, err
	}
	data := map[string]any{"approved": approve, "kind": kind, "version": version}
	if reason != "" {
		data["reason"] = reason
	}
	body := reason
	if approve && kind != "plan_revision" {
		body = "The plan is handed off; the worker is started by the work item."
	}
	title, to := fmt.Sprintf("plan version %d", version), RoleManager
	if kind == "budget" {
		title, to, body = "starting the worker over the budget warning", RoleSystem, "" // not for the manager: it never saw the request
	}
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindApproval, FromRole: RoleOwner, ToRole: to, ReplyTo: req.ID,
		Title: title, Body: strings.TrimSpace(body), Data: data,
		IdemKey: fmt.Sprintf("approval:%d", req.ID)}); err != nil {
		return w, err
	}
	s.changed(workID)
	s.wake(workID)
	return w, nil
}

// SetPaused pauses or resumes the work: while paused nothing is delivered to its sessions.
func (s *Service) SetPaused(workID string, paused bool) (store.Work, error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return w, err
	}
	if w.Paused == paused {
		return w, nil
	}
	w, err = s.Store.UpdateWork(workID, func(x *store.Work) error { x.Paused = paused; return nil })
	if err != nil {
		return w, err
	}
	title := "Resumed"
	if paused {
		title = "Paused"
	} else {
		s.resolveSessionClosed(workID) // resuming answers "a session was closed"
		w = s.resetLoopLocked(w)       // and "continue" to the loop guard
	}
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindPhase, FromRole: RoleOwner, Title: title, Data: map[string]any{"paused": paused}}); err != nil {
		return w, err
	}
	s.changed(workID)
	s.wake(workID)
	return w, nil
}

// Finish ends the work item: cancelled when cancel is set (the phase becomes cancelled), else just
// closed. The caller closes the sessions and removes the scratch tree; the orchestrator also closes
// a master still open (it outlives done). Closing twice is fine.
func (s *Service) Finish(workID string, cancel bool) (store.Work, error) {
	defer s.lock(workID)()
	w, err := s.Store.GetWork(workID)
	if err != nil {
		return w, err
	}
	if w.Closed {
		return w, nil
	}
	if cancel && w.Phase != PhaseCancelled {
		if err := s.setPhase(&w, PhaseCancelled, "cancelled by the owner"); err != nil {
			return w, err
		}
	}
	if !cancel {
		s.note(w, store.WorkEntry{Kind: KindPhase, FromRole: RoleOwner, Title: "closed", Data: map[string]any{"closed": true}})
	}
	s.withdrawOwnerItems(workID) // whatever still waits on the owner is moot now
	w, err = s.Store.UpdateWork(workID, func(x *store.Work) error { x.Closed = true; return nil })
	if err != nil {
		return w, err
	}
	s.changed(workID)
	s.wake(workID)
	return w, nil
}

// Record appends a system or manager entry on behalf of the orchestrator and the daemon (a
// violation, a stall, a note about a restart) and tells the owner when it needs them.
func (s *Service) Record(workID string, e store.WorkEntry) (store.WorkEntry, bool, error) {
	w, err := s.Store.GetWork(workID)
	if err != nil {
		return store.WorkEntry{}, false, err
	}
	e.WorkID = workID
	got, created, err := s.appendEntry(w, e)
	if created {
		s.changed(workID)
	}
	return got, created, err
}
