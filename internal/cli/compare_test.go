package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
)

func claudeOwnsOpus(model string) string {
	if model == "opus" {
		return agents.Claude
	}
	return ""
}

func TestNewCompareStartsClaudeThenGrok(t *testing.T) {
	na, err := parseNewArgs([]string{"--compare", "-n", "fix", "-m", "opus", "fix", "it"})
	if err != nil || !na.compare {
		t.Fatalf("%+v %v", na, err)
	}
	var sent []sessions.CreateRequest
	post := func(r sessions.CreateRequest) (sessions.Row, error) {
		sent = append(sent, r)
		return sessions.Row{Session: store.Session{ID: "0123456789", Name: r.Name}}, nil
	}
	if err := startCompare(na.req, claudeOwnsOpus, post); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 || sent[0].Name != "fix (claude)" || sent[0].Model != "opus" || sent[1].Name != "fix (grok)" || sent[1].Model != "" ||
		sent[1].Prompt != "fix it" {
		t.Errorf("%+v", sent)
	}
}

func TestNewCompareStopsAtTheFirstFailure(t *testing.T) {
	var tools []string
	post := func(r sessions.CreateRequest) (sessions.Row, error) {
		tools = append(tools, r.Tool)
		return sessions.Row{}, errors.New("over budget")
	}
	err := startCompare(sessions.CreateRequest{Prompt: "p"}, claudeOwnsOpus, post)
	if err == nil || !strings.HasPrefix(err.Error(), "claude: over budget") || len(tools) != 1 {
		t.Errorf("%v, posted %v", err, tools)
	}
}
