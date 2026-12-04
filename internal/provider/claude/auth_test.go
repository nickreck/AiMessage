package claude

import (
	"context"
	"testing"

	"github.com/nickreck/agentctl/internal/provider"
)

func TestParseClaudeAuth(t *testing.T) {
	status, detail, ok := parseClaudeAuth([]byte(`{"loggedIn":true,"authMethod":"oauth"}`))
	if !ok || status != provider.AuthLoggedIn || detail != "oauth" {
		t.Fatalf("status=%s detail=%s ok=%v", status, detail, ok)
	}
	status, _, ok = parseClaudeAuth([]byte(`{"loggedIn":false,"authMethod":"none"}`))
	if !ok || status != provider.AuthLoggedOut {
		t.Fatalf("status=%s ok=%v", status, ok)
	}
	if _, _, ok := parseClaudeAuth([]byte("not json")); ok {
		t.Fatal("accepted invalid json")
	}
}

func TestAuthUsesRunner(t *testing.T) {
	p := Provider{Runner: func(context.Context, string, ...string) ([]byte, error) {
		return []byte(`{"loggedIn":true,"authMethod":"api"}`), nil
	}}
	got, err := p.Auth(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != provider.AuthLoggedIn || len(got.Login) < 3 || got.Login[1] != "auth" {
		t.Fatalf("auth = %+v", got)
	}
}
