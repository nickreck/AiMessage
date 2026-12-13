package daemon

import (
	"os"
	"sync"
	"time"

	"github.com/nickreck/agentctl/internal/agents"
	"github.com/nickreck/agentctl/internal/paths"
	"github.com/nickreck/agentctl/internal/usage"
)

const (
	claudePollEvery = 5 * time.Second
	grokPollEvery   = time.Minute
)

// usagePoller remembers what it last read so the 1s tick only does work when
// a transcript changed or a Grok snapshot is due.
type usagePoller struct {
	mu       sync.Mutex
	lastRun  time.Time
	files    map[string]fileStamp
	grokAt   map[string]time.Time
	seen     map[string]bool
	inFlight bool
}

type fileStamp struct {
	size int64
	mod  time.Time
}

// acquire claims the single usage pass. Unforced callers are throttled and
// skip when a pass is running; forced callers (the final ingest on quit) wait
// for the running pass and then run their own, so they are never skipped.
func (p *usagePoller) acquire(force bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for force && p.inFlight {
		p.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
		p.mu.Lock()
	}
	if !force && (p.inFlight || time.Since(p.lastRun) < claudePollEvery) {
		return false
	}
	p.inFlight = true
	p.lastRun = time.Now()
	if p.files == nil {
		p.files = map[string]fileStamp{}
		p.grokAt = map[string]time.Time{}
		p.seen = map[string]bool{}
	}
	return true
}

// collectUsage ingests usage for running sessions. force skips the throttle,
// which shutdown uses for one final read.
func (s *Server) collectUsage(force bool) {
	p := &s.usage
	if !p.acquire(force) {
		return
	}
	defer func() {
		p.mu.Lock()
		p.inFlight = false
		p.mu.Unlock()
	}()

	prices, _ := usage.LoadTable(paths.Pricing())
	targets := s.sess.Targets()
	for _, t := range targets {
		switch t.Tool {
		case agents.Claude:
			path := agents.ClaudeTranscript(t.ProviderSession)
			if path == "" {
				continue
			}
			st, err := os.Stat(path)
			if err != nil {
				continue
			}
			stamp := fileStamp{size: st.Size(), mod: st.ModTime()}
			p.mu.Lock()
			unchanged := p.files[path] == stamp
			p.mu.Unlock()
			if unchanged && !force {
				continue
			}
			evs, err := usage.ClaudeFile(t.ID, path, prices)
			if err != nil {
				continue
			}
			for _, ev := range evs {
				_ = s.store.AddUsage(ev)
			}
			p.mu.Lock()
			p.files[path] = stamp
			p.mu.Unlock()
		case agents.Grok:
			if t.ProviderSession == "" {
				continue
			}
			p.mu.Lock()
			due := force || (!t.Exited && time.Since(p.grokAt[t.ID]) >= grokPollEvery) || (t.Exited && !p.seen[t.ID])
			if due {
				p.grokAt[t.ID] = time.Now()
				if t.Exited {
					p.seen[t.ID] = true
				}
			}
			p.mu.Unlock()
			if !due {
				continue
			}
			cfg, _ := s.store.LoadConfig()
			info, err := agents.FindAny(agents.Grok, "", cfg.GrokPath, cfg.CursorPath)
			if err != nil {
				continue
			}
			ev, err := usage.GrokUsage(info.Path, t.ProviderSession, prices)
			if err != nil {
				continue
			}
			ev.SessionID = t.ID
			ev.DedupeKey = "grok:" + t.ID
			_ = usage.IngestGrokSnapshot(s.store, ev)
		}
	}
}
