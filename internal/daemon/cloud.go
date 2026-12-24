package daemon

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nickreck/guild/cloudapi/wire"
	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/ship"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/usage"
	"github.com/nickreck/guild/internal/work"
)

// cloudLocal is the daemon as the cloud sync agent sees it: the records of a synced repo and the
// commands teammates send to them.
type cloudLocal struct {
	s *Server
	// conversation reads a session's chat as it is now (its thread, the permissions it waits on,
	// its context and permission mode); nil means the session manager's (see liveConversation).
	conversation func(session string) chat.Snapshot
}

// cloudClosedKept is how many closed commissions, and how many closed errands, of a repo stay
// published, the newest first, so the phone's Earlier can show them.
const cloudClosedKept = 50

// Snapshots are the repo's commissions, its sessions (errands and the sessions of commissions)
// with their chats and the permissions they wait on, and its todos. Open items are all sent, and
// of the closed ones the cloudClosedKept newest commissions and errands. A private session is
// left out, chat and all.
func (l cloudLocal) Snapshots(r cloudsync.Repo) ([]cloudsync.Snapshot, error) {
	st := l.s.store
	items, err := st.ListWork(true)
	if err != nil {
		return nil, fmt.Errorf("listing commissions: %w", err)
	}
	published := publishedWork(r, items)
	pricing := make([]workPricing, len(published))
	var ids []string
	for i, wk := range published {
		pricing[i] = l.s.workPricingOf(wk)
		ids = append(ids, pricing[i].ids()...)
	}
	workSpent, err := l.s.usageOf(ids)
	if err != nil {
		return nil, err
	}
	cfg := configOf(st)
	var out []cloudsync.Snapshot
	for i, wk := range published {
		snap, err := l.workSnapshot(r, wk, pricing[i], workSpent, cfg)
		if err != nil {
			return nil, err
		}
		out = append(out, snap)
	}
	rows, err := l.publishedSessions(r)
	if err != nil {
		return nil, err
	}
	spent, err := l.s.usageOf(rowIDs(rows))
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out = append(out, l.sessionSnapshots(row, spent)...)
	}
	todos, err := st.ListTodos(r.Name)
	if err != nil {
		return nil, fmt.Errorf("listing todos: %w", err)
	}
	for _, td := range todos {
		out = append(out, cloudsync.Snapshot{Kind: wire.KindTodo, ID: td.ID, Body: cloudsync.NewTodoBody(td)})
	}
	return out, nil
}

// publishedWork is the repo's open commissions and its newest closed ones.
func publishedWork(r cloudsync.Repo, items []store.Work) []store.Work {
	var open, closed []store.Work
	for _, wk := range items {
		switch {
		case wk.Repo != r.Name:
		case wk.Closed:
			closed = append(closed, wk)
		default:
			open = append(open, wk)
		}
	}
	return append(open, newestKept(closed, func(wk store.Work) time.Time { return wk.UpdatedAt })...)
}

// publishedSessions is the repo's open sessions that sync, each with its git status while it runs,
// and its newest closed errands that sync. A closed session of a commission is not sent: the
// commission's record names it.
func (l cloudLocal) publishedSessions(r cloudsync.Repo) ([]sessions.Row, error) {
	open, err := l.s.sess.List()
	if err != nil {
		return nil, fmt.Errorf("listing open sessions: %w", err)
	}
	closed, err := l.s.store.ListSessions(true)
	if err != nil {
		return nil, fmt.Errorf("listing closed sessions: %w", err)
	}
	open = slices.DeleteFunc(open, func(row sessions.Row) bool { return !syncsSession(r, row.Session) })
	closed = slices.DeleteFunc(closed, func(s store.Session) bool { return !syncsSession(r, s) || s.WorkID != "" })
	for _, s := range newestKept(closed, func(s store.Session) time.Time { return s.StateAt }) {
		open = append(open, sessions.Row{Session: s})
	}
	return open, nil
}

// newestKept is the cloudClosedKept items that changed last, by at, newest first.
func newestKept[T any](items []T, at func(T) time.Time) []T {
	slices.SortStableFunc(items, func(a, b T) int { return at(b).Compare(at(a)) })
	return items[:min(len(items), cloudClosedKept)]
}

// workSnapshot is the record of a commission: what its page on the Mac shows, read from the same
// overview as GET /v1/work/{id}, its costs summed over p from usage that is already loaded and
// capped by the settings cfg.
func (l cloudLocal) workSnapshot(r cloudsync.Repo, wk store.Work, p workPricing, spent usageBySession, cfg config.Config) (cloudsync.Snapshot, error) {
	st, svc := l.s.store, l.s.workSvc()
	ov := l.s.workOverview(wk, p, spent, cfg)
	in := cloudsync.WorkWith{Work: wk, CapUSD: float64(ov.Cost.CapMicros) / 1e6, PiecesDone: ov.PiecesDone, PiecesTotal: ov.PiecesTotal,
		Deliverables: ov.Deliverables, PR: l.s.prState(wk.ID), Overlaps: ov.Overlaps, Consults: ov.OpenConsults, Health: ov.Health,
		Report: svc.CompletionReport(wk.ID)}
	if wk.PlanVersion > 0 {
		if p, err := st.GetPlan(wk.ID, wk.PlanVersion); err == nil {
			in.Plan = &p
		}
	}
	var err error
	if in.Open, err = st.OwnerItems(wk.ID); err != nil {
		return cloudsync.Snapshot{}, fmt.Errorf("reading the open items of %s: %w", wk.ID, err)
	}
	if in.Recent, err = st.LastEntries(wk.ID, cloudsync.RecentEntries); err != nil {
		return cloudsync.Snapshot{}, fmt.Errorf("reading the entries of %s: %w", wk.ID, err)
	}
	if in.Bugs, err = st.ListBugs(store.BugQuery{WorkID: wk.ID}); err != nil {
		return cloudsync.Snapshot{}, fmt.Errorf("reading the bugs of %s: %w", wk.ID, err)
	}
	if ov.Cost.CostMicros != nil {
		in.SpendUSD = float64(*ov.Cost.CostMicros) / 1e6
	}
	if ov.Graph != nil {
		in.Pieces = ov.Graph.Pieces
	}
	for _, row := range ov.Sessions {
		in.Sessions = append(in.Sessions, row.Session)
	}
	return cloudsync.Snapshot{Kind: wire.KindWork, ID: wk.ID, Body: cloudsync.NewWorkBody(r.Slug, in)}, nil
}

// prState is the pull request the cloud publishes for the commission (the main project's, else
// the first opened) as GET /v1/work/{id}/pr shows it: its project, CI and draft as the watcher last
// read them from GitHub (empty and false before the first read), the owner's waiting merge and an
// open Mend run, all of that pull request. The cloud never makes the Mac ask GitHub.
func (s *Server) prState(workID string) cloudsync.PullRequestState {
	svc := s.workSvc()
	repo := svc.DefaultPRRepo(workID)
	got, _ := s.prWatch.poll(prKey(workID, repo))
	_, waiting := svc.PendingMergeIn(workID, repo)
	return cloudsync.PullRequestState{Repo: repo, CI: got.detail.CI, Draft: got.detail.Draft, MergeWaiting: waiting,
		MendRunning: slices.ContainsFunc(svc.MendRuns(workID), func(r work.MendRun) bool { return r.Repo == repo && r.FinishedAt == nil })}
}

// syncsSession reports whether the session is one of the repo's that sync: a private one never is.
func syncsSession(r cloudsync.Repo, sess store.Session) bool {
	return sess.Repo == r.Name && !sess.Private
}

// UsageCounts counts the open commissions and sessions, and the month's estimated spend as the
// budget bar sums it, in all and per agent tool, for the usage report.
func (l cloudLocal) UsageCounts(now time.Time) (cloudsync.UsageCounts, error) {
	st := l.s.store
	cfg, err := st.LoadConfig()
	if err != nil {
		return cloudsync.UsageCounts{}, fmt.Errorf("loading the settings: %w", err)
	}
	work, err := st.ListWork(false)
	if err != nil {
		return cloudsync.UsageCounts{}, fmt.Errorf("listing the open commissions: %w", err)
	}
	open, err := st.ListSessions(false)
	if err != nil {
		return cloudsync.UsageCounts{}, fmt.Errorf("listing the open sessions: %w", err)
	}
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	events, err := st.ListUsage("", monthStart)
	if err != nil {
		return cloudsync.UsageCounts{}, fmt.Errorf("listing the month's usage: %w", err)
	}
	month := usage.Summarize(events, cfg, now)
	counts := cloudsync.UsageCounts{OpenCommissions: len(work), OpenSessions: len(open),
		CostMicros: deref(month.Total.SpendMicros), CostByTool: map[string]int64{}}
	for _, tm := range month.Tools {
		if tm.SpendMicros != nil {
			counts.CostByTool[tm.Tool] = *tm.SpendMicros
		}
	}
	return counts, nil
}

// Run carries out a command through the daemon's own route for it, so a teammate's answer, approval
// or message takes exactly the path the owner's would. The route's 409 (a question already
// answered, a plan not awaiting approval, the budget) is the item refusing; any other error status
// is a failure. A work.create or todo.run returns the id of the commission or session it started,
// and a work.compare both of its sessions' (compareResult); a to-do planned as a commission is then
// linked to it, as the Mac's "Plan as commission…" does.
func (l cloudLocal) Run(r cloudsync.Repo, c wire.Command) (string, error) {
	if c.Action == wire.ActionWorkCompare {
		return l.compare(r, c)
	}
	call, err := l.cloudRoute(r, c)
	if err != nil {
		return "", err
	}
	made, err := l.serve(call)
	switch {
	case err != nil:
		return "", err
	case call.linkTodo != "":
		l.linkTodo(call.linkTodo, made)
	case c.Action != wire.ActionWorkCreate && c.Action != wire.ActionTodoRun:
		return "", nil
	}
	return made, nil
}

// cloudCall is the daemon route a command runs through and its request body, with the to-do to
// link to the commission it makes when it plans one (empty for any other command). The method is
// a POST when empty; a GET sends no body.
type cloudCall struct {
	method   string
	path     string
	body     any
	linkTodo string
}

// serve calls the route in process and returns the id of what it made: a session's, or a
// commission's (which the route's reply holds under work).
func (l cloudLocal) serve(call cloudCall) (string, error) {
	answer, err := l.answer(call)
	if err != nil {
		return "", err
	}
	var made struct {
		ID   string `json:"id"`
		Work struct {
			ID string `json:"id"`
		} `json:"work"`
	}
	_ = json.Unmarshal(answer, &made) // an answer that is not an object made nothing with an id
	return cmp.Or(made.ID, made.Work.ID), nil
}

// answer calls the route in process and returns its JSON. Its 409 is the item refusing
// (cloudsync.Reject); any other error status is a failure with the route's reason.
func (l cloudLocal) answer(call cloudCall) (json.RawMessage, error) {
	var body io.Reader = http.NoBody
	if call.method != http.MethodGet {
		raw, err := json.Marshal(call.body)
		if err != nil {
			return nil, fmt.Errorf("encoding the request to %s: %w", call.path, err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(cmp.Or(call.method, http.MethodPost), call.path, body)
	if err != nil {
		return nil, fmt.Errorf("making the request to %s: %w", call.path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	rec := &recorder{header: http.Header{}, status: http.StatusOK}
	mux := http.NewServeMux()
	l.s.routes(mux)
	mux.ServeHTTP(rec, req)
	if rec.status/100 == 2 {
		return rec.body.Bytes(), nil
	}
	var refused struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(rec.body.Bytes(), &refused) // an answer that is not an object gives no reason
	reason := errors.New(cmp.Or(refused.Error, http.StatusText(rec.status)))
	if rec.status == http.StatusConflict {
		return nil, cloudsync.Reject(reason)
	}
	return nil, reason
}

// Reply carries out a command that asks for a reply through the daemon's own route for it, and
// returns the route's answer unchanged: the same JSON the Mac's own Analytics or Ship sheet reads.
// A machine.options is answered with the choices of the Mac's new-errand wizard.
func (l cloudLocal) Reply(r cloudsync.Repo, c wire.Command) (json.RawMessage, error) {
	if c.Action == wire.ActionMachineOptions {
		return l.machineOptions(r, c)
	}
	call, err := replyRoute(c)
	if err != nil {
		return nil, err
	}
	return l.answer(call)
}

// replyRoute is the daemon route that answers a command asking for a reply.
func replyRoute(c wire.Command) (cloudCall, error) {
	switch c.Action {
	case wire.ActionSessionShipText:
		return cloudCall{path: "/v1/sessions/" + c.TargetID + "/ship/text", body: struct{}{}}, nil
	case wire.ActionAnalyticsReport:
		var a wire.AnalyticsReportArgs
		if err := json.Unmarshal(c.Args, &a); err != nil {
			return cloudCall{}, fmt.Errorf("reading the arguments of %s: %w", c.Action, err)
		}
		return analyticsCall(a)
	}
	return cloudCall{}, fmt.Errorf("this Mac cannot answer %s", c.Action)
}

// cloudQuestionsLimit is how many of the newest questions the questions view asks for, as the
// Mac's Questions tab does.
const cloudQuestionsLimit = 200

// analyticsView is the route of an Analytics view and the query it asks it with.
type analyticsView struct {
	path  string
	query func(wire.AnalyticsReportArgs) url.Values
}

// analyticsViews are the routes of the Mac's Analytics tabs, by the view an analytics.report
// names. Only these routes are asked, with only these parameters: never csv, refresh or a path
// from the arguments.
var analyticsViews = map[string]analyticsView{
	wire.ViewOverview: {"/v1/analytics", periodQuery},
	wire.ViewDelivery: {"/v1/analytics/delivery", periodQuery},
	wire.ViewQuality:  {"/v1/analytics/quality", periodQuery},
	wire.ViewBusiness: {"/v1/analytics/business", periodQuery},
	wire.ViewExplore:  {"/v1/analytics/explore", exploreQuery},
	wire.ViewSchema:   {"/v1/analytics/schema", func(wire.AnalyticsReportArgs) url.Values { return nil }},
	wire.ViewQuestions: {"/v1/work/questions", func(wire.AnalyticsReportArgs) url.Values {
		return url.Values{"limit": {strconv.Itoa(cloudQuestionsLimit)}}
	}},
}

// analyticsCall is the GET of the view an analytics.report asks for.
func analyticsCall(a wire.AnalyticsReportArgs) (cloudCall, error) {
	v, ok := analyticsViews[a.View]
	if !ok {
		return cloudCall{}, fmt.Errorf("this Mac has no Analytics view %q", a.View)
	}
	path := v.path
	if q := v.query(a); len(q) > 0 {
		path += "?" + q.Encode()
	}
	return cloudCall{method: http.MethodGet, path: path}, nil
}

// periodQuery is the window of a report: its period and page.
func periodQuery(a wire.AnalyticsReportArgs) url.Values {
	return url.Values{"period": {a.Period}, "page": {strconv.Itoa(a.Page)}}
}

// exploreQuery is an Explore question as the Mac's Explore tab asks it (AgentKit ExploreQuery):
// lists joined by commas, and one where for each clause.
func exploreQuery(a wire.AnalyticsReportArgs) url.Values {
	q := periodQuery(a)
	e := cmp.Or(a.Explore, &wire.ExploreArgs{})
	for key, list := range map[string][]string{"by": e.By, "measures": e.Measures, "facets": e.Facets} {
		if len(list) > 0 {
			q.Set(key, strings.Join(list, ","))
		}
	}
	if e.Dataset != "" {
		q.Set("dataset", e.Dataset)
	}
	if e.Sort != "" {
		q.Set("sort", e.Sort)
	}
	if e.Limit > 0 {
		q.Set("limit", strconv.Itoa(e.Limit))
	}
	for _, w := range e.Where {
		dim := w.Dim
		if w.Not {
			dim += "!"
		}
		q.Add("where", dim+"="+strings.Join(w.Values, ","))
	}
	return q
}

// linkTodo links the to-do to the commission planned from it. The commission is made either way, so
// a link that fails leaves the command done and is only logged.
func (l cloudLocal) linkTodo(todo, workID string) {
	if _, err := l.serve(cloudCall{path: "/v1/todos/" + todo, body: TodoChange{WorkID: &workID}}); err != nil {
		slog.Warn("a to-do planned as a commission from the cloud could not be linked to it", "todo", todo, "work", workID, "err", err)
	}
}

// todoAsCommission is the todo.run that plans the to-do as a commission, not an errand.
const todoAsCommission = "commission"

// cloudRoute is the daemon route (always a POST) that carries out a command, and its request body.
// A command on a bug runs only on a bug of its commission.
func (l cloudLocal) cloudRoute(r cloudsync.Repo, c wire.Command) (cloudCall, error) {
	target := c.TargetID
	var call cloudCall
	var err error
	switch c.Action {
	case wire.ActionWorkAnswer:
		var a wire.WorkAnswerArgs
		err = json.Unmarshal(c.Args, &a)
		call = cloudCall{path: "/v1/work/" + target + "/answer", body: WorkAnswerRequest{Entry: a.Entry, Answers: a.Answers, Text: a.Text, YouDecide: a.YouDecide}}
	case wire.ActionWorkApprove, wire.ActionWorkReject:
		var a wire.PlanDecisionArgs
		err = json.Unmarshal(c.Args, &a)
		call = cloudCall{path: "/v1/work/" + target + "/" + strings.TrimPrefix(c.Action, "work."), body: WorkApproveRequest{Version: a.Version, Reason: a.Reason}}
	case wire.ActionWorkMessage:
		var a wire.TextArgs
		err = json.Unmarshal(c.Args, &a)
		call = cloudCall{path: "/v1/work/" + target + "/message", body: WorkMessageRequest{Text: a.Text}}
	case wire.ActionWorkPause, wire.ActionWorkResume, wire.ActionWorkCancel, wire.ActionWorkClose:
		call = cloudCall{path: "/v1/work/" + target + "/" + strings.TrimPrefix(c.Action, "work."), body: struct{}{}}
	case wire.ActionWorkCap:
		var a wire.WorkCapArgs
		err = json.Unmarshal(c.Args, &a)
		call = cloudCall{path: "/v1/work/" + target + "/cap", body: WorkCapRequest{USD: a.USD}}
	case wire.ActionWorkAutonomy:
		var a wire.WorkAutonomyArgs
		err = json.Unmarshal(c.Args, &a)
		call = cloudCall{path: "/v1/work/" + target + "/autonomy", body: WorkAutonomyRequest{Level: a.Level, Dials: (*work.Dials)(a.Dials)}}
	case wire.ActionWorkPieceRoute:
		var a wire.WorkPieceRouteArgs
		err = json.Unmarshal(c.Args, &a)
		call = cloudCall{path: piecePath(target, a.Piece, "route"), body: WorkPieceRouteRequest{Model: a.Model, Effort: a.Effort}}
	case wire.ActionWorkPieceRetry:
		var a wire.PieceArgs
		err = json.Unmarshal(c.Args, &a)
		call = cloudCall{path: piecePath(target, a.Piece, "retry"), body: struct{}{}}
	case wire.ActionWorkPieceSkip:
		var a wire.PieceArgs
		err = json.Unmarshal(c.Args, &a)
		// The phone asks before it sends a skip, as the Mac's confirmation does.
		call = cloudCall{path: piecePath(target, a.Piece, "skip"), body: WorkPieceSkipRequest{Confirm: true}}
	case wire.ActionWorkRestart:
		var a wire.WorkRestartArgs
		err = json.Unmarshal(c.Args, &a)
		call = cloudCall{path: "/v1/work/" + target + "/restart", body: WorkRestartRequest{Role: a.Role, Piece: a.Piece}}
	case wire.ActionChatSend:
		var a wire.TextArgs
		err = json.Unmarshal(c.Args, &a)
		call = cloudCall{path: "/v1/sessions/" + target + "/chat/send", body: ChatSendRequest{Text: a.Text}}
	case wire.ActionChatPermission:
		var a wire.ChatPermissionArgs
		err = json.Unmarshal(c.Args, &a)
		call = cloudCall{path: "/v1/sessions/" + target + "/chat/permission", body: ChatPermissionRequest{ID: a.ID, Allow: a.Allow}}
	case wire.ActionChatInterrupt:
		call = cloudCall{path: "/v1/sessions/" + target + "/chat/interrupt", body: struct{}{}}
	case wire.ActionSessionClose:
		call = cloudCall{path: "/v1/sessions/" + target + "/close", body: struct{}{}}
	case wire.ActionTodoUpdate:
		var a wire.TodoUpdateArgs
		err = json.Unmarshal(c.Args, &a)
		change := TodoChange{Title: a.Title, Notes: a.Notes, Done: a.Done}
		if a.Notes != nil {
			// As the Mac's edit does: new notes drop the old prompt, so Run sends what the owner sees.
			change.Prompt = new(string)
		}
		call = cloudCall{path: "/v1/todos/" + target, body: change}
	case wire.ActionTodoCreate:
		var a wire.TodoCreateArgs
		err = json.Unmarshal(c.Args, &a)
		call = cloudCall{path: "/v1/todos", body: store.Todo{Repo: r.Name, Title: a.Title, Notes: a.Notes}}
	case wire.ActionTodoRun:
		return l.todoRunRoute(r, c)
	case wire.ActionSessionShip:
		var a wire.SessionShipArgs
		err = json.Unmarshal(c.Args, &a)
		call = cloudCall{path: "/v1/sessions/" + target + "/ship", body: ship.Request{Commit: a.Commit, Message: a.Message, Push: a.Push,
			OpenPR: a.OpenPR, Title: a.Title, Body: a.Body, Draft: a.Draft}}
	case wire.ActionSessionMerge:
		call = cloudCall{path: "/v1/sessions/" + target + "/merge", body: struct{}{}}
	case wire.ActionSessionReopen:
		call = cloudCall{path: "/v1/history/" + target + "/reopen", body: struct{}{}}
	case wire.ActionSessionForget:
		return l.forgetRoute(target)
	case wire.ActionWorkPRReady, wire.ActionWorkPRMerge, wire.ActionWorkPRRetry:
		call = cloudCall{path: "/v1/work/" + target + "/pr/" + strings.TrimPrefix(c.Action, "work.pr."), body: struct{}{}}
	case wire.ActionWorkPRMergeCancel:
		call = cloudCall{path: "/v1/work/" + target + "/pr/merge/cancel", body: struct{}{}}
	case wire.ActionWorkMend:
		var a wire.WorkMendArgs
		err = json.Unmarshal(c.Args, &a)
		call = cloudCall{path: "/v1/work/" + target + "/mend", body: cloudMendRequest(a)}
	case wire.ActionMendStart:
		var a wire.MendStartArgs
		err = json.Unmarshal(c.Args, &a)
		call = cloudCall{path: "/v1/mend", body: MendRequest{Repo: r.Name, PR: a.PR, WorkMendRequest: cloudMendRequest(a.WorkMendArgs)}}
	case wire.ActionBugFile:
		var a wire.BugFileArgs
		err = json.Unmarshal(c.Args, &a)
		call = cloudCall{path: "/v1/work/" + target + "/bugs", body: BugFileRequest{Description: a.Description}}
	case wire.ActionBugStart, wire.ActionBugReopen, wire.ActionBugDeployed:
		return l.bugRoute(c)
	case wire.ActionWorkCreate:
		var a wire.WorkCreateArgs
		err = json.Unmarshal(c.Args, &a)
		call = cloudCall{path: "/v1/work", body: WorkCreateRequest{Repo: r.Name, Title: a.Title, Objective: a.Objective, ClientKey: cloudClientKey(c)}}
		if a.Kind == wire.WorkKindErrand {
			call = cloudCall{path: "/v1/sessions", body: errandRequest(r, a)}
		}
	default:
		return cloudCall{}, fmt.Errorf("this Mac cannot run %s", c.Action)
	}
	if err != nil {
		return cloudCall{}, fmt.Errorf("reading the arguments of %s: %w", c.Action, err)
	}
	return call, nil
}

// errandRequest is the session a work.create of an errand starts, with the choices of the Mac's
// new-errand wizard: with no branch it works on a new one, as the wizard's does.
func errandRequest(r cloudsync.Repo, a wire.WorkCreateArgs) sessions.CreateRequest {
	return sessions.CreateRequest{Repo: r.Name, Name: a.Title, Prompt: a.Objective, Tool: a.Tool, Model: a.Model, Effort: a.Effort,
		Branch: a.Branch, NewBranch: a.NewBranch || a.Branch == "", Mode: a.Mode}
}

// cloudMendRequest is the Mend run a work.mend or mend.start asks for.
func cloudMendRequest(a wire.WorkMendArgs) WorkMendRequest {
	return WorkMendRequest{Model: a.Model, Fix: a.Fix, Note: a.Note}
}

// piecePath is the route of action on one piece of a commission.
func piecePath(workID, piece, action string) string {
	return "/v1/work/" + workID + "/pieces/" + url.PathEscape(piece) + "/" + action
}

// forgetRoute is the route of a session.forget, as History's Forget: only a closed session is
// forgotten, so an errand that still runs is refused.
func (l cloudLocal) forgetRoute(sessionID string) (cloudCall, error) {
	sess, err := l.s.store.GetSession(sessionID)
	switch {
	case err != nil:
		return cloudCall{}, fmt.Errorf("reading session %s: %w", sessionID, err)
	case !sess.Closed:
		return cloudCall{}, cloudsync.Reject(errors.New("an errand is forgotten only once it is closed"))
	}
	return cloudCall{path: "/v1/history/" + sessionID + "/forget", body: struct{}{}}, nil
}

// compareIDSeparator joins the session ids of a work.compare's result.
const compareIDSeparator = ","

// compareResult is the work_id of a work.compare's result: the ids of the sessions it started,
// Claude's then Grok's, joined by a comma ("<claude id>,<grok id>"); only Claude's when Grok could
// not start.
func compareResult(ids []string) string { return strings.Join(ids, compareIDSeparator) }

// compare carries out a work.compare as the Mac's Compare does: the same errand once with Claude
// and once with Grok, each on a new branch from the one asked for, in chat so the phone can follow
// both. When Claude cannot start Grok is not tried; when Grok cannot, the command fails and names
// Claude's session, which did start.
func (l cloudLocal) compare(r cloudsync.Repo, c wire.Command) (string, error) {
	var a wire.WorkCompareArgs
	if err := json.Unmarshal(c.Args, &a); err != nil {
		return "", fmt.Errorf("reading the arguments of %s: %w", c.Action, err)
	}
	cfg, err := l.s.store.LoadConfig()
	if err != nil {
		return "", fmt.Errorf("loading the settings: %w", err)
	}
	owner := func(model string) string { return agents.OwnerOf(cfg.AgentPaths(), model) }
	req := sessions.CreateRequest{Repo: r.Name, Name: a.Title, Prompt: a.Objective, Base: a.Branch, NewBranch: true, Mode: sessions.ModeChat}
	sides := sessions.CompareRequests(req, owner)
	if err := chooseCompareModels(sides, a, owner); err != nil {
		return "", err
	}
	var ids []string
	for _, side := range sides {
		made, err := l.serve(cloudCall{path: "/v1/sessions", body: side})
		if err == nil {
			ids = append(ids, made)
			continue
		}
		if len(ids) == 0 {
			return "", err
		}
		// %v, not %w: a refusal of the second side after the first started is a failure, not a refusal.
		return compareResult(ids), fmt.Errorf("Grok could not start: %v. The Claude errand started.", err)
	}
	return compareResult(ids), nil
}

// chooseCompareModels gives each side of a Compare the model and effort the command chose for its
// tool; an empty model or effort keeps the side's default. A model that belongs to the other tool
// fails the whole command, so nothing starts.
func chooseCompareModels(sides []sessions.CreateRequest, a wire.WorkCompareArgs, owner func(model string) string) error {
	choices := map[string]struct{ label, model, effort string }{
		agents.Claude: {"Claude", a.ClaudeModel, a.ClaudeEffort},
		agents.Grok:   {"Grok", a.GrokModel, a.GrokEffort},
	}
	for i := range sides {
		c := choices[sides[i].Tool]
		if mt := owner(c.model); mt != "" && mt != sides[i].Tool {
			return fmt.Errorf("That isn't a %s model.", c.label)
		}
		sides[i].Model, sides[i].Effort = c.model, c.effort
	}
	return nil
}

// CloudMachineOptions is the reply to a machine.options: what the Mac's new-errand wizard offers.
// Its JSON is {"tools": ["claude", "grok"], "models": [the models as GET /v1/models lists them
// (agents.Model)], "efforts": {"claude": ["low", …], "grok": […]}, "branches": ["main", …],
// "policy": {GET /v1/work/policy}}.
type CloudMachineOptions struct {
	// Tools are the tools of this Mac's models, in the order of Models.
	Tools []string `json:"tools"`
	// Models are every model of every installed tool, as GET /v1/models lists them.
	Models []agents.Model `json:"models"`
	// Efforts are the efforts each of Tools accepts.
	Efforts map[string][]string `json:"efforts"`
	// Branches are the local and origin branches of the repo asked for, as GET
	// /v1/repos/{name}/branches lists them; absent when no repo was asked for.
	Branches []string `json:"branches,omitempty"`
	// Policy is the list of autonomy presets and job dials, as GET /v1/work/policy gives it, so the
	// phone's "How involved" reads as the Mac's.
	Policy WorkPolicyReply `json:"policy"`
}

// machineOptions answers a machine.options from this Mac's model list, its autonomy policy and, when
// the command names the repo, its branches. Only the command's own repo is answered.
func (l cloudLocal) machineOptions(r cloudsync.Repo, c wire.Command) (json.RawMessage, error) {
	var a wire.MachineOptionsArgs
	if err := json.Unmarshal(c.Args, &a); err != nil {
		return nil, fmt.Errorf("reading the arguments of %s: %w", c.Action, err)
	}
	if a.Repo != "" {
		if slug, err := wire.ParseSlug(a.Repo); err != nil || slug != r.Slug {
			return nil, fmt.Errorf("this command answers the branches of %s only, not %s", r.Slug, a.Repo)
		}
	}
	var models ModelList
	if err := l.answerInto(cloudCall{method: http.MethodGet, path: "/v1/models"}, &models); err != nil {
		return nil, fmt.Errorf("listing the models: %w", err)
	}
	out := CloudMachineOptions{Tools: []string{}, Models: models.Models, Efforts: map[string][]string{}}
	if err := l.answerInto(cloudCall{method: http.MethodGet, path: "/v1/work/policy"}, &out.Policy); err != nil {
		return nil, fmt.Errorf("reading the autonomy policy: %w", err)
	}
	for _, m := range models.Models {
		if _, seen := out.Efforts[m.Tool]; !seen {
			out.Tools = append(out.Tools, m.Tool)
			out.Efforts[m.Tool] = agents.Efforts[m.Tool]
		}
	}
	if a.Repo != "" {
		var list struct {
			Branches []string `json:"branches"`
		}
		if err := l.answerInto(cloudCall{method: http.MethodGet, path: "/v1/repos/" + url.PathEscape(r.Name) + "/branches"}, &list); err != nil {
			return nil, fmt.Errorf("listing the branches of %s: %w", r.Slug, err)
		}
		out.Branches = list.Branches
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encoding the options: %w", err)
	}
	return raw, nil
}

// answerInto calls the route in process and decodes its JSON into v.
func (l cloudLocal) answerInto(call cloudCall, v any) error {
	raw, err := l.answer(call)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("reading the answer of %s: %w", call.path, err)
	}
	return nil
}

// todoRunRoute is the route of a todo.run: the to-do's own run for an errand, and for a commission
// a new commission made from the to-do, as the Mac's "Plan as commission…" makes it, which the
// to-do is then linked to.
func (l cloudLocal) todoRunRoute(r cloudsync.Repo, c wire.Command) (cloudCall, error) {
	var a wire.TodoRunArgs
	if err := json.Unmarshal(c.Args, &a); err != nil {
		return cloudCall{}, fmt.Errorf("reading the arguments of %s: %w", c.Action, err)
	}
	if a.As != todoAsCommission {
		return cloudCall{path: "/v1/todos/" + c.TargetID + "/run", body: TodoRunRequest{}}, nil
	}
	td, ok, err := l.s.findTodo(c.TargetID)
	switch {
	case err != nil:
		return cloudCall{}, fmt.Errorf("reading to-do %s: %w", c.TargetID, err)
	case !ok:
		return cloudCall{}, fmt.Errorf("no to-do %s", c.TargetID)
	}
	return cloudCall{path: "/v1/work", body: WorkCreateRequest{Repo: r.Name, Title: td.Title, Objective: todoPrompt(td), ClientKey: cloudClientKey(c)},
		linkTodo: td.ID}, nil
}

// bugRoute is the route of a command on one of a commission's bugs. A bug.start with no way to fix
// it takes triage's suggestion, else an errand, and never confirms going over the budget: the
// route's budget warning refuses it.
func (l cloudLocal) bugRoute(c wire.Command) (cloudCall, error) {
	var a wire.BugStartArgs
	if err := json.Unmarshal(c.Args, &a); err != nil {
		return cloudCall{}, fmt.Errorf("reading the arguments of %s: %w", c.Action, err)
	}
	b, err := l.s.store.GetBug(a.BugID)
	switch {
	case errors.Is(err, store.ErrNoBug) || err == nil && b.WorkID != c.TargetID:
		return cloudCall{}, fmt.Errorf("commission %s has no bug %s", c.TargetID, a.BugID)
	case err != nil:
		return cloudCall{}, fmt.Errorf("reading bug %s: %w", a.BugID, err)
	}
	path := "/v1/bugs/" + b.ID + "/" + strings.TrimPrefix(c.Action, "bug.")
	if c.Action != wire.ActionBugStart {
		return cloudCall{path: path, body: struct{}{}}, nil
	}
	return cloudCall{path: path, body: BugStartRequest{As: cmp.Or(a.As, b.TriageKind, store.BugFixErrand)}}, nil
}

// cloudClientKey makes a command that creates a commission safe to run again: the same command
// gets the commission it made the first time.
func cloudClientKey(c wire.Command) string { return "cloud:" + c.ID }

// recorder keeps the response of a route called in process.
type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
	wrote  bool
}

func (r *recorder) Header() http.Header { return r.header }

func (r *recorder) WriteHeader(code int) {
	if !r.wrote {
		r.status, r.wrote = code, true
	}
}

func (r *recorder) Write(p []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	return r.body.Write(p)
}

// newCloudAgent makes the cloud sync agent of a daemon: tokens in the Keychain, records and
// commands from this server. The caller sets o.URL: the daemon passes config.CloudURL(), and a test
// passes its fake cloud so it never connects to the real service.
func (s *Server) newCloudAgent(o cloudsync.Options) *cloudsync.Agent {
	o.Store, o.Bus, o.Local, o.Estimates = s.store, s.bus, cloudLocal{s: s}, cloudLocal{s: s}
	if s.mem != nil {
		o.Memory = s.mem
	}
	if o.Tokens == nil {
		o.Tokens = cloudsync.KeychainTokens()
	}
	a := cloudsync.New(o)
	s.forecastAgent.Store(a)
	return a
}

// CloudRepoRequest is POST /v1/cloud/repos.
type CloudRepoRequest struct {
	// Repo is the repo's name in the settings.
	Repo string `json:"repo"`
	On   bool   `json:"on"`
}

// CloudRecords is GET /v1/cloud/records.
type CloudRecords struct {
	Records []cloudsync.MirroredRecord `json:"records"`
}

// CloudCommandRequest is POST /v1/cloud/commands: a command for the machine that owns its target,
// in the synced repo Repo ("owner/repo"). ID is the target record's id, or the machine id for kind
// machine. An empty idem_key gets a new one.
type CloudCommandRequest struct {
	Repo string `json:"repo"`
	wire.CommandPost
}

// setSettingKickingCloud is POST /v1/settings: setSetting, and a pass of cloud sync at once when
// the key is a cloud setting, so new cloud_repos or cloud_github_client_id take effect even while a failing
// cloud is backed off from.
func (s *Server) setSettingKickingCloud(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBody+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(raw)) // setSetting reads it, and refuses one too large
	var req SettingRequest
	_ = json.Unmarshal(raw, &req)
	s.setSetting(w, r)
	if s.cloud != nil && strings.HasPrefix(req.Key, "cloud_") {
		s.cloud.Kick()
	}
}

// cloudAgent is the running agent, or a 503 answered when there is none.
func (s *Server) cloudAgent(w http.ResponseWriter) (*cloudsync.Agent, bool) {
	if s.cloud == nil {
		writeErr(w, http.StatusServiceUnavailable, "cloud sync is not running")
		return nil, false
	}
	return s.cloud, true
}

func (s *Server) cloudStatus(w http.ResponseWriter, r *http.Request) {
	a, ok := s.cloudAgent(w)
	if !ok {
		return
	}
	st, err := a.Status()
	if err != nil {
		cloudErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) cloudTelemetry(w http.ResponseWriter, r *http.Request) {
	a, ok := s.cloudAgent(w)
	if !ok {
		return
	}
	p, err := a.Telemetry()
	if err != nil {
		cloudErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) cloudSignIn(w http.ResponseWriter, r *http.Request) {
	a, ok := s.cloudAgent(w)
	if !ok {
		return
	}
	in, err := a.StartSignIn(r.Context())
	if err != nil {
		cloudErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, in)
}

func (s *Server) cloudSignInPoll(w http.ResponseWriter, r *http.Request) {
	a, ok := s.cloudAgent(w)
	if !ok {
		return
	}
	p, err := a.PollSignIn(r.Context())
	if err != nil {
		cloudErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) cloudSignOut(w http.ResponseWriter, r *http.Request) {
	a, ok := s.cloudAgent(w)
	if !ok {
		return
	}
	if err := a.SignOut(); err != nil {
		cloudErr(w, err)
		return
	}
	s.cloudStatus(w, r)
}

func (s *Server) cloudSetRepo(w http.ResponseWriter, r *http.Request) {
	a, ok := s.cloudAgent(w)
	if !ok {
		return
	}
	var req CloudRepoRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := a.SetRepo(req.Repo, req.On); err != nil {
		cloudErr(w, err)
		return
	}
	s.cloudStatus(w, r)
}

func (s *Server) cloudRecords(w http.ResponseWriter, r *http.Request) {
	a, ok := s.cloudAgent(w)
	if !ok {
		return
	}
	recs, err := a.Records(r.URL.Query().Get("repo"), r.URL.Query().Get("kind"))
	if err != nil {
		cloudErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, CloudRecords{Records: recs})
}

func (s *Server) cloudSendCommand(w http.ResponseWriter, r *http.Request) {
	a, ok := s.cloudAgent(w)
	if !ok {
		return
	}
	var req CloudCommandRequest
	if err := readJSONLimit(r, &req, wire.MaxBody); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cmd, err := a.SendCommand(r.Context(), req.Repo, req.CommandPost)
	if err != nil {
		cloudErr(w, err)
		return
	}
	if it, err := checkCloudViewItem(CloudViewItem{Repo: req.Repo, Kind: req.Kind, ID: req.ID}); err == nil {
		s.cloudViews.noteSent(it, s.sess.Now())
	}
	writeJSON(w, http.StatusOK, cmd)
}

func (s *Server) cloudCommand(w http.ResponseWriter, r *http.Request) {
	a, ok := s.cloudAgent(w)
	if !ok {
		return
	}
	cmd, err := a.Command(r.Context(), r.PathValue("owner")+"/"+r.PathValue("name"), r.PathValue("cid"))
	if err != nil {
		cloudErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cmd)
}

// cloudErr answers a cloud sync error: the cloud's own refusal with its status and code, and the
// agent's with the status that fits.
func cloudErr(w http.ResponseWriter, err error) {
	var ae *cloudsync.APIError
	switch {
	case errors.As(err, &ae):
		writeJSON(w, ae.Status, wire.Error{Error: ae.Error(), Code: ae.Code})
	case errors.Is(err, cloudsync.ErrSignedOut):
		writeErr(w, http.StatusUnauthorized, err.Error())
	case errors.Is(err, cloudsync.ErrUnknownRepo):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, cloudsync.ErrCannotSync):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, cloudsync.ErrNoURL), errors.Is(err, cloudsync.ErrNotSynced), errors.Is(err, cloudsync.ErrNoSignIn):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, cloudsync.ErrUnreachable), errors.Is(err, cloudsync.ErrGitHubRefused):
		writeErr(w, http.StatusBadGateway, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}
