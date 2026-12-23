package sessions

import (
	"testing"

	"github.com/nickreck/guild/internal/agents"
)

func ownerByName(model string) string {
	return map[string]string{"opus": agents.Claude, "grok-4": agents.Grok}[model]
}

func TestCompareRequestsAreClaudeThenGrok(t *testing.T) {
	req := CreateRequest{Repo: "app", Name: "fix bug", Prompt: "fix the bug", Base: "main", NewBranch: true, Mode: ModeChat, Effort: "high"}
	got := CompareRequests(req, ownerByName)
	if len(got) != 2 || got[0].Tool != agents.Claude || got[1].Tool != agents.Grok {
		t.Fatalf("%+v", got)
	}
	for i, name := range []string{"fix bug (claude)", "fix bug (grok)"} {
		r := got[i]
		if r.Name != name || r.Prompt != req.Prompt || r.Repo != req.Repo || r.Base != req.Base || !r.NewBranch || r.Mode != ModeChat || r.Effort != "high" {
			t.Errorf("side %d: %+v", i, r)
		}
	}
}

func TestCompareRequestsDropTheOtherToolsModel(t *testing.T) {
	for _, c := range []struct {
		model, claude, grok string
	}{
		{"opus", "opus", ""},
		{"grok-4", "", "grok-4"},
		{"mystery", "mystery", "mystery"},
		{"", "", ""},
	} {
		got := CompareRequests(CreateRequest{Model: c.model}, ownerByName)
		if got[0].Model != c.claude || got[1].Model != c.grok {
			t.Errorf("%q: claude %q, grok %q", c.model, got[0].Model, got[1].Model)
		}
	}
}

func TestCompareRequestsLeaveAnEmptyNameEmpty(t *testing.T) {
	for _, r := range CompareRequests(CreateRequest{Prompt: "p"}, ownerByName) {
		if r.Name != "" {
			t.Errorf("%s got the name %q", r.Tool, r.Name)
		}
	}
}
