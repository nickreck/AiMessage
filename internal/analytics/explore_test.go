//go:build integration

package analytics

import (
	"fmt"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/usage"
)

func exploreEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	cwd := e.repo
	e.writeTranscript(t, "s1.jsonl",
		tline("user", "2026-12-09T10:00:00Z", cwd, "main", `"fix it"`),
		aline("2026-12-09T10:00:05Z", cwd, "m1", "1", `[{"type":"tool_use","id":"t1","name":"Edit","input":{"new_string":"a\nb"}}]`, ""),
		aline("2026-12-09T10:00:06Z", cwd, "m1", "2", `[{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"ls"}}]`, ""),
		aline("2026-12-10T09:00:05Z", cwd, "m2", "3", `[{"type":"text","text":"x"}]`, ""),
	)
	if _, err := ImportHistory(e.st, e.cfg, ImportOptions{ClaudeDir: e.claude, GrokDir: e.grok, NoGit: true}); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) explore(t *testing.T, q Query) Result {
	t.Helper()
	q.From, q.To = wide[0], wide[1]
	prices := usage.Table{Version: "v", Models: []usage.Rate{{Tool: "claude", Model: "*", InputPerMillion: 10, OutputPerMillion: 100, CachedInputPerMillion: 1}}}
	res, err := Explore(e.st, e.cfg, prices, q)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestExploreGroupsAnyDimensionAndMeasure(t *testing.T) {
	e := exploreEnv(t)
	byTool := e.explore(t, Query{Dataset: "activity", By: []string{"tool_name"}, Measures: []string{"tool_calls", "lines_added"}})
	got := map[string]float64{}
	for _, g := range byTool.Groups {
		got[g.Keys["tool_name"]] = g.Values["tool_calls"]
	}
	if got["Edit"] != 1 || got["Bash"] != 1 {
		t.Fatalf("tool calls by tool: %v", got)
	}
	if byTool.Totals["tool_calls"] != 2 || byTool.Totals["lines_added"] != 2 {
		t.Fatalf("totals %v", byTool.Totals)
	}

	// Two dimensions at once, calendar dims in date order.
	byDay := e.explore(t, Query{Dataset: "activity", By: []string{"day", "model"}, Measures: []string{"output_tokens", "cost"}, Where: []Where{{Dim: "model", Values: []string{"claude-opus-5-5"}}}})
	if len(byDay.Groups) != 2 || byDay.Groups[0].Keys["day"] != "2026-12-09" || byDay.Groups[1].Keys["day"] != "2026-12-10" {
		t.Fatalf("%+v", byDay.Groups)
	}
	if byDay.Groups[0].Values["output_tokens"] != 100 || byDay.Groups[0].Values["cost"] <= 0 {
		t.Fatalf("%+v", byDay.Groups[0])
	}

	// Filters can exclude, and derived measures come from the group's sums.
	not := e.explore(t, Query{Dataset: "activity", By: []string{"repo"}, Measures: []string{"cache_hit_rate", "output_per_reply"}, Where: []Where{{Dim: "tool_name", Values: []string{"Edit"}, Not: true}}})
	if len(not.Groups) != 1 || not.Groups[0].Values["output_per_reply"] != 100 {
		t.Fatalf("%+v", not.Groups)
	}
	if r := not.Groups[0].Values["cache_hit_rate"]; r < 95 || r > 100 {
		t.Fatalf("cache hit rate %v", r)
	}
	// Prompts are counted once even though history and the facts both saw them.
	p := e.explore(t, Query{Dataset: "activity", Measures: []string{"prompts", "typed_sec"}})
	if p.Totals["prompts"] != 1 || p.Totals["typed_sec"] != 60 {
		t.Fatalf("prompts %v", p.Totals)
	}
}

func TestExploreFacetsSortAndErrors(t *testing.T) {
	e := exploreEnv(t)
	res := e.explore(t, Query{Dataset: "activity", By: []string{"weekday"}, Measures: []string{"active_sec"}, Facets: []string{"model", "repo"}})
	if len(res.Facets["repo"]) == 0 || res.Facets["repo"][0].Value != "api" {
		t.Fatalf("%+v", res.Facets)
	}
	if res.Groups[0].Keys["weekday"] != "Wed" || res.Groups[1].Keys["weekday"] != "Thu" {
		t.Fatalf("weekdays in order: %+v", res.Groups)
	}
	for _, bad := range []Query{
		{Dataset: "nope"},
		{Dataset: "activity", By: []string{"nope"}},
		{Dataset: "activity", Measures: []string{"nope"}},
		{Dataset: "activity", Measures: []string{"prompts"}, Sort: "-cost"},
	} {
		bad.From, bad.To = wide[0], wide[1]
		if _, err := Explore(e.st, e.cfg, usage.Table{}, bad); err == nil {
			t.Fatalf("expected an error for %+v", bad)
		}
	}
	// Sorting by a dimension orders by its name.
	ranked := e.explore(t, Query{Dataset: "activity", By: []string{"tool_name"}, Measures: []string{"tool_calls"}, Sort: "tool_name"})
	if len(ranked.Groups) != 3 || ranked.Groups[1].Keys["tool_name"] != "Bash" || ranked.Groups[2].Keys["tool_name"] != "Edit" {
		t.Fatalf("%+v", ranked.Groups)
	}
}

func TestExploreSessionsCommitsPRsAndTodos(t *testing.T) {
	e := newEnv(t)
	start := day.Add(10 * time.Hour)
	if err := e.st.SaveSession(store.Session{ID: "sess1234", Name: "fix", Repo: "api", Tool: "claude", Model: "opus", Status: "working",
		StartedAt: start, StateAt: start, ProviderSession: "p1", Branch: "b", PRNumber: 7}); err != nil {
		t.Fatal(err)
	}
	for i, ev := range []store.SessionEvent{
		{SessionID: "sess1234", At: start, Kind: "created", To: "working"},
		{SessionID: "sess1234", At: start.Add(10 * time.Minute), Kind: "status", From: "working", To: "waiting"},
		{SessionID: "sess1234", At: start.Add(40 * time.Minute), Kind: "status", From: "waiting", To: "working"},
		{SessionID: "sess1234", At: start.Add(50 * time.Minute), Kind: "prompt"},
		{SessionID: "sess1234", At: start.Add(60 * time.Minute), Kind: "closed"},
	} {
		if err := e.st.AddSessionEvent(ev); err != nil {
			t.Fatal(i, err)
		}
	}
	if err := e.st.SaveSession(store.Session{ID: "sess1234", Name: "fix", Repo: "api", Tool: "claude", Model: "opus", Status: "working", Closed: true,
		StartedAt: start, StateAt: start, ProviderSession: "p1", Branch: "b", PRNumber: 7}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SaveCommits("sess1234", []store.SessionCommit{{SHA: "a", Subject: "x", At: start.Add(time.Hour), Additions: 10, Deletions: 4, Files: 2}}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SavePR("sess1234", store.SessionPR{Number: 7, State: "MERGED", CI: "failing", Additions: 10, Deletions: 4,
		CreatedAt: start, MergedAt: start.Add(2 * time.Hour), Checks: []store.Check{{Name: "t", State: "failing"}}}, []store.PRComment{{ID: "c", Kind: "inline"}}); err != nil {
		t.Fatal(err)
	}
	s := e.explore(t, Query{Dataset: "sessions", By: []string{"repo"}, Measures: []string{"sessions", "working_sec", "waiting_sec", "lifetime_sec", "waiting_share", "commits", "prs_merged", "prompts_sent"}})
	v := s.Groups[0].Values
	if v["sessions"] != 1 || v["waiting_sec"] != 1800 || v["working_sec"] != 1800 || v["lifetime_sec"] != 3600 || v["waiting_share"] != 50 || v["commits"] != 1 || v["prs_merged"] != 1 || v["prompts_sent"] != 1 {
		t.Fatalf("%v", v)
	}
	c := e.explore(t, Query{Dataset: "commits", By: []string{"repo"}, Measures: []string{"commits", "net_lines", "avg_commit_size"}})
	if c.Groups[0].Values["net_lines"] != 6 || c.Groups[0].Values["avg_commit_size"] != 14 {
		t.Fatalf("%v", c.Groups)
	}
	p := e.explore(t, Query{Dataset: "prs", By: []string{"state"}, Measures: []string{"prs", "avg_time_to_merge_sec", "merge_rate", "inline_comments", "failing_checks"}})
	pv := p.Groups[0].Values
	if pv["avg_time_to_merge_sec"] != 7200 || pv["merge_rate"] != 100 || pv["inline_comments"] != 1 || pv["failing_checks"] != 1 {
		t.Fatalf("%v", pv)
	}
	if err := e.st.SaveTodo(store.Todo{ID: "t1", Repo: "api", Title: "x", Done: true, CreatedAt: start, DoneAt: start.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	td := e.explore(t, Query{Dataset: "todos", By: []string{"state"}, Measures: []string{"todos", "avg_cycle_sec", "done_rate"}})
	if td.Groups[0].Values["avg_cycle_sec"] != 3600 || td.Groups[0].Values["done_rate"] != 100 {
		t.Fatalf("%v", td.Groups)
	}
}

func TestLearnRatesFromClaudeCostRecords(t *testing.T) {
	// Sonnet-like rates in dollars per million tokens: 2 in, 10 out, 0.1 cache read, 2.5 five-minute and 4 one-hour writes.
	price := func(in, out, cr, c5, c1 int64) float64 {
		return float64(in)*2e-6 + float64(out)*10e-6 + float64(cr)*0.1e-6 + float64(c5)*2.5e-6 + float64(c1)*4e-6
	}
	var snaps []store.CostSnapshot
	for i, n := range [][5]int64{{1000, 200, 50000, 0, 3000}, {40, 900, 120000, 7000, 0}, {5000, 100, 0, 200, 1000}, {10, 10, 900000, 50, 50}, {300, 4000, 20000, 900, 9000}, {70, 20, 5, 6, 7}} {
		snaps = append(snaps, store.CostSnapshot{SessionID: fmt.Sprint(i), Model: "m", Input: n[0], Output: n[1], CacheRead: n[2], Cache5m: n[3], Cache1h: n[4], CostUSD: price(n[0], n[1], n[2], n[3], n[4])})
	}
	got, ok := LearnRates(snaps)["m"]
	if !ok {
		t.Fatal("rates should be recovered from clean data")
	}
	f := store.Fact{InputTokens: 1_000_000, OutputTokens: 1_000_000, CacheReadTokens: 1_000_000, CacheWriteTok: 2_000_000, CacheWrite1hTok: 1_000_000}
	if c := got.Cost(f); c < 18.59 || c > 18.61 { // 2 + 10 + 0.1 + 2.5 + 4 = 18.6
		t.Fatalf("cost %v from %+v", c, got)
	}
	// Records that do not follow a price are not turned into one.
	snaps[0].CostUSD *= 3
	if _, ok := LearnRates(snaps)["m"]; ok {
		t.Fatal("a fit that misses a snapshot by more than 2% must be rejected")
	}
	// A model that never wrote the cache still gets its other rates.
	few := []store.CostSnapshot{
		{Model: "h", Input: 1000, Output: 100, CostUSD: 1000*1e-6 + 100*5e-6},
		{Model: "h", Input: 200, Output: 900, CostUSD: 200*1e-6 + 900*5e-6},
	}
	if r, ok := LearnRates(few)["h"]; !ok || r.Out < 4.99e-6 || r.Out > 5.01e-6 {
		t.Fatalf("%+v %v", r, ok)
	}
}

func TestExploreMemoryDataset(t *testing.T) {
	e := newEnv(t)
	at := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	for _, ev := range []store.MemoryEvent{
		{At: at, Kind: "recall", Source: "hook", Event: "prompt", Repo: "api", Hits: 4, Chars: 400},
		{At: at, Kind: "recall", Source: "hook", Event: "prompt", Repo: "api", Hits: 0, Chars: 40},
		{At: at, Kind: "search", Source: "mcp", Event: "memory_search", Repo: "api", Hits: 3},
		{At: at, Kind: "record", Source: "mcp", Event: "record_fact", Repo: "api"},
	} {
		if err := e.st.AddMemoryEvent(ev); err != nil {
			t.Fatal(err)
		}
	}
	all := e.explore(t, Query{Dataset: "memory", Measures: []string{"events", "recalls", "searches", "records", "hits", "empty", "injected_tokens", "hit_rate", "saves_per_lookup"}})
	want := map[string]float64{"events": 4, "recalls": 2, "searches": 1, "records": 1, "hits": 7, "empty": 1, "injected_tokens": 110, "saves_per_lookup": 1}
	for k, v := range want {
		if all.Totals[k] != v {
			t.Errorf("%s = %v, want %v (%v)", k, all.Totals[k], v, all.Totals)
		}
	}
	if hr := all.Totals["hit_rate"]; hr < 66 || hr > 67 {
		t.Errorf("hit_rate = %v", hr)
	}
	by := e.explore(t, Query{Dataset: "memory", By: []string{"source"}, Measures: []string{"events"}})
	got := map[string]float64{}
	for _, g := range by.Groups {
		got[g.Keys["source"]] = g.Values["events"]
	}
	if got["hook"] != 2 || got["agent"] != 2 {
		t.Fatalf("by source %v", got)
	}
}

func TestExploreGitEventsByRepoAndDay(t *testing.T) {
	e := newEnv(t)
	start := day.Add(10 * time.Hour)
	next := start.Add(24 * time.Hour)
	if err := e.st.SaveSession(store.Session{ID: "sess1234", Name: "fix", Repo: "api", Tool: "claude", Status: "working", StartedAt: start, StateAt: start, Branch: "b"}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SaveCommits("sess1234", []store.SessionCommit{
		{SHA: "a", At: start, Additions: 10, Deletions: 4, Files: 2},
		{SHA: "b", At: next, Additions: 6, Deletions: 0, Files: 1},
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SavePR("sess1234", store.SessionPR{Number: 7, State: "MERGED", Author: "me", Additions: 16, Deletions: 4, CreatedAt: start, MergedAt: next},
		[]store.PRComment{{ID: "c1", Kind: "comment", At: start}, {ID: "c2", Kind: "review", At: next}, {ID: "c3", Kind: "inline", At: next}}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SaveTodo(store.Todo{ID: "i1", Repo: "api", Title: "bug", IssueNumber: 3, IssueState: "CLOSED", Done: true, CreatedAt: start, DoneAt: next}); err != nil {
		t.Fatal(err)
	}
	res := e.explore(t, Query{Dataset: "git", By: []string{"repo", "day"},
		Measures: []string{"commits", "net_lines", "prs_opened", "prs_merged", "comments", "reviews", "inline_comments", "issues_opened", "issues_closed"}})
	if len(res.Groups) != 2 {
		t.Fatalf("want one group per day: %+v", res.Groups)
	}
	d1, d2 := res.Groups[0].Values, res.Groups[1].Values
	if res.Groups[0].Keys["repo"] != "api" || d1["commits"] != 1 || d1["net_lines"] != 6 || d1["prs_opened"] != 1 || d1["comments"] != 1 || d1["issues_opened"] != 1 {
		t.Fatalf("day one %v", d1)
	}
	if d2["commits"] != 1 || d2["prs_merged"] != 1 || d2["reviews"] != 1 || d2["inline_comments"] != 1 || d2["comments"] != 1 || d2["issues_closed"] != 1 {
		t.Fatalf("day two %v", d2)
	}
}
