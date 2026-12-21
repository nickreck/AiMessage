package daemon

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/remote"
)

// Remote access serves a deny-by-default subset of the API to paired phones over TLS on
// remote_port. See docs/remote-access.md for the security model.

// remoteRecheckEvery is how often a long-lived remote request re-checks its GitHub token.
const remoteRecheckEvery = 5 * time.Minute

// remotePingEvery is how often a remote events stream gets an SSE comment, so phones and the
// networks between notice a dead connection.
const remotePingEvery = 30 * time.Second

// remoteSeenEvery is how often a device's last_seen_at is written at most.
const remoteSeenEvery = time.Minute

// remoteShutdownWait bounds how long shutdown waits for remote requests to finish.
const remoteShutdownWait = 2 * time.Second

// remoteAccess is the remote listener and what its requests need. Tests may set the fields above
// mu before the first use; zero values get the production defaults.
type remoteAccess struct {
	// githubAPI is the GitHub API the token check asks.
	githubAPI string
	// ghBin is the gh command asked for the Mac's own GitHub login.
	ghBin string
	// now is the clock of the token cache, pairing codes and last-seen times.
	now func() time.Time
	// recheck returns the ticks at which a long-lived remote request re-checks its GitHub token,
	// and a function that stops them.
	recheck func() (<-chan time.Time, func())
	// pingEvery is how often a remote events stream gets a ping comment.
	pingEvery time.Duration

	once    sync.Once
	checker *remote.Checker
	pairing *remote.Pairing

	// mu guards the listener state and serializes changes to it.
	mu        sync.Mutex
	server    *http.Server
	port      int // the bound port while listening
	wantPort  int // remote_port the listener was started for
	listenErr string
	cert      *remote.Cert
	// ghLogin is the Mac's own gh login, asked once, the allowed account when
	// remote_github_logins is empty.
	ghLogin string

	// callsMu guards calls, revoked and seen.
	callsMu sync.Mutex
	// calls are the cancel functions of each device's requests in flight, so revoking a device
	// ends its streams.
	calls map[string]map[*remoteCall]struct{}
	// revoked are the devices revoked while the daemon runs, so a request that passed the token
	// check just before its device was revoked is not served.
	revoked map[string]bool
	// seen is when each device's last_seen_at was last written.
	seen map[string]time.Time
}

// remoteCall is one request of a paired device in flight.
type remoteCall struct{ cancel context.CancelFunc }

// init fills the defaults of the fields tests did not set.
func (ra *remoteAccess) init() *remoteAccess {
	ra.once.Do(func() {
		if ra.githubAPI == "" {
			ra.githubAPI = remote.GitHubAPI
		}
		if ra.ghBin == "" {
			ra.ghBin = "gh"
		}
		if ra.now == nil {
			ra.now = time.Now
		}
		if ra.recheck == nil {
			ra.recheck = func() (<-chan time.Time, func()) {
				t := time.NewTicker(remoteRecheckEvery)
				return t.C, t.Stop
			}
		}
		if ra.pingEvery == 0 {
			ra.pingEvery = remotePingEvery
		}
		ra.checker = remote.NewChecker(ra.githubAPI, ra.now)
		ra.pairing = remote.NewPairing(ra.now)
		ra.calls = map[string]map[*remoteCall]struct{}{}
		ra.revoked = map[string]bool{}
		ra.seen = map[string]time.Time{}
	})
	return ra
}

// remoteState returns the remote access state, ready to use.
func (s *Server) remoteState() *remoteAccess { return s.remote.init() }

// startRemote starts the remote listener at daemon start when remote access is on. A failure
// is kept in the status (listen_error) and the daemon carries on without it.
func (s *Server) startRemote() {
	cfg, err := s.store.LoadConfig()
	if err != nil {
		slog.Warn("remote access not started", "err", err)
		return
	}
	if !cfg.RemoteEnabled {
		return
	}
	ra := s.remoteState()
	ra.mu.Lock()
	defer ra.mu.Unlock()
	allowed, err := ra.allowedLogins(cfg)
	if err != nil {
		ra.listenErr = err.Error()
		slog.Warn("remote access not started", "err", err)
		return
	}
	s.applyRemoteLocked(cfg, allowed)
}

// allowedLogins is remote_github_logins, or the Mac's own gh login when it is empty. Call with
// mu held.
func (ra *remoteAccess) allowedLogins(cfg config.Config) ([]string, error) {
	if len(cfg.RemoteGitHubLogins) > 0 {
		return cfg.RemoteGitHubLogins, nil
	}
	if ra.ghLogin == "" {
		login, err := remote.GHLogin(context.Background(), ra.ghBin)
		if err != nil {
			return nil, err
		}
		ra.ghLogin = login
	}
	return []string{ra.ghLogin}, nil
}

// applyRemoteLocked makes the listener match cfg: started on remote_port when on, stopped when
// off. allowed are the GitHub logins in force; setting them forgets every cached GitHub answer.
// A port that cannot be bound is kept in listenErr. Call with mu held.
func (s *Server) applyRemoteLocked(cfg config.Config, allowed []string) {
	ra := s.remoteState()
	ra.checker.SetAllowed(allowed)
	if !cfg.RemoteEnabled {
		ra.stopLocked()
		ra.listenErr = ""
		return
	}
	if ra.server != nil && ra.wantPort == cfg.RemotePort {
		return
	}
	ra.stopLocked()
	ra.listenErr = ""
	if ra.cert == nil {
		addrs := remote.LocalAddresses()
		cert, err := remote.LoadOrCreateCert(filepath.Join(paths.Home(), "remote"), addrs.Names, addrs.IPs, ra.now())
		if err != nil {
			ra.listenErr = "Could not make the security certificate: " + err.Error()
			slog.Warn("remote access certificate", "err", err)
			return
		}
		ra.cert = &cert
	}
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", cfg.RemotePort))
	if err != nil {
		ra.listenErr = listenError(cfg.RemotePort, err)
		slog.Warn("remote access listener", "port", cfg.RemotePort, "err", err)
		return
	}
	srv := &http.Server{
		Handler:           s.remoteHandler(),
		ReadHeaderTimeout: 10 * time.Second,
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{ra.cert.TLS}},
		ErrorLog:          slog.NewLogLogger(slog.Default().Handler(), slog.LevelDebug),
	}
	ra.server, ra.wantPort, ra.port = srv, cfg.RemotePort, ln.Addr().(*net.TCPAddr).Port
	go func() {
		if err := srv.ServeTLS(ln, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Warn("remote access stopped", "err", err)
		}
	}()
	slog.Info("remote access listening", "port", ra.port)
}

// listenError says in plain words why the port could not be listened on.
func listenError(port int, err error) string {
	if errors.Is(err, syscall.EADDRINUSE) {
		return fmt.Sprintf("Port %d is already in use by another app. Choose another port.", port)
	}
	return fmt.Sprintf("Could not listen on port %d: %v", port, err)
}

// stopLocked closes the listener and every remote connection. Call with mu held.
func (ra *remoteAccess) stopLocked() {
	if ra.server == nil {
		return
	}
	_ = ra.server.Close()
	ra.server, ra.port, ra.wantPort = nil, 0, 0
	slog.Info("remote access stopped")
}

// shutdownRemote lets remote requests finish (event streams end on quit) and closes the
// listener, at daemon shutdown.
func (s *Server) shutdownRemote() {
	ra := s.remoteState()
	ra.mu.Lock()
	defer ra.mu.Unlock()
	if ra.server == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), remoteShutdownWait)
	defer cancel()
	_ = ra.server.Shutdown(ctx)
	ra.stopLocked()
}

// RemoteStatus is the state of remote access.
type RemoteStatus struct {
	Enabled bool `json:"enabled"`
	// Port is the port phones connect to: the bound port while listening, else remote_port.
	Port      int  `json:"port"`
	Listening bool `json:"listening"`
	// ListenError says why remote access is on but not listening; empty otherwise.
	ListenError string `json:"listen_error"`
	// Fingerprint is the lowercase hex SHA-256 of the certificate phones pin; empty until remote
	// access is first turned on after the daemon starts.
	Fingerprint string `json:"fingerprint"`
	// Hosts are the addresses a phone tries, in order: the .local name, then the IP addresses.
	Hosts []string `json:"hosts"`
	// AllowedLogins are the GitHub accounts a phone may sign in with: remote_github_logins, or the
	// Mac's own gh account when that is empty (once it is known).
	AllowedLogins []string `json:"allowed_logins"`
}

// statusLocked is the remote status for cfg. Call with mu held.
func (ra *remoteAccess) statusLocked(cfg config.Config) RemoteStatus {
	st := RemoteStatus{
		Enabled:       cfg.RemoteEnabled,
		Port:          cfg.RemotePort,
		Listening:     ra.server != nil,
		Hosts:         []string{},
		AllowedLogins: slices.Clone(cfg.RemoteGitHubLogins),
	}
	if len(st.AllowedLogins) == 0 && ra.ghLogin != "" {
		st.AllowedLogins = []string{ra.ghLogin}
	}
	if st.AllowedLogins == nil {
		st.AllowedLogins = []string{}
	}
	if cfg.RemoteEnabled {
		st.ListenError = ra.listenErr
		st.Hosts = remote.LocalAddresses().Hosts()
	}
	if st.Listening {
		st.Port = ra.port
	}
	if ra.cert != nil {
		st.Fingerprint = ra.cert.Fingerprint
	}
	return st
}

// cleanLogins trims the logins and drops empty and repeated ones (GitHub logins ignore case).
func cleanLogins(logins []string) []string {
	out := []string{}
	for _, l := range logins {
		l = strings.TrimSpace(l)
		if l != "" && !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, l) }) {
			out = append(out, l)
		}
	}
	return out
}
