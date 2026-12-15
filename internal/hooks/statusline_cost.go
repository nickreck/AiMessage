package hooks

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/nickreck/agentctl/internal/client"
	"github.com/nickreck/agentctl/internal/usage"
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

// statusline prints the cost for the session that is running this status line.
// It fails quiet: a status line must never break or slow the agent's screen.
func statusline(w io.Writer) {
	session := os.Getenv("AGENTCTL_SESSION")
	if session == "" {
		return
	}
	var sc usage.SessionCost
	if err := client.DoWithin(2*time.Second, http.MethodGet, "/v1/cost?session="+url.QueryEscape(session), nil, &sc); err != nil {
		return
	}
	if s := StatuslineCost(sc); s != "" {
		fmt.Fprintln(w, s)
	}
}
