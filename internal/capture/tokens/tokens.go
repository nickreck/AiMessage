// Package tokens is the enricher a hook runs when an agent turn ends. It
// adds real token counts and a list-price cost to the event. Claude Code usage
// comes from the session transcript, Cursor usage from the hook's own counts.
// Nothing is ever estimated from text. When there is no real usage the
// enricher emits nothing.
package tokens

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nickreck/aimessage/internal/claudetranscript"
	"github.com/nickreck/aimessage/internal/pricing"
)

// Timeout bounds the whole enrichment, so a slow disk can never hold up the
// agent that is waiting on its hook.
const Timeout = 8 * time.Second

const (
	MethodClaude = "claude-transcript-v1"
	MethodCursor = "cursor-native-v2"
	ScopeSession = "session_total"
	ScopeTurn    = "turn"
)

// Enrichment is what the enricher adds to an event.
type Enrichment struct {
	Method        string `json:"method"`
	Scope         string `json:"scope"`
	Source        string `json:"source"`
	GenerationID  string `json:"generation_id,omitempty"`
	InputTokens   int64  `json:"input_tokens"`
	OutputTokens  int64  `json:"output_tokens"`
	CacheRead     int64  `json:"cache_read_tokens"`
	CacheCreation int64  `json:"cache_creation_tokens"`
	// CacheCreation5m and 1h split CacheCreation for pricing.
	CacheCreation5m int64 `json:"cache_creation_5m_tokens"`
	CacheCreation1h int64 `json:"cache_creation_1h_tokens"`
	// CostUSD is the list-price estimate; nil when nothing was priced.
	CostUSD *float64 `json:"cost_usd,omitempty"`
	// ReportedCostUSD is a cost the source reported itself, kept apart so the
	// estimate never overwrites it.
	ReportedCostUSD *float64 `json:"reported_cost_usd,omitempty"`
	Model           string   `json:"model,omitempty"`
	// UnpricedModels are models whose tokens were counted but have no price,
	// so CostUSD is then a lower bound.
	UnpricedModels []string  `json:"unpriced_models,omitempty"`
	Plan           string    `json:"plan,omitempty"`
	Basis          string    `json:"basis,omitempty"`
	Tier           string    `json:"tier,omitempty"`
	MaxMode        bool      `json:"max_mode,omitempty"`
	ContextWindow  int64     `json:"context_window,omitempty"`
	At             time.Time `json:"at"`
}

// Usage is the enrichment's tokens as a breakdown.
func (e Enrichment) Usage() pricing.UsageBreakdown {
	return pricing.UsageBreakdown{Input: e.InputTokens, Output: e.OutputTokens, CacheReadInput: e.CacheRead,
		CacheCreation5m: e.CacheCreation5m, CacheCreation1h: e.CacheCreation1h}
}

// Payload is the part of a hook's stdin the enrichers read. Prompt text and
// tool input are not fields here, so they are never decoded.
type Payload struct {
	SessionID      string `json:"session_id"`
	ConversationID string `json:"conversation_id"`
	GenerationID   string `json:"generation_id"`
	TranscriptPath string `json:"transcript_path"`
	HookEvent      string `json:"hook_event_name"`
	Model          string `json:"model"`

	// Cursor's own counts.
	InputTokens      *int64   `json:"input_tokens"`
	OutputTokens     *int64   `json:"output_tokens"`
	CacheReadTokens  *int64   `json:"cache_read_tokens"`
	CacheWriteTokens *int64   `json:"cache_write_tokens"`
	CostUSD          *float64 `json:"cost_usd"`
	MaxMode          bool     `json:"max_mode"`
	ContextWindow    int64    `json:"context_window"`
}

// ErrNoUsage means there was nothing real to report. It is not a failure.
var ErrNoUsage = errors.New("no real token usage")

// Enrich runs the enricher for one hook event within Timeout. source is
// "claude_code" or "cursor". A nil Enrichment with ErrNoUsage means emit
// nothing; any other error belongs in the pipeline's own log, never in what
// the agent sees.
func Enrich(ctx context.Context, source string, body []byte, cat *pricing.Catalog) (*Enrichment, error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	if cat == nil {
		cat = pricing.MustDefault()
	}
	var p Payload
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, fmt.Errorf("hook payload: %w", err)
	}
	type result struct {
		e   *Enrichment
		err error
	}
	ch := make(chan result, 1)
	go func() {
		var r result
		switch source {
		case "claude_code":
			r.e, r.err = claude(p, cat)
		case "cursor":
			r.e, r.err = cursor(p, cat)
		default:
			r.err = fmt.Errorf("unknown source %q", source)
		}
		ch <- r
	}()
	select {
	case r := <-ch:
		return r.e, r.err
	case <-ctx.Done():
		return nil, fmt.Errorf("token enrichment: %w", ctx.Err())
	}
}

// @mitigates path-traversal in the hook payload by requiring the transcript to be a .jsonl under ~/.claude
func safeTranscript(path string) (string, error) {
	if path == "" {
		return "", errors.New("no transcript path")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(filepath.Join(home, ".claude"))
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	if !strings.HasSuffix(real, ".jsonl") || !strings.HasPrefix(real, root+string(filepath.Separator)) {
		return "", errors.New("transcript path is outside ~/.claude")
	}
	return real, nil
}

// claude totals the whole session, sub-agents included, pricing each message
// with its own model. The result is the session's cumulative usage so far.
func claude(p Payload, cat *pricing.Catalog) (*Enrichment, error) {
	path, err := safeTranscript(p.TranscriptPath)
	if err != nil {
		return nil, err
	}
	msgs, _, err := claudetranscript.ParseFiles(append([]string{path}, claudetranscript.SubagentFiles(path)...))
	if err != nil {
		return nil, err
	}
	if len(msgs) == 0 {
		return nil, ErrNoUsage
	}
	plan, _ := pricing.PlanForSource("claude_code")
	e := &Enrichment{Method: MethodClaude, Scope: ScopeSession, Source: "claude_code", Plan: string(plan), At: msgs[len(msgs)-1].At}
	var usd float64
	priced := false
	unpriced := map[string]bool{}
	tiers, bases := map[string]bool{}, map[string]bool{}
	var u pricing.UsageBreakdown
	for _, m := range msgs {
		u = u.Add(m.Usage)
		if est, ok := cat.EstimateUsageCostBreakdown(m.Model, plan, m.Usage); ok && est.CostUSD <= 1e6 {
			usd += est.CostUSD
			priced = true
			tiers[est.Tier], bases[est.Basis] = true, true
		} else {
			name := m.Model
			if name == "" {
				name = "unknown"
			}
			unpriced[name] = true
		}
		e.Model = m.Model
	}
	e.InputTokens, e.OutputTokens, e.CacheRead = u.Input, u.Output, u.CacheReadInput
	e.CacheCreation5m, e.CacheCreation1h = u.CacheCreation5m, u.CacheCreation1h
	e.CacheCreation = u.CacheWrite()
	if priced {
		e.CostUSD = &usd
		e.Basis, e.Tier = join(bases), join(tiers)
	}
	e.UnpricedModels = keys(unpriced)
	return e, nil
}

func keys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func join(m map[string]bool) string { return strings.Join(keys(m), ",") }
