//go:build integration

package analytics

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func aline(ts, cwd, id, uuidSuffix, content string, extra string) string {
	return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"cwd":%q,"gitBranch":"main","sessionId":"s1","uuid":"u%s","entrypoint":"cli","effort":"medium",%s"message":{"id":%q,"model":"claude-opus-5-5","content":%s,"usage":{"input_tokens":2,"output_tokens":100,"cache_read_input_tokens":1000,"cache_creation_input_tokens":50,"service_tier":"standard","output_tokens_details":{"thinking_tokens":30},"server_tool_use":{"web_search_requests":1,"web_fetch_requests":0}}}}`,
		ts, cwd, uuidSuffix, extra, id, content)
}

func TestImportFactsCountsMessagesOnceAndSplitsByTool(t *testing.T) {
	e := newEnv(t)
	cwd := e.repo
	p := e.writeTranscript(t, "s1.jsonl",
		tline("user", "2026-12-09T10:00:00Z", cwd, "main", `"please fix it"`),
		aline("2026-12-09T10:00:05Z", cwd, "m1", "1", `[{"type":"thinking"}]`, `"thinkingDurationMs":2000,`),
		aline("2026-12-09T10:00:06Z", cwd, "m1", "2", `[{"type":"tool_use","id":"t1","name":"Edit","input":{"old_string":"a\nb","new_string":"a\nb\nc"}}]`, ""),
		aline("2026-12-09T10:00:07Z", cwd, "m1", "3", `[{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"ls"}}]`, ""),
		fmt.Sprintf(`{"type":"user","timestamp":"2026-12-09T10:00:09Z","cwd":%q,"sessionId":"s1","message":{"content":[{"type":"tool_result","tool_use_id":"t2","is_error":true,"content":"boom"}]}}`, cwd),
		fmt.Sprintf(`{"type":"system","subtype":"turn_duration","durationMs":9000,"timestamp":"2026-12-09T10:00:10Z","cwd":%q,"sessionId":"s1"}`, cwd),
	)
	if _, err := ImportHistory(e.st, e.cfg, ImportOptions{ClaudeDir: e.claude, GrokDir: e.grok, NoGit: true}); err != nil {
		t.Fatal(err)
	}
	facts, err := e.st.ListFacts(wide[0], wide[1])
	if err != nil {
		t.Fatal(err)
	}
	var in, out, cr, cw, think, msgs, prompts, chars, calls, errs, edit, turns, search int64
	var added, removed int64
	kinds := map[string]int64{}
	for _, f := range facts {
		in += f.InputTokens
		out += f.OutputTokens
		cr += f.CacheReadTokens
		cw += f.CacheWriteTok
		think += f.ThinkingTokens
		msgs += f.Messages
		prompts += f.Prompts
		chars += f.PromptChars
		calls += f.ToolCalls
		errs += f.ToolErrors
		turns += f.Turns
		search += f.WebSearches
		added += f.LinesAdded
		removed += f.LinesRemoved
		if f.Kind != "" {
			kinds[f.Kind] += f.ToolCalls
		}
		if f.Kind == "Edit" {
			edit++
		}
	}
	if in != 2 || out != 100 || cr != 1000 || cw != 50 || think != 30 || msgs != 1 || search != 1 {
		t.Fatalf("a message with three lines must count once: in=%d out=%d cr=%d cw=%d think=%d msgs=%d search=%d", in, out, cr, cw, think, msgs, search)
	}
	if prompts != 1 || chars != int64(len("please fix it")) {
		t.Fatalf("prompts %d chars %d", prompts, chars)
	}
	if calls != 2 || kinds["Edit"] != 1 || kinds["Bash"] != 1 || errs != 1 || turns != 1 || added != 3 || removed != 2 {
		t.Fatalf("calls=%d kinds=%v errs=%d turns=%d added=%d removed=%d", calls, kinds, errs, turns, added, removed)
	}
	// Importing again changes nothing, and neither does a re-read from the start.
	if _, err := ImportHistory(e.st, e.cfg, ImportOptions{ClaudeDir: e.claude, GrokDir: e.grok, NoGit: true}); err != nil {
		t.Fatal(err)
	}
	e.cfg.Repos = append(e.cfg.Repos, e.cfg.Repos[0])
	e.cfg.Repos[1].Name = "other"
	e.cfg.Repos[1].Path = t.TempDir()
	if _, err := ImportHistory(e.st, e.cfg, ImportOptions{ClaudeDir: e.claude, GrokDir: e.grok, NoGit: true}); err != nil {
		t.Fatal(err)
	}
	again, _ := e.st.ListFacts(wide[0], wide[1])
	var out2 int64
	for _, f := range again {
		out2 += f.OutputTokens
	}
	if out2 != 100 {
		t.Fatalf("re-import changed tokens to %d", out2)
	}
	// Lines appended later add to the totals.
	appendTo(t, p, aline("2026-12-09T10:05:00Z", cwd, "m2", "4", `[{"type":"text","text":"done"}]`, "")+"\n")
	if _, err := ImportHistory(e.st, e.cfg, ImportOptions{ClaudeDir: e.claude, GrokDir: e.grok, NoGit: true}); err != nil {
		t.Fatal(err)
	}
	more, _ := e.st.ListFacts(wide[0], wide[1])
	var out3 int64
	for _, f := range more {
		out3 += f.OutputTokens
	}
	if out3 != 200 {
		t.Fatalf("appended message should add: %d", out3)
	}
}

func TestImportReadsSubagentTranscripts(t *testing.T) {
	e := newEnv(t)
	cwd := e.repo
	e.writeTranscript(t, "s1.jsonl", tline("user", "2026-12-09T10:00:00Z", cwd, "main", `"go"`))
	sub := filepath.Join(e.claude, "-proj", "s1", "subagents")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	line := strings.Replace(aline("2026-12-09T10:00:30Z", cwd, "sub1", "9", `[{"type":"text","text":"x"}]`, ""), `"type":"assistant"`, `"type":"assistant","isSidechain":true`, 1)
	if err := os.WriteFile(filepath.Join(sub, "agent-a1.jsonl"), []byte(line+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportHistory(e.st, e.cfg, ImportOptions{ClaudeDir: e.claude, GrokDir: e.grok, NoGit: true}); err != nil {
		t.Fatal(err)
	}
	facts, _ := e.st.ListFacts(wide[0], wide[1])
	var subOut int64
	for _, f := range facts {
		if f.Sub {
			subOut += f.OutputTokens
		}
	}
	if subOut != 100 {
		t.Fatalf("sub-agent tokens %d in %+v", subOut, facts)
	}
}
