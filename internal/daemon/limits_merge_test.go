package daemon

import (
	"testing"
	"time"

	"github.com/nickreck/aimessage/internal/usage"
)

func TestRateLimitEventMergesIntoStoredLimits(t *testing.T) {
	t.Setenv("AIMESSAGE_HOME", t.TempDir())
	s := &Server{}
	s.limits.set("claude", usage.Limits{"claude/week": {UsedPercent: 81, At: time.Now()}})
	s.limits.set("grok", usage.Limits{"grok/month": {UsedPercent: 12, At: time.Now()}})

	// An event with only the 5 hour window must not drop the weekly figure.
	s.reportRateLimitEvent([]byte(`{"type":"rate_limit_event","rate_limit_info":{"rateLimitType":"five_hour","utilization":0.2,"resetsAt":4102444800}}`))
	got := s.limits.get()
	if got["claude/5h"].UsedPercent < 19.9 || got["claude/5h"].UsedPercent > 20.1 {
		t.Fatalf("5h = %+v", got["claude/5h"])
	}
	if got["claude/week"].UsedPercent != 81 || got["grok/month"].UsedPercent != 12 {
		t.Fatalf("other limits lost: %+v", got)
	}

	// A line that is not a limit report changes nothing.
	s.reportRateLimitEvent([]byte(`not json`))
	if len(s.limits.get()) != 3 {
		t.Fatalf("limits = %+v", s.limits.get())
	}
}
