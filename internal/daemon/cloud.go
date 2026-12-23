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
	"slices"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/usage"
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
	events, err := st.ListUsage("", time.Time{})
	if err != nil {
		return nil, fmt.Errorf("reading usage: %w", err)
	}
	spent := groupUsage(events)
	items, err := st.ListWork(true)
	if err != nil {
		return nil, fmt.Errorf("listing commissions: %w", err)
	}
	var out []cloudsync.Snapshot
	for _, wk := range publishedWork(r, items) {
		snap, err := l.workSnapshot(r, wk, spent)
		if err != nil {
			return nil, err
		}
		out = append(out, snap)
	}
	rows, err := l.publishedSessions(r)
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
// overview as GET /v1/work/{id}, its costs summed from the usage events.
func (l cloudLocal) workSnapshot(r cloudsync.Repo, wk store.Work, spent usageBySession) (cloudsync.Snapshot, error) {
	st, svc := l.s.store, l.s.workSvc()
	ov := l.s.workOverview(wk, spent)
	in := cloudsync.WorkWith{Work: wk, CapUSD: float64(ov.Cost.CapMicros) / 1e6, PiecesDone: ov.PiecesDone, PiecesTotal: ov.PiecesTotal,
		Deliverables: ov.Deliverables, CI: l.s.prChecks(wk.ID), Overlaps: ov.Overlaps, Consults: ov.OpenConsults, Health: ov.Health,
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

// prChecks is the CI of the commission's pull request as the watcher last read it from GitHub,
// empty before the first read. The cloud never makes the Mac ask GitHub.
func (s *Server) prChecks(workID string) string {
	got, _ := s.prWatch.poll(workID)
	return got.detail.CI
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
// is a failure. A work.create or todo.run returns the id of the commission or session it started;
// a to-do planned as a commission is then linked to it, as the Mac's "Plan as commission…" does.
func (l cloudLocal) Run(r cloudsync.Repo, c wire.Command) (string, error) {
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
// link to the commission it makes when it plans one (empty for any other command).
type cloudCall struct {
	path     string
	body     any
	linkTodo string
}

// serve calls the route in process and returns the id of what it made: a session's, or a
// commission's (which the route's reply holds under work).
func (l cloudLocal) serve(call cloudCall) (string, error) {
	raw, err := json.Marshal(call.body)
	if err != nil {
		return "", fmt.Errorf("encoding the request to %s: %w", call.path, err)
	}
	req, err := http.NewRequest(http.MethodPost, call.path, bytes.NewReader(raw))
	if err != nil {
		return "", fmt.Errorf("making the request to %s: %w", call.path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	rec := &recorder{header: http.Header{}, status: http.StatusOK}
	mux := http.NewServeMux()
	l.s.routes(mux)
	mux.ServeHTTP(rec, req)
	var reply struct {
		ID   string `json:"id"`
		Work struct {
			ID string `json:"id"`
		} `json:"work"`
		Error string `json:"error"`
	}
	_ = json.Unmarshal(rec.body.Bytes(), &reply) // a reply that is not an object has no id and no error to read
	switch {
	case rec.status == http.StatusConflict:
		return "", cloudsync.Reject(errors.New(reply.Error))
	case rec.status/100 != 2:
		return "", errors.New(cmp.Or(reply.Error, http.StatusText(rec.status)))
	}
	return cmp.Or(reply.ID, reply.Work.ID), nil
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
		call = cloudCall{path: "/v1/work/" + target + "/autonomy", body: WorkAutonomyRequest{Level: a.Level}}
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
	case wire.ActionWorkCreate:
		var a wire.WorkCreateArgs
		err = json.Unmarshal(c.Args, &a)
		call = cloudCall{path: "/v1/work", body: WorkCreateRequest{Repo: r.Name, Title: a.Title, Objective: a.Objective, ClientKey: cloudClientKey(c)}}
		if a.Kind == "errand" {
			call = cloudCall{path: "/v1/sessions", body: sessions.CreateRequest{Repo: r.Name, Name: a.Title, Prompt: a.Objective, NewBranch: true}}
		}
	default:
		return cloudCall{}, fmt.Errorf("this Mac cannot run %s", c.Action)
	}
	if err != nil {
		return cloudCall{}, fmt.Errorf("reading the arguments of %s: %w", c.Action, err)
	}
	return call, nil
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
// commands from this server. The caller sets o.DefaultURL: the daemon ships config.DefaultCloudURL,
// and a test leaves it empty so it never connects to the real service.
func (s *Server) newCloudAgent(o cloudsync.Options) *cloudsync.Agent {
	o.Store, o.Bus, o.Local = s.store, s.bus, cloudLocal{s: s}
	if s.mem != nil {
		o.Memory = s.mem
	}
	if o.Tokens == nil {
		o.Tokens = cloudsync.KeychainTokens()
	}
	return cloudsync.New(o)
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
// the key is a cloud setting, so a new cloud_url or cloud_repos takes effect even while a failing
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
