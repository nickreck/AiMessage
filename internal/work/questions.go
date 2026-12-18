package work

import (
	"sort"
	"time"

	"github.com/nickreck/aimessage/internal/store"
)

// QuestionRow is one question a builder or worker asked the planner, and what became of it. It is
// a read model over the ledger (consult, consult_answer, consult_held, owner_question and
// owner_answer entries); nothing is stored for it.
type QuestionRow struct {
	ID           int64      `json:"id"`
	WorkID       string     `json:"work_id"`
	WorkTitle    string     `json:"work_title"`
	Piece        string     `json:"piece,omitempty"`
	AskerRole    string     `json:"asker_role"` // builder, worker or reviewer
	AskerSession string     `json:"asker_session,omitempty"`
	AskerModel   string     `json:"asker_model,omitempty"`
	Kind         string     `json:"kind"`
	Question     string     `json:"question"`
	Context      string     `json:"context,omitempty"`
	AskedAt      time.Time  `json:"asked_at"`
	Answer       string     `json:"answer,omitempty"`
	AnsweredAt   *time.Time `json:"answered_at,omitempty"`
	WaitSeconds  int64      `json:"wait_seconds"`
	// What the planner stated and what code decided (see decideConsult). Empty for a consult
	// answered before answers were gated.
	Class          string          `json:"class,omitempty"`
	EffectiveClass string          `json:"effective_class,omitempty"`
	Facts          map[string]bool `json:"facts,omitempty"`
	Disposition    string          `json:"disposition,omitempty"`
	Held           bool            `json:"held"`
	WentToOwner    bool            `json:"went_to_owner"`
	OwnerQuestion  int64           `json:"owner_question,omitempty"`
	OwnerAnswer    string          `json:"owner_answer,omitempty"`
	OwnerAnswerAt  *time.Time      `json:"owner_answered_at,omitempty"`
	// Delivered is how the answer reached the asker: in_band (its waiting call returned it) or
	// message; empty while it is not delivered.
	Delivered string `json:"delivered,omitempty"`
	// Status is waiting (the planner has not answered), with_owner (put to the owner) or answered.
	Status string `json:"status"`
}

// QuestionsSummary counts a list of questions.
type QuestionsSummary struct {
	Asked           int `json:"asked"`
	AnsweredAlone   int `json:"answered_alone"`    // the planner answered, nothing went to the owner
	AnsweredAndTold int `json:"answered_and_told"` // answered, and the owner was told after
	SentToOwner     int `json:"sent_to_owner"`
	Waiting         int `json:"waiting"` // not answered yet, including those with the owner
	// MedianWaitSeconds is the median time from asking to the answer, over answered questions.
	MedianWaitSeconds float64 `json:"median_wait_seconds"`
}

// Question statuses.
const (
	QuestionWaiting   = "waiting"
	QuestionWithOwner = "with_owner"
	QuestionAnswered  = "answered"
)

// Questions are a work item's questions, oldest first, with their summary.
func (s *Service) Questions(workID string) ([]QuestionRow, error) {
	w, err := s.Store.GetWork(workID)
	if err != nil {
		return nil, err
	}
	consults, err := s.Store.EntriesOfKind(workID, KindConsult)
	if err != nil {
		return nil, err
	}
	return s.questionRows(w, consults), nil
}

// AllQuestions are the newest limit questions across every work item, newest first.
func (s *Service) AllQuestions(limit int) ([]QuestionRow, error) {
	consults, err := s.Store.RecentConsults(limit)
	if err != nil {
		return nil, err
	}
	byWork := map[string][]store.WorkEntry{}
	var order []string
	for _, c := range consults {
		if _, ok := byWork[c.WorkID]; !ok {
			order = append(order, c.WorkID)
		}
		byWork[c.WorkID] = append(byWork[c.WorkID], c)
	}
	var rows []QuestionRow
	for _, id := range order {
		w, err := s.Store.GetWork(id)
		if err != nil {
			continue // the work item is gone; its ledger rows are orphans
		}
		rows = append(rows, s.questionRows(w, byWork[id])...)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID > rows[j].ID })
	return rows, nil
}

// SummarizeQuestions counts rows.
func SummarizeQuestions(rows []QuestionRow) QuestionsSummary {
	sum := QuestionsSummary{Asked: len(rows)}
	var waits []float64
	for _, r := range rows {
		if r.WentToOwner {
			sum.SentToOwner++
		}
		switch {
		case r.Status != QuestionAnswered:
			sum.Waiting++
		case r.WentToOwner:
		case r.Disposition == string(Inform):
			sum.AnsweredAndTold++
		default:
			sum.AnsweredAlone++
		}
		if r.Status == QuestionAnswered {
			waits = append(waits, float64(r.WaitSeconds))
		}
	}
	if n := len(waits); n > 0 {
		sort.Float64s(waits)
		sum.MedianWaitSeconds = waits[n/2]
		if n%2 == 0 {
			sum.MedianWaitSeconds = (waits[n/2-1] + waits[n/2]) / 2
		}
	}
	return sum
}

// questionRows builds the rows of one work item's consults (oldest first in, oldest first out).
func (s *Service) questionRows(w store.Work, consults []store.WorkEntry) []QuestionRow {
	if len(consults) == 0 {
		return []QuestionRow{}
	}
	answers := byReply(s.entries(w.ID, KindConsultAnswer))
	holds := byReply(s.entries(w.ID, KindConsultHeld))
	ownerAnswers := byReply(s.entries(w.ID, KindOwnerAnswer))
	linked := map[int64][]store.WorkEntry{} // consult id -> its owner questions
	for _, q := range s.entries(w.ID, KindOwnerQuestion) {
		if cid, _ := q.Data["consult"].(float64); cid > 0 {
			linked[int64(cid)] = append(linked[int64(cid)], q)
		}
	}
	started := s.entries(w.ID, "piece_started")
	models := map[string]string{}
	model := func(session string) string {
		if session == "" {
			return ""
		}
		m, ok := models[session]
		if !ok {
			if rec, err := s.Store.GetSession(session); err == nil {
				m = rec.Model
			}
			models[session] = m
		}
		return m
	}
	now := s.now()
	out := make([]QuestionRow, 0, len(consults))
	for _, c := range consults {
		r := QuestionRow{ID: c.ID, WorkID: w.ID, WorkTitle: w.Title, AskedAt: c.At, Status: QuestionWaiting}
		r.Piece, _ = c.Data["piece"].(string)
		r.Kind, _ = c.Data["kind"].(string)
		r.Question, _ = c.Data["question"].(string)
		if r.Question == "" {
			r.Question = c.Body
		}
		r.Context, _ = c.Data["context"].(string)
		r.AskerRole = "worker"
		if r.Piece != "" {
			r.AskerRole = "builder"
		}
		if role, _ := c.Data["role"].(string); role != "" {
			r.AskerRole = role
		}
		// The asker is the piece's builder as of the question: the newest one started before it. A
		// reviewer's consult names its own session.
		if sess, _ := c.Data["session"].(string); r.AskerRole == RoleReviewer && sess != "" {
			r.AskerSession = sess
		} else if r.Piece != "" {
			for _, e := range started {
				if p, _ := e.Data["piece"].(string); p == r.Piece && !e.At.After(c.At) {
					r.AskerSession, _ = e.Data["session"].(string)
				}
			}
		} else {
			r.AskerSession = w.WorkerSession
		}
		r.AskerModel = model(r.AskerSession)

		var gate store.WorkEntry
		if h, ok := holds[c.ID]; ok {
			r.Held, r.WentToOwner, gate = true, true, h
		}
		if qs := linked[c.ID]; len(qs) > 0 {
			r.WentToOwner = true
			q := qs[len(qs)-1]
			for _, cand := range qs { // the answered one, if any, is the one that counts
				if _, ok := ownerAnswers[cand.ID]; ok {
					q = cand
				}
			}
			r.OwnerQuestion = q.ID
			if oa, ok := ownerAnswers[q.ID]; ok {
				r.OwnerAnswer = oa.Body
				at := oa.At
				r.OwnerAnswerAt = &at
			}
		}
		a, answered := answers[c.ID]
		if answered {
			gate = a
			r.Answer = a.Body
			at := a.At
			r.AnsweredAt = &at
			r.WaitSeconds = int64(a.At.Sub(c.At) / time.Second)
			r.Status = QuestionAnswered
			switch {
			case a.DeliveredAt == nil:
			case c.ResolvedAt != nil && c.ResolvedAt.Equal(*a.DeliveredAt):
				r.Delivered = "in_band"
			default:
				r.Delivered = "message"
			}
		} else {
			r.WaitSeconds = int64(now.Sub(c.At) / time.Second)
			if r.WentToOwner {
				r.Status = QuestionWithOwner
			}
		}
		if gate.ID != 0 {
			r.Class, _ = gate.Data["class"].(string)
			r.EffectiveClass, _ = gate.Data["effective_class"].(string)
			r.Disposition, _ = gate.Data["disposition"].(string)
			if f, ok := gate.Data["facts"].(map[string]any); ok {
				r.Facts = map[string]bool{}
				for k, v := range f {
					r.Facts[k], _ = v.(bool)
				}
			}
			if answered {
				r.Held = r.Held || gate.Data["held"] == true
			}
		}
		out = append(out, r)
	}
	return out
}

// entries lists a work item's entries of one kind; a failed read is no entries.
func (s *Service) entries(workID, kind string) []store.WorkEntry {
	es, _ := s.Store.EntriesOfKind(workID, kind)
	return es
}

// byReply indexes entries by the entry they reply to (the first one wins).
func byReply(es []store.WorkEntry) map[int64]store.WorkEntry {
	m := make(map[int64]store.WorkEntry, len(es))
	for _, e := range es {
		if _, ok := m[e.ReplyTo]; !ok {
			m[e.ReplyTo] = e
		}
	}
	return m
}
