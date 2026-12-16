package daemon

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/nickreck/aimessage/internal/agents"
	"github.com/nickreck/aimessage/internal/paths"
	"github.com/nickreck/aimessage/internal/usage"
)

// limitStore keeps the plan limits the agents last reported: Claude through
// its statusline, Grok and Cursor Agent through `usage --json`.
// They are written to disk so a restart does not lose them.
type limitStore struct {
	mu     sync.Mutex
	loaded bool
	lim    usage.Limits

	pollMu   sync.Mutex
	polling  bool
	polledAt time.Time
}

func limitsFile() string { return filepath.Join(paths.StateDir(), "claude-limits.json") }

func (l *limitStore) get() usage.Limits {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.loaded {
		l.loaded = true
		if b, err := os.ReadFile(limitsFile()); err == nil {
			_ = json.Unmarshal(b, &l.lim)
		}
	}
	return l.lim
}

// set replaces one tool's reported limits and keeps the other tools'.
func (l *limitStore) set(tool string, fresh usage.Limits) {
	l.get()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lim = l.lim.Replace(tool, fresh)
	if b, err := json.Marshal(l.lim); err == nil {
		_ = os.MkdirAll(filepath.Dir(limitsFile()), 0o700)
		_ = os.WriteFile(limitsFile(), b, 0o600)
	}
}

// merge adds reported limits to the stored ones, replacing only the windows
// named in fresh, so a report of one window leaves the other as it was.
func (l *limitStore) merge(fresh usage.Limits) {
	l.get()
	l.mu.Lock()
	defer l.mu.Unlock()
	out := usage.Limits{}
	for k, v := range l.lim {
		out[k] = v
	}
	for k, v := range fresh {
		out[k] = v
	}
	l.lim = out
	if b, err := json.Marshal(l.lim); err == nil {
		_ = os.MkdirAll(filepath.Dir(limitsFile()), 0o700)
		_ = os.WriteFile(limitsFile(), b, 0o600)
	}
}

// reportRateLimitEvent records the limits in a rate_limit_event line a Claude
// chat session printed.
func (s *Server) reportRateLimitEvent(raw []byte) {
	if lim := usage.ParseClaudeRateLimitEvent(raw); lim != nil {
		s.limits.merge(lim)
	}
}

// reportLimits takes Claude Code's statusline JSON and records its rate limits.
func (s *Server) reportLimits(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if lim := usage.ParseClaudeLimits(raw, time.Now()); lim != nil {
		s.limits.set("claude", lim)
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

const planPollEvery = 2 * time.Minute

// collectPlanLimits asks the Grok CLI and Cursor Agent for the plan's usage
// limit (`usage --json`) and records it. Each CLI has its own sign-in, and
// either may be missing or unable to answer, so the first that answers wins.
// It runs in the background and at most one poll is in flight.
func (s *Server) collectPlanLimits() {
	if os.Getenv("AIMESSAGE_NO_PLAN_POLL") == "1" {
		return
	}
	s.limits.pollMu.Lock()
	if s.limits.polling || time.Since(s.limits.polledAt) < planPollEvery {
		s.limits.pollMu.Unlock()
		return
	}
	s.limits.polling, s.limits.polledAt = true, time.Now()
	s.limits.pollMu.Unlock()
	cfg, _ := s.store.LoadConfig()
	go func() {
		defer func() {
			s.limits.pollMu.Lock()
			s.limits.polling = false
			s.limits.pollMu.Unlock()
		}()
		grok, cursor := agents.GrokCLIs(cfg.GrokPath, cfg.CursorPath)
		for _, info := range []*agents.Info{grok, cursor} {
			if info == nil {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			out, err := exec.CommandContext(ctx, info.Path, "usage", "--json").Output()
			cancel()
			if err != nil {
				continue
			}
			if lim, ok := usage.ParsePlanUsage(out, time.Now()); ok {
				s.limits.set("grok", lim)
				return
			}
		}
	}()
}
