package usage

import (
	"encoding/json"
	"strings"
	"time"
)

// Limit is one provider limit window as the provider reports it.
type Limit struct {
	UsedPercent float64   `json:"used_percent"`
	ResetsAt    time.Time `json:"resets_at,omitempty"`
	At          time.Time `json:"at"`
}

// Limits are reported limits keyed "<tool>/<window id>", such as "claude/5h",
// "claude/week" or "grok/month".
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
	for key, id := range map[string]string{"five_hour": "claude/5h", "seven_day": "claude/week"} {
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

// ParseClaudeRateLimitEvent reads the rate_limit_event line Claude Code prints
// in its stream-json output. A chat session runs Claude headless, which never
// runs the statusline, so this is where its 5 hour and weekly usage comes from.
// Utilization there is a fraction (0.89), where the statusline has a percent.
// It returns nil when the line has no usable window.
func ParseClaudeRateLimitEvent(raw []byte) Limits {
	type window struct {
		Utilization *float64 `json:"utilization"`
		ResetsAt    *float64 `json:"resetsAt"`
	}
	var in struct {
		Type string `json:"type"`
		Info struct {
			window
			RateLimitType string            `json:"rateLimitType"`
			Windows       map[string]window `json:"unifiedWindows"`
		} `json:"rate_limit_info"`
	}
	if json.Unmarshal(raw, &in) != nil || in.Type != "rate_limit_event" {
		return nil
	}
	wins := in.Info.Windows
	if len(wins) == 0 && in.Info.RateLimitType != "" {
		wins = map[string]window{in.Info.RateLimitType: in.Info.window}
	}
	out := Limits{}
	for key, id := range map[string]string{"five_hour": "claude/5h", "seven_day": "claude/week"} {
		w, ok := wins[key]
		if !ok || w.Utilization == nil {
			continue
		}
		l := Limit{UsedPercent: *w.Utilization * 100, At: time.Now()}
		if w.ResetsAt != nil {
			v := *w.ResetsAt
			if v > 1e11 { // milliseconds
				v /= 1000
			}
			l.ResetsAt = time.Unix(int64(v), 0)
		}
		out[id] = l
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Exhausted reports whether any reported limit window of the tool ("claude", "grok") is full (100%
// or more) and still current at now: the tool cannot take new work until the window resets.
func (l Limits) Exhausted(tool string, now time.Time) bool {
	for key, lim := range l {
		if strings.HasPrefix(key, tool+"/") && lim.UsedPercent >= 100 && lim.usable(now) {
			return true
		}
	}
	return false
}

// usable reports whether a limit report still describes the current window.
func (l Limit) usable(now time.Time) bool {
	if !l.ResetsAt.IsZero() {
		return now.Before(l.ResetsAt)
	}
	return now.Sub(l.At) < staleAfter
}

// ParsePlanUsage reads `grok usage --json` or `cursor-agent usage --json`,
// which print the plan's usage limit. It returns the monthly limit for the
// grok tool, or false when the plan's usage is not shown (not signed in, the
// background service is not running, or no limit applies).
func ParsePlanUsage(raw []byte, now time.Time) (Limits, bool) {
	var in struct {
		Status      string   `json:"status"`
		UsedPercent *float64 `json:"usedPercent"`
		ResetsAt    string   `json:"resetsAt"`
	}
	if json.Unmarshal(raw, &in) != nil || in.Status != "ok" || in.UsedPercent == nil {
		return nil, false
	}
	l := Limit{UsedPercent: *in.UsedPercent, At: now}
	if t, err := time.Parse(time.RFC3339, in.ResetsAt); err == nil {
		l.ResetsAt = t
	}
	return Limits{"grok/month": l}, true
}

// Replace returns old with every entry of the given tool swapped for fresh.
func (old Limits) Replace(tool string, fresh Limits) Limits {
	out := Limits{}
	for k, v := range old {
		if !strings.HasPrefix(k, tool+"/") {
			out[k] = v
		}
	}
	for k, v := range fresh {
		out[k] = v
	}
	return out
}

// ApplyLimits fills tools' windows with the provider's own usage figures, so
// the bar can show the same "left" figure the provider's CLI does without any
// budget being configured.
func ApplyLimits(rep *MonthReport, lim Limits, now time.Time) {
	for i := range rep.Tools {
		for j := range rep.Tools[i].Windows {
			w := &rep.Tools[i].Windows[j]
			l, ok := lim[rep.Tools[i].Tool+"/"+w.ID]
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
