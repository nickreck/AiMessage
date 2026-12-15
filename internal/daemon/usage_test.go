package daemon

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nickreck/aimessage/internal/store"
)

func TestGrewSince(t *testing.T) {
	n := func(v int64) *int64 { return &v }
	old := store.Usage{OutputTokens: n(5), CostMicros: n(100)}
	if grewSince(old, store.Usage{OutputTokens: n(5), CostMicros: n(100)}) {
		t.Fatal("an identical row is not newer")
	}
	if !grewSince(old, store.Usage{OutputTokens: n(900), CostMicros: n(4000)}) {
		t.Fatal("a message that finished streaming after the first read must update")
	}
}

func TestUsageAcquire(t *testing.T) {
	var p usagePoller
	if !p.acquire(false) {
		t.Fatal("first pass should run")
	}
	if p.acquire(false) {
		t.Fatal("in-flight pass must skip unforced callers")
	}
	done := make(chan bool)
	go func() { done <- p.acquire(true) }()
	select {
	case <-done:
		t.Fatal("forced pass must wait for the running one")
	case <-time.After(50 * time.Millisecond):
	}
	p.mu.Lock()
	p.inFlight = false
	p.mu.Unlock()
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("forced pass must run")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("forced pass never ran")
	}
	p.mu.Lock()
	p.inFlight = false
	p.mu.Unlock()
	if p.acquire(false) {
		t.Fatal("throttle should apply to unforced after a recent pass")
	}
	if !p.acquire(true) {
		t.Fatal("force bypasses the throttle")
	}
}

func TestOpenAPIHasBodySchemas(t *testing.T) {
	var spec struct {
		Paths      map[string]map[string]map[string]any `json:"paths"`
		Components struct {
			Schemas map[string]struct {
				Required   []string       `json:"required"`
				Properties map[string]any `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(OpenAPI(), &spec); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ route, method string }{
		{"/v1/sessions", "post"}, {"/v1/sessions/preflight", "post"}, {"/v1/settings", "post"},
		{"/v1/issues", "post"}, {"/v1/memory/search", "post"},
	} {
		if spec.Paths[c.route][c.method]["requestBody"] == nil {
			t.Errorf("%s %s has no request schema", c.method, c.route)
		}
	}
	for _, c := range []string{"/v1/sessions", "/v1/models", "/v1/repos", "/v1/analytics", "/v1/settings"} {
		if spec.Paths[c]["get"]["responses"] == nil {
			t.Errorf("GET %s has no response schema", c)
		}
	}
	issue := spec.Components.Schemas["IssuesRequest"]
	for _, f := range []string{"title", "body", "kind", "images", "image_data", "include_env"} {
		if issue.Properties[f] == nil {
			t.Errorf("issue request misses %s", f)
		}
	}
	if len(spec.Components.Schemas["CreateRequest"].Properties) < 10 {
		t.Error("session create schema is thin")
	}
}
