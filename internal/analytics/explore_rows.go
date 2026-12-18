package analytics

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/status"
	"github.com/nickreck/aimessage/internal/store"
	"github.com/nickreck/aimessage/internal/usage"
)

// sessionIndex finds the aimessage session behind a row.
type sessionIndex struct {
	byID       map[string]store.Session
	byProvider map[string]store.Session
	// works maps a work item's id to its title, for the work dimension.
	works map[string]string
}

func newSessionIndex(st *store.Store) (*sessionIndex, error) {
	list, err := st.AllSessions()
	if err != nil {
		return nil, err
	}
	x := &sessionIndex{byID: map[string]store.Session{}, byProvider: map[string]store.Session{}, works: map[string]string{}}
	works, err := st.ListWork(true)
	if err != nil {
		return nil, err
	}
	for _, w := range works {
		x.works[w.ID] = w.Title
	}
	for _, s := range list {
		x.byID[s.ID] = s
		if s.ProviderSession != "" {
			x.byProvider[s.ProviderSession] = s
		}
	}
	return x, nil
}

// find resolves a session id as stored in activity ("id" for a live session,
// "claude:<conversation>" for a transcript).
func (x *sessionIndex) find(id string) (store.Session, bool) {
	if s, ok := x.byID[id]; ok {
		return s, true
	}
	if i := strings.IndexByte(id, ':'); i > 0 {
		s, ok := x.byProvider[id[i+1:]]
		return s, ok
	}
	return store.Session{}, false
}

// label names a session for display: its name and a short id, or the
// conversation id for one aimessage never ran.
func (x *sessionIndex) label(id string) string {
	if s, ok := x.find(id); ok {
		return fmt.Sprintf("%s (%s)", s.Name, short(s.ID))
	}
	if id == "" {
		return ""
	}
	if i := strings.IndexByte(id, ':'); i > 0 && len(id) > i+8 {
		return id[:i+1] + id[i+1:i+9]
	}
	return id
}

// workLabel names the work item a session belongs to, "" for one that is not part of any.
func (x *sessionIndex) workLabel(s store.Session) string {
	if s.WorkID == "" {
		return ""
	}
	if title, ok := x.works[s.WorkID]; ok {
		return fmt.Sprintf("%s (%s)", title, short(s.WorkID))
	}
	return "work " + short(s.WorkID)
}

// workIDLabel names a work item by id.
func (x *sessionIndex) workIDLabel(id string) string {
	if title, ok := x.works[id]; ok {
		return fmt.Sprintf("%s (%s)", title, short(id))
	}
	return "work " + short(id)
}

// roleLabel is the session's role for the role dimension: quick, manager, worker, or ordinary.
func roleLabel(s store.Session) string {
	if s.Role == "" {
		return "ordinary"
	}
	return s.Role
}

// setWork fills the work and role dimensions from a session.
func (x *sessionIndex) setWork(r *frow, s store.Session) {
	r.d["work"] = x.workLabel(s)
	r.d["role"] = roleLabel(s)
}

func short(id string) string {
	if len(id) > 6 {
		return id[:6]
	}
	return id
}

func prLabel(n int) string {
	if n <= 0 {
		return ""
	}
	return "#" + strconv.Itoa(n)
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func categoryOf(cfg config.Config, repo string) string {
	if c, ok := cfg.TimesheetCategories[repo]; ok {
		return c
	}
	return repo
}

func buildRows(st *store.Store, cfg config.Config, prices usage.Table, dataset string, q Query) ([]frow, []string, error) {
	switch dataset {
	case "activity":
		return activityRows(st, cfg, prices, q)
	case "sessions":
		return sessionRows(st, cfg, prices, q)
	case "commits":
		return commitRows(st, q)
	case "prs":
		return prRows(st, q)
	case "git":
		return gitRows(st, q)
	case "todos":
		return todoRows(st, q)
	case "meetings":
		return meetingRows(st, cfg, q)
	case "memory":
		return memoryRows(st, q)
	case "requests":
		return requestRows(st, cfg, q)
	}
	return nil, nil, fmt.Errorf("unknown dataset %q", dataset)
}

// costOf prices tokens with the same table the budgets use.
func costOf(prices usage.Table, tool, model string, in, out, cached int64) (float64, bool) {
	micros, _, ok := prices.Price(tool, model, in, out, cached)
	return float64(micros) / 1e6, ok
}

func factRow(f store.Fact, x *sessionIndex, loc *time.Location) *frow {
	r := newRow()
	r.stamp(time.Unix(f.Bucket*60, 0).In(loc))
	r.d["repo"] = f.Repo
	r.d["branch"] = f.Branch
	r.d["agent"] = f.Tool
	r.d["model"] = f.Model
	r.d["tool_name"] = f.Kind
	r.d["effort"] = f.Effort
	r.d["entrypoint"] = f.Entry
	r.d["permission_mode"] = f.PermMode
	r.d["tier"] = f.Tier
	r.d["subagent"] = yesNo(f.Sub)
	r.d["source"] = f.Source
	r.d["session"] = x.label(f.SessionID)
	if s, ok := x.find(f.SessionID); ok {
		if r.d["branch"] == "" {
			r.d["branch"] = s.Branch
		}
		r.d["pr"] = prLabel(s.PRNumber)
		x.setWork(r, s)
	}
	return r
}

func activityRows(st *store.Store, cfg config.Config, prices usage.Table, q Query) ([]frow, []string, error) {
	x, err := newSessionIndex(st)
	if err != nil {
		return nil, nil, err
	}
	mins, err := minutes(st, q.From, q.To, q.NoHistory)
	if err != nil {
		return nil, nil, err
	}
	var facts []store.Fact
	if !q.NoHistory {
		if facts, err = st.ListFacts(q.From, q.To); err != nil {
			return nil, nil, err
		}
	}
	loc := q.From.Location()
	// The model a minute of time belongs to is the one that produced the most
	// output in it, when a transcript says.
	type slot struct {
		session string
		bucket  int64
	}
	topModel := map[slot]string{}
	topOut := map[slot]int64{}
	for _, f := range facts {
		if f.Model == "" {
			continue
		}
		id := f.SessionID
		if s, ok := x.find(id); ok {
			id = s.ID
		}
		k := slot{id, f.Bucket}
		if f.OutputTokens >= topOut[k] {
			topOut[k], topModel[k] = f.OutputTokens, f.Model
		}
	}
	var rows []frow
	for _, m := range mins {
		r := newRow()
		r.stamp(time.Unix(m.bucket*60, 0).In(loc))
		r.d["repo"], r.d["branch"], r.d["agent"] = m.repo, m.branch, m.tool
		r.d["pr"] = prLabel(m.pr)
		r.d["category"] = categoryOf(cfg, m.repo)
		r.d["session"] = x.label(m.session)
		r.d["model"] = topModel[slot{m.session, m.bucket}]
		switch {
		case !m.history:
			r.d["source"] = "live"
		case m.git:
			r.d["source"] = "git"
		default:
			r.d["source"] = m.tool
		}
		if s, ok := x.find(m.session); ok && !m.history {
			r.d["effort"] = s.Effort
		}
		if s, ok := x.find(m.session); ok {
			x.setWork(r, s)
		} else if id, ok := strings.CutPrefix(m.session, "work:"); ok && !m.history {
			// Time on a request page, attributed to the request itself.
			r.d["work"], r.d["role"] = x.workIDLabel(id), "request page"
			r.d["session"] = "Request page"
		}
		r.add("typed_sec", float64(m.typed))
		r.add("viewed_sec", float64(m.viewed))
		r.add("agent_sec", float64(m.agent))
		r.add("active_sec", float64(m.wall()))
		if m.git {
			r.add("commits", 1)
		}
		// Claude transcripts count prompts and tool calls in the fact table.
		if !(m.history && m.tool == "claude" && !q.NoHistory) {
			r.add("prompts", float64(m.prompts))
			r.add("tool_calls", float64(m.toolCalls))
		}
		rows = append(rows, *r)
	}
	pr := newPricer(st, prices)
	unpriced := pr.missing
	for _, f := range facts {
		r := factRow(f, x, loc)
		r.d["category"] = categoryOf(cfg, f.Repo)
		r.add("prompts", float64(f.Prompts))
		r.add("prompt_chars", float64(f.PromptChars))
		r.add("messages", float64(f.Messages))
		r.add("turns", float64(f.Turns))
		r.add("turn_sec", float64(f.TurnMS)/1000)
		r.add("thinking_sec", float64(f.ThinkingMS)/1000)
		r.add("tool_calls", float64(f.ToolCalls))
		r.add("tool_errors", float64(f.ToolErrors))
		r.add("tool_denied", float64(f.ToolDenied))
		r.add("api_errors", float64(f.APIErrors))
		r.add("compactions", float64(f.Compactions))
		r.add("input_tokens", float64(f.InputTokens))
		r.add("output_tokens", float64(f.OutputTokens))
		r.add("cache_read_tokens", float64(f.CacheReadTokens))
		r.add("cache_write_tokens", float64(f.CacheWriteTok))
		r.add("thinking_tokens", float64(f.ThinkingTokens))
		all := f.InputTokens + f.OutputTokens + f.CacheReadTokens + f.CacheWriteTok
		r.add("total_tokens", float64(all))
		r.add("web_searches", float64(f.WebSearches))
		r.add("web_fetches", float64(f.WebFetches))
		r.add("lines_added", float64(f.LinesAdded))
		r.add("lines_removed", float64(f.LinesRemoved))
		if c, ok := pr.fact(f); ok {
			r.add("cost", c)
		}
		rows = append(rows, *r)
	}
	// Tools with no transcript to read (grok), and Claude itself when history is
	// off, report usage as events.
	events, err := st.ListUsage("", q.From)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range events {
		if e.At.Before(q.From) || !e.At.Before(q.To) || (e.Tool == "claude" && !q.NoHistory) {
			continue
		}
		r := newRow()
		r.stamp(e.At.In(loc))
		r.d["agent"], r.d["model"], r.d["source"] = e.Tool, e.Model, "usage"
		r.d["session"] = x.label(e.SessionID)
		if s, ok := x.find(e.SessionID); ok {
			r.d["repo"], r.d["branch"] = s.Repo, s.Branch
			r.d["category"] = categoryOf(cfg, s.Repo)
			r.d["pr"] = prLabel(s.PRNumber)
		}
		var in, out, cached int64
		if e.InputTokens != nil {
			in = *e.InputTokens
		}
		if e.OutputTokens != nil {
			out = *e.OutputTokens
		}
		if e.CachedTokens != nil {
			cached = *e.CachedTokens
		}
		r.add("input_tokens", float64(in))
		r.add("output_tokens", float64(out))
		r.add("cache_read_tokens", float64(cached))
		r.add("total_tokens", float64(in+out+cached))
		switch {
		case e.CostMicros != nil:
			r.add("cost", float64(*e.CostMicros)/1e6)
		case e.InputTokens != nil:
			if c, ok := costOf(prices, e.Tool, e.Model, in, out, cached); ok {
				r.add("cost", c)
			} else {
				unpriced[e.Model] = true
			}
		}
		rows = append(rows, *r)
	}
	var notes []string
	if len(pr.used) > 0 {
		notes = append(notes, "Spend for "+strings.Join(sortedKeys(pr.used), ", ")+" uses rates worked out from Claude Code's own cost records. Add a rate to pricing.json to override.")
	}
	if len(unpriced) > 0 {
		notes = append(notes, "No price for "+strings.Join(sortedKeys(unpriced), ", ")+"; its tokens are counted but not its spend, so spend is a lower bound.")
	}
	if q.NoHistory {
		notes = append(notes, "History is off: only time AiMessage recorded live is shown, and no transcript detail.")
	}
	return rows, notes, nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// stateDurations turns a session's event log into seconds per status.
func stateDurations(s store.Session, evs []store.SessionEvent, now time.Time) (map[string]float64, time.Time) {
	out := map[string]float64{}
	status, since := "", time.Time{}
	var closedAt time.Time
	credit := func(until time.Time) {
		if status != "" && !since.IsZero() && until.After(since) {
			out[status] += until.Sub(since).Seconds()
		}
	}
	for _, e := range evs {
		switch e.Kind {
		case "created":
			status, since = e.To, e.At
		case "status", "exit":
			credit(e.At)
			status, since = e.To, e.At
		case "closed":
			credit(e.At)
			status, closedAt = "", e.At
		case "reopened":
			status, since, closedAt = "working", e.At, time.Time{}
		}
	}
	end := now
	if s.Closed {
		if closedAt.IsZero() {
			closedAt = s.StateAt
		}
		end = closedAt
	}
	credit(end)
	if closedAt.IsZero() && s.Closed {
		closedAt = s.StateAt
	}
	return out, end
}

func sessionRows(st *store.Store, cfg config.Config, prices usage.Table, q Query) ([]frow, []string, error) {
	x, err := newSessionIndex(st)
	if err != nil {
		return nil, nil, err
	}
	evs, err := st.ListSessionEvents(time.Unix(0, 0))
	if err != nil {
		return nil, nil, err
	}
	byS := map[string][]store.SessionEvent{}
	for _, e := range evs {
		byS[e.SessionID] = append(byS[e.SessionID], e)
	}
	commits, err := st.AllCommits()
	if err != nil {
		return nil, nil, err
	}
	prs, err := st.AllPRs()
	if err != nil {
		return nil, nil, err
	}
	far := time.Now().AddDate(10, 0, 0)
	facts, err := st.ListFacts(time.Unix(0, 0), far)
	if err != nil {
		return nil, nil, err
	}
	pr := newPricer(st, prices)
	perSession := map[string]*frow{}
	for _, f := range facts {
		s, ok := x.find(f.SessionID)
		if !ok {
			continue
		}
		r := perSession[s.ID]
		if r == nil {
			r = newRow()
			perSession[s.ID] = r
		}
		r.add("prompts", float64(f.Prompts))
		r.add("tool_calls", float64(f.ToolCalls))
		r.add("lines_added", float64(f.LinesAdded))
		all := f.InputTokens + f.OutputTokens + f.CacheReadTokens + f.CacheWriteTok
		r.add("total_tokens", float64(all))
		if c, ok := pr.fact(f); ok {
			r.add("cost", c)
		}
	}
	now := time.Now()
	loc := q.From.Location()
	var rows []frow
	for _, s := range x.byID {
		if s.StartedAt.Before(q.From) || !s.StartedAt.Before(q.To) {
			continue
		}
		r := newRow()
		r.stamp(s.StartedAt.In(loc))
		r.d["repo"], r.d["branch"], r.d["agent"], r.d["model"], r.d["effort"] = s.Repo, s.Branch, s.Tool, s.Model, s.Effort
		r.d["session"] = fmt.Sprintf("%s (%s)", s.Name, short(s.ID))
		x.setWork(r, s)
		r.d["status"] = s.Status
		r.d["state"] = map[bool]string{true: "closed", false: "open"}[s.Closed]
		r.d["pr_state"] = s.PRState
		r.add("sessions", 1)
		secs, end := stateDurations(s, byS[s.ID], now)
		r.add("working_sec", secs["working"])
		r.add("waiting_sec", secs["waiting"])
		r.add("approval_sec", secs["approval"])
		r.add("lifetime_sec", end.Sub(s.StartedAt).Seconds())
		for _, e := range byS[s.ID] {
			switch e.Kind {
			case "prompt":
				r.add("prompts_sent", 1)
			case "fallback":
				r.add("fallbacks", 1)
			}
		}
		if f := perSession[s.ID]; f != nil {
			for k, v := range f.m {
				r.add(k, v)
			}
		}
		for _, c := range commits[s.ID] {
			r.add("commits", 1)
			r.add("additions", float64(c.Additions))
			r.add("deletions", float64(c.Deletions))
		}
		hasPR := s.PRNumber > 0 || len(prs[s.ID]) > 0
		r.d["has_pr"] = yesNo(hasPR)
		for _, p := range prs[s.ID] {
			r.add("prs", 1)
			if status.ParsePRState(p.State) == status.PRMerged {
				r.add("prs_merged", 1)
			}
			r.add("pr_comments", float64(len(p.Comments)))
			if p.CI == "failing" {
				r.add("ci_failing", 1)
			}
		}
		rows = append(rows, *r)
	}
	notes := []string{}
	if len(evs) == 0 {
		notes = append(notes, "No session events recorded yet; waiting and working times fill in as sessions run.")
	}
	return rows, notes, nil
}

func commitRows(st *store.Store, q Query) ([]frow, []string, error) {
	x, err := newSessionIndex(st)
	if err != nil {
		return nil, nil, err
	}
	all, err := st.AllCommits()
	if err != nil {
		return nil, nil, err
	}
	loc := q.From.Location()
	var rows []frow
	for id, list := range all {
		s, known := x.byID[id]
		for _, c := range list {
			if c.At.Before(q.From) || !c.At.Before(q.To) {
				continue
			}
			r := newRow()
			r.stamp(c.At.In(loc))
			if known {
				r.d["repo"], r.d["branch"], r.d["agent"] = s.Repo, s.Branch, s.Tool
				r.d["session"] = fmt.Sprintf("%s (%s)", s.Name, short(s.ID))
			}
			r.d["author"] = c.Author
			r.add("commits", 1)
			r.add("additions", float64(c.Additions))
			r.add("deletions", float64(c.Deletions))
			r.add("files", float64(c.Files))
			rows = append(rows, *r)
		}
	}
	return rows, nil, nil
}

func prRows(st *store.Store, q Query) ([]frow, []string, error) {
	x, err := newSessionIndex(st)
	if err != nil {
		return nil, nil, err
	}
	all, err := st.AllPRs()
	if err != nil {
		return nil, nil, err
	}
	loc := q.From.Location()
	var rows []frow
	for id, list := range all {
		s, known := x.byID[id]
		for _, p := range list {
			at := p.CreatedAt
			if at.IsZero() {
				at = p.UpdatedAt
			}
			if at.Before(q.From) || !at.Before(q.To) {
				continue
			}
			r := newRow()
			r.stamp(at.In(loc))
			if known {
				r.d["repo"], r.d["agent"] = s.Repo, s.Tool
				r.d["session"] = fmt.Sprintf("%s (%s)", s.Name, short(s.ID))
			}
			r.d["state"], r.d["review"], r.d["ci"], r.d["author"], r.d["base"] = p.State, p.Review, p.CI, p.Author, p.Base
			r.d["draft"] = yesNo(p.Draft)
			r.d["labels"] = strings.Join(p.Labels, ", ")
			r.add("prs", 1)
			switch status.ParsePRState(p.State) {
			case status.PRMerged:
				r.add("merged", 1)
				if !p.MergedAt.IsZero() && !p.CreatedAt.IsZero() {
					r.add("time_to_merge_sec", p.MergedAt.Sub(p.CreatedAt).Seconds())
				}
			case status.PRClosed:
				r.add("closed_unmerged", 1)
			case status.PROpen:
				r.add("open", 1)
			}
			r.add("additions", float64(p.Additions))
			r.add("deletions", float64(p.Deletions))
			r.add("changed_files", float64(p.ChangedFiles))
			r.add("commits", float64(p.CommitCount))
			r.add("comments", float64(len(p.Comments)))
			for _, c := range p.Comments {
				if c.Kind == "inline" {
					r.add("inline_comments", 1)
				}
			}
			if p.CI == "failing" {
				r.add("ci_failing", 1)
			}
			for _, c := range p.Checks {
				if c.State == "failing" {
					r.add("failing_checks", 1)
				}
			}
			rows = append(rows, *r)
		}
	}
	return rows, nil, nil
}

func todoRows(st *store.Store, q Query) ([]frow, []string, error) {
	list, err := st.ListTodos("")
	if err != nil {
		return nil, nil, err
	}
	loc := q.From.Location()
	var rows []frow
	for _, t := range list {
		if t.CreatedAt.Before(q.From) || !t.CreatedAt.Before(q.To) {
			continue
		}
		r := newRow()
		r.stamp(t.CreatedAt.In(loc))
		r.d["repo"] = t.Repo
		r.d["priority"] = strconv.Itoa(t.Priority)
		r.d["state"] = map[bool]string{true: "done", false: "open"}[t.Done]
		r.d["has_session"] = yesNo(t.SessionID != "")
		if len(t.Tags) > 0 {
			r.d["tag"] = strings.Join(t.Tags, ", ")
		}
		r.add("todos", 1)
		if t.Done {
			r.add("done", 1)
			if !t.DoneAt.IsZero() {
				r.add("cycle_sec", t.DoneAt.Sub(t.CreatedAt).Seconds())
			}
		} else {
			r.add("open", 1)
		}
		rows = append(rows, *r)
	}
	return rows, nil, nil
}

func meetingRows(st *store.Store, cfg config.Config, q Query) ([]frow, []string, error) {
	list, err := st.ListMeetings()
	if err != nil {
		return nil, nil, err
	}
	loc := q.From.Location()
	var rows []frow
	for _, m := range list {
		start, end := m.Start, m.End
		if end.Before(q.From) || !start.Before(q.To) {
			continue
		}
		if start.Before(q.From) {
			start = q.From
		}
		if end.After(q.To) {
			end = q.To
		}
		r := newRow()
		r.stamp(start.In(loc))
		r.d["repo"], r.d["title"] = m.Repo, m.Title
		r.d["kind"] = m.Kind
		if r.d["kind"] == "" {
			r.d["kind"] = "meeting"
		}
		r.d["category"] = meetingCategory(m, cfg.TimesheetCategories)
		r.add("meetings", 1)
		r.add("meeting_sec", end.Sub(start).Seconds())
		rows = append(rows, *r)
	}
	return rows, nil, nil
}

// memoryRows turns each memory lookup into a row. A recall by a hook and a
// search by the agent both count as a lookup; saves are counted apart.
func memoryRows(st *store.Store, q Query) ([]frow, []string, error) {
	list, err := st.ListMemoryEvents(q.From, q.To)
	if err != nil {
		return nil, nil, err
	}
	x, err := newSessionIndex(st)
	if err != nil {
		return nil, nil, err
	}
	loc := q.From.Location()
	rows := make([]frow, 0, len(list))
	for _, e := range list {
		r := newRow()
		r.stamp(e.At.In(loc))
		r.d["repo"], r.d["kind"], r.d["event"], r.d["query"] = e.Repo, e.Kind, e.Event, e.Query
		r.d["source"] = map[string]string{"hook": "hook", "mcp": "agent"}[e.Source]
		r.d["session"] = x.label(e.SessionID)
		if _, ok := x.find(e.SessionID); !ok {
			if s, ok := x.byProvider[e.SessionID]; ok {
				r.d["session"] = x.label(s.ID)
			}
		}
		r.add("events", 1)
		switch e.Kind {
		case "recall":
			r.add("recalls", 1)
			r.add("injected_tokens", float64(e.Chars)/4)
		case "search", "context":
			r.add("searches", 1)
			r.add("injected_tokens", float64(e.Chars)/4)
		case "explore":
			r.add("explores", 1)
		case "record":
			r.add("records", 1)
		}
		if e.Kind == "recall" || e.Kind == "search" || e.Kind == "context" {
			r.d["result"] = yesNo(e.Hits > 0)
			if e.Hits == 0 {
				r.add("empty", 1)
			}
			r.add("hits", float64(e.Hits))
		}
		rows = append(rows, *r)
	}
	return rows, nil, nil
}
