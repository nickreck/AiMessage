package analytics

import (
	"fmt"
	"sort"
	"time"

	"github.com/nickreck/aimessage/internal/pricing"
	"github.com/nickreck/aimessage/internal/store"
	"github.com/nickreck/aimessage/internal/usage"
)

// JobEventSchemaVersion is the version of JobEvent. Fields are only ever added within a version;
// removing or renaming one means a new version.
const JobEventSchemaVersion = 1

// Ledger kinds the job events read. They mirror the work package's strings (analytics must not
// import internal/work); the stage constants in stages.go cover the rest.
const (
	kindConsult          = "consult"
	kindConsultAnswer    = "consult_answer"
	kindConsultHeld      = "consult_held"
	kindDirective        = "directive"
	kindPieceEscalated   = "piece_escalated"
	kindSessionStarted   = "session_started"
	kindSessionRelaunch  = "session_relaunched"
	kindReviewStarted    = "review_started"
	roleWorker           = "worker"
	roleManager          = "manager"
	roleReviewer         = "reviewer"
	roleSystem           = "system"
	roleOwner            = "owner"
	sessionStatusWorking = "working"
	kindToolCall         = "tool_call"
)

// JobEvent is one step of a job's life: a ledger entry, a session event, a work tool call or a
// usage row of one of its sessions. Numbers and strings that do not apply are zero or empty
// (and ok is null outside tool calls). Durations are on the closing event of each pair (see
// docs/analytics.md, "Job events").
type JobEvent struct {
	SchemaVersion    int            `json:"schema_version"`
	ID               string         `json:"id"`
	WorkID           string         `json:"work_id"`
	At               string         `json:"at"`
	Kind             string         `json:"kind"`
	Source           string         `json:"source"`
	ActorRole        string         `json:"actor_role"`
	SessionID        string         `json:"session_id"`
	PieceID          string         `json:"piece_id"`
	PlanVersion      int            `json:"plan_version"`
	Round            int            `json:"round"`
	Model            string         `json:"model"`
	Effort           string         `json:"effort"`
	DurationMS       int64          `json:"duration_ms"`
	CostMicros       int64          `json:"cost_micros"`
	InputTokens      int64          `json:"input_tokens"`
	OutputTokens     int64          `json:"output_tokens"`
	CacheReadTokens  int64          `json:"cache_read_tokens"`
	CacheWriteTokens int64          `json:"cache_write_tokens"`
	OK               *bool          `json:"ok"`
	Title            string         `json:"title"`
	Body             string         `json:"body"`
	Attrs            map[string]any `json:"attrs"`
}

// rawEvent is a JobEvent with the time it happened and the keys that order it.
type rawEvent struct {
	at   time.Time
	rank int
	seq  int64
	ev   JobEvent
}

// Sources of job events, in the order events at the same instant are listed.
const (
	sourceLedger = iota
	sourceSession
	sourceToolCall
	sourceUsage
)

var sourceNames = [...]string{"ledger", "session", "tool_call", "usage"}

// sessionInfo is what a job knows about one of its sessions: the ledger's session_started,
// piece_started and review_started entries first, the sessions row for what they do not say.
type sessionInfo struct {
	role, model, effort, tool string
}

// jobSet is what the job readers load once for any number of jobs.
type jobSet struct {
	st       *store.Store
	prices   usage.Table
	cat      *pricing.Catalog
	sessions map[string]store.Session
	byWork   map[string][]store.Session
	events   map[string][]store.SessionEvent
	usage    map[string][]store.Usage
	calls    map[string][]store.WorkToolCall
}

// loadJobSet reads the sessions, session events, usage and tool calls of the job (every job when
// workID is empty). Sessions deleted since are still found through the ledger and the usage.
func loadJobSet(st *store.Store, prices usage.Table, workID string) (*jobSet, error) {
	list, err := st.AllSessions()
	if err != nil {
		return nil, err
	}
	set := &jobSet{st: st, prices: prices, cat: pricing.MustDefault(), sessions: map[string]store.Session{},
		byWork: map[string][]store.Session{}, events: map[string][]store.SessionEvent{}, usage: map[string][]store.Usage{},
		calls: map[string][]store.WorkToolCall{}}
	for _, s := range list {
		set.sessions[s.ID] = s
		if s.WorkID != "" {
			set.byWork[s.WorkID] = append(set.byWork[s.WorkID], s)
		}
	}
	evs, err := st.ListSessionEvents(time.Unix(0, 0))
	if err != nil {
		return nil, err
	}
	for _, e := range evs {
		set.events[e.SessionID] = append(set.events[e.SessionID], e)
	}
	us, err := st.ListUsage("", time.Unix(0, 0))
	if err != nil {
		return nil, err
	}
	for _, u := range us {
		set.usage[u.SessionID] = append(set.usage[u.SessionID], u)
	}
	calls, err := st.ListToolCalls(workID, time.Time{})
	if err != nil {
		return nil, err
	}
	for _, c := range calls {
		set.calls[c.WorkID] = append(set.calls[c.WorkID], c)
	}
	return set, nil
}

// job is one work item with everything its events are made of.
type job struct {
	w        store.Work
	entries  []store.WorkEntry
	sessions []string // every session of the job, in the order they first appear
	info     map[string]*sessionInfo
	calls    []store.WorkToolCall
}

// readJob collects a work item's ledger, sessions and tool calls, and resolves each session's role,
// model and effort.
func (set *jobSet) readJob(w store.Work) (*job, error) {
	entries, err := set.st.ListEntries(w.ID, 0, 0)
	if err != nil {
		return nil, err
	}
	j := &job{w: w, entries: entries, info: map[string]*sessionInfo{}}
	seen := map[string]bool{}
	add := func(id string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		j.sessions = append(j.sessions, id)
		j.info[id] = &sessionInfo{}
	}
	// Sessions the ledger names, then the ones the sessions table ties to the job.
	for _, e := range entries {
		add(dataString(e.Data, "session"))
	}
	add(w.ManagerSession)
	add(w.WorkerSession)
	for _, s := range set.byWork[w.ID] {
		add(s.ID)
	}
	for _, e := range entries {
		id := dataString(e.Data, "session")
		in := j.info[id]
		if in == nil {
			continue
		}
		switch e.Kind {
		case kindSessionStarted:
			fill(&in.role, dataString(e.Data, "role"))
			fill(&in.model, dataString(e.Data, "model"))
			fill(&in.effort, dataString(e.Data, "effort"))
			fill(&in.tool, dataString(e.Data, "tool"))
		case kindPieceStarted:
			fill(&in.role, roleWorker)
			fill(&in.model, dataString(e.Data, "model"))
			fill(&in.effort, dataString(e.Data, "effort"))
		case kindReviewStarted:
			fill(&in.role, roleReviewer)
			fill(&in.model, dataString(e.Data, "model"))
			fill(&in.effort, dataString(e.Data, "effort"))
		}
	}
	for _, id := range j.sessions {
		in := j.info[id]
		if s, ok := set.sessions[id]; ok {
			fill(&in.role, s.Role)
			fill(&in.model, s.Model)
			fill(&in.effort, s.Effort)
			fill(&in.tool, s.Tool)
		}
		switch id {
		case w.ManagerSession:
			fill(&in.role, roleManager)
		case w.WorkerSession:
			fill(&in.role, roleWorker)
		}
	}
	j.calls = set.calls[w.ID]
	return j, nil
}

func fill(dst *string, v string) {
	if *dst == "" {
		*dst = v
	}
}

func dataString(d map[string]any, key string) string {
	s, _ := d[key].(string)
	return s
}

// dataInt reads an integer the ledger stored as a JSON number.
func dataInt(d map[string]any, key string) int {
	switch n := d[key].(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}

// normRole maps a ledger role to the actor_role vocabulary.
func normRole(r string) string {
	switch r {
	case roleOwner, roleManager, roleWorker, roleReviewer:
		return r
	}
	return roleSystem
}

// roleOf is who a session's events are attributed to.
func (j *job) roleOf(session string) string {
	if in := j.info[session]; in != nil && in.role != "" {
		return in.role
	}
	return roleSystem
}

// stamp formats a time for the schema: RFC 3339 with milliseconds, UTC.
func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// events builds the job's events in time order, with durations on the closing event of each pair.
func (set *jobSet) jobEvents(j *job, includeText bool) []rawEvent {
	var out []rawEvent
	add := func(src int, seq int64, at time.Time, ev JobEvent) int {
		ev.SchemaVersion, ev.WorkID, ev.At = JobEventSchemaVersion, j.w.ID, stamp(at)
		if ev.Model == "" || ev.Effort == "" {
			if in := j.info[ev.SessionID]; in != nil {
				fill(&ev.Model, in.model)
				fill(&ev.Effort, in.effort)
			}
		}
		out = append(out, rawEvent{at: at, rank: src, seq: seq, ev: ev})
		return len(out) - 1
	}

	// Ledger entries. Pairs and durations are read here, in ledger order.
	byID := map[int64]store.WorkEntry{}
	openReview := map[reviewID]time.Time{}
	openPiece := map[string]time.Time{}
	prevPhaseAt := j.w.CreatedAt
	for _, e := range j.entries {
		byID[e.ID] = e
		session := dataString(e.Data, "session")
		ev := JobEvent{
			ID: fmt.Sprintf("ledger:%d", e.ID), Kind: e.Kind, Source: sourceNames[sourceLedger],
			ActorRole: normRole(e.FromRole), SessionID: session, PieceID: dataString(e.Data, "piece"),
			PlanVersion: dataInt(e.Data, "plan_version"), Round: dataInt(e.Data, "round"),
			Model: dataString(e.Data, "model"), Effort: dataString(e.Data, "effort"),
			Title: e.Title, Attrs: copyAttrs(e.Data),
		}
		if ev.PlanVersion == 0 {
			ev.PlanVersion = dataInt(e.Data, "version")
		}
		if includeText {
			ev.Body = e.Body
		}
		if e.FromRole == roleSystem && session != "" {
			// A system entry about a session (its start, its relaunch) belongs to that session's role.
			if r := dataString(e.Data, "role"); r != "" {
				ev.ActorRole = normRole(r)
			} else if in := j.info[session]; in != nil && in.role != "" {
				ev.ActorRole = normRole(in.role)
			}
		}
		if ev.Model == "" && session == "" {
			ev.Model = dataString(e.Data, "model")
		}
		idx := add(sourceLedger, e.ID, e.At, ev)

		switch e.Kind {
		case kindOwnerAnswer, kindApproval, kindConsultAnswer:
			// The answer closes the question, approval request or consult it replies to.
			if q, ok := byID[e.ReplyTo]; ok && pairOpens(q.Kind, e.Kind) {
				setDuration(out, idx, e.At.Sub(q.At))
			}
		case kindReviewRequested:
			openReview[reviewKey(e)] = e.At
		case kindReview:
			k := reviewKey(e)
			if at, ok := openReview[k]; ok {
				setDuration(out, idx, e.At.Sub(at))
				delete(openReview, k)
			}
		case kindPieceStarted:
			openPiece[dataString(e.Data, "piece")] = e.At
		case kindPieceDone, kindPieceFailed:
			p := dataString(e.Data, "piece")
			if at, ok := openPiece[p]; ok {
				setDuration(out, idx, e.At.Sub(at))
				delete(openPiece, p)
			}
		case kindPhase:
			if to := dataString(e.Data, "to"); to != "" {
				setDuration(out, idx, e.At.Sub(prevPhaseAt))
				prevPhaseAt = e.At
				out[idx].ev.Attrs["from"] = dataString(e.Data, "from")
			}
		}
	}

	// Session events. A turn is a prompt and the next status that is not "working".
	for _, sid := range j.sessions {
		pending := time.Time{}
		hasPending := false
		for n, e := range set.events[sid] {
			ev := JobEvent{
				ID: fmt.Sprintf("session:%s:%d", sid, n+1), Kind: "session." + e.Kind, Source: sourceNames[sourceSession],
				ActorRole: j.roleOf(sid), SessionID: sid, Title: sessionTitle(e),
				Attrs: map[string]any{},
			}
			if e.From != "" {
				ev.Attrs["from"] = e.From
			}
			if e.To != "" {
				ev.Attrs["to"] = e.To
			}
			if e.Detail != "" {
				ev.Attrs["detail"] = e.Detail
			}
			idx := add(sourceSession, int64(n+1), e.At, ev)
			switch e.Kind {
			case "prompt":
				pending, hasPending = e.At, true
			case "status":
				if hasPending && e.To != sessionStatusWorking {
					setDuration(out, idx, e.At.Sub(pending))
					hasPending = false
				}
			}
		}
	}

	// Work tool calls: each its own event, with its own duration.
	for _, c := range j.calls {
		ok := c.OK
		ev := JobEvent{
			ID: fmt.Sprintf("tool:%d", c.ID), Kind: kindToolCall, Source: sourceNames[sourceToolCall],
			ActorRole: normRole(c.Role), SessionID: c.SessionID, PieceID: c.PieceID,
			DurationMS: c.DurationMS, OK: &ok, Title: c.Name,
			Attrs: map[string]any{"name": c.Name, "args_bytes": c.ArgsBytes},
		}
		if c.Error != "" {
			ev.Attrs["error"] = c.Error
		}
		add(sourceToolCall, c.ID, c.At, ev)
	}

	// Usage rows of the job's sessions, priced once each.
	for _, sid := range j.sessions {
		for n, u := range set.usage[sid] {
			micros, how := set.usageCost(u)
			ev := JobEvent{
				ID: "usage:" + usageKey(u, sid, n), Kind: "usage", Source: sourceNames[sourceUsage],
				ActorRole: j.roleOf(sid), SessionID: sid, Model: u.Model, CostMicros: micros,
				Title: u.Model, Attrs: map[string]any{"tool": u.Tool, "scope": u.Scope, "cost_source": how},
			}
			if u.InputTokens != nil {
				ev.InputTokens = *u.InputTokens
			}
			if u.OutputTokens != nil {
				ev.OutputTokens = *u.OutputTokens
			}
			ev.CacheReadTokens, ev.CacheWriteTokens = cacheTokens(u)
			add(sourceUsage, int64(n+1), u.At, ev)
		}
	}
	return out
}

// pairOpens reports whether an opening ledger kind is closed by the answer kind.
func pairOpens(open, answer string) bool {
	switch answer {
	case kindOwnerAnswer:
		return open == kindOwnerQuestion
	case kindApproval:
		return open == kindApprovalRequest
	case kindConsultAnswer:
		return open == kindConsult
	}
	return false
}

func setDuration(out []rawEvent, idx int, d time.Duration) {
	if d < 0 {
		d = 0
	}
	out[idx].ev.DurationMS = d.Milliseconds()
}

func sessionTitle(e store.SessionEvent) string {
	switch e.Kind {
	case "status":
		return "status " + e.From + " to " + e.To
	case "prompt":
		return "prompt sent"
	}
	return e.Kind
}

func copyAttrs(d map[string]any) map[string]any {
	out := make(map[string]any, len(d))
	for k, v := range d {
		out[k] = v
	}
	return out
}

// usageKey is a stable id for a usage row: its dedupe key when it has one.
func usageKey(u store.Usage, sid string, n int) string {
	if u.DedupeKey != "" {
		return u.DedupeKey
	}
	return fmt.Sprintf("%s:%d", sid, n+1)
}

// cacheTokens splits a usage row's cache figures into reads and writes. A row that only has the
// combined cached figure reports it as reads.
func cacheTokens(u store.Usage) (read, write int64) {
	if u.CacheReadTokens != nil {
		read = *u.CacheReadTokens
	} else if u.CachedTokens != nil {
		read = *u.CachedTokens
	}
	if u.Cache5mTokens != nil {
		write += *u.Cache5mTokens
	}
	if u.Cache1hTokens != nil {
		write += *u.Cache1hTokens
	}
	return read, write
}

// usageCost prices a usage row the way the activity and cost reports do: the stored cost, else the
// price table, else the built-in catalog. how says which one it was (empty when none priced it).
func (set *jobSet) usageCost(u store.Usage) (micros int64, how string) {
	if u.CostMicros != nil {
		return *u.CostMicros, "stored"
	}
	if u.InputTokens == nil {
		return 0, ""
	}
	var in, out, cached int64
	in = *u.InputTokens
	if u.OutputTokens != nil {
		out = *u.OutputTokens
	}
	if u.CachedTokens != nil {
		cached = *u.CachedTokens
	}
	if m, _, ok := set.prices.Price(u.Tool, u.Model, in, out, cached); ok {
		return m, "price_table"
	}
	if m, ok, _ := priceRow(set.cat, u); ok {
		return m, "catalog"
	}
	return 0, ""
}

// rawJobEvents builds the events of the jobs in set (one job when workID is set), filtered to
// those at or after since, ordered by time, then by source and id.
func rawJobEvents(st *store.Store, prices usage.Table, workID string, since time.Time, includeText bool) ([]rawEvent, map[string]store.Work, error) {
	set, err := loadJobSet(st, prices, workID)
	if err != nil {
		return nil, nil, err
	}
	var works []store.Work
	if workID != "" {
		w, err := st.GetWork(workID)
		if err != nil {
			return nil, nil, err
		}
		works = []store.Work{w}
	} else if works, err = st.ListWork(true); err != nil {
		return nil, nil, err
	}
	titles := map[string]store.Work{}
	var out []rawEvent
	for _, w := range works {
		titles[w.ID] = w
		j, err := set.readJob(w)
		if err != nil {
			return nil, nil, err
		}
		for _, r := range set.jobEvents(j, includeText) {
			if !since.IsZero() && r.at.Before(since) {
				continue
			}
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(a, b int) bool {
		x, y := out[a], out[b]
		if !x.at.Equal(y.at) {
			return x.at.Before(y.at)
		}
		if x.rank != y.rank {
			return x.rank < y.rank
		}
		if x.seq != y.seq {
			return x.seq < y.seq
		}
		return x.ev.WorkID < y.ev.WorkID
	})
	return out, titles, nil
}

// JobEvents returns the events of one job (every job when workID is empty), ordered by time. since
// keeps the events at or after it (zero keeps all); durations always come from the whole history.
// includeText adds each ledger entry's body. An unknown workID is store.ErrNoWork.
func JobEvents(st *store.Store, prices usage.Table, workID string, since time.Time, includeText bool) ([]JobEvent, error) {
	raw, _, err := rawJobEvents(st, prices, workID, since, includeText)
	if err != nil {
		return nil, err
	}
	out := make([]JobEvent, 0, len(raw))
	for _, r := range raw {
		out = append(out, r.ev)
	}
	return out, nil
}
