package daemon

import "net/http"

// WorkChatReadRequest is POST /v1/work/{id}/chat/read: the owner has read the chat up to this
// ledger entry id. It only moves the marker forward.
type WorkChatReadRequest struct {
	UpTo int64 `json:"up_to"`
}

func (s *Server) workChat(w http.ResponseWriter, r *http.Request) {
	wk, ok := s.getWorkOr404(w, r)
	if !ok {
		return
	}
	view, err := s.workSvc().Chat(wk.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) workChatRead(w http.ResponseWriter, r *http.Request) {
	wk, ok := s.getWorkOr404(w, r)
	if !ok {
		return
	}
	var req WorkChatReadRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	view, err := s.workSvc().MarkChatRead(wk.ID, req.UpTo)
	if err != nil {
		workErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}
