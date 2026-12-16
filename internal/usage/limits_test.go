package usage

import (
	"testing"
	"time"

	"github.com/nickreck/aimessage/internal/config"
)

func TestParseClaudeLimits(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	lim := ParseClaudeLimits([]byte(`{"rate_limits":{"five_hour":{"used_percentage":42.5,"resets_at":1800003600},"seven_day":{"used_percentage":10,"resets_at":"2027-01-01T00:00:00Z"}}}`), now)
	if lim["claude/5h"].UsedPercent != 42.5 || !lim["claude/5h"].ResetsAt.Equal(time.Unix(1800003600, 0)) {
		t.Fatalf("5h = %+v", lim["claude/5h"])
	}
	if lim["claude/week"].UsedPercent != 10 || lim["claude/week"].ResetsAt.IsZero() {
		t.Fatalf("week = %+v", lim["claude/week"])
	}
	for _, none := range []string{`{}`, `{"rate_limits":{}}`, `not json`} {
		if ParseClaudeLimits([]byte(none), now) != nil {
			t.Fatalf("%q should have no limits", none)
		}
	}
}

func TestApplyLimitsSetsWindowPercent(t *testing.T) {
	now := time.Now()
	rep := Summarize(nil, config.Config{}, now)
	rep.Tools = []ToolMonth{{Tool: "claude", Windows: []Window{{ID: "5h"}, {ID: "week"}}}}
	ApplyLimits(&rep, Limits{
		"claude/5h":   {UsedPercent: 40, ResetsAt: now.Add(time.Hour), At: now},
		"claude/week": {UsedPercent: 90, ResetsAt: now.Add(-time.Minute), At: now.Add(-time.Hour)}, // already reset
	}, now)
	w := rep.Tools[0].Windows
	if w[0].UsedPercent == nil || *w[0].UsedPercent != 40 || w[0].ResetsAt == nil {
		t.Fatalf("5h = %+v", w[0])
	}
	if w[1].UsedPercent != nil {
		t.Fatalf("expired report must not show: %+v", w[1])
	}
}

func TestParsePlanUsage(t *testing.T) {
	now := time.Now()
	lim, ok := ParsePlanUsage([]byte(`{"status":"ok","plan":"Pro","period":"monthly","usedPercent":12.8,"resetsAt":"2026-12-23T22:04:51Z"}`), now)
	l := lim["grok/month"]
	if !ok || l.UsedPercent != 12.8 || l.ResetsAt.IsZero() {
		t.Fatalf("got %+v ok=%v", lim, ok)
	}
	for _, bad := range []string{`{"status":"error"}`, `{"status":"ok"}`, `Error: can't show`} {
		if _, ok := ParsePlanUsage([]byte(bad), now); ok {
			t.Fatalf("%q should not parse", bad)
		}
	}
}

func TestLimitsReplaceKeepsOtherTools(t *testing.T) {
	old := Limits{"claude/5h": {UsedPercent: 1}, "grok/month": {UsedPercent: 2}}
	got := old.Replace("grok", Limits{"grok/month": {UsedPercent: 3}})
	if got["claude/5h"].UsedPercent != 1 || got["grok/month"].UsedPercent != 3 {
		t.Fatalf("got %+v", got)
	}
}

func TestApplyLimitsGrokMonth(t *testing.T) {
	now := time.Now()
	rep := MonthReport{Tools: []ToolMonth{{Tool: "grok", Windows: []Window{{ID: "month"}}}}}
	ApplyLimits(&rep, Limits{"grok/month": {UsedPercent: 12, ResetsAt: now.Add(time.Hour), At: now}}, now)
	if p := rep.Tools[0].Windows[0].UsedPercent; p == nil || *p != 12 {
		t.Fatalf("got %+v", rep.Tools[0].Windows[0])
	}
}

func TestParseClaudeRateLimitEvent(t *testing.T) {
	ev := `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed_warning","resetsAt":1797699600,"rateLimitType":"seven_day","utilization":0.89,"unifiedWindows":{"five_hour":{"utilization":0.2,"resetsAt":1797474000},"seven_day":{"utilization":0.89,"resetsAt":1797699600}}}}`
	lim := ParseClaudeRateLimitEvent([]byte(ev))
	if got := lim["claude/5h"]; got.UsedPercent < 19.9 || got.UsedPercent > 20.1 || !got.ResetsAt.Equal(time.Unix(1797474000, 0)) {
		t.Fatalf("5h = %+v", got)
	}
	if got := lim["claude/week"]; got.UsedPercent < 88.9 || got.UsedPercent > 89.1 || got.ResetsAt.IsZero() {
		t.Fatalf("week = %+v", got)
	}

	// Without the unified windows, the event's own window stands in.
	one := ParseClaudeRateLimitEvent([]byte(`{"type":"rate_limit_event","rate_limit_info":{"rateLimitType":"five_hour","utilization":0.5,"resetsAt":1797474000}}`))
	if len(one) != 1 || one["claude/5h"].UsedPercent != 50 {
		t.Fatalf("single window = %+v", one)
	}

	for _, none := range []string{`{}`, `not json`, `{"type":"result"}`, `{"type":"rate_limit_event","rate_limit_info":{}}`} {
		if ParseClaudeRateLimitEvent([]byte(none)) != nil {
			t.Fatalf("%q should have no limits", none)
		}
	}
}
