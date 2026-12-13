package setup

import (
	"testing"

	"github.com/nickreck/agentctl/internal/agents"
)

func TestPickModel(t *testing.T) {
	list := []agents.Model{{ID: "opus", Tool: agents.Claude}, {ID: "grok-4", Tool: agents.Grok}}
	for in, want := range map[string]string{"": "", "2": "grok-4", "1": "opus", "9": "", "sonnet": "sonnet"} {
		if got := pickModel(in, list); got != want {
			t.Errorf("pickModel(%q) = %q, want %q", in, got, want)
		}
	}
}
