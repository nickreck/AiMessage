package daemon

import (
	"net/http"
	"strconv"

	"github.com/nickreck/aimessage/internal/work"
)

// QuestionsReply is GET /v1/work/{id}/questions (oldest first) and GET /v1/work/questions (newest
// first, across work items): the questions builders and workers asked the planner and what
// became of each, with counts.
type QuestionsReply struct {
	Questions []work.QuestionRow    `json:"questions"`
	Summary   work.QuestionsSummary `json:"summary"`
}

func (s *Server) workQuestions(w http.ResponseWriter, r *http.Request) {
	wk, ok := s.getWorkOr404(w, r)
	if !ok {
		return
	}
	rows, err := s.workSvc().Questions(wk.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, QuestionsReply{Questions: rows, Summary: work.SummarizeQuestions(rows)})
}

func (s *Server) allWorkQuestions(w http.ResponseWriter, r *http.Request) {
	limit := 200
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			writeErr(w, http.StatusBadRequest, "limit must be 1 to 1000")
			return
		}
		limit = n
	}
	rows, err := s.workSvc().AllQuestions(limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if rows == nil {
		rows = []work.QuestionRow{}
	}
	writeJSON(w, http.StatusOK, QuestionsReply{Questions: rows, Summary: work.SummarizeQuestions(rows)})
}
