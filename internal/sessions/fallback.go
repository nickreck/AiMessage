package sessions

import (
	"fmt"
	"log/slog"
	"regexp"

	"github.com/nickreck/aimessage/internal/agents"
	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/events"
	"github.com/nickreck/aimessage/internal/store"
)

// limitText matches what Claude Code and Grok print when an account runs out
// of usage or is rate limited.
var limitText = regexp.MustCompile(`(?i)usage limit (reached|exceeded)|hit your (usage )?limit|(5-hour|five-hour|weekly|session|daily) limit (reached|hit)|rate[ _-]?limit(ed| exceeded| reached| error)?|quota (exceeded|reached)|too many requests|\b429\b`)

// limitTailBytes is how much of the final output is searched.
const limitTailBytes = 3000

// hitLimit reports whether a process that exited with code and left tail as
// its last output failed on a usage or rate limit.
func hitLimit(code int, tail string) bool {
	return code != 0 && limitText.MatchString(stripANSI(tail))
}

// fallbackFor returns the model to switch rec to after it exited with code
// and tail, or "" when it should just stop. It switches only when the setting
// is on, the tool has a fallback model that differs from the current one, the
// failure was a limit, and the session has not already switched once.
func fallbackFor(cfg config.Config, rec store.Session, code int, tail string) string {
	if !cfg.AutoFallback || rec.FallbackModel != "" || !hitLimit(code, tail) {
		return ""
	}
	model := cfg.ClaudeFallback
	if rec.Tool == agents.Grok {
		model = cfg.GrokFallback
	}
	if model == "" || model == rec.Model {
		return ""
	}
	return model
}

// tryFallback relaunches a session that just failed on a usage limit with
// the tool's fallback model, once. It reports whether it did.
func (m *Manager) tryFallback(rec store.Session, code int, tail string) bool {
	cfg, err := m.store.LoadConfig()
	if err != nil {
		return false
	}
	model := fallbackFor(cfg, rec, code, tail)
	if model == "" {
		return false
	}
	from := rec.Model
	m.event(rec.ID, "fallback", from, model, fmt.Sprintf("exit %d", code))
	rec.FallbackModel = from
	rec.Model = model
	rec.Activity = fmt.Sprintf("Hit a usage limit; retried on %s (was %s)", model, from)
	if _, err := m.relaunch(rec, "", true); err != nil {
		slog.Warn("fallback relaunch failed", "session", rec.ID, "model", model, "err", err)
		return false
	}
	slog.Info("session hit a usage limit; relaunched on the fallback model", "session", rec.ID, "from", from, "to", model)
	m.bus.Publish(events.Event{Type: "toast", Data: map[string]string{
		"id": rec.ID, "name": rec.Name, "message": fmt.Sprintf("%s hit a usage limit; retrying on %s", rec.Name, model),
	}})
	return true
}
