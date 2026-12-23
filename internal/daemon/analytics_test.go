//go:build integration

package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/nickreck/guild/internal/analytics"
	"github.com/nickreck/guild/internal/config"
)

func TestAnalyticsHistoryImportAndFlags(t *testing.T) {
	h := newHarness(t)
	repo := filepath.Join(h.home, "api")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg, _ := h.srv.store.LoadConfig()
	cfg.Repos = []config.Repo{{Name: "api", Path: repo}}
	if err := h.srv.store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(h.home, ".claude", "projects", "p")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf(`{"type":"user","timestamp":"2026-12-09T10:00:30Z","cwd":%q,"gitBranch":"main","sessionId":"s1","message":{"content":"hi"}}`+"\n", repo)
	if err := os.WriteFile(filepath.Join(dir, "s.jsonl"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	var res analytics.ImportResult
	h.want(200, "POST", "/v1/analytics/import", nil, &res)
	if res.FilesImported != 1 || res.Minutes < 1 {
		t.Fatalf("import %+v", res)
	}
	q := "/v1/analytics?from=2026-12-09&to=2026-12-09"
	var rep analytics.Report
	h.want(200, "GET", q, nil, &rep)
	if !rep.History || rep.Overview.TypedSec != 60 || rep.Overview.HistorySec == 0 || len(rep.Hours) != 24 {
		t.Fatalf("with history: %+v", rep.Overview)
	}
	h.want(200, "GET", q+"&no_history=1&idle=0", nil, &rep)
	if rep.History || rep.Overview.TypedSec != 0 || rep.IdleMin != 0 {
		t.Fatalf("no history: %+v idle %d", rep.Overview, rep.IdleMin)
	}
	h.want(400, "GET", q+"&idle=x", nil, nil)
}

func TestAnalyticsExploreAndSchema(t *testing.T) {
	h := newHarness(t)
	repo := filepath.Join(h.home, "api")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg, _ := h.srv.store.LoadConfig()
	cfg.Repos = []config.Repo{{Name: "api", Path: repo}}
	if err := h.srv.store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(h.home, ".claude", "projects", "p")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf(`{"type":"assistant","timestamp":"2026-12-09T10:00:30Z","cwd":%q,"gitBranch":"main","sessionId":"s1","message":{"id":"m1","model":"claude-opus-5-5","content":[{"type":"tool_use","id":"t","name":"Bash","input":{}}],"usage":{"input_tokens":1,"output_tokens":9}}}`+"\n", repo)
	if err := os.WriteFile(filepath.Join(dir, "s.jsonl"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	h.want(200, "POST", "/v1/analytics/import", nil, nil)

	var schema analytics.Schema
	h.want(200, "GET", "/v1/analytics/schema", nil, &schema)
	if len(schema.Datasets) < 5 || schema.Datasets[0].Key != "activity" || len(schema.Datasets[0].Measures) < 20 {
		t.Fatalf("schema %+v", schema)
	}
	var res analytics.Result
	h.want(200, "GET", "/v1/analytics/explore?dataset=activity&by=model,tool_name&measures=output_tokens,tool_calls&where=model=claude-opus-5-5&where=tool_name!=(none)&from=2026-12-09&to=2026-12-09&facets=model", nil, &res)
	if len(res.Groups) != 1 || res.Groups[0].Keys["tool_name"] != "Bash" || res.Groups[0].Values["tool_calls"] != 1 || len(res.Facets["model"]) == 0 {
		t.Fatalf("%+v", res)
	}
	h.want(400, "GET", "/v1/analytics/explore?dataset=activity&by=nope", nil, nil)
	h.want(400, "GET", "/v1/analytics/explore?where=oops", nil, nil)
}

// A repo found under repos_dir, never saved with `repo add`, still gets its
// transcripts imported; otherwise prompts, tool calls and history time stay 0.
func TestAnalyticsImportCoversReposDir(t *testing.T) {
	h := newHarness(t)
	reposDir := filepath.Join(h.home, "gh")
	repo := filepath.Join(reposDir, "web")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg, _ := h.srv.store.LoadConfig()
	cfg.Repos = nil
	cfg.ReposDir = reposDir
	if err := h.srv.store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(h.home, ".claude", "projects", "p")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf(`{"type":"user","timestamp":"2026-12-09T10:00:30Z","cwd":%q,"gitBranch":"main","sessionId":"s1","message":{"content":"hi"}}`+"\n", repo)
	if err := os.WriteFile(filepath.Join(dir, "s.jsonl"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	var res analytics.ImportResult
	h.want(200, "POST", "/v1/analytics/import", nil, &res)
	if res.Minutes < 1 {
		t.Fatalf("nothing imported for a repos_dir repo: %+v", res)
	}
}
