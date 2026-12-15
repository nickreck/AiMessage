package daemon

import (
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nickreck/aimessage/internal/agents"
	"github.com/nickreck/aimessage/internal/capture/spend"
	"github.com/nickreck/aimessage/internal/paths"
	"github.com/nickreck/aimessage/internal/pricing"
	"github.com/nickreck/aimessage/internal/store"
	"github.com/nickreck/aimessage/internal/usage"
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
	grokAt   map[string]time.Time
	seen     map[string]bool
	legacy   map[string]bool
	reader   *spend.Reader
	inFlight bool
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
	if p.grokAt == nil {
		p.grokAt = map[string]time.Time{}
		p.seen = map[string]bool{}
		p.legacy = map[string]bool{}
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
	if p.reader == nil {
		p.reader = spend.NewReader(pricing.MustDefault())
		// A restarted daemon measures Grok's next snapshot against the rows
		// it already stored, so the session total is not counted again.
		if rows, err := s.store.ListUsage("", time.Time{}); err == nil {
			p.reader.Seed(rows)
		}
	}
	targets := s.sess.Targets()
	var claude []spend.Target
	for _, t := range targets {
		switch t.Tool {
		case agents.Claude:
			if path := agents.ClaudeTranscript(t.ProviderSession); path != "" {
				p.mu.Lock()
				first := !p.legacy[t.ID]
				p.legacy[t.ID] = true
				p.mu.Unlock()
				if first {
					// the old reader kept no timestamps or cache kinds; the new
					// one rewrites this session's rows from its transcript
					_ = s.store.DeleteUsageSource(t.ID, "claude-jsonl")
				}
				claude = append(claude, spend.Target{SessionID: t.ID, Transcript: path})
			}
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
			snap := spend.Snapshot{At: time.Now(), CostMicros: ev.CostMicros, Usage: pricing.UsageBreakdown{
				Input: deref(ev.InputTokens), Output: deref(ev.OutputTokens), CacheReadInput: deref(ev.CachedTokens)}}
			for _, row := range p.reader.Snapshot(t.ID, "grok", ev.Model, snap) {
				row.PricingVersion = ev.PricingVersion
				if err := s.store.PutUsage(row); err != nil {
					slog.Warn("store usage", "err", err)
				}
			}
		}
	}
	rows, err := p.reader.Refresh(claude)
	if err != nil {
		slog.Debug("usage refresh", "err", err)
	}
	for _, row := range rows {
		if err := s.store.PutUsage(row); err != nil {
			slog.Warn("store usage", "err", err)
		}
	}
}

func deref(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// backfillSince is how far back the transcript backread goes: the start of
// the month (cost mode's period) or a week back, whichever is earlier, which
// covers Claude's rolling weekly window too.
func backfillSince(now time.Time) time.Time {
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	if week := now.Add(-7 * 24 * time.Hour); week.Before(month) {
		return week
	}
	return month
}

// backfillUsage reads every Claude transcript on disk back to the start of the
// period and stores the messages the daemon has no row for. Rows the live
// reader already wrote (it knows the aimessage session) are left to it.
func (s *Server) backfillUsage(b *spend.Backfill, projectsDir string) {
	since := backfillSince(time.Now())
	rows, err := b.Scan(projectsDir, since)
	if err != nil {
		slog.Debug("usage backfill", "err", err)
	}
	if len(rows) == 0 {
		return
	}
	// The transcripts were just read, so they replace what the older reader
	// stored for the same period: that had no cost and would count the same
	// messages a second time.
	if n, err := s.store.DeleteUsageSourceSince("claude-jsonl", since); err != nil {
		slog.Warn("retire legacy usage", "err", err)
	} else if n > 0 {
		slog.Info("usage backfill replaced legacy rows", "rows", n)
	}
	have := map[string]store.Usage{}
	if stored, err := s.store.ListUsage("", since); err == nil {
		for _, u := range stored {
			have[u.DedupeKey] = u
		}
	}
	for _, row := range rows {
		if old, ok := have[row.DedupeKey]; ok {
			// A message read while Claude was still writing it is stored with
			// partial tokens; the later pass has the final figures. Keep the
			// session that already owns the row.
			if !grewSince(old, row) {
				continue
			}
			row.SessionID = old.SessionID
		}
		if err := s.store.PutUsage(row); err != nil {
			slog.Warn("store usage", "err", err)
		}
	}
}

// grewSince reports whether a re-read row has more usage than the stored one.
func grewSince(old, row store.Usage) bool {
	return deref(row.OutputTokens) > deref(old.OutputTokens) ||
		deref(row.InputTokens) > deref(old.InputTokens) ||
		deref(row.CachedTokens) > deref(old.CachedTokens) ||
		deref(row.CostMicros) > deref(old.CostMicros)
}

// usageBackfillLoop backreads at start and then with the history import, so
// usage from sessions started outside aimessage is counted too.
func (s *Server) usageBackfillLoop() {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	dir := filepath.Join(home, ".claude", "projects")
	b := spend.NewBackfill(pricing.MustDefault())
	t := time.NewTicker(historyEvery)
	defer t.Stop()
	for {
		s.backfillUsage(b, dir)
		select {
		case <-s.quit:
			return
		case <-t.C:
		}
	}
}
