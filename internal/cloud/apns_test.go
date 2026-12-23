//go:build integration

package cloud

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloud/cloudtest"
	"github.com/nickreck/guild/internal/cloud/wire"
)

// p8 is a freshly made P-256 key as Apple's .p8 file holds it.
func p8(t *testing.T) (*ecdsa.PrivateKey, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return key, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

// apnsCall is one request the fake APNs received.
type apnsCall struct {
	proto   int
	path    string
	header  http.Header
	payload []byte
}

// fakeAPNs is Apple's push service over HTTP/2 with TLS, answering each request with the status
// and body it is set to.
type fakeAPNs struct {
	srv *httptest.Server

	mu     sync.Mutex
	calls  []apnsCall
	status int
	answer string
}

func newFakeAPNs(t *testing.T) *fakeAPNs {
	t.Helper()
	f := &fakeAPNs{status: http.StatusOK}
	f.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, apnsCall{r.ProtoMajor, r.URL.Path, r.Header.Clone(), body})
		w.WriteHeader(f.status)
		_, _ = io.WriteString(w, f.answer)
	}))
	f.srv.EnableHTTP2 = true
	f.srv.StartTLS()
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAPNs) answerWith(status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.answer = status, body
}

func (f *fakeAPNs) last(t *testing.T) apnsCall {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		t.Fatal("APNs got no request")
	}
	return f.calls[len(f.calls)-1]
}

// newTestAPNs is an APNs client of the fake, for both environments, on the clock.
func newTestAPNs(t *testing.T, f *fakeAPNs, clock *cloudtest.Clock) (*APNs, *ecdsa.PrivateKey) {
	t.Helper()
	key, pemKey := p8(t)
	a, err := NewAPNs(APNsConfig{Key: pemKey, KeyID: "KEY123", TeamID: "TEAM456", Topic: "dev.guild.mobile", Now: clock.Now,
		Client: f.srv.Client(), Hosts: map[string]string{wire.PushSandbox: f.srv.URL, wire.PushProduction: f.srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	return a, key
}

var testNote = Notification{Token: aliceToken, Environment: wire.PushSandbox, Title: "Ship it", Body: "Delivered",
	Repo: repo, Kind: wire.KindWork, ID: "w1"}

// A notification goes over HTTP/2 to the token's path, for the app's topic, with the title, the
// words, the repo as its thread and the item to open; nothing else.
func TestAPNsSendsTheNotification(t *testing.T) {
	f := newFakeAPNs(t)
	a, _ := newTestAPNs(t, f, cloudtest.NewClock())
	if err := a.Push(context.Background(), testNote); err != nil {
		t.Fatal(err)
	}
	call := f.last(t)
	if call.proto != 2 {
		t.Errorf("HTTP/%d, want HTTP/2", call.proto)
	}
	if call.path != "/3/device/"+aliceToken {
		t.Errorf("path %s", call.path)
	}
	for name, want := range map[string]string{"apns-topic": "dev.guild.mobile", "apns-push-type": "alert", "Content-Type": "application/json"} {
		if got := call.header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	want := `{"aps":{"alert":{"title":"Ship it","body":"Delivered"},"thread-id":"acme/app","sound":"default"},` +
		`"repo":"acme/app","kind":"work","id":"w1"}`
	if string(call.payload) != want {
		t.Errorf("payload\n%s\nwant\n%s", call.payload, want)
	}
}

// claimsOf checks a provider token's ES256 signature against the key and returns its header and
// claims.
func claimsOf(t *testing.T, token string, key *ecdsa.PrivateKey) (header, claims map[string]any) {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token %q has %d parts", token, len(parts))
	}
	enc := base64.RawURLEncoding
	sig, err := enc.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		t.Fatalf("signature %q: %v", parts[2], err)
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r, s := new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])
	if !ecdsa.Verify(&key.PublicKey, sum[:], r, s) {
		t.Fatal("the token's signature does not verify with the key")
	}
	for i, out := range []*map[string]any{&header, &claims} {
		data, err := enc.DecodeString(parts[i])
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatal(err)
		}
	}
	return header, claims
}

// The provider token is an ES256 token signed with the key, naming the key and the team, kept
// for apnsTokenLife and then made anew.
func TestAPNsProviderToken(t *testing.T) {
	f := newFakeAPNs(t)
	clock := cloudtest.NewClock()
	a, key := newTestAPNs(t, f, clock)
	bearer := func() string {
		t.Helper()
		if err := a.Push(context.Background(), testNote); err != nil {
			t.Fatal(err)
		}
		token, ok := strings.CutPrefix(f.last(t).header.Get("Authorization"), "bearer ")
		if !ok {
			t.Fatalf("authorization %q", f.last(t).header.Get("Authorization"))
		}
		return token
	}
	first := bearer()
	header, claims := claimsOf(t, first, key)
	if header["alg"] != "ES256" || header["kid"] != "KEY123" || claims["iss"] != "TEAM456" ||
		claims["iat"] != float64(clock.Now().Unix()) {
		t.Errorf("header %v, claims %v", header, claims)
	}
	clock.Add(apnsTokenLife - time.Second)
	if bearer() != first {
		t.Error("the token was made anew before apnsTokenLife")
	}
	clock.Add(time.Second)
	renewed := bearer()
	if renewed == first {
		t.Fatal("the token was not made anew after apnsTokenLife")
	}
	if _, claims := claimsOf(t, renewed, key); claims["iat"] != float64(clock.Now().Unix()) {
		t.Errorf("renewed claims %v", claims)
	}
}

// A token Apple no longer knows gives ErrDeviceGone; any other refusal is a plain error.
func TestAPNsRefusals(t *testing.T) {
	f := newFakeAPNs(t)
	a, _ := newTestAPNs(t, f, cloudtest.NewClock())
	for _, c := range []struct {
		status int
		answer string
		gone   bool
	}{
		{http.StatusGone, `{"reason":"Unregistered","timestamp":1}`, true},
		{http.StatusGone, ``, true},
		{http.StatusBadRequest, `{"reason":"BadDeviceToken"}`, true},
		{http.StatusBadRequest, `{"reason":"PayloadTooLarge"}`, false},
		{http.StatusForbidden, `{"reason":"InvalidProviderToken"}`, false},
		{http.StatusTooManyRequests, `not json`, false},
	} {
		f.answerWith(c.status, c.answer)
		err := a.Push(context.Background(), testNote)
		if err == nil || errors.Is(err, ErrDeviceGone) != c.gone {
			t.Errorf("%d %s: %v, want gone %v", c.status, c.answer, err, c.gone)
		}
		if err != nil && strings.Contains(err.Error(), aliceToken) {
			t.Errorf("the error quotes the device token: %v", err)
		}
	}
}

func TestAPNsUnknownEnvironment(t *testing.T) {
	f := newFakeAPNs(t)
	a, _ := newTestAPNs(t, f, cloudtest.NewClock())
	n := testNote
	n.Environment = "staging"
	if err := a.Push(context.Background(), n); err == nil {
		t.Error("a notification for an unknown environment was sent")
	}
}

// An unreachable APNs is an error that does not quote the device token.
func TestAPNsUnreachable(t *testing.T) {
	f := newFakeAPNs(t)
	a, _ := newTestAPNs(t, f, cloudtest.NewClock())
	f.srv.Close()
	err := a.Push(context.Background(), testNote)
	if err == nil || errors.Is(err, ErrDeviceGone) || strings.Contains(err.Error(), aliceToken) {
		t.Errorf("err = %v", err)
	}
}

func TestNewAPNsRefusesBadConfig(t *testing.T) {
	_, good := p8(t)
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	rsaDER, err := x509.MarshalPKCS8PrivateKey(rsaKey)
	if err != nil {
		t.Fatal(err)
	}
	p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p384DER, err := x509.MarshalPKCS8PrivateKey(p384)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]APNsConfig{
		"no key id":   {Key: good, TeamID: "T", Topic: "x"},
		"no team id":  {Key: good, KeyID: "K", Topic: "x"},
		"no topic":    {Key: good, KeyID: "K", TeamID: "T"},
		"not PEM":     {Key: []byte("MIGT secret"), KeyID: "K", TeamID: "T", Topic: "x"},
		"not PKCS #8": {Key: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("secret")}), KeyID: "K", TeamID: "T", Topic: "x"},
		"RSA":         {Key: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: rsaDER}), KeyID: "K", TeamID: "T", Topic: "x"},
		"P-384":       {Key: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: p384DER}), KeyID: "K", TeamID: "T", Topic: "x"},
	} {
		_, err := NewAPNs(c)
		if err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: the error quotes the key: %v", name, err)
		}
	}
	a, err := NewAPNs(APNsConfig{Key: good, KeyID: "K", TeamID: "T", Topic: "x"})
	if err != nil || a.hosts[wire.PushProduction] != "https://api.push.apple.com" || a.hosts[wire.PushSandbox] != "https://api.sandbox.push.apple.com" {
		t.Errorf("defaults: %v, %v", a, err)
	}
}

// The service pushes through APNs end to end: a record change reaches the fake APNs as one
// HTTP/2 request per phone.
func TestThroughAPNs(t *testing.T) {
	f := newFakeAPNs(t)
	clock := cloudtest.NewClock()
	a, _ := newTestAPNs(t, f, clock)
	e := newEnvWith(t, func(o *Options) { o.Pusher = a; o.Now = clock.Now })
	e.bind(alice, "m1", repo)
	e.register(alice, "alice-phone", aliceToken, false)
	e.mustPut(alice, "m1", wire.KindWork, "w1", 1, `{"title":"Ship it","phase":"verifying"}`)
	e.mustPut(alice, "m1", wire.KindWork, "w1", 2, `{"title":"Ship it","phase":"done"}`)
	cloudtest.WaitUntil(t, "APNs gets the notification", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.calls) == 1
	})
	if call := f.last(t); call.proto != 2 || !strings.Contains(string(call.payload), `"body":"Delivered"`) {
		t.Errorf("call %+v", call)
	}
}
