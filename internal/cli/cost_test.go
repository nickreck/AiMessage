package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/sessions"
	"github.com/nickreck/aimessage/internal/store"
	"github.com/nickreck/aimessage/internal/usage"
)

func micros(v int64) *int64 { return &v }

var t0 = time.Date(2026, 12, 1, 10, 30, 0, 0, time.Local)

func sample() usage.SessionCost {
	return usage.SessionCost{
		SessionID: "abc123", Tool: "claude", Models: []string{"claude-opus-5-5", "mystery"}, First: t0, Last: t0.Add(time.Minute), Events: 2,
		Tokens:     usage.Kinds{Input: 1234567, Output: 89, CacheRead: 7000, CacheWrite5m: 100, CacheWrite1h: 5, Total: 1241761},
		CostMicros: micros(4_010_000), Cost: "$4.01", UnpricedModels: []string{"mystery"}, LowerBound: true,
		LastRequest: &usage.Request{At: t0.Add(time.Minute), Model: "mystery", Tokens: usage.Kinds{Input: 9, Total: 9}, Cost: "unavailable", PricingNote: "no price for this model"},
		Note:        "Estimated at list price.",
	}
}

func TestCostTextNamesUnpricedAndNeverShowsZero(t *testing.T) {
	var b bytes.Buffer
	if err := renderCost(&b, sample(), false); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"abc123", "last request", "mystery", "cost  unavailable", "session total  $4.01+  (lower bound)", "in 1,234,567", "cache write 5m 100 / 1h 5", "no price for: mystery"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "$0.00") {
		t.Errorf("an unpriced cost must never read $0.00:\n%s", out)
	}
}

func TestCostUnpricedSessionIsUnavailable(t *testing.T) {
	sc := usage.SessionCost{SessionID: "s", Events: 1, Cost: "unavailable", UnpricedModels: []string{"m"}, Tokens: usage.Kinds{Input: 5, Total: 5}}
	var b bytes.Buffer
	_ = renderCost(&b, sc, false)
	if !strings.Contains(b.String(), "session total  unavailable") || strings.Contains(b.String(), "$") {
		t.Errorf("%s", b.String())
	}
}

func TestCostNoUsage(t *testing.T) {
	var b bytes.Buffer
	_ = renderCost(&b, usage.SessionCost{}, false)
	if strings.TrimSpace(b.String()) != "no usage recorded yet" {
		t.Errorf("%q", b.String())
	}
}

func TestCostJSON(t *testing.T) {
	var b bytes.Buffer
	if err := renderCost(&b, sample(), true); err != nil {
		t.Fatal(err)
	}
	var got usage.SessionCost
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatalf("not json: %v\n%s", err, b.String())
	}
	if got.Cost != "$4.01" || !got.LowerBound || got.UnpricedModels[0] != "mystery" || got.LastRequest.Cost != "unavailable" || got.Tokens.CacheWrite1h != 5 {
		t.Errorf("%+v", got)
	}
	var raw map[string]any
	_ = json.Unmarshal(b.Bytes(), &raw)
	if _, ok := raw["last_request"].(map[string]any)["cost_micros"]; ok {
		t.Error("an unpriced request must carry no cost_micros at all")
	}
}

func TestSessionTextAndJSON(t *testing.T) {
	row := sessions.Row{Session: store.Session{ID: "abc123", Name: "fix bug", Tool: "claude", Model: "opus", StartedAt: t0, Status: "working"}}
	var b bytes.Buffer
	if err := renderSession(&b, row, sample(), false); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"abc123", "fix bug", "claude", "claude-opus-5-5, mystery", "events", "input tokens", "1,234,567", "cache read tokens", "7,000", "cache write 1h tokens", "total tokens", "$4.01+", "no price for"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	b.Reset()
	if err := renderSession(&b, row, sample(), true); err != nil {
		t.Fatal(err)
	}
	var j struct {
		ID    string            `json:"id"`
		Tool  string            `json:"tool"`
		Usage usage.SessionCost `json:"usage"`
	}
	if err := json.Unmarshal(b.Bytes(), &j); err != nil || j.ID != "abc123" || j.Tool != "claude" || j.Usage.Events != 2 {
		t.Errorf("%v %+v", err, j)
	}
}

func TestParseCostArgs(t *testing.T) {
	id, js, err := parseCostArgs([]string{"--json", "--session", "ab"})
	if err != nil || id != "ab" || !js {
		t.Errorf("%q %v %v", id, js, err)
	}
	if id, _, _ := parseCostArgs([]string{"--session=xy"}); id != "xy" {
		t.Errorf("%q", id)
	}
	if id, js, err := parseCostArgs(nil); err != nil || id != "" || js {
		t.Errorf("default must be the last session")
	}
	for _, bad := range [][]string{{"--session"}, {"nope"}} {
		if _, _, err := parseCostArgs(bad); err == nil {
			t.Errorf("%v must be a usage error", bad)
		}
	}
}

func TestUsageTextAndJSON(t *testing.T) {
	cfg := config.Default()
	cfg.MonthlyBudget["claude"] = 10
	cfg.MonthlyTokenBudget["all"] = 100
	now := time.Now()
	n := func(v int64) *int64 { return &v }
	rep := usage.Summarize([]store.Usage{
		{Tool: "claude", Model: "claude-opus-5-5", At: now, InputTokens: n(60), CostMicros: n(8_500_000)},
		{Tool: "claude", Model: "mystery", At: now, InputTokens: n(30)},
	}, cfg, now)
	var b bytes.Buffer
	if err := renderUsage(&b, rep, false); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"claude", "$8.50+", "$10", "near limit", "no price for: mystery"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	b.Reset()
	_ = renderUsage(&b, rep, true)
	var got usage.MonthReport
	if err := json.Unmarshal(b.Bytes(), &got); err != nil || got.Total.TotalTokens != 90 || !got.Tools[0].LowerBound {
		t.Errorf("%v %+v", err, got.Total)
	}
}

func TestCommandsRouted(t *testing.T) {
	for _, n := range []string{"cost", "session", "usage"} {
		if !isCommand(n) {
			t.Errorf("%s not routed", n)
		}
	}
}
