package claude

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nickreck/agentctl/internal/provider"
	"github.com/nickreck/agentctl/internal/usage"
)

func TestParseResultUsage(t *testing.T) {
	line := `{"type":"result","subtype":"success","result":"done","total_cost_usd":0.042,"session_id":"abc","modelUsage":{"claude-opus":{"inputTokens":1200,"outputTokens":450,"cacheReadInputTokens":80,"cacheCreationInputTokens":20}}}`
	events := Provider{}.ParseLine(line, "opus")
	var tokens, cost *usage.Snapshot
	for _, ev := range events {
		if ev.Usage == nil {
			continue
		}
		if ev.Usage.CostMicros != nil {
			cost = ev.Usage
		} else {
			tokens = ev.Usage
		}
	}
	if tokens == nil || *tokens.Input != 1200 || *tokens.Cached != 80 || !tokens.Cumulative {
		t.Fatalf("tokens = %+v", tokens)
	}
	if cost == nil || *cost.CostMicros != 42000 || cost.Classification != usage.ClassEstimated {
		t.Fatalf("cost = %+v", cost)
	}
	var sawText bool
	for _, ev := range events {
		if ev.Text == "done" && ev.Status == "idle" {
			sawText = true
		}
	}
	if !sawText {
		t.Fatalf("events = %+v", events)
	}
}

func TestApprovalIsStructured(t *testing.T) {
	events := Provider{}.ParseLine(`{"type":"permission_request","subtype":"tool"}`, "opus")
	if len(events) != 1 || events[0].Status != "approval_required" {
		t.Fatalf("events = %+v", events)
	}
}

func TestTranscriptUsageDedupesByUUID(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	abs, _ := filepath.Abs(work)
	dir := filepath.Join(home, "projects", encodeProject(abs))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"uuid":"m1","type":"assistant","message":{"model":"opus","usage":{"input_tokens":10,"output_tokens":4,"cache_read_input_tokens":2,"cache_creation_input_tokens":1}}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "session.jsonl"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	p := Provider{Home: home}
	res, err := p.CollectUsage(context.Background(), provider.UsageInput{Worktree: work, Model: "opus", Now: time.Unix(10, 0).UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Snapshots) != 1 || res.Snapshots[0].DedupeKey != "claude-transcript|m1" {
		t.Fatalf("snapshots = %+v", res.Snapshots)
	}
	res, err = p.CollectUsage(context.Background(), provider.UsageInput{Worktree: work, TranscriptPath: res.TranscriptPath, TranscriptOffset: res.TranscriptOffset})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Snapshots) != 0 {
		t.Fatalf("reread snapshots = %+v", res.Snapshots)
	}
}
