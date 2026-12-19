package sessions

import (
	"fmt"

	"github.com/nickreck/aimessage/internal/status"
)

// hookSource labels events that came from an agent's hooks.
const hookSource = "hook"

// HookEvents is the adapter for agent hooks (Claude's and Grok's alike). The hook
// command posts a body of {state, inflight, prompted}; this turns it into the
// neutral events the status machine takes. In-flight changes come first, then the
// state, so a Stop (turn-end plus waiting) clears the tools before it reports idle.
// An unknown state or inflight kind is an error.
func HookEvents(state, inflight string, prompted bool) ([]status.Event, error) {
	var evs []status.Event
	add := func(k status.Kind) { evs = append(evs, status.Event{Kind: k, Source: hookSource}) }
	switch inflight {
	case "":
	case "tool+":
		add(status.ToolStarted)
	case "tool-":
		add(status.ToolEnded)
	case "subagent+":
		add(status.SubagentStarted)
	case "subagent-":
		add(status.SubagentEnded)
	case "turn-end":
		add(status.ToolsCleared)
	default:
		return nil, fmt.Errorf("unknown inflight %q", inflight)
	}
	switch state {
	case "":
	case "working":
		if prompted {
			add(status.TurnStarted)
		} else {
			add(status.AgentBusy)
		}
	case "waiting":
		add(status.AgentIdle)
	case "approval":
		add(status.NeedsApproval)
	default:
		return nil, fmt.Errorf("unknown state %q", state)
	}
	return evs, nil
}
