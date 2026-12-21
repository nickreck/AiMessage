package bridge

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/nickreck/guild/internal/frames"
)

// fakeDaemon serves /v1/health and a terminal attach on a Unix socket, and reports the input it receives.
func fakeDaemon(t *testing.T) (socket string, input <-chan []byte) {
	t.Helper()
	socket = filepath.Join(t.TempDir(), "d.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan []byte, 4)
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/health", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != "" || r.Header.Get("X-Guild-Token") != "" {
			http.Error(w, "the token leaked to the daemon", http.StatusTeapot)
			return
		}
		io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("/v1/sessions/s1/attach", func(w http.ResponseWriter, r *http.Request) {
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: guild-terminal\r\nConnection: Upgrade\r\n\r\n")
		frames.Write(rw, 'S', []byte("hello"))
		rw.Flush()
		typ, payload, err := frames.Read(rw)
		if err == nil && typ == 'I' {
			got <- payload
		}
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { _ = srv.Close() })
	return socket, got
}

func start(t *testing.T, socket string, origins ...string) *Bridge {
	t.Helper()
	b, err := Start(Options{Socket: socket, Origins: origins})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}

func TestTokenIsRequired(t *testing.T) {
	socket, _ := fakeDaemon(t)
	b := start(t, socket)
	resp, err := http.Get(b.URL + "/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token: status %d, want 401", resp.StatusCode)
	}
	resp, err = http.Get(b.URL + "/v1/health?token=wrong")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token: status %d, want 401", resp.StatusCode)
	}
}

func TestProxiesToTheDaemonWithoutTheToken(t *testing.T) {
	socket, _ := fakeDaemon(t)
	b := start(t, socket)
	req, _ := http.NewRequest("GET", b.URL+"/v1/health?token="+b.Token, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"ok":true`) {
		t.Fatalf("status %d body %s", resp.StatusCode, body)
	}
}

func TestOnlyListedOriginsMayCall(t *testing.T) {
	socket, _ := fakeDaemon(t)
	b := start(t, socket, "http://wails.localhost")
	for origin, want := range map[string]int{"http://evil.example": http.StatusForbidden, "http://wails.localhost": http.StatusOK} {
		req, _ := http.NewRequest("GET", b.URL+"/v1/health", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("X-Guild-Token", b.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("origin %s: status %d, want %d", origin, resp.StatusCode, want)
		}
		if want == http.StatusOK && resp.Header.Get("Access-Control-Allow-Origin") != origin {
			t.Fatalf("origin %s: no CORS header", origin)
		}
	}
}

func TestAttachCarriesFramesBothWays(t *testing.T) {
	socket, input := fakeDaemon(t)
	b := start(t, socket)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, strings.Replace(b.URL, "http", "ws", 1)+"/attach?path=/v1/sessions/s1/attach&token="+b.Token, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	_, msg, err := ws.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if string(msg) != "Shello" {
		t.Fatalf("first message %q, want the snapshot frame", msg)
	}
	if err := ws.Write(ctx, websocket.MessageBinary, []byte("Ihi")); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-input:
		if string(got) != "hi" {
			t.Fatalf("daemon got %q", got)
		}
	case <-ctx.Done():
		t.Fatal("the daemon never got the input")
	}
}

func TestAttachRefusesOtherPaths(t *testing.T) {
	socket, _ := fakeDaemon(t)
	b := start(t, socket)
	for _, p := range []string{"/v1/sessions", "/etc/passwd", "/v1/x/attach\r\nHost: evil"} {
		resp, err := http.Get(b.URL + "/attach?token=" + b.Token + "&path=" + url.QueryEscape(p))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("path %q: status %d, want 400", p, resp.StatusCode)
		}
	}
}
