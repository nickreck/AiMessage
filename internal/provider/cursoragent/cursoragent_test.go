package cursoragent

import (
	"context"
	"strings"
	"testing"

	"github.com/nickreck/agentctl/internal/provider"
)

const modelsOut = "\x1b[2mAvailable models\x1b[22m\n\n" +
	"\x1b[36mgrok-4.7\x1b[39m \x1b[2m- Grok 4.7\x1b[22m\n" +
	"\x1b[32mcomposer-2.5\x1b[39m \x1b[2m- Composer 2.5\x1b[22m\x1b[2m (current, default)\x1b[22m\n" +
	"claude-opus-5-5 - Claude Opus 5.5\n" +
	"gpt-6.2-astra\n" +
	"\nTip: use --model <id> (or /model <id> in interactive mode) to switch.\n"

func TestParseModels(t *testing.T) {
	models, labels, def := parseModels(modelsOut)
	if got := strings.Join(models, ","); got != "grok-4.7,composer-2.5,claude-opus-5-5,gpt-6.2-astra" {
		t.Fatalf("models = %s", got)
	}
	if labels["claude-opus-5-5"] != "Claude Opus 5.5" || labels["grok-4.7"] != "Grok 4.7" || def != "composer-2.5" {
		t.Fatalf("labels %v default %q", labels, def)
	}
}

func TestParseModelsBulletList(t *testing.T) {
	out := "You are logged in with cursor.com.\n\nDefault model: grok-4.7\n\nAvailable models:\n  - default\n  * grok-4.7 (default)\n  - composer-2.5\n  - claude-opus-5-5\n"
	models, _, def := parseModels(out)
	if got := strings.Join(models, ","); got != "default,grok-4.7,composer-2.5,claude-opus-5-5" {
		t.Fatalf("models = %s", got)
	}
	if def != "grok-4.7" {
		t.Fatalf("default = %q", def)
	}
}

func TestDiscoverAndAuth(t *testing.T) {
	p := Provider{Bin: "cursor-agent", Runner: func(_ context.Context, _ string, args ...string) (string, error) {
		if args[0] == "status" {
			return `{"status":"authenticated","isAuthenticated":true,"message":"Logged in"}`, nil
		}
		return modelsOut, nil
	}}
	found, err := p.Discover(context.Background())
	if err != nil || len(found.Models) != 4 || found.Label("composer-2.5") != "Composer 2.5" {
		t.Fatalf("found %+v err %v", found, err)
	}
	auth, _ := p.Auth(context.Background())
	if auth.Status != provider.AuthLoggedIn {
		t.Fatalf("auth = %+v", auth)
	}
}

func TestLoggedOut(t *testing.T) {
	p := Provider{Bin: "cursor-agent", Runner: func(context.Context, string, ...string) (string, error) {
		return `{"status":"unauthenticated","isAuthenticated":false,"message":"Not logged in"}`, nil
	}}
	auth, _ := p.Auth(context.Background())
	if auth.Status != provider.AuthLoggedOut || strings.Join(auth.Login, " ") != "cursor-agent login" {
		t.Fatalf("auth = %+v", auth)
	}
}

func TestCommand(t *testing.T) {
	cmd, _ := Provider{Bin: "cursor-agent"}.Command("gpt-6.2-astra", "/wt", "", "name")
	if strings.Join(cmd.Args, " ") != "cursor-agent --workspace /wt --trust --model gpt-6.2-astra" || cmd.Dir != "/wt" {
		t.Fatalf("cmd = %+v", cmd)
	}
}
