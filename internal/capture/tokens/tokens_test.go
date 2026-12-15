package tokens

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func home(t *testing.T) string {
	t.Helper()
	h := t.TempDir()
	t.Setenv("HOME", h)
	return h
}

func write(t *testing.T, path, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func line(id, model string, in, out, read, c5, c1 int64) string {
	return fmt.Sprintf(`{"timestamp":"2026-12-01T10:00:00Z","message":{"id":%q,"model":%q,"usage":{"input_tokens":%d,"output_tokens":%d,"cache_read_input_tokens":%d,"cache_creation_input_tokens":%d,"cache_creation":{"ephemeral_5m_input_tokens":%d,"ephemeral_1h_input_tokens":%d}}}}`+"\n",
		id, model, in, out, read, c5+c1, c5, c1)
}

func payload(path string) []byte {
	return []byte(fmt.Sprintf(`{"session_id":"S","transcript_path":%q,"hook_event_name":"Stop","prompt":"never decoded"}`, path))
}

func TestClaudeSessionTotalMixedModelsAndSubagents(t *testing.T) {
	h := home(t)
	tr := filepath.Join(h, ".claude", "projects", "p", "S.jsonl")
	write(t, tr, line("a", "claude-opus-5-5", 1_000_000, 0, 0, 0, 0)+line("b", "mystery", 10, 20, 0, 0, 0))
	write(t, filepath.Join(h, ".claude", "projects", "p", "S", "subagents", "x.jsonl"), line("c", "claude-haiku-5-5", 100_000, 0, 0, 0, 0)+line("a", "claude-opus-5-5", 1_000_000, 0, 0, 0, 0))
	e, err := Enrich(context.Background(), "claude_code", payload(tr), nil)
	if err != nil {
		t.Fatal(err)
	}
	if e.Method != MethodClaude || e.Scope != ScopeSession || e.InputTokens != 1_100_010 || e.OutputTokens != 20 {
		t.Errorf("%+v", e)
	}
	// opus 4.00 + haiku 0.01; the mystery model is unpriced, so a lower bound
	if e.CostUSD == nil || *e.CostUSD < 4.0099 || *e.CostUSD > 4.0101 {
		t.Errorf("cost %v", e.CostUSD)
	}
	if len(e.UnpricedModels) != 1 || e.UnpricedModels[0] != "mystery" {
		t.Errorf("unpriced %v", e.UnpricedModels)
	}
}

func TestClaudeAllUnpricedHasNoCost(t *testing.T) {
	h := home(t)
	tr := filepath.Join(h, ".claude", "p", "S.jsonl")
	write(t, tr, line("a", "mystery", 10, 20, 0, 0, 0))
	e, err := Enrich(context.Background(), "claude_code", payload(tr), nil)
	if err != nil || e.CostUSD != nil || e.InputTokens != 10 || len(e.UnpricedModels) != 1 {
		t.Errorf("%+v %v", e, err)
	}
}

func TestClaudeNoUsageEmitsNothing(t *testing.T) {
	h := home(t)
	tr := filepath.Join(h, ".claude", "p", "S.jsonl")
	write(t, tr, `{"type":"user","message":{"role":"user","content":"hi"}}`+"\n")
	e, err := Enrich(context.Background(), "claude_code", payload(tr), nil)
	if e != nil || !errors.Is(err, ErrNoUsage) {
		t.Errorf("%+v %v", e, err)
	}
}

func TestClaudeRejectsTranscriptOutsideClaudeDir(t *testing.T) {
	h := home(t)
	if err := os.MkdirAll(filepath.Join(h, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(h, "elsewhere.jsonl")
	write(t, outside, line("a", "claude-opus-5-5", 1, 1, 0, 0, 0))
	if _, err := Enrich(context.Background(), "claude_code", payload(outside), nil); err == nil {
		t.Error("a path outside ~/.claude must be refused")
	}
	if _, err := Enrich(context.Background(), "claude_code", payload(filepath.Join(h, ".claude", "..", "elsewhere.jsonl")), nil); err == nil {
		t.Error("traversal must be refused")
	}
	notJSONL := filepath.Join(h, ".claude", "secrets.txt")
	write(t, notJSONL, "x")
	if _, err := Enrich(context.Background(), "claude_code", payload(notJSONL), nil); err == nil {
		t.Error("non-transcript file must be refused")
	}
}

func TestBadPayloadAndSourceAreErrorsNotPanics(t *testing.T) {
	home(t)
	if _, err := Enrich(context.Background(), "claude_code", []byte("{"), nil); err == nil {
		t.Error("bad json")
	}
	if _, err := Enrich(context.Background(), "nope", []byte("{}"), nil); err == nil {
		t.Error("unknown source")
	}
}

func TestCanceledContextReturnsPromptly(t *testing.T) {
	h := home(t)
	tr := filepath.Join(h, ".claude", "p", "S.jsonl")
	write(t, tr, line("a", "claude-opus-5-5", 1, 1, 0, 0, 0))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// Either the result or the cancellation wins the race; neither may hang.
	_, _ = Enrich(ctx, "claude_code", payload(tr), nil)
}

func cursorBody(extra string) []byte {
	return []byte(`{"generation_id":"gen-1","conversation_id":"c1","model":"claude-sonnet-5-5","input_tokens":1000000,"output_tokens":1000000` + extra + `}`)
}

func TestCursorTurnPricedWithTeamsRules(t *testing.T) {
	e, err := Enrich(context.Background(), "cursor", cursorBody(`,"max_mode":true,"context_window":200000,"cost_usd":1.5`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if e.Method != MethodCursor || e.Scope != ScopeTurn || e.GenerationID != "gen-1" || !e.MaxMode || e.ContextWindow != 200000 {
		t.Errorf("%+v", e)
	}
	if e.CostUSD == nil || *e.CostUSD != 12.5 {
		t.Errorf("cost %v", e.CostUSD)
	}
	if e.ReportedCostUSD == nil || *e.ReportedCostUSD != 1.5 {
		t.Errorf("reported cost must be kept apart: %v", e.ReportedCostUSD)
	}
	row := e.Row("S")
	if row.DedupeKey != "cursor:gen-1" || row.Tool != "cursor" || row.Source != "capture" || *row.CostMicros != 12_500_000 {
		t.Errorf("%+v", row)
	}
}

func TestCursorUnpricedAndEmptyAndInvalid(t *testing.T) {
	e, err := Enrich(context.Background(), "cursor", []byte(`{"generation_id":"g","model":"composer-9","input_tokens":5}`), nil)
	if err != nil || e.CostUSD != nil || len(e.UnpricedModels) != 1 || e.Row("S").CostMicros != nil {
		t.Errorf("%+v %v", e, err)
	}
	if e, err := Enrich(context.Background(), "cursor", []byte(`{"generation_id":"g","model":"x"}`), nil); e != nil || !errors.Is(err, ErrNoUsage) {
		t.Errorf("no usage: %+v %v", e, err)
	}
	for _, body := range []string{
		`{"generation_id":"bad id","input_tokens":1}`,
		`{"input_tokens":1}`,
		`{"generation_id":"g","input_tokens":-1}`,
		`{"generation_id":"g","input_tokens":99999999999999}`,
	} {
		if _, err := Enrich(context.Background(), "cursor", []byte(body), nil); err == nil || errors.Is(err, ErrNoUsage) {
			t.Errorf("%s: want a real error, got %v", body, err)
		}
	}
}
