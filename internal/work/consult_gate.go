package work

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nickreck/aimessage/internal/store"
)

// AnswerFacts are the yes/no facts the manager states about a consult when it answers it. Code,
// not the manager, turns them into whether the owner must be asked (decideConsult).
var AnswerFacts = []string{"changes_acceptance_or_scope", "irreversible_or_external", "security_relevant", "adds_cost", "owner_preference_only"}

// ClassNone is the class of a pure fact lookup: a question with no decision in it.
const ClassNone = "none"

// DispositionOwnerAnswered is the disposition of an answer delivered because the owner answered.
const DispositionOwnerAnswered = "owner_answered"

// consultGate is what code decided about answering one consult.
type consultGate struct {
	Class          string          // as the manager stated it
	EffectiveClass string          // after the facts forced it
	Facts          map[string]bool // all five, as stated
	Important      bool
	Disposition    string // decide, inform, ask or owner_answered
}

func (g consultGate) data() map[string]any {
	facts := map[string]any{}
	for k, v := range g.Facts {
		facts[k] = v
	}
	return map[string]any{"class": g.Class, "effective_class": g.EffectiveClass, "facts": facts, "important": g.Important, "disposition": g.Disposition}
}

// parseAnswerFacts reads the five required booleans.
func parseAnswerFacts(v any) (map[string]bool, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("facts is required: an object with the booleans %s", strings.Join(AnswerFacts, ", "))
	}
	out := map[string]bool{}
	var bad []string
	for _, k := range AnswerFacts {
		b, ok := m[k].(bool)
		if !ok {
			bad = append(bad, k)
		}
		out[k] = b
	}
	if len(bad) > 0 {
		return nil, fmt.Errorf("facts must state every one as true or false; missing or not a boolean: %s", strings.Join(bad, ", "))
	}
	return out, nil
}

// decideConsult is the gate: the facts force the class, any true fact makes the decision
// important, and the policy of the work item says what may be done with it. Nothing here is the
// manager's judgement beyond the facts it states.
func decideConsult(w store.Work, class string, facts map[string]bool) consultGate {
	g := consultGate{Class: class, EffectiveClass: class, Facts: facts}
	for _, v := range facts {
		g.Important = g.Important || v
	}
	switch {
	case facts["irreversible_or_external"] || facts["security_relevant"]:
		g.EffectiveClass = string(ClassRisky)
	case facts["changes_acceptance_or_scope"]:
		g.EffectiveClass = string(ClassScope)
	case class == ClassNone && g.Important:
		// A lookup that carries a cost or an owner preference is still a decision.
		g.EffectiveClass = string(ClassApproach)
		if facts["owner_preference_only"] {
			g.EffectiveClass = string(ClassAssumption)
		}
	}
	if g.EffectiveClass == ClassNone {
		g.Disposition = string(Decide)
		return g
	}
	g.Disposition = string(ParsePolicy(w.PolicyJSON, w.Autonomy).DispositionFor(Class(g.EffectiveClass), g.Important))
	return g
}

// consultQuestion is the owner question linked to a consult (data.consult), made by ask_owner or
// by the gate. answered reports that the owner answered it; otherwise q is an open one.
func (s *Service) consultQuestion(workID string, consultID int64) (q store.WorkEntry, answered, found bool) {
	qs, _ := s.Store.EntriesOfKind(workID, KindOwnerQuestion)
	for _, e := range qs {
		if cid, _ := e.Data["consult"].(float64); int64(cid) != consultID {
			continue
		}
		if e.ResolvedAt != nil {
			if s.hasOwnerAnswer(workID, e.ID) {
				return e, true, true
			}
			continue
		}
		q, found = e, true
	}
	return q, false, found
}

func (s *Service) hasOwnerAnswer(workID string, questionID int64) bool {
	as, _ := s.Store.EntriesOfKind(workID, KindOwnerAnswer)
	for _, a := range as {
		if a.ReplyTo == questionID {
			return true
		}
	}
	return false
}

const heldNote = "This needs the owner under the current policy. The builder keeps waiting; when the owner answers you get their answer as a message: then call answer_worker again for this consult."

func (s *Service) answerWorker(workID string, args map[string]any) (any, error) {
	w, err := s.open(workID)
	if err != nil {
		return nil, err
	}
	cid, ok := args["consult_id"].(float64)
	if !ok || cid <= 0 {
		return nil, errors.New("consult_id is required: the id from the consult message")
	}
	answer := str(args, "answer")
	if answer == "" {
		return nil, errors.New("answer is required")
	}
	class := str(args, "class")
	if class != ClassNone && !ValidClass(class) {
		return nil, fmt.Errorf("class is required and must be one of %s, or none for a pure fact lookup", classNames())
	}
	facts, err := parseAnswerFacts(args["facts"])
	if err != nil {
		return nil, err
	}
	c, err := s.Store.GetEntry(int64(cid))
	if err != nil || c.WorkID != workID || c.Kind != KindConsult {
		return nil, fmt.Errorf("#%d is not a consult of this work item", int64(cid))
	}
	// The caller (CallSession) holds the work item's lock.
	if old, found, _ := s.Store.AnswerOf(c.ID); found {
		return map[string]any{"status": "already_answered", "entry": old.ID, "note": "This consult was answered already."}, nil
	}
	gate := decideConsult(w, class, facts)
	q, ownerAnswered, linked := s.consultQuestion(workID, c.ID)
	switch {
	case ownerAnswered:
		gate.Disposition = DispositionOwnerAnswered
	case linked:
		return s.heldReply(c, q.ID), nil // the owner has not answered yet: the same status, no second question
	case gate.Disposition == string(Ask):
		return s.holdConsult(w, c, answer, gate)
	}
	data := gate.data()
	data["held"] = false
	if ownerAnswered {
		data["owner_question"] = q.ID
	}
	// The answer is addressed to whoever asked: a builder (its piece), a reviewer (its piece, or the
	// whole change) or the single worker.
	toRole := RoleWorker
	if p, _ := c.Data["piece"].(string); p != "" {
		data["piece"] = p
	}
	if role, _ := c.Data["role"].(string); role == RoleReviewer {
		toRole, data["role"] = RoleReviewer, RoleReviewer
		if in, _ := c.Data["integration"].(bool); in {
			data["integration"] = true
		}
	}
	e, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindConsultAnswer, FromRole: RoleManager, ToRole: toRole, ReplyTo: c.ID,
		Title: fmt.Sprintf("Answer to consult #%d", c.ID), Body: answer, Class: gate.EffectiveClass, Data: data, IdemKey: fmt.Sprintf("consult_answer:%d", c.ID)})
	if err != nil {
		return nil, err
	}
	if gate.Disposition == string(Inform) {
		question, _ := c.Data["question"].(string)
		question = firstNonEmpty(question, c.Body)
		if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindCheckpoint, FromRole: RoleManager, ToRole: RoleOwner,
			Title: "Answered the builder: " + store.Excerpt(question, 120), Body: "Question: " + question + "\n\nAnswer: " + answer,
			Class: gate.EffectiveClass, Data: map[string]any{"checkpoint_kind": "decision", "consult": c.ID}, IdemKey: fmt.Sprintf("consult_inform:%d", c.ID)}); err != nil {
			return nil, err
		}
	}
	s.wakeWaiters(c.ID)
	s.changed(workID)
	s.wake(workID)
	return map[string]any{"status": "sent", "entry": e.ID, "disposition": gate.Disposition}, nil
}

func (s *Service) heldReply(c store.WorkEntry, question int64) map[string]any {
	return map[string]any{"status": "held", "question": question, "consult": c.ID, "note": heldNote}
}

// holdConsult keeps the manager's answer back as a recommendation and puts the question to the
// owner. The builder's wait is not woken: a consult_held entry is not a consult_answer.
func (s *Service) holdConsult(w store.Work, c store.WorkEntry, answer string, gate consultGate) (any, error) {
	question, _ := c.Data["question"].(string)
	question = firstNonEmpty(question, c.Body)
	context, _ := c.Data["context"].(string)
	piece, _ := c.Data["piece"].(string)
	asker := "The worker"
	if piece != "" {
		asker = "The builder of piece " + piece
	}
	if role, _ := c.Data["role"].(string); role == RoleReviewer {
		asker = "The reviewer of the whole change"
		if piece != "" {
			asker = "The reviewer of piece " + piece
		}
	}
	body := asker + " asks:\n" + question + "\n"
	if context != "" {
		body += "\nIts context:\n" + context + "\n"
	}
	body += "\nThe manager's recommended answer:\n" + answer
	qdata := map[string]any{"kind": "consult", "consult": c.ID, "recommended_answer": answer, "question": question, "context": context,
		"class": gate.EffectiveClass, "questions": []any{map[string]any{"question": question}}}
	if piece != "" {
		qdata["piece"] = piece
	}
	q, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindOwnerQuestion, FromRole: RoleManager, ToRole: RoleOwner,
		Title: store.Excerpt(question, 140), Body: body, Class: gate.EffectiveClass, Data: qdata, IdemKey: fmt.Sprintf("consult_question:%d", c.ID)})
	if err != nil {
		return nil, err
	}
	data := gate.data()
	data["held"] = true
	data["owner_question"] = q.ID
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindConsultHeld, FromRole: RoleManager, ToRole: RoleOwner, ReplyTo: c.ID,
		Title: fmt.Sprintf("Answer to consult #%d held for the owner", c.ID), Body: answer, Class: gate.EffectiveClass, Data: data,
		IdemKey: fmt.Sprintf("consult_held:%d", c.ID)}); err != nil {
		return nil, err
	}
	s.changed(w.ID)
	return s.heldReply(c, q.ID), nil
}
