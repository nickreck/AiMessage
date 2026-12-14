package daemon

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nickreck/agentctl/internal/paths"
	"github.com/nickreck/agentctl/internal/usage"
)

// limitStore keeps the limits Claude last reported through its statusline.
// They are written to disk so a restart does not lose them.
type limitStore struct {
	mu     sync.Mutex
	loaded bool
	lim    usage.Limits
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

func (l *limitStore) set(lim usage.Limits) {
	l.get()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lim = lim
	if b, err := json.Marshal(lim); err == nil {
		_ = os.MkdirAll(filepath.Dir(limitsFile()), 0o700)
		_ = os.WriteFile(limitsFile(), b, 0o600)
	}
}

// reportLimits takes Claude Code's statusline JSON and records its rate limits.
func (s *Server) reportLimits(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if lim := usage.ParseClaudeLimits(raw, time.Now()); lim != nil {
		s.limits.set(lim)
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}
