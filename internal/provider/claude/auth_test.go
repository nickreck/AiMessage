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

func TestHelpAliases(t *testing.T) {
	help := "  --mcp-config <configs...>             Load MCP servers\n" +
		"  --model <model>                       Model for the current session. Use an\n" +
		"                                        alias for the latest model (e.g.\n" +
		"                                        'fable', 'opus', or 'sonnet') or a\n" +
		"                                        model's full name.\n" +
		"  -n, --name <name>                     Set a display name ('ignored')\n"
	got := helpAliases(help)
	if len(got) != 3 || got[0] != "fable" || got[1] != "opus" || got[2] != "sonnet" {
		t.Fatalf("aliases = %v", got)
	}
	if helpAliases("no model flag here") != nil {
		t.Fatal("found aliases without --model")
	}
}

func TestDiscoverFallsBackToKnownAliases(t *testing.T) {
	p := Provider{Runner: func(context.Context, string, ...string) ([]byte, error) { return []byte("usage"), nil }}
	found, err := p.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !found.Manual || len(found.Models) != 3 || found.Models[0] != "opus" {
		t.Fatalf("found = %+v", found)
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
