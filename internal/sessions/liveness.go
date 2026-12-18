package sessions

import (
	"fmt"

	"github.com/nickreck/aimessage/internal/id"
)

// Liveness is what the work orchestrator needs to know about a session right now.
type Liveness struct {
	// Exists is false for an id with no session record.
	Exists bool
	Closed bool
	// Exited is true when the session's process ended (or never started again after a restart).
	Exited bool
	Status string
	// Settled is true when the session has finished its turn for good: its status is waiting (not
	// the raw chat idle flag, which flips between a result and the next queued turn) and no tool or
	// background subagent is still reported in flight.
	Settled bool
	// ChatID names the running conversation; it changes whenever the agent is relaunched. Empty
	// when there is no running chat.
	ChatID string
}

// Liveness reports the current state of a session.
func (m *Manager) Liveness(sessionID string) Liveness {
	m.mu.Lock()
	lv := m.live[sessionID]
	if lv != nil && lv.proc != nil {
		out := Liveness{Exists: true, Closed: lv.rec.Closed, Status: lv.rec.Status}
		out.Exited, _ = lv.proc.Exited()
		if lv.chat != nil {
			out.ChatID = fmt.Sprintf("%p", lv.chat)
		}
		out.Settled = !out.Exited && lv.rec.Status == StatusWaiting && lv.sm.Tools+lv.sm.Subagents == 0
		m.mu.Unlock()
		return out
	}
	busy := m.relaunching[sessionID]
	m.mu.Unlock()
	rec, err := m.store.GetSession(sessionID)
	if err != nil {
		return Liveness{}
	}
	if busy { // being replaced right now: not dead, so nobody should relaunch it again
		return Liveness{Exists: true, Closed: rec.Closed, Status: rec.Status}
	}
	// Not live: closed, or it could not be restored (its status says stopped).
	return Liveness{Exists: true, Closed: rec.Closed, Exited: true, Status: rec.Status}
}

// Resume relaunches a session whose process ended, on its own conversation (--resume), without
// the fallback-model swap Retry does.
func (m *Manager) Resume(sessionID string) (Row, error) {
	row, err := m.Get(sessionID)
	if err != nil {
		return Row{}, err
	}
	return m.relaunch(row.Session, "", true)
}

// Restart relaunches a session on a new conversation: the same session record (so its cost keeps
// summing) and its first message is prompt. It is for a conversation that was lost.
func (m *Manager) Restart(sessionID, prompt string) (Row, error) {
	row, err := m.Get(sessionID)
	if err != nil {
		return Row{}, err
	}
	rec := row.Session
	rec.ProviderSession = id.UUID()
	rec.Prompt = prompt
	return m.relaunch(rec, "", false)
}
