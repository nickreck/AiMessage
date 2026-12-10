package session

import (
	"testing"

	"github.com/nickreck/agentctl/internal/store"
)

func TestActivityFromPane(t *testing.T) {
	cases := []struct {
		title, screen, status string
	}{
		{"agentctl - Waiting for you", "", store.StatusWaiting},
		{"agentctl - Working ...", "Add a follow-up", store.StatusRunning},
		{"cursor-agent", "esc to interrupt", store.StatusRunning},
		{"", "Waiting for approval", store.StatusWaiting},
		{"sh", "", store.StatusRunning},
	}
	for _, tc := range cases {
		status, _ := ActivityFromPane(tc.title, tc.screen)
		if status != tc.status {
			t.Errorf("title %q screen %q = %s, want %s", tc.title, tc.screen, status, tc.status)
		}
	}
}
