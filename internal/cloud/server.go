// Package cloud is the hosted Guild service. It keeps each GitHub repo's synced records (work,
// sessions, chat, todos, memory, repo settings), streams them to readers, and relays commands to
// the machine that owns their target. Agents never run here: the owning Mac runs every command.
// Access follows GitHub: pull access to a repo lets a caller read it, push access lets them write
// records and send commands.
package cloud

import (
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

	"github.com/nickreck/guild/internal/cloud/ghauth"
	"github.com/nickreck/guild/internal/cloud/wire"
)

// DefaultPingInterval is how often an idle feed sends a comment, well inside CloudFront's 30s
// origin timeout.
const DefaultPingInterval = 15 * time.Second

// Options configures a Server.
type Options struct {
	// DB is the path of the SQLite database, created when missing.
	DB string
	// GitHubAPI is the GitHub REST API to check tokens with; empty means ghauth.API.
	GitHubAPI string
	// Now reads the time; nil means time.Now.
	Now func() time.Time
	// PingInterval is how often an idle feed pings; zero means DefaultPingInterval.
	PingInterval time.Duration
}

// Server serves the cloud API.
type Server struct {
	store *store
	gh    *ghauth.Checker
	now   func() time.Time
	ping  time.Duration
	hub   *hub
	mux   *http.ServeMux

	endFeeds sync.Once
	ending   chan struct{} // closed by EndFeeds
}

// New opens the database and returns the server. Close it when done.
func New(o Options) (*Server, error) {
	if o.GitHubAPI == "" {
		o.GitHubAPI = ghauth.API
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.PingInterval <= 0 {
		o.PingInterval = DefaultPingInterval
	}
	st, err := openStore(o.DB)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", o.DB, err)
	}
	s := &Server{
		store:  st,
		gh:     ghauth.NewChecker(o.GitHubAPI, o.Now),
		now:    o.Now,
		ping:   o.PingInterval,
		hub:    newHub(),
		mux:    http.NewServeMux(),
		ending: make(chan struct{}),
	}
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "ok")
	})
	for _, r := range []struct {
		pattern string
		handle  func(http.ResponseWriter, *http.Request) error
	}{
		{"GET /v1/me", s.me},
		{"POST /v1/machines", s.bindMachine},
		{"GET /v1/machines", s.machines},
		{"PUT /v1/repos/{o}/{r}/records/{kind}/{id...}", s.putRecord},
		{"GET /v1/repos/{o}/{r}/records", s.records},
		{"GET /v1/repos/{o}/{r}/feed", s.feed},
		{"POST /v1/repos/{o}/{r}/commands", s.sendCommand},
		{"GET /v1/repos/{o}/{r}/commands/{cid}", s.getCommand},
		{"POST /v1/repos/{o}/{r}/commands/{cid}/result", s.commandResult},
	} {
		s.mux.HandleFunc(r.pattern, func(w http.ResponseWriter, req *http.Request) {
			if err := r.handle(w, req); err != nil {
				writeError(w, req, err)
			}
		})
	}
	return s, nil
}

// ServeHTTP serves one request.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

// EndFeeds ends every open feed and every feed opened later, so an http.Server shutting down
// does not wait on them; its other requests run to the end.
func (s *Server) EndFeeds() { s.endFeeds.Do(func() { close(s.ending) }) }

// Close ends the feeds and closes the database.
func (s *Server) Close() error {
	s.EndFeeds()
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

// readJSON decodes the request body, at most wire.MaxBody, into v.
func readJSON(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, wire.MaxBody))
	err := dec.Decode(v)
	if err == nil {
		if err = dec.Decode(new(json.RawMessage)); err == io.EOF {
			err = nil
		} else if err == nil {
			err = errors.New("more than one JSON value")
		}
	}
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		return fail(http.StatusRequestEntityTooLarge, wire.CodeTooLarge, "the request is over %d bytes", wire.MaxBody)
	case err != nil:
		return fail(http.StatusBadRequest, wire.CodeBadRequest, "bad JSON: %v", err)
	}
	return nil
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

// inRepo returns the signed-in caller and the repo slug of the request's path, checking that
// the caller has the access the route needs there.
func (s *Server) inRepo(r *http.Request, n need) (caller, string, error) {
	slug, err := wire.Slug(r.PathValue("o"), r.PathValue("r"))
	if err != nil {
		return caller{}, "", badRequest(err)
	}
	c, err := s.signedIn(r)
	if err != nil {
		return caller{}, "", err
	}
	if err := s.checkAccess(r.Context(), c, slug, n); err != nil {
		return caller{}, "", err
	}
	return c, slug, nil
}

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
	c, err := s.signedIn(r)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, wire.Me{Login: c.Login, ID: c.ID})
	return nil
}

// maxNameLen is the longest machine name, in bytes.
const maxNameLen = 200

func (s *Server) bindMachine(w http.ResponseWriter, r *http.Request) error {
	c, err := s.signedIn(r)
	if err != nil {
		return err
	}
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
	if m.Repos, err = slugSet(in.Repos); err != nil {
		return badRequest(err)
	}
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
	c, err := s.signedIn(r)
	if err != nil {
		return err
	}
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
