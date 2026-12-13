package usage

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nickreck/agentctl/internal/config"
	"github.com/nickreck/agentctl/internal/store"
)

func TestClaudeAndBudget(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.jsonl")
	body := `{"uuid":"m1","type":"assistant","message":{"model":"opus","usage":{"input_tokens":1000,"output_tokens":500,"cache_read_input_tokens":200}}}
{"uuid":"m1","type":"assistant","message":{"model":"opus","usage":{"input_tokens":1000,"output_tokens":500}}}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	prices := Table{Version: "v1", Models: []Rate{{Tool: "claude", Model: "opus", InputPerMillion: 15, OutputPerMillion: 75, CachedInputPerMillion: 1.5}}}
	evs, err := ClaudeFile("s", path, prices)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 {
		t.Fatalf("dedupe by uuid in the parser keeps both lines; got %d", len(evs))
	}
	if evs[0].Classification != ClassEstimated || evs[0].CostMicros == nil {
		t.Fatalf("%+v", evs[0])
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, ev := range evs {
		ev.At = time.Now()
		if err := st.AddUsage(ev); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.AddUsage(evs[0]); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.MonthlyBudget["claude"] = 1
	cfg.MonthlyTokenBudget["claude"] = 1000
	rows, _ := st.ListUsage("", time.Time{})
	rep := Summarize(rows, cfg, time.Now())
	if rep.Tools[0].TotalTokens != 1700 {
		t.Fatalf("tokens %+v", rep.Tools[0])
	}
	if rep.Tools[0].Level != "over" {
		t.Fatalf("level %s", rep.Tools[0].Level)
	}
	if rep.Tools[0].Spend == "unavailable" {
		t.Fatal("priced spend should be present")
	}
	warn := Check(rep)
	if warn == "" {
		t.Fatal("expected budget warning")
	}
}

func TestGrokUnparsedStaysEmpty(t *testing.T) {
	if _, ok := ParseGrokUsage("s", "no numbers here", Table{}); ok {
		t.Fatal("unrecognized output must not become a zero-cost event")
	}
	ev, ok := ParseGrokUsage("s", "input tokens: 10\noutput tokens: 4\n", Table{})
	if !ok || ev.CostMicros != nil || *ev.InputTokens != 10 {
		t.Fatalf("%+v %v", ev, ok)
	}
	if ev.Classification != ClassUnavailable {
		t.Fatal(ev.Classification)
	}
}

func TestMissingPrice(t *testing.T) {
	evs, err := ClaudeFile("s", writeJSONL(t), Table{})
	if err != nil {
		t.Fatal(err)
	}
	if evs[0].CostMicros != nil || evs[0].Classification != ClassUnavailable {
		t.Fatalf("%+v", evs[0])
	}
	if *evs[0].InputTokens != 3 {
		t.Fatal(*evs[0].InputTokens)
	}
}

func writeJSONL(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a.jsonl")
	if err := os.WriteFile(path, []byte(`{"uuid":"z","message":{"model":"opus","usage":{"input_tokens":3,"output_tokens":1}}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestGrokUsageTimesOut(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "grok")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := grokUsageTimeout
	grokUsageTimeout = 200 * time.Millisecond
	defer func() { grokUsageTimeout = old }()
	start := time.Now()
	if _, err := GrokUsage(bin, "s1", Table{}); err == nil {
		t.Fatal("want an error from a stuck grok")
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("GrokUsage took %v; the timeout did not apply", d)
	}
}
