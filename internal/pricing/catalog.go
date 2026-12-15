// Package pricing prices real token usage from a built-in list of Anthropic
// API list prices and Cursor's published rates. The numbers are estimates at
// list price, not a bill. A model with no entry has no price: callers keep its
// tokens and leave its cost out. Cost is never guessed.
package pricing

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"strings"
	"sync"
)

//go:embed model_pricing.json
var embedded []byte

// LongContext is the rate card a model switches to for long prompts.
type LongContext struct {
	AbovePromptTokens int64   `json:"above_prompt_tokens"`
	Input             float64 `json:"input"`
	Output            float64 `json:"output"`
	CacheRead         float64 `json:"cache_read"`
}

// Rate is one model's list price in USD per million tokens. A zero cache
// write rate means the default multiple of Input (1.25x for 5 minutes, 2x for
// 1 hour).
type Rate struct {
	ID           string       `json:"id"`
	Aliases      []string     `json:"aliases,omitempty"`
	Input        float64      `json:"input"`
	Output       float64      `json:"output"`
	CacheRead    float64      `json:"cache_read"`
	CacheWrite5m float64      `json:"cache_write_5m,omitempty"`
	CacheWrite1h float64      `json:"cache_write_1h,omitempty"`
	LongContext  *LongContext `json:"long_context,omitempty"`
}

// CursorRules is how Cursor bills on top of list price.
type CursorRules struct {
	Plan                     string  `json:"plan"`
	TokenRatePerMTok         float64 `json:"token_rate_per_mtok"`
	TokenRateExemptCacheRead float64 `json:"token_rate_exempt_cache_read_below"`
	Models                   []Rate  `json:"models"`
}

// Catalog is the whole price list.
type Catalog struct {
	Version string      `json:"version"`
	Claude  []Rate      `json:"claude"`
	Cursor  CursorRules `json:"cursor"`

	claude map[string]*Rate
	cursor map[string]*Rate
}

// Parse reads a catalog from JSON. A rate with a negative price is rejected so
// a bad file can never produce a negative cost.
func Parse(b []byte) (*Catalog, error) {
	var c Catalog
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	c.claude = index(c.Claude)
	c.cursor = index(c.Cursor.Models)
	return &c, nil
}

func index(rates []Rate) map[string]*Rate {
	m := map[string]*Rate{}
	for i := range rates {
		r := &rates[i]
		if r.Input < 0 || r.Output < 0 || r.CacheRead < 0 || r.CacheWrite5m < 0 || r.CacheWrite1h < 0 {
			continue
		}
		m[Normalize(r.ID)] = r
		for _, a := range r.Aliases {
			m[Normalize(a)] = r
		}
	}
	return m
}

var (
	defaultOnce sync.Once
	defaultCat  *Catalog
)

// MustDefault returns the built-in catalog. It panics only if the embedded
// file is malformed, which a test guards.
func MustDefault() *Catalog {
	defaultOnce.Do(func() {
		c, err := Parse(embedded)
		if err != nil {
			panic("pricing: embedded model_pricing.json: " + err.Error())
		}
		defaultCat = c
	})
	return defaultCat
}

var (
	dateSuffix = regexp.MustCompile(`-(20\d{6})$`)
	ctxSuffix  = regexp.MustCompile(`\[[^\]]*\]$`)
	pointVer   = regexp.MustCompile(`(\d)\.(\d)`)
)

// Normalize maps the many spellings of a model id to one key: lower case, no
// provider prefix, no "[1m]" context suffix, no date stamp, dots as dashes.
func Normalize(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	m = strings.TrimPrefix(m, "anthropic.")
	m = ctxSuffix.ReplaceAllString(m, "")
	m = strings.ReplaceAll(m, " ", "-")
	m = pointVer.ReplaceAllString(m, "$1-$2")
	m = dateSuffix.ReplaceAllString(m, "")
	return m
}

// ClaudeRate finds the list price of a Claude model.
func (c *Catalog) ClaudeRate(model string) (*Rate, bool) {
	r, ok := c.claude[Normalize(model)]
	return r, ok
}

// CursorRate finds Cursor's published rate for a model.
func (c *Catalog) CursorRate(model string) (*Rate, bool) {
	r, ok := c.cursor[Normalize(model)]
	return r, ok
}

// Has reports whether a model is priced for a plan.
func (c *Catalog) Has(model string, plan Plan) bool {
	_, _, ok := c.rate(model, plan)
	return ok
}

func (c *Catalog) rate(model string, plan Plan) (*Rate, string, bool) {
	switch plan {
	case PlanCursorTeams:
		if r, ok := c.CursorRate(model); ok {
			return r, "cursor-published", true
		}
		return nil, "", false
	default:
		if r, ok := c.ClaudeRate(model); ok {
			return r, "anthropic-list", true
		}
		return nil, "", false
	}
}
