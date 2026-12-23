//go:build integration

package daemon

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/capture/tokens"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/usage"
)

func i64(v int64) *int64 { return &v }

func (h *harness) addUsage(u store.Usage) {
	h.t.Helper()
	u.Classification = "unavailable"
	if err := h.srv.store.PutUsage(u); err != nil {
		h.t.Fatal(err)
	}
}

func TestCostEndpointDefaultsToLastSessionAndNamesUnpriced(t *testing.T) {
	h := newHarness(t)
	now := time.Now()
	h.addUsage(store.Usage{SessionID: "old", Tool: "claude", Model: "claude-opus-5-5", At: now.Add(-time.Hour), InputTokens: i64(1), CostMicros: i64(5), DedupeKey: "a"})
	h.addUsage(store.Usage{SessionID: "new", Tool: "claude", Model: "claude-opus-5-5", At: now.Add(-time.Minute), InputTokens: i64(100), OutputTokens: i64(0), CostMicros: i64(2_500_000), DedupeKey: "b"})
	h.addUsage(store.Usage{SessionID: "new", Tool: "claude", Model: "mystery", At: now, InputTokens: i64(9), DedupeKey: "c"})

	var sc usage.SessionCost
	h.want(200, "GET", "/v1/cost", nil, &sc)
	if sc.SessionID != "new" || sc.Cost != "$2.50" || !sc.LowerBound || len(sc.UnpricedModels) != 1 || sc.UnpricedModels[0] != "mystery" {
		t.Errorf("%+v", sc)
	}
	if sc.LastRequest == nil || sc.LastRequest.Model != "mystery" || sc.LastRequest.Cost != "unavailable" {
		t.Errorf("last request %+v", sc.LastRequest)
	}
	h.want(200, "GET", "/v1/cost?session=old", nil, &sc)
	if sc.SessionID != "old" || sc.Tokens.Input != 1 {
		t.Errorf("%+v", sc)
	}
	var none usage.SessionCost
	h.want(200, "GET", "/v1/cost?session=nope", nil, &none)
	if none.Events != 0 || none.Cost != "unavailable" {
		t.Errorf("%+v", none)
	}
}

func TestCostEndpointWithNoUsage(t *testing.T) {
	h := newHarness(t)
	var sc usage.SessionCost
	h.want(200, "GET", "/v1/cost", nil, &sc)
	if sc.Events != 0 || sc.Cost != "unavailable" {
		t.Errorf("%+v", sc)
	}
}

func TestIngestStoresCursorTurnOncePerGeneration(t *testing.T) {
	h := newHarness(t)
	enr := tokens.Enrichment{Method: tokens.MethodCursor, Scope: tokens.ScopeTurn, Source: "cursor", GenerationID: "gen-1",
		InputTokens: 1_000_000, OutputTokens: 1_000_000, Model: "claude-sonnet-5-5", At: time.Now(),
		// a forged cost must be ignored: the daemon reprices
		CostUSD: func() *float64 { v := 0.01; return &v }()}
	for i := 0; i < 2; i++ {
		var rep UsageIngestReply
		h.want(200, "POST", "/v1/usage/ingest", UsageIngestRequest{SessionID: "conv", Enrichment: &enr}, &rep)
		if !rep.Stored {
			t.Fatal("not stored")
		}
	}
	rows, _ := h.srv.store.ListUsage("conv", time.Time{})
	if len(rows) != 1 {
		t.Fatalf("one row per generation, got %d", len(rows))
	}
	if rows[0].CostMicros == nil || *rows[0].CostMicros != 12_500_000 || rows[0].Source != "capture" || rows[0].Tool != "cursor" || rows[0].Method != tokens.MethodCursor {
		t.Errorf("%+v", rows[0])
	}
}

func TestIngestRejectsForgedOrOutOfRange(t *testing.T) {
	h := newHarness(t)
	base := tokens.Enrichment{Method: tokens.MethodCursor, Scope: tokens.ScopeTurn, Source: "cursor", GenerationID: "g", InputTokens: 5, Model: "m"}
	bad := func(mut func(*tokens.Enrichment), session string) {
		e := base
		mut(&e)
		if code := h.call("POST", "/v1/usage/ingest", UsageIngestRequest{SessionID: session, Enrichment: &e}, nil); code != 400 {
			t.Errorf("status %d, want 400", code)
		}
	}
	bad(func(e *tokens.Enrichment) { e.GenerationID = "bad id\n" }, "s")
	bad(func(e *tokens.Enrichment) { e.InputTokens = -1 }, "s")
	bad(func(e *tokens.Enrichment) { e.OutputTokens = 1e14 }, "s")
	bad(func(e *tokens.Enrichment) {}, "bad session!")
	bad(func(e *tokens.Enrichment) { e.Source = "grok" }, "s")
	resp, err := http.Post(h.http.URL+"/v1/usage/ingest", "application/json", strings.NewReader("{"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Errorf("garbage body: %d", resp.StatusCode)
	}
	var raw json.RawMessage
	h.want(400, "POST", "/v1/usage/ingest", map[string]any{"session_id": "s"}, &raw)
	if rows, _ := h.srv.store.ListUsage("", time.Time{}); len(rows) != 0 {
		t.Errorf("nothing may be stored: %v", rows)
	}
}

func TestBudgetStartNeedsConfirmationAtEightyPercent(t *testing.T) {
	h := newHarness(t)
	cfg, _ := h.srv.store.LoadConfig()
	cfg.MonthlyBudget["claude"] = 10
	if err := h.srv.store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	h.addUsage(store.Usage{SessionID: "x", Tool: "claude", Model: "claude-opus-5-5", At: time.Now(), InputTokens: i64(1), CostMicros: i64(8_000_000), DedupeKey: "k"})
	var warn struct {
		BudgetWarning string `json:"budget_warning"`
	}
	req := map[string]any{"no_repo": true, "tool": "claude", "model": "opus", "prompt": "hi", "name": "t"}
	h.want(409, "POST", "/v1/sessions", req, &warn)
	if warn.BudgetWarning == "" {
		t.Error("expected a budget warning at 80%")
	}
	req["confirm_budget"] = true
	h.want(200, "POST", "/v1/sessions", req, nil)
}
