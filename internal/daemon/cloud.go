package daemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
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
	// conversation reads a session's thread and the permissions it waits on; nil means the
	// session manager's (see liveConversation).
	conversation func(session string) ([]chat.Message, []chat.Permission)
}

// Snapshots are the repo's open commissions, open sessions (errands and the sessions of
// commissions) with their chats and the permissions they wait on, and its todos. A private session
// is left out, chat and all.
func (l cloudLocal) Snapshots(r cloudsync.Repo) ([]cloudsync.Snapshot, error) {
	st := l.s.store
	items, err := st.ListWork(false)
	if err != nil {
		return nil, err
	}
	usageEvents, err := st.ListUsage("", time.Time{})
	if err != nil {
		return nil, err
	}
	var out []cloudsync.Snapshot
	for _, wk := range items {
		if wk.Repo != r.Name {
			continue
		}
		in := cloudsync.WorkWith{Work: wk}
		if wk.PlanVersion > 0 {
			if p, err := st.GetPlan(wk.ID, wk.PlanVersion); err == nil {
				in.Plan = &p
			}
		}
		if in.Open, err = st.OwnerItems(wk.ID); err != nil {
			return nil, err
		}
		if in.Recent, err = st.LastEntries(wk.ID, cloudsync.RecentEntries); err != nil {
			return nil, err
		}
		if c := workCostFrom(usageEvents, l.s.workSessions(wk.ID)); c.CostMicros != nil {
			in.SpendUSD = float64(*c.CostMicros) / 1e6
		}
		out = append(out, cloudsync.Snapshot{Kind: wire.KindWork, ID: wk.ID, Body: cloudsync.NewWorkBody(r.Slug, in)})
	}
	open, err := st.ListSessions(false)
	if err != nil {
		return nil, err
	}
	for _, sess := range open {
		if syncsSession(r, sess) {
			out = append(out, l.sessionSnapshots(sess)...)
		}
	}
	todos, err := st.ListTodos(r.Name)
	if err != nil {
		return nil, err
	}
	for _, td := range todos {
		out = append(out, cloudsync.Snapshot{Kind: wire.KindTodo, ID: td.ID, Body: cloudsync.NewTodoBody(td)})
	}
	return out, nil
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
// is a failure.
func (l cloudLocal) Run(r cloudsync.Repo, c wire.Command) (string, error) {
	method, path, body, err := cloudRoute(r, c)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequest(method, path, bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	rec := &recorder{header: http.Header{}, status: http.StatusOK}
	mux := http.NewServeMux()
	l.s.routes(mux)
	mux.ServeHTTP(rec, req)
	var reply struct {
		ID    string `json:"id"`
		Error string `json:"error"`
	}
	_ = json.Unmarshal(rec.body.Bytes(), &reply)
	switch {
	case rec.status == http.StatusConflict:
		return "", cloudsync.Reject(errors.New(reply.Error))
	case rec.status/100 != 2:
		if reply.Error == "" {
			reply.Error = http.StatusText(rec.status)
		}
		return "", errors.New(reply.Error)
	case c.Action == wire.ActionWorkCreate:
		return reply.ID, nil
	}
	return "", nil
}

// cloudRoute is the daemon route that carries out a command, and its request body.
func cloudRoute(r cloudsync.Repo, c wire.Command) (method, path string, body any, err error) {
	target := c.TargetID
	switch c.Action {
	case wire.ActionWorkAnswer:
		var a wire.WorkAnswerArgs
		err = json.Unmarshal(c.Args, &a)
		body = WorkAnswerRequest{Entry: a.Entry, Answers: a.Answers, Text: a.Text, YouDecide: a.YouDecide}
		path = "/v1/work/" + target + "/answer"
	case wire.ActionWorkApprove, wire.ActionWorkReject:
		var a wire.PlanDecisionArgs
		err = json.Unmarshal(c.Args, &a)
		body = WorkApproveRequest{Version: a.Version, Reason: a.Reason}
		path = "/v1/work/" + target + "/approve"
		if c.Action == wire.ActionWorkReject {
			path = "/v1/work/" + target + "/reject"
		}
	case wire.ActionWorkMessage:
		var a wire.TextArgs
		err = json.Unmarshal(c.Args, &a)
		body, path = WorkMessageRequest{Text: a.Text}, "/v1/work/"+target+"/message"
	case wire.ActionChatSend:
		var a wire.TextArgs
		err = json.Unmarshal(c.Args, &a)
		body, path = ChatSendRequest{Text: a.Text}, "/v1/sessions/"+target+"/chat/send"
	case wire.ActionChatPermission:
		var a wire.ChatPermissionArgs
		err = json.Unmarshal(c.Args, &a)
		body, path = ChatPermissionRequest{ID: a.ID, Allow: a.Allow}, "/v1/sessions/"+target+"/chat/permission"
	case wire.ActionTodoUpdate:
		var a wire.TodoUpdateArgs
		err = json.Unmarshal(c.Args, &a)
		body, path = TodoChange{Title: a.Title, Notes: a.Notes, Done: a.Done}, "/v1/todos/"+target
	case wire.ActionWorkCreate:
		var a wire.WorkCreateArgs
		err = json.Unmarshal(c.Args, &a)
		if a.Kind == "errand" {
			body, path = sessions.CreateRequest{Repo: r.Name, Name: a.Title, Prompt: a.Objective, NewBranch: true}, "/v1/sessions"
		} else {
			body, path = WorkCreateRequest{Repo: r.Name, Title: a.Title, Objective: a.Objective, ClientKey: "cloud:" + c.ID}, "/v1/work"
		}
	default:
		return "", "", nil, fmt.Errorf("this Mac cannot run %s", c.Action)
	}
	return http.MethodPost, path, body, err
}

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
