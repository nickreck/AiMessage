package daemon

import (
	"github.com/nickreck/aimessage/internal/agents"
	"github.com/nickreck/aimessage/internal/sessions"
	"github.com/nickreck/aimessage/internal/store"
	"github.com/nickreck/aimessage/internal/work"
)

// profileFor is what a session's role and policy add to its Claude launch. It is the
// Manager.Profile hook: every launch, restore and retry asks it again from the stored row.
func profileFor(sess store.Session) agents.Profile {
	switch sess.Role {
	case sessions.RoleQuick:
		return agents.Profile{AppendSystemPrompt: work.QuickPrompt()}
	}
	return agents.Profile{}
}
