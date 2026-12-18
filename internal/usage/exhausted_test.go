package usage

import (
	"testing"
	"time"
)

func TestLimitsExhausted(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	lim := Limits{
		"claude/5h":   {UsedPercent: 100, ResetsAt: now.Add(time.Hour), At: now},
		"claude/week": {UsedPercent: 40, ResetsAt: now.Add(24 * time.Hour), At: now},
		"grok/month":  {UsedPercent: 10, ResetsAt: now.Add(24 * time.Hour), At: now},
	}
	if !lim.Exhausted("claude", now) || lim.Exhausted("grok", now) {
		t.Fatal("a full window exhausts only its own tool")
	}
	if lim.Exhausted("claude", now.Add(2*time.Hour)) {
		t.Fatal("a window that has reset is no longer full")
	}
	stale := Limits{"claude/5h": {UsedPercent: 120, At: now.Add(-7 * time.Hour)}}
	if stale.Exhausted("claude", now) {
		t.Fatal("a report with no reset time that is old is not trusted")
	}
	if (Limits{}).Exhausted("claude", now) || Limits(nil).Exhausted("claude", now) {
		t.Fatal("no report, not exhausted")
	}
}
