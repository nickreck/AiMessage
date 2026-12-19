package daemon

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nickreck/aimessage/internal/analytics"
	"github.com/nickreck/aimessage/internal/paths"
	"github.com/nickreck/aimessage/internal/usage"
)

// Paging of GET /v1/work/events: the default and the largest page.
const (
	jobEventsDefaultLimit = 1000
	jobEventsMaxLimit     = 5000
)

// JobEventsReply is GET /v1/work/events and GET /v1/work/{id}/events: the job event stream
// (schema in docs/analytics.md). NextCursor is empty on the last page and on a single job's stream.
type JobEventsReply struct {
	Events     []analytics.JobEvent `json:"events"`
	NextCursor string               `json:"next_cursor"`
}

// JobSummariesReply is GET /v1/work/summaries: one row per job, oldest first.
type JobSummariesReply struct {
	Summaries []analytics.JobSummary `json:"summaries"`
}

// parseSince reads a since value: empty (no limit), RFC3339, or a duration back from now such as
// 90m, 12h or 30d.
func parseSince(v string, now time.Time) (time.Time, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	if n, ok := strings.CutSuffix(v, "d"); ok {
		if days, err := strconv.Atoi(n); err == nil && days >= 0 {
			return now.AddDate(0, 0, -days), nil
		}
	}
	if d, err := time.ParseDuration(v); err == nil && d >= 0 {
		return now.Add(-d), nil
	}
	return time.Time{}, fmt.Errorf("since must be RFC3339 or a duration such as 30d")
}

// jobCursor is where a page stopped: the millisecond and id of the last event it returned.
type jobCursor struct {
	atMS int64
	id   string
}

func parseJobCursor(v string) (jobCursor, error) {
	ms, id, ok := strings.Cut(v, ":")
	n, err := strconv.ParseInt(ms, 10, 64)
	if !ok || err != nil || n < 0 || id == "" {
		return jobCursor{}, fmt.Errorf("cursor must be the next_cursor of an earlier page")
	}
	return jobCursor{atMS: n, id: id}, nil
}

func eventMS(e analytics.JobEvent) int64 {
	t, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

// afterCursor drops what an earlier page already returned: events before the cursor's
// millisecond, and at that millisecond everything up to and including the cursor's event (every
// event of that millisecond when the id is gone).
func afterCursor(evs []analytics.JobEvent, c jobCursor) []analytics.JobEvent {
	start, found := 0, false
	for i, e := range evs {
		ms := eventMS(e)
		if ms < c.atMS {
			start = i + 1
			continue
		}
		if ms > c.atMS {
			break
		}
		if e.ID == c.id {
			start, found = i+1, true
			break
		}
	}
	if !found {
		start = 0
		for start < len(evs) && eventMS(evs[start]) <= c.atMS {
			start++
		}
	}
	return evs[start:]
}

func (s *Server) jobEventsFor(w http.ResponseWriter, workID string, since time.Time, text bool) ([]analytics.JobEvent, bool) {
	prices, _ := usage.LoadTable(paths.Pricing())
	evs, err := analytics.JobEvents(s.store, prices, workID, since, text)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return nil, false
	}
	if evs == nil {
		evs = []analytics.JobEvent{}
	}
	return evs, true
}

// allJobEvents is GET /v1/work/events?since=&limit=&cursor=&text=1: every job's events, a page at a time.
func (s *Server) allJobEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	since, err := parseSince(q.Get("since"), time.Now())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	limit := jobEventsDefaultLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > jobEventsMaxLimit {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("limit must be 1 to %d", jobEventsMaxLimit))
			return
		}
		limit = n
	}
	var cur *jobCursor
	if v := q.Get("cursor"); v != "" {
		c, err := parseJobCursor(v)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		cur = &c
		if from := time.UnixMilli(c.atMS); from.After(since) {
			since = from
		}
	}
	evs, ok := s.jobEventsFor(w, "", since, q.Get("text") == "1")
	if !ok {
		return
	}
	if cur != nil {
		evs = afterCursor(evs, *cur)
	}
	reply := JobEventsReply{Events: evs}
	if len(evs) >= limit {
		reply.Events = evs[:limit]
		last := reply.Events[limit-1]
		reply.NextCursor = fmt.Sprintf("%d:%s", eventMS(last), last.ID)
	}
	writeJSON(w, http.StatusOK, reply)
}

// workJobEvents is GET /v1/work/{id}/events?text=1: one job's whole stream.
func (s *Server) workJobEvents(w http.ResponseWriter, r *http.Request) {
	wk, ok := s.getWorkOr404(w, r)
	if !ok {
		return
	}
	evs, ok := s.jobEventsFor(w, wk.ID, time.Time{}, r.URL.Query().Get("text") == "1")
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, JobEventsReply{Events: evs})
}

// jobSummaries is GET /v1/work/summaries?since=: one row per job.
func (s *Server) jobSummaries(w http.ResponseWriter, r *http.Request) {
	since, err := parseSince(r.URL.Query().Get("since"), time.Now())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	prices, _ := usage.LoadTable(paths.Pricing())
	rows, err := analytics.JobSummaries(s.store, prices, since)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if rows == nil {
		rows = []analytics.JobSummary{}
	}
	writeJSON(w, http.StatusOK, JobSummariesReply{Summaries: rows})
}
