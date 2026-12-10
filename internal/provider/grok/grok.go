package grok

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/nickreck/agentctl/internal/provider"
	"github.com/nickreck/agentctl/internal/usage"
)

type Provider struct {
	Bin    string
	Home   string
	Runner func(ctx context.Context, name string, args ...string) (string, error)
}

func (p Provider) home() string {
	if p.Home != "" {
		return p.Home
	}
	if v := os.Getenv("GROK_HOME"); v != "" {
		return v
	}
	dir, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, ".grok")
}

func (p Provider) ID() string   { return "grok" }
func (p Provider) Name() string { return "Grok Build" }

func (p Provider) bin() string {
	if p.Bin != "" {
		return p.Bin
	}
	if v := os.Getenv("AGENTCTL_GROK_BIN"); v != "" {
		return v
	}
	return "grok"
}

func (p Provider) Discover(ctx context.Context) (provider.Discovery, error) {
	if p.Runner == nil {
		if _, err := exec.LookPath(p.bin()); err != nil {
			return provider.Discovery{Missing: true, Note: "not installed"}, nil
		}
	}
	out, err := p.run(ctx, p.bin(), "models")
	if err != nil {
		return provider.Discovery{Manual: true, Note: "grok models failed: " + firstLine(err.Error())}, nil
	}
	models := parseModels(out)
	if len(models) == 0 {
		return provider.Discovery{Manual: true, Note: "grok models listed no models"}, nil
	}
	found := provider.Discovery{Models: models, Default: defaultModel(out)}
	found.Labels, found.Details = readModelCache(filepath.Join(p.home(), "models_cache.json"))
	if strings.Contains(strings.ToLower(out), "not authenticated") {
		found.Note = "not signed in; run grok login"
	}
	return found, nil
}

// readModelCache reads display names and descriptions from the cache grok
// writes when it fetches the model list. A missing or unreadable cache is fine.
func readModelCache(path string) (map[string]string, map[string]string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil
	}
	var cache struct {
		Models map[string]struct {
			Info struct {
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"info"`
		} `json:"models"`
	}
	if json.Unmarshal(raw, &cache) != nil {
		return nil, nil
	}
	labels, details := map[string]string{}, map[string]string{}
	for id, m := range cache.Models {
		if m.Info.Name != "" {
			labels[id] = m.Info.Name
		}
		if m.Info.Description != "" {
			details[id] = m.Info.Description
		}
	}
	return labels, details
}

func (p Provider) Command(model, worktree, providerSession, _ string) (provider.Command, error) {
	args := []string{p.bin(), "--model", model, "--cwd", worktree}
	if providerSession != "" {
		args = append(args, "--session-id", providerSession)
	}
	return provider.Command{Args: args, Dir: worktree}, nil
}

func (p Provider) ParseLine(line, fallbackModel string) []provider.Event {
	var raw map[string]any
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		return []provider.Event{{Kind: "text", Text: line}}
	}
	kind, _ := raw["type"].(string)
	subtype, _ := raw["subtype"].(string)
	events := []provider.Event{}
	if sid, _ := raw["session_id"].(string); sid != "" {
		events = append(events, provider.Event{Kind: "session", Session: sid})
	}
	if kind == "assistant" || kind == "text" {
		if text := grokText(raw); text != "" {
			events = append(events, provider.Event{Kind: "text", Text: text})
		}
	}
	if strings.Contains(kind, "approval") || strings.Contains(subtype, "approval") || strings.Contains(subtype, "permission_request") {
		events = append(events, provider.Event{Kind: "status", Status: "approval_required", Activity: "approval required"})
	}
	if kind == "result" {
		text, _ := raw["result"].(string)
		events = append(events, provider.Event{Kind: "status", Status: "idle", Activity: text, Text: text})
		if snap, ok := resultUsage(raw, fallbackModel); ok {
			events = append(events, provider.Event{Kind: "usage", Usage: &snap})
		}
	}
	if len(events) == 0 {
		return nil
	}
	return events
}

func (p Provider) CollectUsage(ctx context.Context, in provider.UsageInput) (provider.UsageResult, error) {
	if in.ProviderSession == "" {
		return provider.UsageResult{}, nil
	}
	out, err := p.run(ctx, p.bin(), "usage", in.ProviderSession)
	if err != nil {
		return provider.UsageResult{}, nil
	}
	snap, ok := ParseUsageReport(out, in.Model)
	if !ok {
		return provider.UsageResult{}, nil
	}
	return provider.UsageResult{Snapshots: []usage.Snapshot{snap}}, nil
}

func ParseUsageReport(out, model string) (usage.Snapshot, bool) {
	out = strings.TrimSpace(out)
	if out == "" {
		return usage.Snapshot{}, false
	}
	if strings.HasPrefix(out, "{") {
		var raw map[string]any
		if json.Unmarshal([]byte(out), &raw) == nil {
			if snap, ok := resultUsage(raw, model); ok {
				snap.Source = "grok_usage"
				snap.Cumulative = true
				if snap.CostMicros != nil {
					snap.CostCumulative = true
					snap.Classification = usage.ClassEstimated
				}
				return snap, true
			}
		}
	}
	snap := usage.Snapshot{Model: model, Source: "grok_usage", Cumulative: true, Classification: usage.ClassUnavailable}
	found := false
	for _, line := range strings.Split(out, "\n") {
		label, value, ok := splitLabel(line)
		if !ok {
			continue
		}
		switch label {
		case "input", "input tokens", "input_tokens":
			snap.Input, found = parseInt(value), true
		case "output", "output tokens", "output_tokens":
			snap.Output, found = parseInt(value), true
		case "cached", "cached input", "cached input tokens", "cache read", "cache read tokens":
			snap.Cached, found = parseInt(value), true
		case "cache write", "cache write tokens", "cache creation", "cache creation tokens":
			snap.CacheWrite, found = parseInt(value), true
		case "cost", "session cost", "total cost", "cost usd":
			if micros, ok := parseMoney(value); ok {
				snap.CostMicros = &micros
				snap.CostCumulative = true
				snap.Classification = usage.ClassEstimated
				found = true
			}
		}
	}
	if !found {
		return usage.Snapshot{}, false
	}
	if snap.Model == "" {
		snap.Model = "unknown"
	}
	return snap, true
}

func parseModels(out string) []string {
	out = strings.TrimSpace(out)
	if out == "" {
		return nil
	}
	if strings.HasPrefix(out, "[") {
		var ids []string
		if json.Unmarshal([]byte(out), &ids) == nil {
			return compact(ids)
		}
		var objs []map[string]any
		if json.Unmarshal([]byte(out), &objs) == nil {
			for _, obj := range objs {
				for _, key := range []string{"id", "name", "model"} {
					if s, ok := obj[key].(string); ok {
						ids = append(ids, s)
						break
					}
				}
			}
			return compact(ids)
		}
	}
	var ids []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasSuffix(line, ":") {
			continue
		}
		bullet := false
		for _, mark := range []string{"* ", "- ", "• "} {
			if strings.HasPrefix(line, mark) {
				line = strings.TrimSpace(strings.TrimPrefix(line, mark))
				bullet = true
				break
			}
		}
		if bullet {
			if i := strings.IndexAny(line, " \t"); i >= 0 {
				line = line[:i]
			}
		} else if strings.ContainsAny(line, " \t:") {
			continue
		}
		if line != "" {
			ids = append(ids, line)
		}
	}
	return compact(ids)
}

// defaultModel reads the "Default model: <id>" line from grok models.
func defaultModel(out string) string {
	for _, line := range strings.Split(out, "\n") {
		label, value, ok := splitLabel(line)
		if ok && label == "default model" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func resultUsage(raw map[string]any, fallback string) (usage.Snapshot, bool) {
	in := firstInt(raw, "inputTokens", "input_tokens")
	out := firstInt(raw, "outputTokens", "output_tokens")
	cached := firstInt(raw, "cacheReadTokens", "cache_read_input_tokens", "cached_input_tokens")
	write := firstInt(raw, "cacheWriteTokens", "cache_creation_input_tokens", "cache_write_tokens")
	if usageObj, ok := raw["usage"].(map[string]any); ok {
		if in == nil {
			in = firstInt(usageObj, "inputTokens", "input_tokens")
		}
		if out == nil {
			out = firstInt(usageObj, "outputTokens", "output_tokens")
		}
		if cached == nil {
			cached = firstInt(usageObj, "cacheReadTokens", "cache_read_input_tokens", "cached_input_tokens")
		}
		if write == nil {
			write = firstInt(usageObj, "cacheWriteTokens", "cache_creation_input_tokens")
		}
	}
	if in == nil && out == nil && cached == nil && write == nil {
		return usage.Snapshot{}, false
	}
	model, _ := raw["model"].(string)
	if model == "" {
		model = fallback
	}
	return usage.Snapshot{
		Model: model, Input: in, Output: out, Cached: cached, CacheWrite: write,
		Cumulative: true, Source: "grok_stream_json", Classification: usage.ClassUnavailable,
	}, true
}

func grokText(raw map[string]any) string {
	if s, ok := raw["text"].(string); ok {
		return s
	}
	if s, ok := raw["result"].(string); ok && raw["type"] != "result" {
		return s
	}
	msg, _ := raw["message"].(map[string]any)
	if msg == nil {
		return ""
	}
	switch content := msg["content"].(type) {
	case string:
		return content
	case []any:
		var parts []string
		for _, item := range content {
			block, _ := item.(map[string]any)
			if block == nil {
				continue
			}
			if s, ok := block["text"].(string); ok && (block["type"] == nil || block["type"] == "text") {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "")
	default:
		return ""
	}
}

func firstInt(raw map[string]any, keys ...string) *int64 {
	for _, key := range keys {
		switch v := raw[key].(type) {
		case float64:
			n := int64(v)
			return &n
		case json.Number:
			n, err := v.Int64()
			if err == nil {
				return &n
			}
		}
	}
	return nil
}

func splitLabel(line string) (string, string, bool) {
	line = strings.TrimSpace(line)
	for _, sep := range []string{":", "="} {
		if i := strings.Index(line, sep); i > 0 {
			return strings.ToLower(strings.TrimSpace(line[:i])), strings.TrimSpace(line[i+1:]), true
		}
	}
	return "", "", false
}

var moneyRe = regexp.MustCompile(`[-+]?[0-9]*\.?[0-9]+`)

func parseMoney(v string) (int64, bool) {
	match := moneyRe.FindString(strings.ReplaceAll(v, ",", ""))
	if match == "" {
		return 0, false
	}
	n, err := strconv.ParseFloat(match, 64)
	if err != nil {
		return 0, false
	}
	return int64(n*1_000_000 + 0.5), true
}

func parseInt(v string) *int64 {
	n, err := strconv.ParseInt(strings.ReplaceAll(strings.TrimSpace(v), ",", ""), 10, 64)
	if err != nil {
		return nil
	}
	return &n
}

func compact(ids []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func (p Provider) run(ctx context.Context, args ...string) (string, error) {
	if p.Runner != nil {
		return p.Runner(ctx, args[0], args[1:]...)
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}
