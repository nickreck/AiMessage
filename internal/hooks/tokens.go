package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/nickreck/aimessage/internal/capture/tokens"
	"github.com/nickreck/aimessage/internal/client"
	"github.com/nickreck/aimessage/internal/logfile"
	"github.com/nickreck/aimessage/internal/paths"
)

const hookLogMax = 1 << 20

// logHookError records a failure in the pipeline's own log. It never prints:
// whatever a hook writes to stdout or stderr can reach the agent. A hook is a
// short-lived process, so the log is opened for the one line.
func logHookError(event string, err error) {
	w, openErr := logfile.Open(paths.HookLog(), hookLogMax, 1)
	if openErr != nil {
		return
	}
	defer w.Close()
	line, _ := json.Marshal(map[string]string{"at": time.Now().Format(time.RFC3339), "event": event, "error": err.Error()})
	_, _ = w.Write(append(line, '\n'))
}

// runTokens is the tokens enricher a hook runs when an agent turn ends: Claude
// Stop and SessionEnd, Cursor stop and afterAgentResponse. It is bounded by
// tokens.Timeout, prints nothing, and reports problems only to hooks.log.
func runTokens(source, event, session string, body []byte) {
	ctx, cancel := context.WithTimeout(context.Background(), tokens.Timeout)
	defer cancel()
	e, err := tokens.Enrich(ctx, source, body, nil)
	if err != nil {
		if !errors.Is(err, tokens.ErrNoUsage) {
			logHookError(event, err)
		}
		return
	}
	if e == nil {
		return
	}
	if session == "" {
		var p tokens.Payload
		_ = json.Unmarshal(body, &p)
		session = p.ConversationID
		if session == "" {
			session = p.SessionID
		}
	}
	err = client.DoWithin(3*time.Second, http.MethodPost, "/v1/usage/ingest", map[string]any{"session_id": session, "enrichment": e}, nil)
	// A daemon that is not running is normal, and the next daemon start reads
	// the transcript anyway. Only a refusal from a running daemon is logged.
	var statusErr *client.StatusError
	if err != nil && errors.As(err, &statusErr) {
		logHookError(event, err)
	}
}
