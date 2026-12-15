package hooks

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/nickreck/aimessage/internal/client"
	"github.com/nickreck/aimessage/internal/usage"
)

// StatuslineCost is the cost segment for Claude Code's status line. An
// unpriced cost reads "unavailable", never "$0.00", and a total that leaves
// models out is marked as a lower bound with "+".
func StatuslineCost(sc usage.SessionCost) string {
	if sc.Events == 0 {
		return ""
	}
	switch {
	case sc.CostMicros == nil:
		return "cost unavailable"
	case sc.LowerBound:
		return fmt.Sprintf("%s+", sc.Cost)
	default:
		return sc.Cost
	}
}

// costSegment is the cost of the session running this status line, or "". It
// fails quiet: a status line must never break or slow the agent's screen.
func costSegment() string {
	session := os.Getenv("AIMESSAGE_SESSION")
	if session == "" {
		return ""
	}
	var sc usage.SessionCost
	if err := client.DoWithin(2*time.Second, http.MethodGet, "/v1/cost?session="+url.QueryEscape(session), nil, &sc); err != nil {
		return ""
	}
	return StatuslineCost(sc)
}
