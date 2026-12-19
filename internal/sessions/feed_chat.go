package sessions

import (
	"github.com/nickreck/aimessage/internal/chat"
	"github.com/nickreck/aimessage/internal/status"
)

// chatSource labels events that came from a conversation's own stream.
const chatSource = "chat"

// chatEvents is the adapter for a conversation. A chat knows exactly what it is
// doing, so it reports every tick: waiting on a permission, working, or idle.
// A stream that has ended reports nothing; process exit is its own event.
func chatEvents(ch *chat.Chat) []status.Event {
	if exited, _ := ch.Exited(); exited {
		return nil
	}
	kind := status.AgentIdle
	switch {
	case ch.Waiting():
		kind = status.NeedsApproval
	case ch.Status() == chat.StatusWorking:
		kind = status.AgentBusy
	}
	return []status.Event{{Kind: kind, Source: chatSource}}
}
