package daemon

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/nickreck/guild/internal/remote"
	"github.com/nickreck/guild/internal/store"
)

// remoteRoutes are the routeTable patterns a paired phone may call; every other route is 404 on
// the remote listener. A phone has the Mac app's rights on these, nothing more: no settings,
// tools, terminals, quitting, or the work sessions' own routes.
var remoteRoutes = []string{
	"GET /v1/health",
	"GET /v1/events",
	"POST /v1/viewing",
	"POST /v1/remote/pair",
	"GET /v1/sessions",
	"POST /v1/sessions",
	"POST /v1/sessions/preflight",
	"GET /v1/sessions/{id}",
	"GET /v1/sessions/{id}/chat",
	"GET /v1/sessions/{id}/chat/messages",
	"POST /v1/sessions/{id}/chat/send",
	"POST /v1/sessions/{id}/chat/interrupt",
	"POST /v1/sessions/{id}/chat/permission",
	"GET /v1/repos",
	"GET /v1/models",
	"GET /v1/work",
	"POST /v1/work",
	"GET /v1/work/summaries",
	"GET /v1/work/questions",
	"GET /v1/work/policy",
	"GET /v1/work/{id}",
	"GET /v1/work/{id}/entries",
	"GET /v1/work/{id}/plans",
	"GET /v1/work/{id}/plans/{version}",
	"GET /v1/work/{id}/graph",
	"GET /v1/work/{id}/questions",
	"GET /v1/work/{id}/chat",
	"GET /v1/work/{id}/pr",
	"POST /v1/work/{id}/answer",
	"POST /v1/work/{id}/approve",
	"POST /v1/work/{id}/reject",
	"POST /v1/work/{id}/message",
	"POST /v1/work/{id}/pause",
	"POST /v1/work/{id}/resume",
	"POST /v1/work/{id}/cancel",
	"POST /v1/work/{id}/chat/read",
}

// remoteOpenRoutes need no sign-in: the liveness check, and pairing, which checks its own.
var remoteOpenRoutes = map[string]bool{
	"GET /v1/health":       true,
	"POST /v1/remote/pair": true,
}

// remoteBodyLimit is the largest request body a phone may send, as on the local socket.
const remoteBodyLimit = 2 << 20

// Which part of a remote sign-in failed, in a 401 or 403 body.
const (
	remotePartDevice = "device"
	remotePartGitHub = "github"
	remotePartCode   = "code"
)

// RemoteAuthError is the body of a remote 401 (and of a 403 for a bad pairing code): the reason in
// plain words and which part failed. It never quotes a token or code.
type RemoteAuthError struct {
	Error string `json:"error"`
	// Part is device (pair the phone again), github (sign in with GitHub again) or code (the
	// pairing code).
	Part string `json:"part"`
}

// remoteKey marks a request that came in over the remote listener.
type remoteKey struct{}

// fromRemote reports whether the request came in over the remote listener.
func fromRemote(ctx context.Context) bool {
	return ctx.Value(remoteKey{}) != nil
}

// remoteHandler serves the remote routes: 404 for any other route, then the device token and the
// GitHub sign-in are checked (except for the open routes) before the request reaches its handler.
func (s *Server) remoteHandler() http.Handler {
	mux := http.NewServeMux()
	allowed := map[string]bool{}
	for _, p := range remoteRoutes {
		allowed[p] = true
	}
	for _, rt := range s.routeTable() {
		if allowed[rt.pattern] {
			mux.HandleFunc(rt.pattern, rt.handler)
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// An empty pattern is no route at all, or the wrong method for one: both are 404 here.
		_, pattern := mux.Handler(r)
		if pattern == "" {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, remoteBodyLimit)
		ctx := context.WithValue(r.Context(), remoteKey{}, true)
		if !remoteOpenRoutes[pattern] {
			dev, ghToken, ok := s.authRemote(w, r)
			if !ok {
				return
			}
			var done func()
			if ctx, done, ok = s.remoteState().track(ctx, dev, ghToken); !ok {
				writeAuthErr(w, remotePartDevice, deviceRevokedMsg)
				return
			}
			defer done()
		}
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
}

// authRemote checks a remote request's device token and GitHub token, and writes the 401 (or 503
// when GitHub cannot be asked) itself when they do not pass.
func (s *Server) authRemote(w http.ResponseWriter, r *http.Request) (store.RemoteDevice, string, bool) {
	deviceToken, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !bearer || deviceToken == "" {
		writeAuthErr(w, remotePartDevice, "This phone is not paired with this Mac. Pair it again.")
		return store.RemoteDevice{}, "", false
	}
	ghToken := r.Header.Get("X-GitHub-Token")
	if ghToken == "" {
		writeAuthErr(w, remotePartGitHub, "Sign in with GitHub again.")
		return store.RemoteDevice{}, "", false
	}
	dev, err := s.store.RemoteDeviceByToken(remote.HashToken(deviceToken))
	if errors.Is(err, store.ErrNoDevice) {
		writeAuthErr(w, remotePartDevice, deviceRevokedMsg)
		return store.RemoteDevice{}, "", false
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return store.RemoteDevice{}, "", false
	}
	ra := s.remoteState()
	login, err := ra.checker.Check(r.Context(), ghToken)
	if !writeGitHubErr(w, err) {
		return store.RemoteDevice{}, "", false
	}
	if !strings.EqualFold(login, dev.GitHubLogin) {
		writeAuthErr(w, remotePartGitHub, "This GitHub account is not the one this phone was paired with. Sign in with GitHub again.")
		return store.RemoteDevice{}, "", false
	}
	ra.noteSeen(s.store, dev.ID)
	return dev, ghToken, true
}

// writeGitHubErr writes the reply for a failed GitHub check and reports whether err is nil.
func writeGitHubErr(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, remote.ErrGitHubRejected):
		writeAuthErr(w, remotePartGitHub, "This GitHub sign-in is not allowed on this Mac. Sign in with GitHub again.")
	default:
		writeErr(w, http.StatusServiceUnavailable, remote.ErrGitHubUnreachable.Error())
	}
	return false
}

// deviceRevokedMsg is the 401 for a device token that is unknown or was revoked.
const deviceRevokedMsg = "This phone was disconnected from this Mac. Pair it again."

func writeAuthErr(w http.ResponseWriter, part, msg string) {
	writeJSON(w, http.StatusUnauthorized, RemoteAuthError{Error: msg, Part: part})
}

// noteSeen writes a device's last_seen_at, at most once every remoteSeenEvery.
func (ra *remoteAccess) noteSeen(st *store.Store, id string) {
	now := ra.now()
	ra.callsMu.Lock()
	due := now.Sub(ra.seen[id]) >= remoteSeenEvery
	if due {
		ra.seen[id] = now
	}
	ra.callsMu.Unlock()
	if due {
		if err := st.TouchRemoteDevice(id, now); err != nil {
			slog.Warn("remote device last seen", "err", err)
		}
	}
}

// track registers a device's request so revoking the device ends it, and re-checks its GitHub
// token at every recheck tick while it runs (an events stream runs for hours), ending it when the
// check fails. done unregisters it. It reports false, with nothing registered, when the device was
// revoked since its token was checked.
func (ra *remoteAccess) track(ctx context.Context, dev store.RemoteDevice, ghToken string) (context.Context, func(), bool) {
	ctx, cancel := context.WithCancel(ctx)
	call := &remoteCall{cancel: cancel}
	ra.callsMu.Lock()
	if ra.revoked[dev.ID] {
		ra.callsMu.Unlock()
		cancel()
		return ctx, nil, false
	}
	if ra.calls[dev.ID] == nil {
		ra.calls[dev.ID] = map[*remoteCall]struct{}{}
	}
	ra.calls[dev.ID][call] = struct{}{}
	ra.callsMu.Unlock()
	go func() {
		ticks, stop := ra.recheck()
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticks:
				if login, err := ra.checker.Check(ctx, ghToken); err != nil || !strings.EqualFold(login, dev.GitHubLogin) {
					cancel()
					return
				}
			}
		}
	}()
	return ctx, func() {
		cancel()
		ra.callsMu.Lock()
		delete(ra.calls[dev.ID], call)
		if len(ra.calls[dev.ID]) == 0 {
			delete(ra.calls, dev.ID)
		}
		ra.callsMu.Unlock()
	}, true
}

// endDevice ends every request of a revoked device in flight, and any that passed the token check
// before the revoke but was not registered yet.
func (ra *remoteAccess) endDevice(id string) {
	ra.callsMu.Lock()
	defer ra.callsMu.Unlock()
	ra.revoked[id] = true
	for call := range ra.calls[id] {
		call.cancel()
	}
	delete(ra.seen, id)
}
