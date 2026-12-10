package grok

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/agentctl/internal/usage"
)

func TestParseUsageTextIsCumulative(t *testing.T) {
	snap, ok := ParseUsageReport("Input tokens: 125000\nOutput tokens: 32000\nCached input tokens: 10\nCost: $2.45\n", "grok-2")
	if !ok || !snap.Cumulative || !snap.CostCumulative || snap.Classification != usage.ClassEstimated {
		t.Fatalf("snap = %+v ok=%v", snap, ok)
	}
	if *snap.Input != 125000 || *snap.Output != 32000 || *snap.CostMicros != 2_450_000 {
		t.Fatalf("values = %+v", snap)
	}
}

func TestUnparsedUsageIsUnavailable(t *testing.T) {
	if _, ok := ParseUsageReport("usage limit remaining: plenty", "m"); ok {
		t.Fatal("parsed an unrecognized report")
	}
}

func TestParseModelsBulletList(t *testing.T) {
	out := "You are logged in with grok.com.\n\nDefault model: grok-4.7\n\nAvailable models:\n  * grok-4.7 (default)\n  - grok-4.5\n"
	if got := strings.Join(parseModels(out), ","); got != "grok-4.7,grok-4.5" {
		t.Fatalf("models = %s", got)
	}
	if got := defaultModel(out); got != "grok-4.7" {
		t.Fatalf("default = %s", got)
	}
}

func TestDiscoverReadsModelCache(t *testing.T) {
	home := t.TempDir()
	cache := `{"models":{"grok-4.7":{"info":{"name":"Grok 4.7","description":"Latest frontier model"}}}}`
	if err := os.WriteFile(filepath.Join(home, "models_cache.json"), []byte(cache), 0o644); err != nil {
		t.Fatal(err)
	}
	p := Provider{Home: home, Runner: func(context.Context, string, ...string) (string, error) {
		return "Default model: grok-4.7\n\nAvailable models:\n  * grok-4.7 (default)\n", nil
	}}
	found, err := p.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if found.Label("grok-4.7") != "Grok 4.7" || found.Details["grok-4.7"] != "Latest frontier model" {
		t.Fatalf("found = %+v", found)
	}
}

func TestModelsAndResult(t *testing.T) {
	models := parseModels("grok-2\n\nheader line\nopus\n")
	if strings.Join(models, ",") != "grok-2,opus" {
		t.Fatalf("models = %#v", models)
	}
	events := Provider{}.ParseLine(`{"type":"result","result":"ok","inputTokens":3,"outputTokens":4,"cacheReadTokens":1}`, "fallback")
	var snap *usage.Snapshot
	for _, ev := range events {
		if ev.Usage != nil {
			snap = ev.Usage
		}
	}
	if snap == nil || *snap.Input != 3 || *snap.Cached != 1 || snap.Source != "grok_stream_json" {
		t.Fatalf("snap = %+v", snap)
	}
}
