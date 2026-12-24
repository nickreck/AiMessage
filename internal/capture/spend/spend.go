package spend

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nickreck/guild/internal/claudetranscript"
	"github.com/nickreck/guild/internal/pricing"
	"github.com/nickreck/guild/internal/store"
)

// Row labels. The store's Source is always "capture" for what this package
// reads itself, so every figure traces back to real usage on disk.
const (
	Source         = "capture"
	MethodClaude   = "claude-transcript-v1"
	MethodCursor   = "cursor-native-v2"
	ScopeMessage   = "message"
	ScopeTurn      = "turn"
	ScopeSession   = "session_total"
	ClassEstimated = "estimated"
	ClassUnavail   = "unavailable"
	// SnapshotSource is the Source of the rows taken from Grok's session snapshots.
	SnapshotSource  = "grok-usage"
	maxFilesPerSess = 200
)

// Target is one running or known session to read.
type Target struct {
	SessionID string
	// Transcript is the Claude Code transcript path. Sub-agent transcripts in
	// <transcript without .jsonl>/subagents/*.jsonl are read with it.
	Transcript string
}

// Reader reads Claude transcripts incrementally and prices each message with
// its own model. It holds only offsets and per-message maxima, never text.
type Reader struct {
	Catalog *pricing.Catalog

	mu    sync.Mutex
	files map[string]*fileState
	msgs  map[string]map[string]claudetranscript.Message // session -> message id -> usage
	snaps *sessions
}

type fileState struct {
	offset int64
}

// NewReader builds a reader over a catalog (nil means the built-in one).
func NewReader(c *pricing.Catalog) *Reader {
	if c == nil {
		c = pricing.MustDefault()
	}
	return &Reader{Catalog: c, files: map[string]*fileState{}, msgs: map[string]map[string]claudetranscript.Message{}, snaps: newSessions()}
}

// @mitigates log-replay double counting by keying every row on a message id so re-reads rewrite the same rows
// Refresh reads whatever each target's transcript gained since the last call
// and returns the usage rows that are new or changed. Rows carry a dedupe key
// per message, so storing them with PutUsage makes re-reading harmless.
func (r *Reader) Refresh(targets []Target) ([]store.Usage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []store.Usage
	var firstErr error
	for _, t := range targets {
		if t.SessionID == "" || t.Transcript == "" {
			continue
		}
		if _, known := r.msgs[t.SessionID]; !known && len(r.msgs) >= MaxSessions {
			continue
		}
		rows, err := r.refreshSession(t)
		out = append(out, rows...)
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return out, firstErr
}

func (r *Reader) refreshSession(t Target) ([]store.Usage, error) {
	paths := []string{t.Transcript}
	sub, _ := filepath.Glob(filepath.Join(strings.TrimSuffix(t.Transcript, ".jsonl"), "subagents", "*.jsonl"))
	sort.Strings(sub)
	if len(sub) > maxFilesPerSess {
		sub = sub[:maxFilesPerSess]
	}
	paths = append(paths, sub...)
	known := r.msgs[t.SessionID]
	if known == nil {
		known = map[string]claudetranscript.Message{}
		r.msgs[t.SessionID] = known
	}
	changed := map[string]bool{}
	var firstErr error
	for _, p := range paths {
		if err := r.readFile(p, known, changed); err != nil && firstErr == nil && !os.IsNotExist(err) {
			firstErr = err
		}
	}
	ids := make([]string, 0, len(changed))
	for id := range changed {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	rows := make([]store.Usage, 0, len(ids))
	for _, id := range ids {
		rows = append(rows, r.claudeRow(t.SessionID, known[id]))
	}
	return rows, firstErr
}

// readFile reads the complete lines after the saved offset. A file that shrank
// is read again from the start.
func (r *Reader) readFile(path string, known map[string]claudetranscript.Message, changed map[string]bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	fs := r.files[path]
	if fs == nil {
		fs = &fileState{}
		r.files[path] = fs
	}
	if st.Size() < fs.offset {
		fs.offset = 0
	}
	if st.Size() == fs.offset {
		return nil
	}
	if _, err := f.Seek(fs.offset, 0); err != nil {
		return err
	}
	fallback := st.ModTime()
	n, _, err := claudetranscript.ScanLines(f, claudetranscript.MaxLineBytes, func(b []byte) {
		m, ok := claudetranscript.ParseLine(b)
		if !ok {
			return
		}
		if m.At.IsZero() {
			m.At = fallback
		}
		cur, seen := known[m.ID]
		if !seen {
			if len(known) >= claudetranscript.MaxMessages {
				return
			}
			known[m.ID] = m
			changed[m.ID] = true
			return
		}
		before := cur
		cur.Merge(m)
		if cur != before {
			known[m.ID] = cur
			changed[m.ID] = true
		}
	})
	fs.offset += n
	return err
}

// claudeRow prices one message with that message's model. A model with no
// price keeps its tokens and has no cost.
func (r *Reader) claudeRow(session string, m claudetranscript.Message) store.Usage {
	u := m.Usage
	in, out, cached := u.Input, u.Output, u.Cached()
	read, c5, c1 := u.CacheReadInput, u.CacheCreation5m, u.CacheCreation1h
	row := store.Usage{
		SessionID: session, Tool: "claude", Model: m.Model, At: m.At,
		InputTokens: &in, OutputTokens: &out, CachedTokens: &cached,
		CacheReadTokens: &read, Cache5mTokens: &c5, Cache1hTokens: &c1,
		Classification: ClassUnavail, Source: Source, Scope: ScopeMessage, Method: MethodClaude,
		DedupeKey: "claude:" + m.ID,
	}
	plan, _ := pricing.PlanForSource("claude_code")
	// @mitigates cost-forgery against absurd or negative figures with a range check
	if e, ok := r.Catalog.EstimateUsageCostBreakdown(m.Model, plan, u); ok && ValidCost(e.CostUSD) {
		micros := e.Micros()
		row.CostMicros = &micros
		row.Classification = ClassEstimated
		row.PricingVersion = r.Catalog.Version
		row.Plan, row.Basis, row.Tier = string(e.Plan), e.Basis, e.Tier
	}
	return row
}

// ValidCost reports whether a dollar figure is in range.
func ValidCost(usd float64) bool { return usd >= 0 && usd <= MaxCostUSD && usd == usd }

// Seed rebuilds a session's snapshot history from rows already stored, so a
// restarted daemon measures the next snapshot against what was recorded
// instead of counting the whole total again.
func (r *Reader) Seed(rows []store.Usage) {
	r.mu.Lock()
	defer r.mu.Unlock()
	by := map[string][]store.Usage{}
	for _, u := range rows {
		if u.Source == SnapshotSource {
			by[u.SessionID] = append(by[u.SessionID], u)
		}
	}
	for id, list := range by {
		sort.SliceStable(list, func(i, j int) bool { return list[i].At.Before(list[j].At) })
		var run pricing.UsageBreakdown
		var cost *int64
		for _, u := range list {
			run = run.Add(pricing.UsageBreakdown{
				Input: deref(u.InputTokens), Output: deref(u.OutputTokens),
				CacheReadInput:  deref(u.CacheReadTokens),
				CacheCreation5m: deref(u.Cache5mTokens) + max(0, deref(u.CachedTokens)-deref(u.CacheReadTokens)-deref(u.Cache5mTokens)-deref(u.Cache1hTokens)),
				CacheCreation1h: deref(u.Cache1hTokens),
			})
			if u.CostMicros != nil {
				v := *u.CostMicros
				if cost != nil {
					v += *cost
				}
				cost = &v
			}
			c := cost
			r.snaps.add(id, Snapshot{At: u.At, Usage: run, CostMicros: copyPtr(c)})
		}
	}
}

func deref(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func copyPtr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// Snapshot records a cumulative reading for a session (Grok today) and returns
// the rows that changed: one per increase, keyed by session and time, so a
// replayed or late snapshot rewrites the same rows and never double counts.
func (r *Reader) Snapshot(session, tool, model string, snap Snapshot) []store.Usage {
	r.mu.Lock()
	defer r.mu.Unlock()
	if snap.At.IsZero() {
		snap.At = time.Now()
	}
	if !r.snaps.add(session, snap) {
		return nil
	}
	var rows []store.Usage
	for _, inc := range r.snaps.increases(session) {
		u := inc.Usage
		in, out, cached := u.Input, u.Output, u.Cached()
		read, c5, c1 := u.CacheReadInput, u.CacheCreation5m, u.CacheCreation1h
		row := store.Usage{
			SessionID: session, Tool: tool, Model: model, At: inc.At,
			InputTokens: &in, OutputTokens: &out, CachedTokens: &cached,
			CacheReadTokens: &read, Cache5mTokens: &c5, Cache1hTokens: &c1,
			CostMicros: inc.CostMicros, Classification: ClassUnavail, Source: SnapshotSource,
			Scope: ScopeSession, Method: "grok-usage-v1",
			DedupeKey: fmt.Sprintf("%s:%s:%d", tool, session, inc.At.UnixNano()),
		}
		if row.CostMicros != nil {
			row.Classification = ClassEstimated
		}
		rows = append(rows, row)
	}
	return rows
}
