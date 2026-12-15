package sessions

import (
	"testing"

	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/store"
)

func TestFallbackFor(t *testing.T) {
	cfg := config.Default()
	cfg.ClaudeFallback = "haiku"
	cfg.GrokFallback = "grok-3"
	limit := "\x1b[31mClaude usage limit reached.\x1b[0m Your limit will reset at 5pm."
	rec := store.Session{Tool: "claude", Model: "opus"}
	cases := []struct {
		name string
		cfg  func(*config.Config)
		rec  func(*store.Session)
		code int
		tail string
		want string
	}{
		{"limit on claude", nil, nil, 1, limit, "haiku"},
		{"rate limit text", nil, nil, 1, "API Error: 429 rate_limit_error", "haiku"},
		{"grok", nil, func(r *store.Session) { r.Tool, r.Model = "grok", "grok-4" }, 1, "Rate limit exceeded", "grok-3"},
		{"clean exit", nil, nil, 0, limit, ""},
		{"ordinary failure", nil, nil, 1, "panic: something broke", ""},
		{"setting off", func(c *config.Config) { c.AutoFallback = false }, nil, 1, limit, ""},
		{"no fallback model", func(c *config.Config) { c.ClaudeFallback = "" }, nil, 1, limit, ""},
		{"already on fallback", nil, func(r *store.Session) { r.Model = "haiku" }, 1, limit, ""},
		{"already switched once", nil, func(r *store.Session) { r.FallbackModel = "opus" }, 1, limit, ""},
	}
	for _, c := range cases {
		cc, r := cfg, rec
		if c.cfg != nil {
			c.cfg(&cc)
		}
		if c.rec != nil {
			c.rec(&r)
		}
		if got := fallbackFor(cc, r, c.code, c.tail); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
