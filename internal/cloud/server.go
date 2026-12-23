// Package cloud is the hosted Guild service. It keeps each GitHub repo's synced records (work,
// sessions, chat, todos, memory, repo settings), streams them to readers, and relays commands to
// the machine that owns their target. Agents never run here: the owning Mac runs every command.
// Access follows GitHub: pull access to a repo lets a caller read it, push access lets them write
// records and send commands, and admin access to the admin repo lets them read the usage
// statistics signed-in Macs report. Beside the repos, each account has a personal space that only
// it can read, holding the replies its machines give to its commands.
package cloud

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nickreck/guild/internal/cloud/admin"
	"github.com/nickreck/guild/internal/cloud/ghauth"
	"github.com/nickreck/guild/internal/cloud/wire"
)

// DefaultAdminRepo is the GitHub repo whose admins may read the usage statistics.
const DefaultAdminRepo = "nickreck/guild"

// DefaultPingInterval is how often an idle feed sends a comment, well inside CloudFront's 30s
// origin timeout.
const DefaultPingInterval = 15 * time.Second

// Options configures a Server.
type Options struct {
	// DB is the path of the SQLite database, created when missing.
	DB string
	// GitHubAPI is the GitHub REST API to check tokens with; empty means ghauth.API.
	GitHubAPI string
	// GitHubURL is where the admin sign-in relays GitHub's OAuth device flow; empty means
	// ghauth.GitHubURL.
	GitHubURL string
	// GitHubClientID is the OAuth app the admin sign-in signs in to. It is public; with none,
	// GitHub refuses the sign-in.
	GitHubClientID string
	// AdminRepo is the "owner/repo" whose admins may call the admin routes; empty means
	// DefaultAdminRepo.
	AdminRepo string
	// Now reads the time; nil means time.Now.
	Now func() time.Time
	// PingInterval is how often an idle feed pings; zero means DefaultPingInterval.
	PingInterval time.Duration
	// Pusher sends push notifications; nil turns them off, though phones can still register.
	Pusher Pusher
}

// Server serves the cloud API.
type Server struct {
	store *store
	gh    *ghauth.Checker
	// device relays the admin sign-in to GitHub.
	device *ghauth.DeviceFlow
	// adminRepo is the lowercase slug whose admins may call the admin routes.
	adminRepo string
	now       func() time.Time
	ping      time.Duration
	hub       *hub
	// presence is who is looking at what, in memory only.
	presence *presenceBook
	// notifier pushes what newly waits on people to their phones.
	notifier *notifier
	mux      *http.ServeMux
	// routes is every route and who may call it, in the order they were declared; tests walk it.
	routes []route

	endFeeds sync.Once
	ending   chan struct{} // closed by EndFeeds
}

// New opens the database and returns the server. Close it when done.
func New(o Options) (*Server, error) {
	o.GitHubAPI = cmp.Or(o.GitHubAPI, ghauth.API)
	o.GitHubURL = cmp.Or(o.GitHubURL, ghauth.GitHubURL)
	adminRepo, err := wire.ParseSlug(cmp.Or(o.AdminRepo, DefaultAdminRepo))
	if err != nil {
		return nil, fmt.Errorf("admin repo: %w", err)
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.PingInterval <= 0 {
		o.PingInterval = DefaultPingInterval
	}
	if o.Pusher == nil {
		o.Pusher = noPush{}
	}
	st, err := openStore(o.DB)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", o.DB, err)
	}
	s := &Server{
		store:     st,
		gh:        ghauth.NewChecker(o.GitHubAPI, o.Now),
		device:    ghauth.NewDeviceFlow(o.GitHubURL, o.GitHubClientID, &http.Client{}, o.Now),
		adminRepo: adminRepo,
		now:       o.Now,
		ping:      o.PingInterval,
		hub:       newHub(),
		presence:  newPresenceBook(),
		notifier:  newNotifier(st, o.Pusher, pushDrainGrace),
		mux:       http.NewServeMux(),
		ending:    make(chan struct{}),
	}
	// Every route is declared here, with who may call it. The middleware in route does the
	// sign-in and the repo check before a handler runs, so a handler never has to, and a route
	// cannot be added without saying who may call it.
	s.route("GET /healthz", accessPublic, func(w http.ResponseWriter, _ *http.Request) error {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, err := io.WriteString(w, "ok")
		return err
	})
	s.route("GET /v1/me", accessSignedIn, s.me)
	s.route("POST /v1/machines", accessSignedIn, s.bindMachine)
	s.route("GET /v1/machines", accessSignedIn, s.machines)
	s.route("PUT /v1/repos/{o}/{r}/records/{kind}/{id...}", accessRepoWrite, s.putRecord)
	s.route("GET /v1/repos/{o}/{r}/records", accessRepoRead, s.records)
	s.route("GET /v1/repos/{o}/{r}/feed", accessRepoRead, s.feed)
	s.route("PUT /v1/repos/{o}/{r}/presence", accessRepoRead, s.putPresence)
	s.route("POST /v1/repos/{o}/{r}/commands", accessRepoWrite, s.sendCommand)
	s.route("GET /v1/repos/{o}/{r}/commands/{cid}", accessRepoRead, s.getCommand)
	s.route("POST /v1/repos/{o}/{r}/commands/{cid}/result", accessRepoWrite, s.commandResult)
	s.route("PUT /v1/repos/{o}/{r}/push/{device}", accessRepoRead, s.putPushDevice)
	s.route("DELETE /v1/repos/{o}/{r}/push/{device}", accessRepoRead, s.deletePushDevice)
	// The personal space: each handler reads and writes only the caller's own records.
	s.route("PUT /v1/me/records/reply/{id}", accessSignedIn, s.putReply)
	s.route("GET /v1/me/records/reply/{id}", accessSignedIn, s.reply)
	s.route("PUT /v1/telemetry", accessSignedIn, s.putTelemetry)
	s.route("GET /v1/admin/summary", accessAdmin, s.adminSummary)
	s.route("GET /v1/admin/users", accessAdmin, s.adminUsers)
	s.route("GET /admin/dashboard", accessAdmin, s.adminDashboard)
	// The browser cannot call GitHub's OAuth endpoints itself (they send no CORS headers), so
	// the dashboard signs in through these. They keep nothing and answer only what GitHub said.
	s.route("POST /admin/signin", accessPublic, s.adminSignIn)
	s.route("POST /admin/signin/poll", accessPublic, s.adminSignInPoll)
	// The dashboard page is public; it shows nothing until its sign-in passes the admin check.
	for _, a := range admin.Assets() {
		s.route("GET "+a.Path, accessPublic, func(w http.ResponseWriter, _ *http.Request) error {
			a.Write(w)
			return nil
		})
	}
	return s, nil
}

// ServeHTTP serves one request. Nothing the service answers is for a shared cache or for sniffing.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	s.mux.ServeHTTP(w, r)
}

// access is who may call a route. Every route declares one; accessUnset is the zero value so that
// forgetting to declare it is refused when the server starts, never served open.
type access int

const (
	accessUnset     access = iota
	accessPublic           // anyone, with no sign-in: /healthz, the sign-in relays, the dashboard page
	accessSignedIn         // any signed-in GitHub account
	accessRepoRead         // pull access to the repo in the path
	accessRepoWrite        // push access to the repo in the path
	accessAdmin            // admin access to the service's admin repo
)

func (a access) needsRepo() bool { return a == accessRepoRead || a == accessRepoWrite }

// route is one declared route and who may call it.
type route struct {
	pattern string
	access  access
}

// route registers a handler behind the sign-in and repo checks its access asks for. Every route
// goes through here: the checks run before the handler, so a handler reads the caller from the
// request (callerOf, repoOf) and does not sign anyone in itself.
func (s *Server) route(pattern string, a access, handle func(http.ResponseWriter, *http.Request) error) {
	if a < accessPublic || a > accessAdmin {
		panic(fmt.Sprintf("cloud: route %q declares no access", pattern))
	}
	s.routes = append(s.routes, route{pattern, a})
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		err := s.guard(a, r, &r)
		if err == nil {
			err = handle(w, r)
		}
		if err != nil {
			writeError(w, r, err)
		}
	})
}

// guard signs the request's caller in and checks the repo or admin access a asks for, then
// stores the caller and repo on *r for the handler.
func (s *Server) guard(a access, r *http.Request, out **http.Request) error {
	if a == accessPublic {
		return nil
	}
	c, err := s.signedIn(r)
	if err != nil {
		return err
	}
	ctx := context.WithValue(r.Context(), callerKey{}, c)
	if a == accessAdmin {
		if err := s.checkAdmin(r.Context(), c); err != nil {
			return err
		}
	}
	if a.needsRepo() {
		slug, err := wire.Slug(r.PathValue("o"), r.PathValue("r"))
		if err != nil {
			return badRequest(err)
		}
		n := needPull
		if a == accessRepoWrite {
			n = needPush
		}
		if err := s.checkAccess(r.Context(), c, slug, n); err != nil {
			return err
		}
		ctx = context.WithValue(ctx, repoKey{}, slug)
	}
	*out = r.WithContext(ctx)
	return nil
}

type (
	callerKey struct{}
	repoKey   struct{}
)

// callerOf is the signed-in account of a request on a route that is not public. It panics on a
// public route, which is a bug in the route's declaration, never a request's doing.
func callerOf(r *http.Request) caller {
	c, ok := r.Context().Value(callerKey{}).(caller)
	if !ok {
		panic("cloud: handler of a public route asked for the caller")
	}
	return c
}

// repoOf is the repo slug of a request on a repo route, whose caller has the access it declared.
func repoOf(r *http.Request) string {
	slug, ok := r.Context().Value(repoKey{}).(string)
	if !ok {
		panic("cloud: handler of a route with no repo asked for it")
	}
	return slug
}

// EndFeeds ends every open feed and every feed opened later, so an http.Server shutting down
// does not wait on them; its other requests run to the end.
func (s *Server) EndFeeds() { s.endFeeds.Do(func() { close(s.ending) }) }

// Close ends the feeds, lets the queued push notifications go out and closes the database.
func (s *Server) Close() error {
	s.EndFeeds()
	s.notifier.close()
	return s.store.close()
}

// apiError is an error answered with its status and wire code.
type apiError struct {
	status int
	code   string
	msg    string
}

func (e *apiError) Error() string { return e.msg }

func fail(status int, code, format string, args ...any) error {
	return &apiError{status: status, code: code, msg: fmt.Sprintf(format, args...)}
}

func badRequest(err error) error { return fail(http.StatusBadRequest, wire.CodeBadRequest, "%v", err) }

// writeError answers err: an apiError with its own status, GitHub refusals as 401 or 503, and
// anything else as a logged 500.
func writeError(w http.ResponseWriter, r *http.Request, err error) {
	var ae *apiError
	switch {
	case errors.As(err, &ae):
	case errors.Is(err, ghauth.ErrRejected):
		ae = &apiError{http.StatusUnauthorized, wire.CodeGitHub, err.Error()}
	case errors.Is(err, ghauth.ErrUnreachable), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		// A context ends while a check waits on GitHub; the caller has gone or given up.
		ae = &apiError{http.StatusServiceUnavailable, wire.CodeGitHubUnreachable, ghauth.ErrUnreachable.Error()}
	default:
		slog.Error("cloud request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		ae = &apiError{http.StatusInternalServerError, wire.CodeInternal, "the service failed"}
	}
	writeJSON(w, ae.status, wire.Error{Error: ae.msg, Code: ae.code})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Debug("cloud response not written", "err", err)
	}
}

// bodyRules is how a JSON request body is read: at most max bytes, and with unknown fields
// refused when strict.
type bodyRules struct {
	max    int64
	strict bool
}

// readJSON decodes the request body, at most wire.MaxBody, into v; unknown fields are ignored.
func readJSON(w http.ResponseWriter, r *http.Request, v any) error {
	return readBody(w, r, v, bodyRules{max: wire.MaxBody})
}

// readBody decodes the request body into v as the rules say.
func readBody(w http.ResponseWriter, r *http.Request, v any, rules bodyRules) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, rules.max))
	if rules.strict {
		dec.DisallowUnknownFields()
	}
	err := dec.Decode(v)
	if err == nil {
		if err = dec.Decode(new(json.RawMessage)); err == io.EOF {
			err = nil
		} else if err == nil {
			err = errors.New("more than one JSON value")
		}
	}
	if err != nil {
		return bodyError(err, rules.max, "bad JSON")
	}
	return nil
}

// bodyError answers a request body that could not be read: over maxBytes is a 413, anything
// else a 400 that says what was wrong.
func bodyError(err error, maxBytes int64, what string) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return fail(http.StatusRequestEntityTooLarge, wire.CodeTooLarge, "the request is over %d bytes", maxBytes)
	}
	return fail(http.StatusBadRequest, wire.CodeBadRequest, "%s: %v", what, err)
}

// caller is a signed-in GitHub account and its token.
type caller struct {
	ghauth.User
	token string
}

// signedIn returns the account of the request's bearer token.
func (s *Server) signedIn(r *http.Request) (caller, error) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || strings.TrimSpace(token) == "" {
		return caller{}, fail(http.StatusUnauthorized, wire.CodeGitHub, "sign in with GitHub")
	}
	u, err := s.gh.User(r.Context(), token)
	if err != nil {
		return caller{}, err
	}
	return caller{User: u, token: token}, nil
}

// need is the repo access a route needs.
type need int

const (
	needPull need = iota // read
	needPush             // write records, send commands
)

// checkAccess asks GitHub (or its cached answer) whether c has the access n to the repo slug.
func (s *Server) checkAccess(ctx context.Context, c caller, slug string, n need) error {
	a, err := s.gh.Repo(ctx, c.token, slug)
	switch {
	case err != nil:
		return err
	case n == needPush && !a.Push:
		return fail(http.StatusForbidden, wire.CodeRepo, "you need write access to %s on GitHub", slug)
	case !a.Pull:
		return fail(http.StatusForbidden, wire.CodeRepo, "you need read access to %s on GitHub", slug)
	}
	return nil
}

// checkAdmin asks GitHub (or its cached answer) whether c has admin access to the admin repo.
func (s *Server) checkAdmin(ctx context.Context, c caller) error {
	a, err := s.gh.Repo(ctx, c.token, s.adminRepo)
	if err != nil {
		return err
	}
	if !a.Admin {
		return fail(http.StatusForbidden, wire.CodeAdmin, "you need admin access to %s on GitHub", s.adminRepo)
	}
	return nil
}

// ownMachine returns the machine id when it is bound to c, and a 403 machine otherwise.
func (s *Server) ownMachine(ctx context.Context, c caller, machineID string) (machine, error) {
	m, err := s.store.machine(ctx, machineID)
	switch {
	case errors.Is(err, errNotFound) || err == nil && m.OwnerID != c.ID:
		return machine{}, fail(http.StatusForbidden, wire.CodeMachine, "machine %q is not one of your machines", machineID)
	case err != nil:
		return machine{}, err
	}
	return m, nil
}

// touch records that the machine was heard from. It is bookkeeping, so a failure is logged and
// does not fail the request.
func (s *Server) touch(ctx context.Context, machineID string, now time.Time) {
	if err := s.store.touchMachine(ctx, machineID, now); err != nil {
		slog.Warn("cloud machine last seen not saved", "machine", machineID, "err", err)
	}
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) error {
	c := callerOf(r)
	writeJSON(w, http.StatusOK, wire.Me{Login: c.Login, ID: c.ID})
	return nil
}

// maxNameLen is the longest machine name, in bytes.
const maxNameLen = 200

func (s *Server) bindMachine(w http.ResponseWriter, r *http.Request) error {
	c := callerOf(r)
	var in wire.MachineBind
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := wire.CheckMachineID(in.MachineID); err != nil {
		return badRequest(err)
	}
	m := machine{OwnerID: c.ID, Login: c.Login}
	m.MachineID, m.Name = in.MachineID, strings.TrimSpace(in.Name)
	if m.Name == "" {
		m.Name = in.MachineID
	}
	if len(m.Name) > maxNameLen {
		return fail(http.StatusBadRequest, wire.CodeBadRequest, "the name is over %d bytes", maxNameLen)
	}
	repos, err := slugSet(in.Repos)
	if err != nil {
		return badRequest(err)
	}
	m.Repos = repos
	now := stamp(s.now())
	switch err := s.store.bindMachine(r.Context(), m, now); {
	case errors.Is(err, errMachineTaken):
		return fail(http.StatusConflict, wire.CodeMachine, "%v", err)
	case err != nil:
		return err
	}
	m.LastSeenAt = now
	writeJSON(w, http.StatusOK, m.Machine)
	return nil
}

// slugSet checks and lowercases repo slugs, without repeats, in their first order.
func slugSet(in []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range in {
		slug, err := wire.ParseSlug(s)
		if err != nil {
			return nil, err
		}
		if !seen[slug] {
			seen[slug] = true
			out = append(out, slug)
		}
	}
	return out, nil
}

func (s *Server) machines(w http.ResponseWriter, r *http.Request) error {
	c := callerOf(r)
	ms, err := s.store.machinesOf(r.Context(), c.ID)
	if err != nil {
		return err
	}
	out := make([]wire.Machine, len(ms))
	for i, m := range ms {
		out[i] = m.Machine
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}
