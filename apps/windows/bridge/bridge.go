// Package bridge connects the app's web UI to the Guild daemon. The daemon
// listens only on a Unix socket, which a web view cannot reach, so the bridge
// serves a small HTTP server on 127.0.0.1 that forwards /v1 requests to the
// socket (event streams included) and carries terminal attach streams over
// WebSockets. Every request must carry the random token the bridge was
// started with; nothing else on the machine can use it without that token.
package bridge

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/nickreck/guild/internal/frames"
	"github.com/nickreck/guild/internal/ipc"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/procgroup"
)

// Options configures a bridge.
type Options struct {
	// Assets, when set, is served at / (the dev server's way of showing the UI in a browser).
	Assets fs.FS
	// Origins may call the bridge from another origin (the Wails page). Same-origin requests are always allowed.
	Origins []string
	// Notify shows a desktop notification; nil ignores /app/notify.
	Notify func(title, body string) error
	// OpenURL opens a link in the default browser; nil uses the platform's opener.
	OpenURL func(url string) error
	// Socket is the daemon's socket; empty means the default (GUILD_HOME aware).
	Socket string
}

// Bridge is a running bridge.
type Bridge struct {
	URL   string // http://127.0.0.1:PORT
	Token string
	opt   Options
	srv   *http.Server
	ln    net.Listener

	startMu sync.Mutex
}

// Start listens on a random loopback port and serves until Close.
func Start(opt Options) (*Bridge, error) {
	if opt.Socket == "" {
		opt.Socket = paths.Socket()
	}
	tok := make([]byte, 24)
	if _, err := rand.Read(tok); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	b := &Bridge{URL: "http://" + ln.Addr().String(), Token: hex.EncodeToString(tok), opt: opt, ln: ln}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/", b.guard(b.proxy))
	mux.HandleFunc("/attach", b.guard(b.attach))
	mux.HandleFunc("/app/notify", b.guard(b.notify))
	mux.HandleFunc("/app/open", b.guard(b.open))
	mux.HandleFunc("/app/info", b.guard(b.info))
	if opt.Assets != nil {
		mux.Handle("/", http.FileServerFS(opt.Assets))
	}
	b.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = b.srv.Serve(ln) }()
	return b, nil
}

// Close stops the server.
func (b *Bridge) Close() error { return b.srv.Close() }

// guard checks the token (header, or query for EventSource and WebSocket,
// which cannot set headers) and answers CORS for the allowed origins.
func (b *Bridge) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && origin != b.URL {
			allowed := false
			for _, o := range b.opt.Origins {
				if strings.EqualFold(o, origin) {
					allowed = true
				}
			}
			if !allowed {
				http.Error(w, "origin not allowed", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Guild-Token")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE")
			w.Header().Set("Vary", "Origin")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		tok := r.Header.Get("X-Guild-Token")
		if tok == "" {
			tok = r.URL.Query().Get("token")
		}
		if subtle.ConstantTimeCompare([]byte(tok), []byte(b.Token)) != 1 {
			http.Error(w, "missing or wrong token", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func (b *Bridge) dial(ctx context.Context) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "unix", b.opt.Socket)
}

func (b *Bridge) transport() *http.Transport {
	return &http.Transport{
		DialContext:     func(ctx context.Context, _, _ string) (net.Conn, error) { return b.dial(ctx) },
		MaxIdleConns:    16,
		IdleConnTimeout: 30 * time.Second,
	}
}

// proxy forwards a /v1 request to the daemon, starting the daemon first if
// it is not running. FlushInterval -1 streams /v1/events as it arrives.
func (b *Bridge) proxy(w http.ResponseWriter, r *http.Request) {
	if err := b.EnsureDaemon(); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	q := r.URL.Query()
	q.Del("token")
	target := &url.URL{Scheme: "http", Host: "guild", Path: r.URL.Path, RawQuery: q.Encode()}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL = target
			pr.Out.Host = "guild"
			pr.Out.Header.Del("X-Guild-Token")
			pr.Out.Header.Del("Origin")
		},
		Transport:     b.transport(),
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			writeError(w, http.StatusBadGateway, "the Guild daemon is not reachable: "+err.Error())
		},
	}
	rp.ServeHTTP(w, r)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	fmt.Fprintf(w, "{\"error\":%q}\n", msg)
}

// healthy reports whether the daemon answers /v1/health.
func (b *Bridge) healthy() bool {
	c := &http.Client{Transport: b.transport(), Timeout: 2 * time.Second}
	resp, err := c.Get("http://guild/v1/health")
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// EnsureDaemon starts `guild daemon` when nothing answers on the socket, the
// way the command line does, and waits up to ten seconds for it.
func (b *Bridge) EnsureDaemon() error {
	if b.healthy() {
		return nil
	}
	b.startMu.Lock()
	defer b.startMu.Unlock()
	if b.healthy() {
		return nil
	}
	if err := ipc.CheckPath(b.opt.Socket); err != nil {
		return err
	}
	exe, err := guildExe()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "daemon")
	procgroup.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting the Guild daemon: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if b.healthy() {
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return errors.New("the Guild daemon did not start; run guild doctor in a terminal")
}

// guildExe finds the command line: next to this program first (build.ps1 installs both into one folder), then on PATH.
func guildExe() (string, error) {
	name := "guild"
	if runtime.GOOS == "windows" {
		name = "guild.exe"
	}
	if self, err := os.Executable(); err == nil {
		p := filepath.Join(filepath.Dir(self), name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	paths.WidenPath()
	if p, err := exec.LookPath("guild"); err == nil {
		return p, nil
	}
	return "", errors.New("guild was not found next to the app or on PATH; run scripts\\windows\\build.ps1")
}

// attach carries one terminal over a WebSocket. A binary message from the daemon side is a frame type byte and its
// payload; from the page, the same ('I' input, 'R' resize). ?path= is the daemon path (/v1/sessions/ID/attach or
// /v1/terminals/ID/attach).
func (b *Bridge) attach(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if !strings.HasPrefix(path, "/v1/") || !strings.HasSuffix(path, "/attach") || strings.ContainsAny(path, "\r\n ") {
		http.Error(w, "bad path", http.StatusBadRequest)
		return
	}
	if err := b.EnsureDaemon(); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true}) // the token is the check
	if err != nil {
		return
	}
	ws.SetReadLimit(frames.MaxPayload + 1)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	conn, err := b.dial(ctx)
	if err != nil {
		_ = ws.Close(websocket.StatusInternalError, "daemon unreachable")
		return
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "GET "+path+" HTTP/1.1\r\nHost: guild\r\nUpgrade: guild-terminal\r\nConnection: Upgrade\r\n\r\n"); err != nil {
		return
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		_ = ws.Close(websocket.StatusInternalError, "attach failed")
		return
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		_ = ws.Close(websocket.StatusPolicyViolation, truncate(strings.TrimSpace(string(body)), 120))
		return
	}
	go func() {
		defer cancel()
		for {
			typ, payload, err := frames.Read(br)
			if err != nil {
				return
			}
			msg := make([]byte, 1+len(payload))
			msg[0] = typ
			copy(msg[1:], payload)
			if err := ws.Write(ctx, websocket.MessageBinary, msg); err != nil {
				return
			}
		}
	}()
	for {
		_, msg, err := ws.Read(ctx)
		if err != nil {
			_ = ws.CloseNow()
			return
		}
		if len(msg) == 0 {
			continue
		}
		if msg[0] == 'R' && len(msg) != 5 {
			continue
		}
		if err := frames.Write(conn, msg[0], msg[1:]); err != nil {
			return
		}
	}
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (b *Bridge) notify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	title, body := r.FormValue("title"), r.FormValue("body")
	if b.opt.Notify != nil {
		if err := b.opt.Notify(title, body); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// open opens an http(s) link in the default browser (pull requests, docs).
func (b *Bridge) open(w http.ResponseWriter, r *http.Request) {
	link := r.FormValue("url")
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		http.Error(w, "only http and https links open", http.StatusBadRequest)
		return
	}
	opener := b.opt.OpenURL
	if opener == nil {
		opener = openDefault
	}
	if err := opener(u.String()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func openDefault(link string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", link).Start()
	case "darwin":
		return exec.Command("open", link).Start()
	default:
		return exec.Command("xdg-open", link).Start()
	}
}

// info tells the page about the machine: the platform (for key labels) and the data folder.
func (b *Bridge) info(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, "{\"platform\":%q,\"home\":%q}\n", runtime.GOOS, paths.Home())
}

// ResizePayload is exported for tests: two big-endian uint16, columns then rows.
func ResizePayload(cols, rows int) []byte {
	p := make([]byte, 4)
	binary.BigEndian.PutUint16(p, uint16(cols))
	binary.BigEndian.PutUint16(p[2:], uint16(rows))
	return p
}
