package usage

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nickreck/aimessage/internal/store"
)

// Kinds are token counts by the kinds that are priced differently.
type Kinds struct {
	Input        int64 `json:"input"`
	Output       int64 `json:"output"`
	CacheRead    int64 `json:"cache_read"`
	CacheWrite5m int64 `json:"cache_write_5m"`
	CacheWrite1h int64 `json:"cache_write_1h"`
	// CacheUnsplit is cached tokens whose kind was not recorded (Grok, and
	// rows written before kinds were stored). They count toward Total but
	// cannot be priced by kind.
	CacheUnsplit int64 `json:"cache_unsplit,omitempty"`
	Total        int64 `json:"total"`
}

// Request is one request's usage: the last one a session made.
type Request struct {
	At          time.Time `json:"at"`
	Model       string    `json:"model"`
	Tokens      Kinds     `json:"tokens"`
	CostMicros  *int64    `json:"cost_micros,omitempty"`
	Cost        string    `json:"cost"`
	Plan        string    `json:"plan,omitempty"`
	Basis       string    `json:"basis,omitempty"`
	Tier        string    `json:"tier,omitempty"`
	PricingNote string    `json:"pricing_note,omitempty"`
}

// SessionCost is what one session has used and what it cost at list price.
type SessionCost struct {
	SessionID string    `json:"session_id"`
	Tool      string    `json:"tool,omitempty"`
	Models    []string  `json:"models"`
	First     time.Time `json:"first_at"`
	Last      time.Time `json:"last_at"`
	Events    int       `json:"events"`
	Tokens    Kinds     `json:"tokens"`
	// CostMicros is nil when nothing was priced: Cost then reads "unavailable".
	CostMicros *int64 `json:"cost_micros,omitempty"`
	Cost       string `json:"cost"`
	// UnpricedModels have tokens but no price. They are left out of Cost, which
	// is then a lower bound.
	UnpricedModels []string `json:"unpriced_models"`
	LowerBound     bool     `json:"lower_bound,omitempty"`
	LastRequest    *Request `json:"last_request,omitempty"`
	Note           string   `json:"note"`
}

func addKinds(k *Kinds, e store.Usage) {
	get := func(p *int64) int64 {
		if p == nil {
			return 0
		}
		return *p
	}
	k.Input += get(e.InputTokens)
	k.Output += get(e.OutputTokens)
	k.CacheRead += get(e.CacheReadTokens)
	k.CacheWrite5m += get(e.Cache5mTokens)
	k.CacheWrite1h += get(e.Cache1hTokens)
	if rest := get(e.CachedTokens) - get(e.CacheReadTokens) - get(e.Cache5mTokens) - get(e.Cache1hTokens); rest > 0 {
		k.CacheUnsplit += rest
	}
	k.Total = k.Input + k.Output + k.CacheRead + k.CacheWrite5m + k.CacheWrite1h + k.CacheUnsplit
}

func money(micros *int64) string {
	if micros == nil {
		return "unavailable"
	}
	return Dollars(*micros)
}

// Dollars formats a priced amount. A real cost under half a cent is shown as
// "<$0.01", never "$0.00": a cost that was priced is not zero, and "$0.00" is
// reserved for nothing at all (which never appears, see "unavailable").
func Dollars(micros int64) string {
	if micros > 0 && micros < 5_000 {
		return "<$0.01"
	}
	return USD(float64(micros)/1_000_000, 2)
}

// USD formats a dollar amount with the given decimals and thousands commas,
// e.g. USD(1234.5, 2) is "$1,234.50".
func USD(v float64, decimals int) string {
	s := strconv.FormatFloat(v, 'f', decimals, 64)
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	whole, frac, hasFrac := strings.Cut(s, ".")
	var b strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	out := sign + "$" + b.String()
	if hasFrac {
		out += "." + frac
	}
	return out
}

// LastSession is the session that most recently had usage, or "".
func LastSession(events []store.Usage) string {
	var best store.Usage
	for _, e := range events {
		if e.SessionID != "" && !e.At.Before(best.At) {
			best = e
		}
	}
	return best.SessionID
}

// Session totals one session's usage rows. A row with tokens and no cost adds
// its model to UnpricedModels instead of adding zero dollars.
func Session(sessionID string, events []store.Usage) SessionCost {
	sc := SessionCost{SessionID: sessionID, Models: []string{}, UnpricedModels: []string{},
		Note: "Estimated at list price from real token usage; not a bill. Unpriced models are counted in tokens only."}
	models, unpriced := map[string]bool{}, map[string]bool{}
	var last *store.Usage
	rows := make([]store.Usage, 0, len(events))
	for _, e := range events {
		if e.SessionID == sessionID {
			rows = append(rows, e)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].At.Before(rows[j].At) })
	for i, e := range rows {
		sc.Events++
		sc.Tool = e.Tool
		if sc.First.IsZero() || e.At.Before(sc.First) {
			sc.First = e.At
		}
		if e.At.After(sc.Last) {
			sc.Last = e.At
		}
		if e.Model != "" {
			models[e.Model] = true
		}
		addKinds(&sc.Tokens, e)
		if e.CostMicros != nil {
			if sc.CostMicros == nil {
				z := int64(0)
				sc.CostMicros = &z
			}
			*sc.CostMicros += *e.CostMicros
		} else if hasTokens(e) {
			name := e.Model
			if name == "" {
				name = "unknown"
			}
			unpriced[name] = true
		}
		last = &rows[i]
	}
	for m := range models {
		sc.Models = append(sc.Models, m)
	}
	sort.Strings(sc.Models)
	for m := range unpriced {
		sc.UnpricedModels = append(sc.UnpricedModels, m)
	}
	sort.Strings(sc.UnpricedModels)
	sc.Cost = money(sc.CostMicros)
	sc.LowerBound = sc.CostMicros != nil && len(sc.UnpricedModels) > 0
	if last != nil {
		r := &Request{At: last.At, Model: last.Model, CostMicros: last.CostMicros, Cost: money(last.CostMicros),
			Plan: last.Plan, Basis: last.Basis, Tier: last.Tier}
		addKinds(&r.Tokens, *last)
		if last.CostMicros == nil && hasTokens(*last) {
			r.PricingNote = "no price for this model"
		}
		sc.LastRequest = r
	}
	return sc
}
