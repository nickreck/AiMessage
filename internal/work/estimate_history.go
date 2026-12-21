package work

import (
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// maxDurationHistory is how many merged pieces the time estimate learns from (the newest ones).
const maxDurationHistory = 200

// historyTTL is how long the history is reused before the ledger is read again. A merge
// invalidates it at once, so only history written by another process waits this long.
const historyTTL = 5 * time.Minute

// historyCache holds the piece history between reads of the ledger. The zero value is an empty
// cache that is ready to use. The slice it hands out is shared, so callers must not change it.
type historyCache struct {
	mu      sync.Mutex
	samples []factory.PieceDuration
	readAt  time.Time
	valid   bool
}

// get is the cached history, or what load reads when there is none or it is older than historyTTL
// at now. Concurrent callers wait for the one that loads.
func (c *historyCache) get(now time.Time, load func() []factory.PieceDuration) []factory.PieceDuration {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.valid || now.Sub(c.readAt) >= historyTTL || now.Before(c.readAt) {
		c.samples, c.readAt, c.valid = load(), now, true
	}
	return c.samples
}

// invalidate makes the next get read the ledger again.
func (c *historyCache) invalidate() {
	c.mu.Lock()
	c.valid = false
	c.mu.Unlock()
}

// durationSample is one merged piece: how long it took and when it was merged.
type durationSample struct {
	factory.PieceDuration
	mergedAt time.Time
}

// pieceHistory is the history of the last pieceHistoryUncached, read again after historyTTL or a
// piece merging.
func (s *Service) pieceHistory() []factory.PieceDuration {
	return s.history.get(s.now(), s.pieceHistoryUncached)
}

// pieceHistoryUncached is how long this Mac's pieces took, from the builder starting (the first
// piece_started entry of the piece) to the merge (piece_merged), with each piece's final grade.
// It reads work items newest first and keeps the newest maxDurationHistory merged pieces. A piece
// whose start or grade is unknown, or whose duration is not positive, is left out.
func (s *Service) pieceHistoryUncached() []factory.PieceDuration {
	works, err := s.Store.ListWork(true)
	if err != nil {
		slog.Warn("time estimate: could not list the work items, using the shipped durations", "error", err)
		return nil
	}
	var samples []durationSample
	for _, w := range works {
		samples = append(samples, s.mergedDurations(w)...)
		if len(samples) >= maxDurationHistory {
			break
		}
	}
	sort.SliceStable(samples, func(i, j int) bool { return samples[i].mergedAt.After(samples[j].mergedAt) })
	samples = samples[:min(len(samples), maxDurationHistory)]
	out := make([]factory.PieceDuration, len(samples))
	for i, sm := range samples {
		out[i] = sm.PieceDuration
	}
	return out
}

// mergedDurations are the merged pieces of one work item. A work item that cannot be read adds
// nothing (and is logged): the estimate then leans on the rest.
func (s *Service) mergedDurations(w store.Work) []durationSample {
	merged, err := s.Store.EntriesOfKind(w.ID, KindPieceMerged)
	if err != nil || len(merged) == 0 {
		if err != nil {
			slog.Warn("time estimate: could not read merged pieces", "work", w.ID, "error", err)
		}
		return nil
	}
	started, err := s.Store.EntriesOfKind(w.ID, KindPieceStarted)
	if err != nil {
		slog.Warn("time estimate: could not read started pieces", "work", w.ID, "error", err)
		return nil
	}
	firstStart := map[string]time.Time{} // oldest first, so the first entry of a piece is its start
	for _, e := range started {
		if id, _ := e.Data["piece"].(string); id != "" {
			if _, seen := firstStart[id]; !seen {
				firstStart[id] = e.At
			}
		}
	}
	grades := s.finalGrades(w)
	var out []durationSample
	for _, e := range merged {
		id, _ := e.Data["piece"].(string)
		start, ok := firstStart[id]
		if d := e.At.Sub(start); ok && d > 0 && grades[id] > 0 {
			out = append(out, durationSample{PieceDuration: factory.PieceDuration{Grade: grades[id], Duration: d}, mergedAt: e.At})
		}
	}
	return out
}

// finalGrades are the final grades of the pieces of the newest graph of a work item, by piece id.
// Pieces that started carry over to every newer graph, so the newest one has all merged pieces.
func (s *Service) finalGrades(w store.Work) map[string]int {
	out := map[string]int{}
	g, ok, err := s.Store.LatestGraph(w.ID, 0)
	if err != nil || !ok {
		return out
	}
	rows, err := s.Store.Pieces(w.ID, g.Version)
	if err != nil {
		slog.Warn("time estimate: could not read the pieces", "work", w.ID, "error", err)
		return out
	}
	for _, r := range rows {
		out[r.ID] = r.Grade
	}
	return out
}

// maxBuilders is work_max_builders with its default, as the orchestrator applies it.
func (s *Service) maxBuilders() int {
	cfg, err := s.Store.LoadConfig()
	if err != nil {
		return config.Default().MaxBuilders()
	}
	return cfg.MaxBuilders()
}
