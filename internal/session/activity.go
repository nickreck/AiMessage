package session

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/nickreck/agentctl/internal/store"
)

// ActivityFromPane reads the agent's own status. Cursor Agent puts it in the
// pane title ("Working …" or "Waiting for you"). The screen text is the fallback.
// A live agent with neither signal counts as working, so closing it asks first.
func ActivityFromPane(title, screen string) (status, activity string) {
	title = strings.ToLower(strings.TrimSpace(title))
	switch {
	case strings.Contains(title, "waiting"):
		return store.StatusWaiting, "waiting for you"
	case containsAny(title, "working", "planning", "generating", "reviewing", "running shell"):
		return store.StatusRunning, "working"
	}
	plain := strings.ToLower(ansi.Strip(screen))
	switch {
	case containsAny(plain, "esc to interrupt", "running shell", "working"):
		return store.StatusRunning, "working"
	case containsAny(plain, "waiting for you", "waiting for confirmation", "waiting for approval", "waiting for input", "add a follow-up"):
		return store.StatusWaiting, "waiting for you"
	}
	return store.StatusRunning, "working"
}

func containsAny(s string, parts ...string) bool {
	for _, part := range parts {
		if strings.Contains(s, part) {
			return true
		}
	}
	return false
}

// Live is a session whose agent process is still in tmux.
func Live(status string) bool {
	switch status {
	case store.StatusRunning, store.StatusWaiting, store.StatusApproval, store.StatusIdle, store.StatusInitializing:
		return true
	}
	return false
}

// Waiting is a live session paused for the user, so it can be closed directly.
func Waiting(status string) bool {
	switch status {
	case store.StatusWaiting, store.StatusApproval, store.StatusIdle:
		return true
	}
	return false
}
