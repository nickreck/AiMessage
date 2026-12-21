package daemon

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/remote"
	"github.com/nickreck/guild/internal/remote/remotetest"
	"github.com/nickreck/guild/internal/store"
)

// The GitHub tokens the fake GitHub knows, and the Mac's own login (the gh stub's answer).
const (
	ghOcto    = "gho_octo_token"
	ghMona    = "gho_mona_token"
	macLogin  = "octocat"
	monaLogin = "mona"
)

// remoteHarness is the daemon API with a fake GitHub, a gh that is logged in as octocat, a clock
// and re-check ticks the test drives, and its log captured.
type remoteHarness struct {
	*harness
	gh     *remotetest.GitHub
	clock  *remotetest.Clock
	ticks  chan time.Time
	logs   *syncBuffer
	client *http.Client
}

// syncBuffer is a log sink handlers may write from several goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newRemoteHarness(t *testing.T) *remoteHarness {
	t.Helper()
	logs := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	h := newHarness(t)
	stubGHLogin(t, h, "echo "+macLogin)
	rh := &remoteHarness{harness: h, gh: remotetest.NewGitHub(t), clock: remotetest.NewClock(), ticks: make(chan time.Time), logs: logs}
	rh.gh.SetLogin(ghOcto, macLogin)
	rh.gh.SetLogin(ghMona, monaLogin)
	ra := &h.srv.remote
	ra.githubAPI = rh.gh.URL
	ra.now = rh.clock.Now
	ra.recheck = func() (<-chan time.Time, func()) { return rh.ticks, func() {} }
	ra.pingEvery = time.Hour
	rh.client = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	t.Cleanup(func() {
		h.srv.shutdownRemote()
		rh.client.CloseIdleConnections()
	})
	return rh
}

// stubGHLogin puts a gh on the harness's PATH that runs body.
func stubGHLogin(t *testing.T, h *harness, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(h.home, "bin", "gh"), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// enable turns remote access on, on a free port, and returns the status.
func (rh *remoteHarness) enable(extra map[string]any) RemoteStatus {
	rh.t.Helper()
	body := map[string]any{"enabled": true, "port": 0}
	for k, v := range extra {
		body[k] = v
	}
	var st RemoteStatus
	rh.want(200, "POST", "/v1/remote", body, &st)
	if !st.Listening || st.Port == 0 {
		rh.t.Fatalf("not listening: %+v", st)
	}
	return st
}

func (rh *remoteHarness) baseURL() string {
	rh.srv.remote.mu.Lock()
	defer rh.srv.remote.mu.Unlock()
	return "https://127.0.0.1:" + strconv.Itoa(rh.srv.remote.port)
}

// creds are the two tokens a phone sends; empty ones are left out.
type creds struct{ device, github string }

func (rh *remoteHarness) request(method, path string, c creds, body any) *http.Request {
	rh.t.Helper()
	var rd io.Reader = http.NoBody
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, rh.baseURL()+path, rd)
	if err != nil {
		rh.t.Fatal(err)
	}
	if c.device != "" {
		req.Header.Set("Authorization", "Bearer "+c.device)
	}
	if c.github != "" {
		req.Header.Set("X-GitHub-Token", c.github)
	}
	return req
}

// remote sends a request over the remote listener and returns the status and body.
func (rh *remoteHarness) remote(method, path string, c creds, body any) (int, string) {
	rh.t.Helper()
	resp, err := rh.client.Do(rh.request(method, path, c, body))
	if err != nil {
		rh.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

// wantAuthErr checks a remote reply is code with the given part.
func (rh *remoteHarness) wantAuthErr(what string, code int, body string, gotCode int, part string) {
	rh.t.Helper()
	var e RemoteAuthError
	_ = json.Unmarshal([]byte(body), &e)
	if gotCode != code || e.Part != part || e.Error == "" {
		rh.t.Fatalf("%s: %d %s, want %d with part %q", what, gotCode, body, code, part)
	}
}

// pairingCode makes a pairing code on the Mac.
func (rh *remoteHarness) pairingCode() RemotePairing {
	rh.t.Helper()
	var p RemotePairing
	rh.want(200, "POST", "/v1/remote/pairing", nil, &p)
	return p
}

// pair pairs a phone signed in with ghToken and returns its device token.
func (rh *remoteHarness) pair(ghToken string) RemotePairReply {
	rh.t.Helper()
	code, body := rh.remote("POST", "/v1/remote/pair", creds{github: ghToken}, RemotePairRequest{Code: rh.pairingCode().Code, DeviceName: "Test phone"})
	if code != 200 {
		rh.t.Fatalf("pair: %d %s", code, body)
	}
	var reply RemotePairReply
	if err := json.Unmarshal([]byte(body), &reply); err != nil {
		rh.t.Fatal(err)
	}
	return reply
}

func TestRemoteDisabledByDefault(t *testing.T) {
	rh := newRemoteHarness(t)
	var st RemoteStatus
	rh.want(200, "GET", "/v1/remote", nil, &st)
	if st.Enabled || st.Listening || st.Port != 7787 || st.ListenError != "" || len(st.Hosts) != 0 {
		t.Fatalf("default status %+v", st)
	}
	rh.srv.startRemote() // as at daemon start
	if rh.srv.remote.server != nil {
		t.Fatal("a listener runs while remote access is off")
	}
	rh.want(409, "POST", "/v1/remote/pairing", nil, nil)
	if _, err := os.Stat(filepath.Join(rh.home, "remote")); !os.IsNotExist(err) {
		t.Fatalf("a certificate was made while remote access is off: %v", err)
	}
}

func TestRemoteEnableServesTLS13AndDisableStops(t *testing.T) {
	rh := newRemoteHarness(t)
	st := rh.enable(nil)
	if !slices.Equal(st.AllowedLogins, []string{macLogin}) || st.ListenError != "" || len(st.Fingerprint) != 64 {
		t.Fatalf("status %+v", st)
	}
	if rh.config()["remote_enabled"] != true {
		t.Fatal("remote_enabled not saved")
	}
	resp, err := rh.client.Do(rh.request("GET", "/v1/health", creds{}, nil))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.TLS.Version != tls.VersionTLS13 {
		t.Fatalf("health %d over TLS %x", resp.StatusCode, resp.TLS.Version)
	}
	if fp := remote.Fingerprint(resp.TLS.PeerCertificates[0].Raw); fp != st.Fingerprint {
		t.Fatalf("served certificate %s, status says %s", fp, st.Fingerprint)
	}

	old := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true, MaxVersion: tls.VersionTLS12}}}
	if resp, err := old.Get(rh.baseURL() + "/v1/health"); err == nil {
		resp.Body.Close()
		t.Fatal("a TLS 1.2 client was served")
	}

	// Certificate and key are private to the user.
	dir := filepath.Join(rh.home, "remote")
	for path, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, "cert.pem"): 0o600, filepath.Join(dir, "key.pem"): 0o600} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Fatalf("%s: %v %v, want mode %o", path, info, err, want)
		}
	}

	addr := strings.TrimPrefix(rh.baseURL(), "https://")
	rh.want(200, "POST", "/v1/remote", map[string]any{"enabled": false}, &st)
	if st.Enabled || st.Listening {
		t.Fatalf("after disabling: %+v", st)
	}
	waitFor(t, "the listener to close", func() bool {
		c, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			c.Close()
		}
		return err != nil
	})

	// Turning it on again keeps the certificate, so paired phones keep their pin.
	if again := rh.enable(nil); again.Fingerprint != st.Fingerprint {
		t.Fatalf("fingerprint changed from %s to %s", st.Fingerprint, again.Fingerprint)
	}
}

func TestRemoteStartsAtDaemonStart(t *testing.T) {
	rh := newRemoteHarness(t)
	cfg, _ := rh.srv.store.LoadConfig()
	cfg.RemoteEnabled, cfg.RemotePort = true, 0
	if err := rh.srv.store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	rh.srv.startRemote()
	if code, body := rh.remote("GET", "/v1/health", creds{}, nil); code != 200 {
		t.Fatalf("health %d %s", code, body)
	}
}

func TestRemoteStartAtDaemonStartWithoutGHLogin(t *testing.T) {
	rh := newRemoteHarness(t)
	stubGHLogin(t, rh.harness, "exit 1")
	cfg, _ := rh.srv.store.LoadConfig()
	cfg.RemoteEnabled, cfg.RemotePort = true, 0
	if err := rh.srv.store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	rh.srv.startRemote()
	var st RemoteStatus
	rh.want(200, "GET", "/v1/remote", nil, &st)
	if st.Listening || !strings.Contains(st.ListenError, "Log in to GitHub with gh first") {
		t.Fatalf("status %+v", st)
	}
}

func TestRemotePortInUse(t *testing.T) {
	rh := newRemoteHarness(t)
	taken, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { taken.Close() })
	port := taken.Addr().(*net.TCPAddr).Port
	var st RemoteStatus
	rh.want(200, "POST", "/v1/remote", map[string]any{"enabled": true, "port": port}, &st)
	if !st.Enabled || st.Listening || st.Port != port || !strings.Contains(st.ListenError, "already in use") {
		t.Fatalf("status %+v", st)
	}
	rh.want(200, "GET", "/v1/remote", nil, &st)
	if st.Listening || st.ListenError == "" {
		t.Fatalf("status read again %+v", st)
	}
	// Another port works without a restart.
	rh.enable(nil)
}

func TestRemoteEnableNeedsGHLoginOrAccounts(t *testing.T) {
	rh := newRemoteHarness(t)
	stubGHLogin(t, rh.harness, "echo 'not logged in' >&2; exit 1")
	code := rh.call("POST", "/v1/remote", map[string]any{"enabled": true, "port": 0}, nil)
	if code != 400 || !strings.Contains(rh.lastBody, "Log in to GitHub with gh first") {
		t.Fatalf("%d %s", code, rh.lastBody)
	}
	if rh.config()["remote_enabled"] != false || rh.srv.remote.server != nil {
		t.Fatal("remote access was turned on without an allowed account")
	}
	// Naming the accounts needs no gh.
	st := rh.enable(map[string]any{"github_logins": []string{" mona ", "Mona", ""}})
	if !slices.Equal(st.AllowedLogins, []string{monaLogin}) {
		t.Fatalf("allowed %v", st.AllowedLogins)
	}
}

func TestRemoteSettingsValidation(t *testing.T) {
	rh := newRemoteHarness(t)
	rh.want(400, "POST", "/v1/remote", map[string]any{"port": 70000}, nil)
	rh.want(400, "POST", "/v1/remote", map[string]any{"github_logins": []string{"bad name"}}, nil)
	for _, key := range []string{"remote_enabled", "remote_port", "remote_github_logins"} {
		if code := rh.call("POST", "/v1/settings", SettingRequest{Key: key, Value: "true"}, nil); code != 400 || !strings.Contains(rh.lastBody, "Remote access") {
			t.Fatalf("%s through settings: %d %s", key, code, rh.lastBody)
		}
	}
	if rh.config()["remote_enabled"] != false {
		t.Fatal("remote_enabled changed")
	}
}

func TestRemotePairingCode(t *testing.T) {
	rh := newRemoteHarness(t)
	st := rh.enable(nil)
	p := rh.pairingCode()
	if len(p.Code) < 26 || p.Fingerprint != st.Fingerprint || p.Port != st.Port || !slices.Equal(p.Hosts, st.Hosts) {
		t.Fatalf("pairing %+v, status %+v", p, st)
	}
	if want := rh.clock.Now().Add(remote.PairingTTL); !p.ExpiresAt.Equal(want) {
		t.Fatalf("expires %v, want %v", p.ExpiresAt, want)
	}
	u, err := url.Parse(p.URL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	hosts := []string{}
	if h := q.Get("h"); h != "" {
		hosts = strings.Split(h, ",")
	}
	if u.Scheme != "guild" || u.Host != "pair" || q.Get("v") != "1" || q.Get("code") != p.Code || q.Get("fp") != p.Fingerprint ||
		q.Get("port") != strconv.Itoa(p.Port) || !slices.Equal(hosts, p.Hosts) {
		t.Fatalf("url %s for %+v", p.URL, p)
	}
	if !strings.HasPrefix(p.URL, "guild://pair?v=1&code=") {
		t.Fatalf("url %s", p.URL)
	}
}

func TestPairingURLEscapesHosts(t *testing.T) {
	got := pairingURL("ABC", "ff", 7787, []string{"mac.local", "fd7a::1", "100.64.0.1"})
	u, err := url.Parse(got)
	if err != nil {
		t.Fatal(err)
	}
	if h := u.Query().Get("h"); h != "mac.local,fd7a::1,100.64.0.1" {
		t.Fatalf("%s: hosts %q", got, h)
	}
}

func TestRemotePair(t *testing.T) {
	rh := newRemoteHarness(t)
	rh.enable(nil)
	p := rh.pairingCode()
	code, body := rh.remote("POST", "/v1/remote/pair", creds{github: ghOcto}, RemotePairRequest{Code: p.Code, DeviceName: "  Nick's phone  "})
	if code != 200 {
		t.Fatalf("pair %d %s", code, body)
	}
	var reply RemotePairReply
	_ = json.Unmarshal([]byte(body), &reply)
	if reply.DeviceID == "" || reply.GitHubLogin != macLogin {
		t.Fatalf("reply %+v", reply)
	}
	if raw, err := base64.RawURLEncoding.DecodeString(reply.Token); err != nil || len(raw) != 32 {
		t.Fatalf("device token %q: %d bytes, %v", reply.Token, len(raw), err)
	}

	// The row holds the token's hash and the GitHub login, never the token.
	var name, login, hash string
	if err := rh.srv.store.DB.QueryRow(`SELECT name, github_login, token_hash FROM remote_devices WHERE id = ?`, reply.DeviceID).Scan(&name, &login, &hash); err != nil {
		t.Fatal(err)
	}
	if name != "Nick's phone" || login != macLogin || hash != remote.HashToken(reply.Token) {
		t.Fatalf("row %q %q %q", name, login, hash)
	}
	var dump string
	_ = rh.srv.store.DB.QueryRow(`SELECT group_concat(id || name || github_login || token_hash || created_at, '|') FROM remote_devices`).Scan(&dump)
	if strings.Contains(dump, reply.Token) {
		t.Fatal("the device token is stored")
	}

	// The code is used up, and the device works.
	code, body = rh.remote("POST", "/v1/remote/pair", creds{github: ghOcto}, RemotePairRequest{Code: p.Code})
	rh.wantAuthErr("reused code", 403, body, code, remotePartCode)
	if code, body := rh.remote("GET", "/v1/sessions", creds{reply.Token, ghOcto}, nil); code != 200 {
		t.Fatalf("paired device: %d %s", code, body)
	}

	var list RemoteDeviceList
	rh.want(200, "GET", "/v1/remote/devices", nil, &list)
	if len(list.Devices) != 1 || list.Devices[0].ID != reply.DeviceID || list.Devices[0].GitHubLogin != macLogin {
		t.Fatalf("devices %+v", list)
	}
	if strings.Contains(rh.lastBody, hash) || strings.Contains(rh.lastBody, reply.Token) {
		t.Fatalf("the device list shows a token: %s", rh.lastBody)
	}
}

func TestRemotePairRefusals(t *testing.T) {
	rh := newRemoteHarness(t)
	rh.enable(nil)
	pair := func(code, ghToken string) (int, string) {
		return rh.remote("POST", "/v1/remote/pair", creds{github: ghToken}, RemotePairRequest{Code: code})
	}

	p := rh.pairingCode()
	code, body := pair(p.Code+"X", ghOcto)
	rh.wantAuthErr("wrong code", 403, body, code, remotePartCode)

	rh.clock.Add(remote.PairingTTL)
	code, body = pair(p.Code, ghOcto)
	rh.wantAuthErr("expired code", 403, body, code, remotePartCode)

	// GitHub down: 503, and the code survives it.
	p = rh.pairingCode()
	rh.gh.SetStatus(ghOcto, http.StatusBadGateway)
	for range remote.MaxPairingAttempts {
		if code, body := pair(p.Code, ghOcto); code != 503 || !strings.Contains(body, "cannot reach GitHub") {
			t.Fatalf("GitHub down: %d %s", code, body)
		}
	}
	rh.gh.SetLogin(ghOcto, macLogin)
	if code, body := pair(p.Code, ghOcto); code != 200 {
		t.Fatalf("after GitHub came back: %d %s", code, body)
	}

	// A sign-in that does not pass is 401 and an attempt; with wrong codes five use up the code.
	p = rh.pairingCode()
	code, body = pair(p.Code, ghMona) // mona is not allowed
	rh.wantAuthErr("other account", 401, body, code, remotePartGitHub)
	code, body = pair(p.Code, "")
	rh.wantAuthErr("no GitHub token", 401, body, code, remotePartGitHub)
	code, body = pair(p.Code, "gho_unknown")
	rh.wantAuthErr("invalid GitHub token", 401, body, code, remotePartGitHub)
	for range 2 {
		code, body = pair("WRONG", ghOcto)
		rh.wantAuthErr("wrong code", 403, body, code, remotePartCode)
	}
	code, body = pair(p.Code, ghOcto)
	rh.wantAuthErr("code after five failed attempts", 403, body, code, remotePartCode)

	var list RemoteDeviceList
	rh.want(200, "GET", "/v1/remote/devices", nil, &list)
	if len(list.Devices) != 1 {
		t.Fatalf("devices %+v", list.Devices)
	}

	// Pairing is not served on the local socket.
	rh.want(404, "POST", "/v1/remote/pair", RemotePairRequest{Code: rh.pairingCode().Code}, nil)
}

func TestRemoteAuth(t *testing.T) {
	rh := newRemoteHarness(t)
	rh.enable(map[string]any{"github_logins": []string{macLogin, monaLogin}})
	octo := rh.pair(ghOcto)
	revoked := rh.pair(ghOcto)
	rh.want(200, "DELETE", "/v1/remote/devices/"+revoked.DeviceID, nil, nil)
	rh.want(404, "DELETE", "/v1/remote/devices/"+revoked.DeviceID, nil, nil)
	rh.gh.SetStatus("gho_expired", http.StatusUnauthorized)
	rh.gh.SetStatus("gho_forbidden", http.StatusForbidden)

	for _, tc := range []struct {
		what string
		c    creds
		part string
	}{
		{"no tokens", creds{}, remotePartDevice},
		{"no device token", creds{github: ghOcto}, remotePartDevice},
		{"no GitHub token", creds{device: octo.Token}, remotePartGitHub},
		{"unknown device", creds{"not-a-device", ghOcto}, remotePartDevice},
		{"revoked device", creds{revoked.Token, ghOcto}, remotePartDevice},
		{"GitHub says 401", creds{octo.Token, "gho_expired"}, remotePartGitHub},
		{"GitHub says 403", creds{octo.Token, "gho_forbidden"}, remotePartGitHub},
		{"another allowed account than the device's", creds{octo.Token, ghMona}, remotePartGitHub},
	} {
		code, body := rh.remote("GET", "/v1/sessions", tc.c, nil)
		rh.wantAuthErr(tc.what, 401, body, code, tc.part)
		for _, secret := range []string{octo.Token, revoked.Token, ghOcto, ghMona} {
			if strings.Contains(body, secret) {
				t.Fatalf("%s: the reply quotes a token: %s", tc.what, body)
			}
		}
	}

	// The device token must come as a bearer token.
	req := rh.request("GET", "/v1/sessions", creds{github: ghOcto}, nil)
	req.Header.Set("Authorization", "Basic "+octo.Token)
	resp, err := rh.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	rh.wantAuthErr("not a bearer token", 401, string(raw), resp.StatusCode, remotePartDevice)

	for _, path := range []string{"/v1/sessions", "/v1/work", "/v1/repos", "/v1/work/questions"} {
		if code, body := rh.remote("GET", path, creds{octo.Token, ghOcto}, nil); code != 200 {
			t.Fatalf("GET %s: %d %s", path, code, body)
		}
	}

	rh.gh.SetStatus("gho_down", http.StatusInternalServerError)
	if code, body := rh.remote("GET", "/v1/sessions", creds{octo.Token, "gho_down"}, nil); code != 503 || !strings.Contains(body, "cannot reach GitHub to check your sign-in") {
		t.Fatalf("GitHub down: %d %s", code, body)
	}

	rh.assertNoSecretsLogged(octo.Token, revoked.Token, ghOcto, ghMona)
}

func TestRemoteCachesGitHubCheck(t *testing.T) {
	rh := newRemoteHarness(t)
	rh.enable(nil)
	dev := rh.pair(ghOcto)
	before := rh.gh.Requests()
	for range 3 {
		if code, body := rh.remote("GET", "/v1/sessions", creds{dev.Token, ghOcto}, nil); code != 200 {
			t.Fatalf("%d %s", code, body)
		}
	}
	if got := rh.gh.Requests() - before; got != 0 {
		t.Fatalf("%d GitHub requests within five minutes of the pairing check", got)
	}
	rh.clock.Add(remote.CheckTTL)
	rh.remote("GET", "/v1/sessions", creds{dev.Token, ghOcto}, nil)
	if got := rh.gh.Requests() - before; got != 1 {
		t.Fatalf("%d GitHub requests after five minutes, want 1", got)
	}
}

func TestRemoteRemovedLoginIsLockedOut(t *testing.T) {
	rh := newRemoteHarness(t)
	rh.enable(map[string]any{"github_logins": []string{macLogin, monaLogin}})
	octo, mona := rh.pair(ghOcto), rh.pair(ghMona)
	var st RemoteStatus
	rh.want(200, "POST", "/v1/remote", map[string]any{"github_logins": []string{monaLogin}}, &st)
	if !st.Listening || !slices.Equal(st.AllowedLogins, []string{monaLogin}) {
		t.Fatalf("status %+v", st)
	}
	code, body := rh.remote("GET", "/v1/sessions", creds{octo.Token, ghOcto}, nil)
	rh.wantAuthErr("removed account", 401, body, code, remotePartGitHub)
	if code, body := rh.remote("GET", "/v1/sessions", creds{mona.Token, ghMona}, nil); code != 200 {
		t.Fatalf("kept account: %d %s", code, body)
	}
}

func TestRemoteRoutesAllowlist(t *testing.T) {
	rh := newRemoteHarness(t)
	rh.enable(nil)
	dev := rh.pair(ghOcto)
	// A made-up session id: the 404 comes from the allowlist, before any handler, so a phone
	// cannot learn whether a session exists.
	const session = "s-none"
	for _, rt := range []struct{ method, path string }{
		{"POST", "/v1/work/call"},
		{"POST", "/v1/work/tools"},
		{"POST", "/v1/quit"},
		{"POST", "/v1/settings"},
		{"GET", "/v1/settings"},
		{"GET", "/v1/sessions/" + session + "/attach"},
		{"POST", "/v1/sessions/" + session + "/kill"},
		{"GET", "/v1/remote"},
		{"POST", "/v1/remote"},
		{"POST", "/v1/remote/pairing"},
		{"GET", "/v1/remote/devices"},
		{"DELETE", "/v1/remote/devices/" + dev.DeviceID},
		{"GET", "/v1/openapi.json"},
		{"GET", "/v1/nope"},
	} {
		for _, c := range []creds{{dev.Token, ghOcto}, {}} {
			if code, body := rh.remote(rt.method, rt.path, c, map[string]string{}); code != 404 {
				t.Fatalf("%s %s (signed in %v): %d %s", rt.method, rt.path, c.device != "", code, body)
			}
		}
	}
	if rh.srv.idleQuit.Load() {
		t.Fatal("a remote quit was scheduled")
	}
	// The device still reaches the allowlisted routes.
	if code, body := rh.remote("GET", "/v1/sessions", creds{dev.Token, ghOcto}, nil); code != 200 {
		t.Fatalf("allowlisted route: %d %s", code, body)
	}
}

func TestRemoteRoutesAreInRouteTable(t *testing.T) {
	have := map[string]bool{}
	for _, rt := range (&Server{}).routeTable() {
		have[rt.pattern] = true
	}
	for _, p := range remoteRoutes {
		if !have[p] {
			t.Errorf("remote route %q is not in routeTable", p)
		}
	}
	for p := range remoteOpenRoutes {
		if !slices.Contains(remoteRoutes, p) {
			t.Errorf("open route %q is not a remote route", p)
		}
	}
}

func TestRemoteBodyLimit(t *testing.T) {
	rh := newRemoteHarness(t)
	rh.enable(nil)
	dev := rh.pair(ghOcto)
	big := map[string]string{"pad": strings.Repeat("x", remoteBodyLimit+1)}
	if code, body := rh.remote("POST", "/v1/viewing", creds{dev.Token, ghOcto}, big); code != 400 {
		t.Fatalf("oversized body: %d %s", code, body)
	}
	if code, body := rh.remote("POST", "/v1/viewing", creds{dev.Token, ghOcto}, map[string]any{"ids": []string{}}); code != 200 {
		t.Fatalf("viewing: %d %s", code, body)
	}
}

func TestRemoteLastSeen(t *testing.T) {
	rh := newRemoteHarness(t)
	rh.enable(nil)
	dev := rh.pair(ghOcto)
	seen := func() *time.Time {
		list, err := rh.srv.store.RemoteDevices()
		if err != nil || len(list) != 1 {
			t.Fatalf("%v %v", list, err)
		}
		return list[0].LastSeenAt
	}
	if seen() != nil {
		t.Fatal("seen before its first request")
	}
	rh.remote("GET", "/v1/sessions", creds{dev.Token, ghOcto}, nil)
	first := seen()
	if first == nil || !first.Equal(rh.clock.Now()) {
		t.Fatalf("last seen %v, want %v", first, rh.clock.Now())
	}
	rh.clock.Add(remoteSeenEvery - time.Second)
	rh.remote("GET", "/v1/sessions", creds{dev.Token, ghOcto}, nil)
	if got := seen(); !got.Equal(*first) {
		t.Fatalf("written again within a minute: %v", got)
	}
	rh.clock.Add(time.Second)
	rh.remote("GET", "/v1/sessions", creds{dev.Token, ghOcto}, nil)
	if got := seen(); !got.Equal(rh.clock.Now()) {
		t.Fatalf("after a minute: %v, want %v", got, rh.clock.Now())
	}
}

// sseStream reads an events stream line by line until it ends.
type sseStream struct {
	lines chan string
	ended chan struct{}
}

func openStream(t *testing.T, client *http.Client, req *http.Request) *sseStream {
	t.Helper()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("events: %d %s", resp.StatusCode, raw)
	}
	s := &sseStream{lines: make(chan string, 100), ended: make(chan struct{})}
	t.Cleanup(func() { resp.Body.Close() })
	go func() {
		defer close(s.ended)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			select {
			case s.lines <- sc.Text():
			default: // a test that does not read lines does not block the stream
			}
		}
	}()
	return s
}

// waitLine waits for a line with the prefix.
func (s *sseStream) waitLine(t *testing.T, prefix string) {
	t.Helper()
	deadline := time.After(15 * time.Second)
	for {
		select {
		case l := <-s.lines:
			if strings.HasPrefix(l, prefix) {
				return
			}
		case <-s.ended:
			t.Fatalf("stream ended before a line starting %q", prefix)
		case <-deadline:
			t.Fatalf("no line starting %q", prefix)
		}
	}
}

func (s *sseStream) waitEnd(t *testing.T, what string) {
	t.Helper()
	select {
	case <-s.ended:
	case <-time.After(15 * time.Second):
		t.Fatalf("the stream did not end after %s", what)
	}
}

func TestRemoteEventsStreamIsNotTheApp(t *testing.T) {
	rh := newRemoteHarness(t)
	rh.enable(nil)
	dev := rh.pair(ghOcto)
	s := openStream(t, rh.client, rh.request("GET", "/v1/events", creds{dev.Token, ghOcto}, nil))
	s.waitLine(t, `data: {"type":"hello"}`)
	if n := rh.srv.apps.Load(); n != 0 {
		t.Fatalf("a phone's stream counts as %d apps: Mac notifications would stop", n)
	}
	local, err := http.NewRequest("GET", rh.http.URL+"/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	ls := openStream(t, http.DefaultClient, local)
	ls.waitLine(t, `data: {"type":"hello"}`)
	if n := rh.srv.apps.Load(); n != 1 {
		t.Fatalf("the app's stream counts as %d apps", n)
	}
}

func TestRemoteEventsPing(t *testing.T) {
	rh := newRemoteHarness(t)
	rh.srv.remote.pingEvery = 10 * time.Millisecond
	rh.enable(nil)
	dev := rh.pair(ghOcto)
	s := openStream(t, rh.client, rh.request("GET", "/v1/events", creds{dev.Token, ghOcto}, nil))
	s.waitLine(t, ": ping")

	local, _ := http.NewRequest("GET", rh.http.URL+"/v1/events", nil)
	ls := openStream(t, http.DefaultClient, local)
	ls.waitLine(t, `data: {"type":"hello"}`)
	quiet := time.After(200 * time.Millisecond) // 20 pings' worth
	for {
		select {
		case l := <-ls.lines:
			if l != "" { // the blank line that ends the hello event
				t.Fatalf("the app's stream got %q", l)
			}
			continue
		case <-quiet:
		}
		break
	}
}

func TestRemoteRevokeEndsStream(t *testing.T) {
	rh := newRemoteHarness(t)
	rh.enable(nil)
	dev, other := rh.pair(ghOcto), rh.pair(ghOcto)
	s := openStream(t, rh.client, rh.request("GET", "/v1/events", creds{dev.Token, ghOcto}, nil))
	s.waitLine(t, `data: {"type":"hello"}`)
	kept := openStream(t, rh.client, rh.request("GET", "/v1/events", creds{other.Token, ghOcto}, nil))
	kept.waitLine(t, `data: {"type":"hello"}`)
	start := time.Now()
	rh.want(200, "DELETE", "/v1/remote/devices/"+dev.DeviceID, nil, nil)
	s.waitEnd(t, "the device was revoked")
	if d := time.Since(start); d > time.Second {
		t.Fatalf("the stream ended %v after the revoke, want within a second", d)
	}
	select {
	case <-kept.ended:
		t.Fatal("revoking one device ended another's stream")
	default:
	}
	kept.waitLine(t, `data: {"type":"remote_devices"}`) // still served
}

func TestRemoteStreamEndsWhenGitHubCheckFails(t *testing.T) {
	rh := newRemoteHarness(t)
	rh.enable(nil)
	dev := rh.pair(ghOcto)
	s := openStream(t, rh.client, rh.request("GET", "/v1/events", creds{dev.Token, ghOcto}, nil))
	s.waitLine(t, `data: {"type":"hello"}`)

	// A re-check that passes keeps the stream.
	rh.clock.Add(remote.CheckTTL)
	rh.ticks <- time.Now()
	waitFor(t, "the re-check to ask GitHub", func() bool { return rh.gh.Requests() == 2 })
	select {
	case <-s.ended:
		t.Fatal("a passing re-check ended the stream")
	default:
	}

	rh.gh.SetStatus(ghOcto, http.StatusUnauthorized) // the token was revoked on GitHub
	rh.clock.Add(remote.CheckTTL)
	deadline := time.After(15 * time.Second)
	for {
		select {
		case rh.ticks <- time.Now():
			continue
		case <-s.ended:
		case <-deadline:
			t.Fatal("the stream did not end after the GitHub check failed")
		}
		break
	}
}

func TestRemoteShutdownClosesListener(t *testing.T) {
	rh := newRemoteHarness(t)
	rh.enable(nil)
	addr := strings.TrimPrefix(rh.baseURL(), "https://")
	rh.srv.shutdownRemote()
	if rh.srv.remote.server != nil {
		t.Fatal("listener kept after shutdown")
	}
	if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		c.Close()
		t.Fatal("still accepting connections after shutdown")
	}
}

// assertNoSecretsLogged fails when the daemon's log quotes a secret.
func (rh *remoteHarness) assertNoSecretsLogged(secrets ...string) {
	rh.t.Helper()
	logs := rh.logs.String()
	for _, s := range secrets {
		if s != "" && strings.Contains(logs, s) {
			rh.t.Fatalf("the log quotes a secret:\n%s", logs)
		}
	}
}

func TestRemoteLogsNoSecrets(t *testing.T) {
	rh := newRemoteHarness(t)
	rh.enable(nil)
	p := rh.pairingCode()
	rh.remote("POST", "/v1/remote/pair", creds{github: ghMona}, RemotePairRequest{Code: p.Code})
	code, body := rh.remote("POST", "/v1/remote/pair", creds{github: ghOcto}, RemotePairRequest{Code: p.Code})
	if code != 200 {
		t.Fatalf("pair %d %s", code, body)
	}
	var dev RemotePairReply
	_ = json.Unmarshal([]byte(body), &dev)
	rh.remote("GET", "/v1/sessions", creds{dev.Token, ghOcto}, nil)
	rh.remote("GET", "/v1/sessions", creds{dev.Token, "gho_unknown"}, nil)
	rh.want(200, "POST", "/v1/remote", map[string]any{"enabled": false}, nil)
	if !strings.Contains(rh.logs.String(), "remote access") {
		t.Fatalf("nothing was logged, so this test checks nothing:\n%s", rh.logs.String())
	}
	rh.assertNoSecretsLogged(p.Code, dev.Token, ghOcto, ghMona, "gho_unknown")
	if key, err := os.ReadFile(filepath.Join(rh.home, "remote", "key.pem")); err != nil || strings.Contains(rh.logs.String(), string(key)) {
		t.Fatalf("private key logged or unreadable: %v", err)
	}
}

func TestRemoteTrackRefusesDeviceRevokedAfterItsCheck(t *testing.T) {
	ra := (&remoteAccess{recheck: func() (<-chan time.Time, func()) { return nil, func() {} }}).init()
	dev := store.RemoteDevice{ID: "dev1", GitHubLogin: macLogin}
	ra.endDevice(dev.ID) // the revoke lands between the token check and track
	ctx, _, ok := ra.track(context.Background(), dev, ghOcto)
	if ok || ctx.Err() == nil {
		t.Fatal("a request of a revoked device was tracked and would be served")
	}
	_, done, ok := ra.track(context.Background(), store.RemoteDevice{ID: "dev2"}, ghOcto)
	if !ok {
		t.Fatal("another device was refused")
	}
	done()
}
