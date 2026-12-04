package grok

import (
	"fmt"
	"testing"

	"github.com/nickreck/agentctl/internal/provider"
)

func TestParseGrokAuth(t *testing.T) {
	login := []string{"grok", "login"}
	out := "You are not authenticated.\n\nAvailable models:\n  * grok-4.6\n"
	if got := parseGrokAuth(out, nil, login); got.Status != provider.AuthLoggedOut {
		t.Fatalf("status = %s", got.Status)
	}
	if got := parseGrokAuth("Default model: grok-4.6\nAvailable models:\n  * grok-4.6\n", nil, login); got.Status != provider.AuthLoggedIn {
		t.Fatalf("status = %s", got.Status)
	}
	if got := parseGrokAuth("", fmt.Errorf("exit"), login); got.Status != provider.AuthUnknown {
		t.Fatalf("status = %s", got.Status)
	}
}
