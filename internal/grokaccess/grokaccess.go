// Package grokaccess remembers when Grok Build last refused the account, so the grok
// tool runs on the Cursor Agent fallback for a day before Grok Build is tried again.
package grokaccess

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/headless"
)

// KV is the store's key-value table.
type KV interface {
	KVGet(key string) (string, bool, error)
	KVSet(key, value string) error
}

// RetryAfter is how long the grok tool stays on Cursor Agent after Grok Build refused the
// account. The first grok launch after it tries Grok Build again.
const RetryAfter = 24 * time.Hour

const refusedKey = "grok_refused_at"

// Tracker reads and records Grok Build's refusals in the store.
type Tracker struct {
	kv  KV
	now func() time.Time
}

// New is a Tracker over kv that reads the time from now.
func New(kv KV, now func() time.Time) *Tracker {
	return &Tracker{kv: kv, now: now}
}

// Refused reports whether Grok Build refused the account less than RetryAfter ago. A nil
// Tracker never refuses.
func (t *Tracker) Refused() bool {
	if t == nil {
		return false
	}
	at := t.refusedAt()
	return !at.IsZero() && t.now().Before(at.Add(RetryAfter))
}

// RecordRefusal remembers that Grok Build refused the account just now.
func (t *Tracker) RecordRefusal() error {
	if err := t.kv.KVSet(refusedKey, t.now().UTC().Format(time.RFC3339)); err != nil {
		return fmt.Errorf("recording that Grok Build refused the account: %w", err)
	}
	return nil
}

// RetryAt is when Grok Build may be tried again after the last refusal, or zero when none
// was recorded.
func (t *Tracker) RetryAt() time.Time {
	at := t.refusedAt()
	if at.IsZero() {
		return time.Time{}
	}
	return at.Add(RetryAfter)
}

func (t *Tracker) refusedAt() time.Time {
	raw, ok, err := t.kv.KVGet(refusedKey)
	if err != nil {
		slog.Warn("grok access: refusal date unreadable, trying Grok Build", "err", err)
		return time.Time{}
	}
	if !ok {
		return time.Time{}
	}
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		slog.Warn("grok access: refusal date garbled, trying Grok Build", "value", raw, "err", err)
		return time.Time{}
	}
	return at
}

// Paths are cfg's CLIs, with grok models looked up in Cursor Agent's list while t says Grok
// Build refuses the account.
func Paths(t *Tracker, cfg config.Config) agents.Paths {
	p := cfg.AgentPaths()
	p.Cursor = t.Refused()
	return p
}

// AskTool runs a one-shot prompt on tool's default model. The grok tool goes through Ask when
// t is set, so it runs on Cursor Agent while Grok Build refuses the account.
func AskTool(ctx context.Context, t *Tracker, cfg config.Config, tool, prompt string, timeout time.Duration) (string, error) {
	if tool == agents.Grok && t != nil {
		return Ask(ctx, t, cfg.GrokPath, "", prompt, timeout)
	}
	info, err := agents.FindAny(tool, cfg.ClaudePath, cfg.GrokPath)
	if err != nil {
		return "", fmt.Errorf("finding %s: %w", tool, err)
	}
	return headless.RunModelContext(ctx, tool, info.Path, "", prompt, timeout)
}

// Ask runs a one-shot prompt on the grok tool. It uses Cursor Agent while t says Grok Build
// refuses the account and a distinct Cursor Agent is installed, and Grok Build otherwise.
// When Grok Build refuses, the refusal is recorded and the prompt runs once more on Cursor
// Agent. On Cursor Agent, a model it does not list gives way to its default.
func Ask(ctx context.Context, t *Tracker, grokPath, model, prompt string, timeout time.Duration) (string, error) {
	cursor := agents.CursorFallback(grokPath) != ""
	if cursor && t.Refused() {
		return askCursor(ctx, grokPath, model, prompt, timeout)
	}
	grok, err := agents.GrokBin(grokPath)
	if err != nil {
		return "", fmt.Errorf("finding Grok Build: %w", err)
	}
	out, err := headless.RunInfo(ctx, grok, model, prompt, timeout)
	if err == nil || !agents.GrokRefused(err.Error()) {
		return out, err
	}
	if rerr := t.RecordRefusal(); rerr != nil {
		slog.Warn("grok access: refusal not saved, so Grok Build will be tried again next time", "err", rerr)
	}
	if !cursor {
		return "", err
	}
	return askCursor(ctx, grokPath, model, prompt, timeout)
}

func askCursor(ctx context.Context, grokPath, model, prompt string, timeout time.Duration) (string, error) {
	info, err := agents.GrokCLIFor(grokPath, true)
	if err != nil {
		return "", fmt.Errorf("finding Cursor Agent: %w", err)
	}
	return headless.RunInfo(ctx, info, cursorModel(grokPath, model), prompt, timeout)
}

func cursorModel(grokPath, model string) string {
	for _, m := range agents.CursorModelList(grokPath) {
		if m.ID == model {
			return model
		}
	}
	return ""
}
