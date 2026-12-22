package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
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
		"-admin-repo owner/repo", cloud.DefaultAdminRepo, "-github-client-id", config.DefaultCloudGitHubClientID} {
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
	url := startService(t)
	resp, err := http.Get(url + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Fatalf("healthz: %d %q", resp.StatusCode, body)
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
	url := startService(t, "--admin-repo", "Acme/Guild", "--github-client-id", "Iv1.flag")

	for token, want := range map[string]int{"tok-admin": http.StatusOK, "tok-default": http.StatusForbidden} {
		if got := status(t, http.MethodGet, url+"/v1/admin/summary", token); got != want {
			t.Errorf("summary as %s: %d, want %d", token, got, want)
		}
	}
	if got := status(t, http.MethodPost, url+"/v1/admin/signin", ""); got != http.StatusOK {
		t.Fatalf("signin: %d", got)
	}
	if forms := oauth.Forms(cloudtest.DeviceCodePath); len(forms) != 1 || forms[0].Get("client_id") != "Iv1.flag" {
		t.Fatalf("device code forms %v", forms)
	}
}

// startService runs the service on a free port with the flags and returns its URL. It is
// stopped when the test ends, and must exit 0.
func startService(t *testing.T, flags ...string) string {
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
	deadline := time.Now().Add(15 * time.Second)
	for {
		if m := addr.FindStringSubmatch(logs.String()); m != nil {
			return "http://" + m[1]
		}
		if time.Now().After(deadline) {
			t.Fatalf("the service did not start:\n%s", logs.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// status sends a request with the bearer token (none when empty) and returns the status.
func status(t *testing.T, method, url, token string) int {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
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
