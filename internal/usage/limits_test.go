package usage

import (
	"testing"
	"time"

	"github.com/nickreck/agentctl/internal/config"
)

func TestParseClaudeLimits(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	lim := ParseClaudeLimits([]byte(`{"rate_limits":{"five_hour":{"used_percentage":42.5,"resets_at":1800003600},"seven_day":{"used_percentage":10,"resets_at":"2027-01-01T00:00:00Z"}}}`), now)
	if lim["5h"].UsedPercent != 42.5 || !lim["5h"].ResetsAt.Equal(time.Unix(1800003600, 0)) {
		t.Fatalf("5h = %+v", lim["5h"])
	}
	if lim["week"].UsedPercent != 10 || lim["week"].ResetsAt.IsZero() {
		t.Fatalf("week = %+v", lim["week"])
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
		"5h":   {UsedPercent: 40, ResetsAt: now.Add(time.Hour), At: now},
		"week": {UsedPercent: 90, ResetsAt: now.Add(-time.Minute), At: now.Add(-time.Hour)}, // already reset
	}, now)
	w := rep.Tools[0].Windows
	if w[0].UsedPercent == nil || *w[0].UsedPercent != 40 || w[0].ResetsAt == nil {
		t.Fatalf("5h = %+v", w[0])
	}
	if w[1].UsedPercent != nil {
		t.Fatalf("expired report must not show: %+v", w[1])
	}
}
