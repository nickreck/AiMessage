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
)

func TestHelpPrintsTheFlags(t *testing.T) {
	var out bytes.Buffer
	if code := run(context.Background(), []string{"--help"}, &out); code != 0 {
		t.Fatalf("--help exited %d", code)
	}
	for _, want := range []string{"-addr", `":8080"`, "-db", githubAPIEnv} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("help has no %q:\n%s", want, out.String())
		}
	}
}

func TestBadArguments(t *testing.T) {
	for _, args := range [][]string{{"--port", "1"}, {"serve"}} {
		var out bytes.Buffer
		if code := run(context.Background(), args, &out); code != 2 {
			t.Errorf("%v exited %d, want 2", args, code)
		}
	}
}

func TestServesUntilStopped(t *testing.T) {
	t.Setenv(githubAPIEnv, "http://127.0.0.1:1") // never asked: /healthz needs no sign-in
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	logs := &syncBuffer{}
	db := filepath.Join(t.TempDir(), "cloud.db")
	exited := make(chan int, 1)
	go func() { exited <- run(ctx, []string{"--addr", "127.0.0.1:0", "--db", db}, logs) }()

	addr := regexp.MustCompile(`addr=(127\.0\.0\.1:\d+)`)
	var url string
	deadline := time.Now().Add(15 * time.Second)
	for url == "" {
		if m := addr.FindStringSubmatch(logs.String()); m != nil {
			url = "http://" + m[1]
		} else if time.Now().After(deadline) {
			t.Fatalf("the service did not start:\n%s", logs.String())
		} else {
			time.Sleep(5 * time.Millisecond)
		}
	}
	resp, err := http.Get(url + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Fatalf("healthz: %d %q", resp.StatusCode, body)
	}
	stop()
	select {
	case code := <-exited:
		if code != 0 {
			t.Fatalf("exited %d:\n%s", code, logs.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the service did not stop")
	}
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
