package usage

import (
	"encoding/json"
	"time"
)

// Limit is one provider limit window as the provider reports it.
type Limit struct {
	UsedPercent float64   `json:"used_percent"`
	ResetsAt    time.Time `json:"resets_at,omitempty"`
	At          time.Time `json:"at"`
}

// Limits are reported limits by window id ("5h", "week"), for Claude.
type Limits map[string]Limit

// staleAfter is how long a report with no reset time is trusted.
const staleAfter = 6 * time.Hour

// ParseClaudeLimits reads the rate_limits object of Claude Code's statusline
// JSON. It returns nil when the payload has no limits (API-key users).
func ParseClaudeLimits(raw []byte, now time.Time) Limits {
	var in struct {
		RateLimits map[string]struct {
			UsedPercentage *float64 `json:"used_percentage"`
			ResetsAt       any      `json:"resets_at"`
		} `json:"rate_limits"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return nil
	}
	out := Limits{}
	for key, id := range map[string]string{"five_hour": "5h", "seven_day": "week"} {
		w, ok := in.RateLimits[key]
		if !ok || w.UsedPercentage == nil {
			continue
		}
		l := Limit{UsedPercent: *w.UsedPercentage, At: now}
		switch v := w.ResetsAt.(type) {
		case float64:
			if v > 1e11 { // milliseconds
				v /= 1000
			}
			l.ResetsAt = time.Unix(int64(v), 0)
		case string:
			if t, err := time.Parse(time.RFC3339, v); err == nil {
				l.ResetsAt = t
			}
		}
		out[id] = l
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// usable reports whether a limit report still describes the current window.
func (l Limit) usable(now time.Time) bool {
	if !l.ResetsAt.IsZero() {
		return now.Before(l.ResetsAt)
	}
	return now.Sub(l.At) < staleAfter
}

// ApplyLimits fills Claude's windows with the provider's own usage figures,
// so the bar can show the same "left" figure the Claude CLI does without any
// budget being configured.
func ApplyLimits(rep *MonthReport, lim Limits, now time.Time) {
	for i := range rep.Tools {
		if rep.Tools[i].Tool != "claude" {
			continue
		}
		for j := range rep.Tools[i].Windows {
			w := &rep.Tools[i].Windows[j]
			l, ok := lim[w.ID]
			if !ok || !l.usable(now) {
				continue
			}
			p := l.UsedPercent
			w.UsedPercent = &p
			if !l.ResetsAt.IsZero() {
				r := l.ResetsAt
				w.ResetsAt = &r
			}
		}
	}
}
