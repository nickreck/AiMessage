package daemon

import (
	"net/http"
	"time"

	"github.com/nickreck/guild/internal/capture/spend"
	"github.com/nickreck/guild/internal/capture/tokens"
	"github.com/nickreck/guild/internal/claudetranscript"
	"github.com/nickreck/guild/internal/pricing"
	"github.com/nickreck/guild/internal/usage"
)

// UsageIngestRequest is what the tokens hook sends the daemon when an agent
// turn ends.
type UsageIngestRequest struct {
	SessionID  string             `json:"session_id"`
	Enrichment *tokens.Enrichment `json:"enrichment"`
}

// UsageIngestReply says what the daemon did with it.
type UsageIngestReply struct {
	Stored bool `json:"stored"`
}

// cost reports one session's tokens by kind and list-price cost. Without a
// session it picks the one that most recently had usage.
func (s *Server) cost(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("session")
	if id == "" {
		last, err := s.store.LastUsageSession()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		id = last
	}
	if id == "" {
		writeJSON(w, http.StatusOK, usage.Session("", nil))
		return
	}
	events, err := s.store.ListUsage(id, time.Time{})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, usage.Session(id, events))
}

// usageIngest takes the hook's enrichment. A Cursor turn becomes one row keyed
// by its generation id. A Claude session total is not stored as a row, since
// the transcript reader already records every message; it only brings that
// read forward so cost is current the moment a turn ends.
//
// @mitigates forged-usage by revalidating ids and ranges and repricing here instead of trusting the hook's cost
func (s *Server) usageIngest(w http.ResponseWriter, r *http.Request) {
	var req UsageIngestRequest
	if err := readJSON(r, &req); err != nil || req.Enrichment == nil {
		writeErr(w, http.StatusBadRequest, "bad usage ingest")
		return
	}
	e := *req.Enrichment
	switch {
	case e.Source == "claude_code" && e.Scope == tokens.ScopeSession:
		s.collectUsage(true)
		writeJSON(w, http.StatusOK, UsageIngestReply{})
	case e.Source == "cursor" && e.Scope == tokens.ScopeTurn:
		if !claudetranscript.ValidID(e.GenerationID) || !claudetranscript.ValidID(req.SessionID) {
			writeErr(w, http.StatusBadRequest, "invalid id")
			return
		}
		for _, n := range []int64{e.InputTokens, e.OutputTokens, e.CacheRead, e.CacheCreation5m, e.CacheCreation1h} {
			if n < 0 || n > claudetranscript.MaxTokens {
				writeErr(w, http.StatusBadRequest, "token count out of range")
				return
			}
		}
		e.CostUSD, e.ReportedCostUSD = nil, nil
		plan, _ := pricing.PlanForSource("cursor")
		if est, ok := pricing.MustDefault().EstimateUsageCostBreakdown(e.Model, plan, e.Usage()); ok && spend.ValidCost(est.CostUSD) {
			c := est.CostUSD
			e.CostUSD, e.Basis, e.Tier = &c, est.Basis, est.Tier
		}
		if e.At.IsZero() || e.At.After(time.Now().Add(time.Hour)) {
			e.At = time.Now()
		}
		if err := s.store.PutUsage(e.Row(req.SessionID)); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, UsageIngestReply{Stored: true})
	default:
		writeErr(w, http.StatusBadRequest, "unsupported source or scope")
	}
}
