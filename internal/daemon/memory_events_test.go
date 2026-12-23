//go:build integration

package daemon

import (
	"testing"
	"time"
)

func TestMemoryLookupsAreRecordedForAnalytics(t *testing.T) {
	h := newHarness(t)
	repo := t.TempDir()
	h.want(200, "POST", "/v1/memory/call", map[string]any{"name": "memory_search", "arguments": map[string]any{"query": "anything at all", "cwd": repo, "session": "abc"}}, nil)
	h.want(200, "POST", "/v1/hooks/prompt", map[string]any{"event": "prompt", "session_id": "abc", "cwd": repo, "stdin": `{"prompt":"what did we decide about vim keys"}`}, nil)

	got, err := h.srv.store.ListMemoryEvents(time.Now().Add(-time.Minute), time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Kind != "search" || got[0].Source != "mcp" || got[0].SessionID != "abc" || got[1].Kind != "recall" || got[1].Source != "hook" {
		t.Fatalf("%+v", got)
	}
}
