package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/nickreck/agentctl/internal/provider"
	"github.com/nickreck/agentctl/internal/usage"
)

type Provider struct {
	Bin    string
	Home   string
	Runner func(ctx context.Context, name string, args ...string) ([]byte, error)
}

func (p Provider) ID() string   { return "claude" }
func (p Provider) Name() string { return "Claude Code" }

func (p Provider) bin() string {
	if p.Bin != "" {
		return p.Bin
	}
	if v := os.Getenv("AGENTCTL_CLAUDE_BIN"); v != "" {
		return v
	}
	return "claude"
}

var fallbackAliases = []string{"opus", "sonnet", "haiku"}

// Discover lists the model aliases documented by claude --help. Claude Code has
// no model-list command, so a full model id can still be typed by hand.
func (p Provider) Discover(ctx context.Context) (provider.Discovery, error) {
	if p.Runner == nil {
		if _, err := exec.LookPath(p.bin()); err != nil {
			return provider.Discovery{Missing: true, Note: "not installed"}, nil
		}
	}
	out, _ := p.run(ctx, p.bin(), "--help")
	models := helpAliases(string(out))
	if len(models) == 0 {
		models = append([]string(nil), fallbackAliases...)
	}
	labels := map[string]string{}
	for _, m := range models {
		labels[m] = "Claude " + strings.ToUpper(m[:1]) + m[1:]
	}
	return provider.Discovery{Models: models, Manual: true, Labels: labels}, nil
}

var quotedAlias = regexp.MustCompile(`'([a-z][a-z0-9.\-]*)'`)

func helpAliases(help string) []string {
	i := strings.Index(help, "--model <model>")
	if i < 0 {
		return nil
	}
	block := help[i:]
	if end := strings.Index(block[len("--model <model>"):], "\n  -"); end >= 0 {
		block = block[:end+len("--model <model>")]
	}
	var out []string
	seen := map[string]bool{}
	for _, match := range quotedAlias.FindAllStringSubmatch(block, -1) {
		alias := match[1]
		if seen[alias] {
			continue
		}
		seen[alias] = true
		out = append(out, alias)
	}
	return out
}

func (p Provider) Command(model, worktree, providerSession, name string) (provider.Command, error) {
	args := []string{p.bin(), "--model", model, "--name", name}
	if providerSession != "" {
		args = append(args, "--session-id", providerSession)
	}
	return provider.Command{Args: args, Dir: worktree}, nil
}

func (p Provider) ParseLine(line, fallbackModel string) []provider.Event {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		return []provider.Event{{Kind: "text", Text: line}}
	}
	var kind, subtype, text, sessionID string
	_ = json.Unmarshal(raw["type"], &kind)
	_ = json.Unmarshal(raw["subtype"], &subtype)
	_ = json.Unmarshal(raw["session_id"], &sessionID)
	events := []provider.Event{}
	if sessionID != "" {
		events = append(events, provider.Event{Kind: "session", Session: sessionID})
	}
	switch {
	case kind == "assistant":
		if msg := messageText(raw["message"]); msg != "" {
			events = append(events, provider.Event{Kind: "text", Text: msg})
		}
	case kind == "result":
		_ = json.Unmarshal(raw["result"], &text)
		activity := text
		var isError bool
		_ = json.Unmarshal(raw["is_error"], &isError)
		if (isError || strings.HasPrefix(subtype, "error")) && activity == "" {
			activity = subtype
		}
		events = append(events, provider.Event{Kind: "status", Status: "idle", Activity: activity, Text: text})
		events = append(events, usageEvents(raw, fallbackModel)...)
	case strings.Contains(kind, "permission") || strings.Contains(subtype, "permission_request") || subtype == "approval_required":
		events = append(events, provider.Event{Kind: "status", Status: "approval_required", Activity: "approval required"})
	case subtype == "waiting_for_input" || kind == "ask_user":
		events = append(events, provider.Event{Kind: "status", Status: "waiting_for_input", Activity: "waiting for input"})
	}
	if len(events) == 0 {
		return nil
	}
	return events
}

func (p Provider) CollectUsage(ctx context.Context, in provider.UsageInput) (provider.UsageResult, error) {
	path := in.TranscriptPath
	if path == "" {
		path = newestTranscript(p.home(), in.Worktree)
	}
	if path == "" {
		return provider.UsageResult{}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return provider.UsageResult{}, err
	}
	defer f.Close()
	if _, err := f.Seek(in.TranscriptOffset, 0); err != nil {
		return provider.UsageResult{}, err
	}
	buf, err := readAll(f)
	if err != nil {
		return provider.UsageResult{}, err
	}
	var snaps []usage.Snapshot
	data := string(buf)
	for _, line := range strings.Split(data, "\n") {
		snaps = append(snaps, transcriptUsage(line, in.Model, in.Now)...)
	}
	return provider.UsageResult{Snapshots: snaps, TranscriptPath: path, TranscriptOffset: in.TranscriptOffset + int64(len(buf))}, nil
}

func transcriptUsage(line, fallback string, now time.Time) []usage.Snapshot {
	line = strings.TrimSpace(line)
	if line == "" {
		return nil
	}
	var row struct {
		UUID    string `json:"uuid"`
		Type    string `json:"type"`
		Message struct {
			Model string `json:"model"`
			Usage struct {
				Input      *int64 `json:"input_tokens"`
				Output     *int64 `json:"output_tokens"`
				CacheRead  *int64 `json:"cache_read_input_tokens"`
				CacheWrite *int64 `json:"cache_creation_input_tokens"`
			} `json:"usage"`
		} `json:"message"`
	}
	if err := json.Unmarshal([]byte(line), &row); err != nil || row.Message.Usage.Input == nil && row.Message.Usage.Output == nil {
		return nil
	}
	model := row.Message.Model
	if model == "" {
		model = fallback
	}
	at := now
	if at.IsZero() {
		at = time.Now().UTC()
	}
	snap := usage.Snapshot{
		Model: model, Input: row.Message.Usage.Input, Output: row.Message.Usage.Output,
		Cached: row.Message.Usage.CacheRead, CacheWrite: row.Message.Usage.CacheWrite,
		Source: "claude_transcript", Classification: usage.ClassUnavailable, At: at,
	}
	if row.UUID != "" {
		snap.DedupeKey = "claude-transcript|" + row.UUID
	}
	return []usage.Snapshot{snap}
}

func usageEvents(raw map[string]json.RawMessage, fallback string) []provider.Event {
	var events []provider.Event
	var cost *float64
	if v, ok := raw["total_cost_usd"]; ok {
		var n float64
		if json.Unmarshal(v, &n) == nil {
			cost = &n
		}
	}
	if models, ok := raw["modelUsage"]; ok {
		var parsed map[string]struct {
			Input       int64 `json:"inputTokens"`
			Output      int64 `json:"outputTokens"`
			CacheRead   int64 `json:"cacheReadInputTokens"`
			CacheCreate int64 `json:"cacheCreationInputTokens"`
		}
		if json.Unmarshal(models, &parsed) == nil {
			for model, u := range parsed {
				in, out, cached, write := u.Input, u.Output, u.CacheRead, u.CacheCreate
				events = append(events, provider.Event{Kind: "usage", Usage: &usage.Snapshot{
					Model: model, Input: &in, Output: &out, Cached: &cached, CacheWrite: &write,
					Cumulative: true, Source: "claude_stream_json", Classification: usage.ClassUnavailable,
				}})
			}
		}
	}
	if cost != nil {
		micros := int64(*cost*1_000_000 + 0.5)
		events = append(events, provider.Event{Kind: "usage", Usage: &usage.Snapshot{
			Model: fallbackOr(fallback, "session"), CostMicros: &micros, CostCumulative: true, Cumulative: true,
			Source: "claude_stream_json_cost", Classification: usage.ClassEstimated,
		}})
	}
	return events
}

func messageText(raw json.RawMessage) string {
	var msg struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &msg) != nil {
		return ""
	}
	var text string
	if json.Unmarshal(msg.Content, &text) == nil {
		return text
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(msg.Content, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, block := range blocks {
		if block.Type == "text" && block.Text != "" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "")
}

func (p Provider) home() string {
	if p.Home != "" {
		return p.Home
	}
	if v := os.Getenv("CLAUDE_CONFIG_DIR"); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".claude")
}

func newestTranscript(home, worktree string) string {
	if home == "" || worktree == "" {
		return ""
	}
	abs, err := filepath.Abs(worktree)
	if err != nil {
		return ""
	}
	dir := filepath.Join(home, "projects", encodeProject(abs))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	var best string
	var bestTime time.Time
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if best == "" || info.ModTime().After(bestTime) {
			best = filepath.Join(dir, entry.Name())
			bestTime = info.ModTime()
		}
	}
	return best
}

func encodeProject(abs string) string {
	return strings.ReplaceAll(filepath.Clean(abs), string(os.PathSeparator), "-")
}

func fallbackOr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func readAll(f *os.File) ([]byte, error) {
	var buf bytes.Buffer
	_, err := buf.ReadFrom(f)
	return buf.Bytes(), err
}

func (p Provider) run(ctx context.Context, args ...string) ([]byte, error) {
	if p.Runner != nil {
		return p.Runner(ctx, args[0], args[1:]...)
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return out, nil
}
