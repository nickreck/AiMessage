package sessions

import (
	"log/slog"
	"time"

	"github.com/nickreck/aimessage/internal/status"
)

// idleAfter is how long a terminal's output must stay silent before it counts as quiet.
const idleAfter = 5 * time.Second

// outputEvent is the adapter for a terminal process's output timing, the only
// signal an agent without hooks gives. The machine ignores it once the agent has
// reported anything itself. It reports nothing for a process that has exited:
// process exit is its own event, sent by watchExit.
func outputEvent(proc runner, now time.Time) (status.Event, bool) {
	if proc == nil {
		return status.Event{}, false
	}
	if exited, _ := proc.Exited(); exited {
		return status.Event{}, false
	}
	kind := status.OutputQuiet
	if now.Sub(proc.LastData()) < idleAfter {
		kind = status.OutputActive
	}
	return status.Event{Kind: kind, Source: "fallback"}, true
}

// slogRejected notes an event the machine refused, for debugging a late signal.
func slogRejected(id string, ev status.Event, tr status.Transition) {
	slog.Debug("status event rejected", "session", id, "event", ev.Kind, "source", ev.Source, "state", tr.From, "reason", tr.Reason)
}
