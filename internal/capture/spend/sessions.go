// Package spend turns real usage found on disk into deduplicated store.Usage
// rows. It reads logs incrementally by byte offset, decodes only numbers, and
// is bounded in sessions, snapshots and line length.
package spend

import (
	"sort"
	"time"

	"github.com/nickreck/aimessage/internal/pricing"
)

// @mitigates unbounded-growth by capping sessions (20000) and snapshots per session (5000)
// Caps that bound memory however many sessions or snapshots a source produces.
const (
	MaxSessions                 = 20000
	MaxSnapshotsPerSess         = 5000
	MaxCostUSD          float64 = 1e6
)

// Snapshot is a cumulative reading: everything one session has used so far,
// at a point in time. Grok's `grok usage` and a Claude Stop or SessionEnd hook
// (scope session_total) both report this way.
type Snapshot struct {
	At         time.Time
	Usage      pricing.UsageBreakdown
	CostMicros *int64
}

// Increase is what one snapshot added over the one before it, stamped at that
// snapshot's time.
type Increase struct {
	At         time.Time
	Usage      pricing.UsageBreakdown
	CostMicros *int64
}

// Increases sorts one session's snapshots by time and turns each into the
// increase over the previous one.
//
//   - A replayed snapshot (same totals) adds nothing, and a duplicate time is
//     taken once, so replays and late arrivals never double count.
//   - Snapshots out of order are sorted first, so each increase is measured
//     against the right predecessor.
//   - A total that falls (a restarted counter) starts over: that snapshot's
//     whole total is the increase. An increase is never negative.
func Increases(snaps []Snapshot) []Increase { return increasesFrom(nil, snaps) }

// increasesFrom is Increases measured against a baseline snapshot that came
// before all of snaps, so dropping old snapshots never changes later rows.
func increasesFrom(base *Snapshot, snaps []Snapshot) []Increase {
	s := append([]Snapshot(nil), snaps...)
	if base != nil {
		s = append([]Snapshot{*base}, s...)
	}
	sort.SliceStable(s, func(i, j int) bool { return s[i].At.Before(s[j].At) })
	// Two readings at one instant are one reading: keep the larger.
	uniq := s[:0]
	for _, cur := range s {
		if n := len(uniq); n > 0 && uniq[n-1].At.Equal(cur.At) {
			if cur.Usage.Total() > uniq[n-1].Usage.Total() {
				uniq[n-1] = cur
			}
			continue
		}
		uniq = append(uniq, cur)
	}
	var out []Increase
	for i, cur := range uniq {
		d, dc := cur.Usage, cur.CostMicros
		if i > 0 {
			prev := uniq[i-1]
			costFalls := prev.CostMicros != nil && cur.CostMicros != nil && *cur.CostMicros < *prev.CostMicros
			if !falls(prev.Usage, cur.Usage) && !costFalls {
				d = sub(cur.Usage, prev.Usage)
				if cur.CostMicros != nil {
					v := *cur.CostMicros
					if prev.CostMicros != nil {
						v -= *prev.CostMicros
					}
					dc = &v
				}
			}
			// else: the total fell, so the counter restarted and this
			// snapshot's whole total is the increase.
		}
		if base != nil && i == 0 {
			continue // the baseline itself was already counted
		}
		if !d.Empty() || (dc != nil && *dc > 0) {
			out = append(out, Increase{At: cur.At, Usage: d, CostMicros: dc})
		}
	}
	return out
}

func falls(a, b pricing.UsageBreakdown) bool {
	return b.Input < a.Input || b.Output < a.Output || b.CacheReadInput < a.CacheReadInput ||
		b.CacheCreation5m < a.CacheCreation5m || b.CacheCreation1h < a.CacheCreation1h
}

func sub(b, a pricing.UsageBreakdown) pricing.UsageBreakdown {
	return pricing.UsageBreakdown{
		Input: b.Input - a.Input, Output: b.Output - a.Output, CacheReadInput: b.CacheReadInput - a.CacheReadInput,
		CacheCreation5m: b.CacheCreation5m - a.CacheCreation5m, CacheCreation1h: b.CacheCreation1h - a.CacheCreation1h,
	}
}

// sessions holds each session's snapshots, bounded. When a session overflows,
// its oldest snapshot becomes the baseline instead of being forgotten, so the
// rows already written for later snapshots stay exactly as they were.
type sessions struct {
	m    map[string][]Snapshot
	base map[string]Snapshot
}

func newSessions() *sessions {
	return &sessions{m: map[string][]Snapshot{}, base: map[string]Snapshot{}}
}

// add records a snapshot. It refuses (false) a new session past the session
// cap. A snapshot that repeats the latest reading, or that is older than the
// baseline, adds nothing.
func (s *sessions) add(id string, snap Snapshot) bool {
	list, known := s.m[id]
	if !known && len(s.m) >= MaxSessions {
		return false
	}
	if b, ok := s.base[id]; ok && !snap.At.After(b.At) {
		return true
	}
	for _, o := range list {
		if o.At.Equal(snap.At) && o.Usage == snap.Usage && sameCost(o.CostMicros, snap.CostMicros) {
			return true
		}
	}
	if n := len(list); n > 0 {
		last := list[0]
		for _, o := range list {
			if o.At.After(last.At) {
				last = o
			}
		}
		// the same totals again, later: a poll that saw no growth
		if last.Usage == snap.Usage && sameCost(last.CostMicros, snap.CostMicros) && snap.At.After(last.At) {
			return true
		}
	}
	list = append(list, snap)
	if len(list) > MaxSnapshotsPerSess {
		sort.SliceStable(list, func(i, j int) bool { return list[i].At.Before(list[j].At) })
		s.base[id] = list[0]
		list = list[1:]
	}
	s.m[id] = list
	return true
}

func sameCost(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (s *sessions) increases(id string) []Increase {
	var base *Snapshot
	if b, ok := s.base[id]; ok {
		base = &b
	}
	return increasesFrom(base, s.m[id])
}
