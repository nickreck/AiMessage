package cloud

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"

	"github.com/nickreck/guild/internal/cloud/wire"
)

// Page sizes of GET /v1/repos/{o}/{r}/records.
const (
	defaultPage = 200
	maxPage     = 500
)

func (s *Server) putRecord(w http.ResponseWriter, r *http.Request) error {
	c, slug, err := s.inRepo(r, needPush)
	if err != nil {
		return err
	}
	kind, recordID := r.PathValue("kind"), r.PathValue("id")
	if !wire.IsRecordKind(kind) {
		return fail(http.StatusBadRequest, wire.CodeBadRequest, "unknown record kind %q", kind)
	}
	if err := wire.CheckID(recordID); err != nil {
		return badRequest(err)
	}
	var in wire.RecordPut
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Version <= 0 {
		return fail(http.StatusBadRequest, wire.CodeBadRequest, "version must be positive")
	}
	// A deleted record keeps no body: a session made private leaves nothing behind.
	body := []byte("null")
	if !in.Deleted {
		body = bytes.TrimSpace(in.Body)
		if len(body) == 0 || body[0] != '{' {
			return fail(http.StatusBadRequest, wire.CodeBadRequest, "body must be a JSON object")
		}
	}
	if _, err := s.ownMachine(r.Context(), c, in.MachineID); err != nil {
		return err
	}
	now := s.now()
	rec, written, err := s.store.putRecord(r.Context(), slug, wire.Record{
		Kind: kind, ID: recordID, MachineID: in.MachineID, Login: c.Login,
		Version: in.Version, Deleted: in.Deleted, Body: body,
	}, now)
	switch {
	case errors.Is(err, errNotOwner):
		return fail(http.StatusConflict, wire.CodeNotOwner, "%v", err)
	case err != nil:
		return err
	}
	if written {
		s.hub.notify(slug)
	}
	s.touch(r.Context(), in.MachineID, now)
	writeJSON(w, http.StatusOK, rec)
	return nil
}

func (s *Server) records(w http.ResponseWriter, r *http.Request) error {
	_, slug, err := s.inRepo(r, needPull)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	after, err := queryInt(q.Get("after"), 0, 0, math.MaxInt64)
	if err != nil {
		return badRequest(fmt.Errorf("after: %w", err))
	}
	limit := defaultPage
	if v := q.Get("limit"); v != "" {
		// Parsed straight to int and bounded here, so there is no
		// narrowing conversion for a large value to overflow.
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxPage {
			return badRequest(fmt.Errorf("limit: %q is not a number from 1 to %d", v, maxPage))
		}
		limit = n
	}
	recs, err := s.store.recordsAfter(r.Context(), slug, after, limit)
	if err != nil {
		return err
	}
	page := wire.RecordPage{Records: recs, Next: after}
	if len(recs) > 0 {
		page.Next = recs[len(recs)-1].Seq
	}
	writeJSON(w, http.StatusOK, page)
	return nil
}

// queryInt parses a query value in [min, max], def when it is empty.
func queryInt(v string, def, min, max int64) (int64, error) {
	if v == "" {
		return def, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < min || n > max {
		return 0, fmt.Errorf("%q is not a number from %d to %d", v, min, max)
	}
	return n, nil
}
