//go:build integration

package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloud"
	"github.com/nickreck/guild/internal/cloud/cloudtest"
	"github.com/nickreck/guild/internal/config"
)

func TestHelpPrintsTheFlags(t *testing.T) {
	var out bytes.Buffer
	if code := run(context.Background(), []string{"--help"}, &out); code != 0 {
		t.Fatalf("--help exited %d", code)
	}
	for _, want := range []string{"-addr", `":8080"`, "-db", githubAPIEnv, githubURLEnv,
		"-admin-repo owner/repo", cloud.DefaultAdminRepo, "-github-client-id", config.DefaultCloudGitHubClientID,
		apnsKeyEnv, apnsKeyFileEnv, apnsKeyIDEnv, apnsTeamIDEnv, apnsTopicEnv} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("help has no %q:\n%s", want, out.String())
		}
	}
}

func TestBadArguments(t *testing.T) {
	for _, args := range [][]string{{"--port", "1"}, {"serve"}, {"--admin-repo", "nickreck"}, {"--admin-repo", "a/b/c"}} {
		var out bytes.Buffer
		if code := run(context.Background(), args, &out); code != 2 {
			t.Errorf("%v exited %d, want 2", args, code)
		}
	}
}

func TestServesUntilStopped(t *testing.T) {
	t.Setenv(githubAPIEnv, "http://127.0.0.1:1") // never asked: /healthz needs no sign-in
	t.Setenv(apnsKeyEnv, "")
	url, logs := startService(t)
	resp, err := http.Get(url + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Fatalf("healthz: %d %q", resp.StatusCode, body)
	}
	if !strings.Contains(logs.String(), "push notifications are off") {
		t.Errorf("the service did not say push is off:\n%s", logs.String())
	}
}

// The admin repo, the OAuth app's client id and the GitHub to relay to reach the service.
func TestAdminFlagsReachTheService(t *testing.T) {
	gh := cloudtest.NewGitHub(t)
	gh.SetUser("tok-admin", "admin", 1)
	gh.SetRepo("tok-admin", "acme/guild", cloudtest.Admin)
	gh.SetUser("tok-default", "default", 2)
	gh.SetRepo("tok-default", cloud.DefaultAdminRepo, cloudtest.Admin)
	oauth := cloudtest.NewOAuth(t)
	oauth.Answer(cloudtest.DeviceCodePath, http.StatusOK, `{"device_code":"d","user_code":"U","interval":5}`)
	t.Setenv(githubAPIEnv, gh.URL)
	t.Setenv(githubURLEnv, oauth.URL)
	url, _ := startService(t, "--admin-repo", "Acme/Guild", "--github-client-id", "Iv1.flag")

	for token, want := range map[string]int{"tok-admin": http.StatusOK, "tok-default": http.StatusForbidden} {
		if got := status(t, http.MethodGet, url+"/v1/admin/summary", token); got != want {
			t.Errorf("summary as %s: %d, want %d", token, got, want)
		}
	}
	if got := status(t, http.MethodPost, url+"/admin/signin", ""); got != http.StatusOK {
		t.Fatalf("signin: %d", got)
	}
	if forms := oauth.Forms(cloudtest.DeviceCodePath); len(forms) != 1 || forms[0].Get("client_id") != "Iv1.flag" {
		t.Fatalf("device code forms %v", forms)
	}
}

// startService runs the service on a free port with the flags and returns its URL and its logs.
// It is stopped when the test ends, and must exit 0.
func startService(t *testing.T, flags ...string) (string, *syncBuffer) {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	logs := &syncBuffer{}
	db := filepath.Join(t.TempDir(), "cloud.db")
	exited := make(chan int, 1)
	args := append([]string{"--addr", "127.0.0.1:0", "--db", db}, flags...)
	go func() { exited <- run(ctx, args, logs) }()
	t.Cleanup(func() {
		stop()
		select {
		case code := <-exited:
			if code != 0 {
				t.Errorf("exited %d:\n%s", code, logs.String())
			}
		case <-time.After(15 * time.Second):
			t.Error("the service did not stop")
		}
	})

	addr := regexp.MustCompile(`addr=(127\.0\.0\.1:\d+)`)
	var url string
	cloudtest.WaitUntil(t, "the service listens", func() bool {
		if m := addr.FindStringSubmatch(logs.String()); m != nil {
			url = "http://" + m[1]
		}
		return url != ""
	})
	return url, logs
}

// status sends a request with the bearer token (none when empty) and returns the status. It
// sends HX-Request too, as the admin page does, which the routes the page does not use ignore.
func status(t *testing.T, method, url, token string) int {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("HX-Request", "true")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// syncBuffer is a buffer the service logs to while the test reads it.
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

// p8 is a freshly made P-256 key as Apple's .p8 file holds it.
func p8(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// Push is on only with the key, its id and the team id, and a key that parses. The log says
// which, and never holds the key.
func TestAPNsPusherFromTheEnvironment(t *testing.T) {
	key := p8(t)
	all := map[string]string{apnsKeyEnv: key, apnsKeyIDEnv: "KEY123", apnsTeamIDEnv: "TEAM456"}
	without := func(name string) map[string]string {
		m := maps.Clone(all)
		delete(m, name)
		return m
	}
	badKey := maps.Clone(all)
	badKey[apnsKeyEnv] = "-----BEGIN PRIVATE KEY-----\nc2VjcmV0\n-----END PRIVATE KEY-----\n"
	keyFile := filepath.Join(t.TempDir(), "apns.p8")
	if err := os.WriteFile(keyFile, []byte(key), 0o600); err != nil {
		t.Fatal(err)
	}
	fromFile := without(apnsKeyEnv)
	fromFile[apnsKeyFileEnv] = keyFile
	fileWins := maps.Clone(badKey)
	fileWins[apnsKeyFileEnv] = keyFile
	missingFile := maps.Clone(all)
	missingFile[apnsKeyFileEnv] = filepath.Join(t.TempDir(), "none.p8")
	badFile := without(apnsKeyEnv)
	badFile[apnsKeyFileEnv] = filepath.Join(t.TempDir(), "bad.p8")
	if err := os.WriteFile(badFile[apnsKeyFileEnv], []byte(badKey[apnsKeyEnv]), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		env  map[string]string
		on   bool
		log  string
	}{
		{"nothing set", map[string]string{}, false, "push notifications are off"},
		{"no key", without(apnsKeyEnv), false, "push notifications are off"},
		{"no key id", without(apnsKeyIDEnv), false, "push notifications are off"},
		{"no team id", without(apnsTeamIDEnv), false, "push notifications are off"},
		{"a bad key", badKey, false, "the APNs key is not usable"},
		{"all set", all, true, "push notifications are on"},
		{"the key from its file", fromFile, true, "push notifications are on"},
		{"the file wins over the contents", fileWins, true, "push notifications are on"},
		{"a missing key file", missingFile, false, "the APNs key file is not readable"},
		{"a bad key file", badFile, false, "the APNs key is not usable"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var logs bytes.Buffer
			p := apnsPusher(func(name string) string { return c.env[name] }, slog.New(slog.NewTextHandler(&logs, nil)))
			if (p != nil) != c.on {
				t.Errorf("pusher %v, want on %v", p, c.on)
			}
			if got := logs.String(); !strings.Contains(got, c.log) || strings.Count(got, "push notifications") != 1 {
				t.Errorf("log %q, want one line with %q", got, c.log)
			}
			for _, secret := range []string{"c2VjcmV0", strings.Split(key, "\n")[1]} {
				if strings.Contains(logs.String(), secret) {
					t.Errorf("the log holds the key: %s", logs.String())
				}
			}
		})
	}
}

func TestAPNsTopic(t *testing.T) {
	env := map[string]string{apnsKeyEnv: p8(t), apnsKeyIDEnv: "K", apnsTeamIDEnv: "T"}
	for topic, want := range map[string]string{"": defaultTopic, "dev.guild.other": "dev.guild.other"} {
		env[apnsTopicEnv] = topic
		var logs bytes.Buffer
		if p := apnsPusher(func(name string) string { return env[name] }, slog.New(slog.NewTextHandler(&logs, nil))); p == nil {
			t.Fatalf("topic %q: push is off: %s", topic, logs.String())
		}
		if !strings.Contains(logs.String(), "topic="+want) {
			t.Errorf("topic %q: log %q, want topic=%s", topic, logs.String(), want)
		}
	}
}
