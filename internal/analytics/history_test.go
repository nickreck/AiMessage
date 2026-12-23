//go:build integration

package analytics

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/usage"
)

type env struct {
	st           *store.Store
	cfg          config.Config
	repo         string
	claude, grok string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	t.Setenv("GUILD_HOME", t.TempDir())
	st, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	repo = filepath.Join(repo, "api")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Repos = []config.Repo{{Name: "api", Path: repo}}
	return &env{st: st, cfg: cfg, repo: repo, claude: t.TempDir(), grok: t.TempDir()}
}

func (e *env) opts() ImportOptions {
	return ImportOptions{ClaudeDir: e.claude, GrokDir: e.grok, GitEmail: "me@example.com"}
}

func (e *env) writeTranscript(t *testing.T, name string, lines ...string) string {
	t.Helper()
	dir := filepath.Join(e.claude, "-proj")
	_ = os.MkdirAll(dir, 0o755)
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func appendTo(t *testing.T, p string, text string) {
	t.Helper()
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

func tline(typ, ts, cwd, branch, content string) string {
	return fmt.Sprintf(`{"type":%q,"timestamp":%q,"cwd":%q,"gitBranch":%q,"sessionId":"s1","message":{"content":%s}}`, typ, ts, cwd, branch, content)
}

var (
	day  = time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	wide = [2]time.Time{day.AddDate(0, 0, -1), day.AddDate(0, 0, 2)}
)

func (e *env) report(t *testing.T, opt Options) Report {
	t.Helper()
	rep, err := BuildOpts(e.st, e.cfg, wide[0], wide[1], usage.Table{}, opt)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestImportClaudeTranscriptIsIdempotentAndIncremental(t *testing.T) {
	e := newEnv(t)
	p := e.writeTranscript(t, "s1.jsonl",
		`{"type":"mode","mode":"normal"}`,
		tline("user", "2026-12-09T10:00:30Z", e.repo, "feat/x", `"build it"`),
		tline("assistant", "2026-12-09T10:00:40Z", e.repo, "feat/x", `[{"type":"text","text":"ok"}]`),
		tline("assistant", "2026-12-09T10:02:10Z", e.repo, "feat/x", `[{"type":"tool_use"}]`),
		tline("user", "2026-12-09T10:03:00Z", e.repo, "feat/x", `[{"type":"tool_result","content":"x"}]`),
		tline("user", "2026-12-09T10:30:00Z", "/elsewhere", "main", `"unrelated"`),
	)
	res, err := ImportHistory(e.st, e.cfg, e.opts())
	if err != nil || res.FilesImported != 1 {
		t.Fatalf("import %+v %v", res, err)
	}
	rep := e.report(t, Options{})
	// typed: 10:00. agent: 10:00-10:03 (pauses bridged). viewed: 10:01-10:10.
	if o := rep.Overview; o.TypedSec != 60 || o.AgentSec != 4*60 || o.ViewedSec != 10*60 || o.HistorySec != 11*60 {
		t.Fatalf("overview %+v", o)
	}
	if !rep.History || len(rep.Sessions) != 1 || !rep.Sessions[0].History || rep.Sessions[0].Branch != "feat/x" {
		t.Fatalf("sessions %+v", rep.Sessions)
	}
	if len(rep.Branches) != 1 || rep.Branches[0].Branch != "feat/x" || rep.Branches[0].TypedSec != 60 {
		t.Fatalf("branches %+v", rep.Branches)
	}

	// Unchanged file: nothing read. Re-importing never double counts.
	if res, _ = ImportHistory(e.st, e.cfg, e.opts()); res.FilesImported != 0 {
		t.Fatalf("second import %+v", res)
	}
	// Appended lines are read from the saved offset; a half-written line waits.
	appendTo(t, p, tline("user", "2026-12-09T11:00:00Z", e.repo, "feat/x", `"again"`)+"\n"+`{"type":"user","timest`)
	if res, _ = ImportHistory(e.st, e.cfg, e.opts()); res.FilesImported != 1 {
		t.Fatalf("third import %+v", res)
	}
	f, _, _ := e.st.HistoryFileState(p)
	info, _ := os.Stat(p)
	if f.Off >= info.Size() {
		t.Fatalf("partial line was consumed: off %d size %d", f.Off, info.Size())
	}
	if o := e.report(t, Options{}).Overview; o.TypedSec != 120 {
		t.Fatalf("after append %+v", o)
	}
	// Rewriting the whole file from scratch gives the same totals.
	if err := e.st.SetHistoryFileState(store.HistoryFile{Path: p}); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportHistory(e.st, e.cfg, e.opts()); err != nil {
		t.Fatal(err)
	}
	if o := e.report(t, Options{}).Overview; o.TypedSec != 120 || o.HistorySec != 22*60 {
		t.Fatalf("re-read %+v", o)
	}
}

func TestNoHistoryAndLiveMinutesWin(t *testing.T) {
	e := newEnv(t)
	e.writeTranscript(t, "s1.jsonl", tline("user", "2026-12-09T10:00:30Z", e.repo, "main", `"hi"`))
	if _, err := ImportHistory(e.st, e.cfg, e.opts()); err != nil {
		t.Fatal(err)
	}
	if o := e.report(t, Options{NoHistory: true}).Overview; o.TypedSec != 0 {
		t.Fatalf("no_history still counted %+v", o)
	}
	if rep := e.report(t, Options{NoHistory: true}); rep.History {
		t.Fatal("history flag")
	}
	// The live log saw the same minute in the same repo: history steps aside
	// for that minute but still adds the minutes the live log missed.
	bucket := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC).Unix() / 60
	if err := e.st.AddActivity(store.Activity{Bucket: bucket, SessionID: "live", Repo: "api", Tool: "claude", TypedSec: 5}); err != nil {
		t.Fatal(err)
	}
	o := e.report(t, Options{}).Overview
	if o.TypedSec != 5 || o.ViewedSec != 10*60 {
		t.Fatalf("live minute replaced: %+v", o)
	}
}

func TestBranchPRHoursWeekdaysAndIdle(t *testing.T) {
	e := newEnv(t)
	sess := store.Session{ID: "live", Name: "n", Repo: "api", Branch: "feat/pr", Tool: "claude", Status: "finished",
		StartedAt: day, StateAt: day, PRNumber: 7, PRURL: "https://x/pull/7", PRHead: "feat/pr"}
	if err := e.st.SaveSession(sess); err != nil {
		t.Fatal(err)
	}
	for _, m := range []int{10 * 60, 10*60 + 4} { // two active minutes, 3 idle between
		if err := e.st.AddActivity(store.Activity{Bucket: day.Unix()/60 + int64(m), SessionID: "live", Repo: "api", Tool: "claude", TypedSec: 30, AgentSec: 60}); err != nil {
			t.Fatal(err)
		}
	}
	rep := e.report(t, Options{})
	if len(rep.Hours) != 24 || len(rep.Weekdays) != 7 {
		t.Fatalf("shape %d %d", len(rep.Hours), len(rep.Weekdays))
	}
	if h := rep.Hours[10]; h.Hour != 10 || h.TypedSec != 60 || h.AgentSec != 120 {
		t.Fatalf("hour %+v", h)
	}
	if w := rep.Weekdays[time.Wednesday]; w.Name != "Wednesday" || w.AgentSec != 120 {
		t.Fatalf("weekday %+v", w)
	}
	if len(rep.Branches) != 1 || rep.Branches[0].Branch != "feat/pr" || rep.Branches[0].AgentSec != 120 {
		t.Fatalf("branches %+v", rep.Branches)
	}
	if len(rep.PullRequests) != 1 || rep.PullRequests[0].Number != 7 || rep.PullRequests[0].URL == "" {
		t.Fatalf("prs %+v", rep.PullRequests)
	}
	if rep.Sessions[0].PRNumber != 7 || rep.IdleMin != 5 {
		t.Fatalf("session %+v idle %d", rep.Sessions[0], rep.IdleMin)
	}
	// 3 idle minutes between the two active ones: bridged at 5, not at 2.
	if !strings.Contains(rep.HoursCSV, "api,0:05:00") {
		t.Fatalf("default idle csv %q", rep.HoursCSV)
	}
	two := 2
	rep = e.report(t, Options{IdleMin: &two})
	if rep.IdleMin != 2 || !strings.Contains(rep.HoursCSV, "api,0:02:00") {
		t.Fatalf("idle 2: %d %q", rep.IdleMin, rep.HoursCSV)
	}
}

func TestImportGrokPrompts(t *testing.T) {
	e := newEnv(t)
	dir := filepath.Join(e.grok, url.PathEscape(e.repo))
	_ = os.MkdirAll(dir, 0o755)
	line := `{"timestamp":"2026-12-09T10:00:10.5Z","session_id":"g1","prompt":"x","is_bash":false}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "prompt_history.jsonl"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportHistory(e.st, e.cfg, e.opts()); err != nil {
		t.Fatal(err)
	}
	rep := e.report(t, Options{})
	if rep.Overview.TypedSec != 60 || len(rep.Sessions) != 1 || rep.Sessions[0].Tool != "grok" {
		t.Fatalf("grok %+v %+v", rep.Overview, rep.Sessions)
	}
}

func git(t *testing.T, dir string, env []string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func commit(t *testing.T, dir, email, when, file string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(file), 0o644); err != nil {
		t.Fatal(err)
	}
	env := []string{"GIT_AUTHOR_DATE=" + when, "GIT_COMMITTER_DATE=" + when,
		"GIT_AUTHOR_NAME=n", "GIT_COMMITTER_NAME=n", "GIT_AUTHOR_EMAIL=" + email, "GIT_COMMITTER_EMAIL=" + email}
	git(t, dir, env, "add", file)
	git(t, dir, env, "commit", "-q", "-m", file)
}

func TestImportGitCommitsByAuthorAndAgentSuppression(t *testing.T) {
	e := newEnv(t)
	git(t, e.repo, nil, "init", "-q", "-b", "main")
	commit(t, e.repo, "me@example.com", "2026-12-09T09:00:00Z", "a")
	commit(t, e.repo, "other@example.com", "2026-12-09T09:10:00Z", "b")
	git(t, e.repo, nil, "checkout", "-q", "-b", "feat/z")
	commit(t, e.repo, "ME@example.com", "2026-12-09T14:00:00Z", "c") // agent works near this one
	commit(t, e.repo, "me@example.com", "2026-12-09T14:00:20Z", "d") // same minute: one row
	res, err := ImportHistory(e.st, e.cfg, e.opts())
	if err != nil || res.Commits != 3 {
		t.Fatalf("import %+v %v", res, err)
	}
	e.writeTranscript(t, "s1.jsonl",
		tline("user", "2026-12-09T13:55:00Z", e.repo, "feat/z", `"go"`),
		tline("assistant", "2026-12-09T13:58:00Z", e.repo, "feat/z", `[]`))
	if _, err := ImportHistory(e.st, e.cfg, e.opts()); err != nil {
		t.Fatal(err)
	}
	rep := e.report(t, Options{})
	// 09:00 commit stands (60s typed); the 14:00 commit is within 10 minutes
	// of the agent's last line and is dropped; the other author is ignored.
	var gitBranchTyped int
	for _, b := range rep.Branches {
		if b.Branch == "main" {
			gitBranchTyped = b.TypedSec
		}
	}
	if gitBranchTyped != 60 {
		t.Fatalf("branches %+v", rep.Branches)
	}
	for _, b := range rep.Branches {
		if b.Branch == "feat/z" && b.TypedSec != 60 { // only the transcript's prompt
			t.Fatalf("agent commit counted: %+v", b)
		}
	}
	for _, s := range rep.Sessions {
		if s.Tool == "git" {
			t.Fatalf("commits listed as a session: %+v", s)
		}
	}
	// Incremental: a later commit is picked up, earlier ones are not doubled.
	commit(t, e.repo, "me@example.com", "2026-12-10T09:00:00Z", "e")
	if res, _ = ImportHistory(e.st, e.cfg, e.opts()); res.Commits < 1 {
		t.Fatalf("incremental %+v", res)
	}
	if got := e.report(t, Options{}).Overview.TypedSec; got != 60+60+60 { // 09:00, prompt, 12-10 09:00
		t.Fatalf("typed %d", got)
	}
}

func TestRemovedRepoHistoryIsPruned(t *testing.T) {
	e := newEnv(t)
	e.writeTranscript(t, "s1.jsonl", tline("user", "2026-12-09T10:00:30Z", e.repo, "main", `"hi"`))
	if _, err := ImportHistory(e.st, e.cfg, e.opts()); err != nil {
		t.Fatal(err)
	}
	e.cfg.Repos = nil
	res, err := ImportHistory(e.st, e.cfg, e.opts())
	if err != nil || res.Pruned == 0 {
		t.Fatalf("prune %+v %v", res, err)
	}
	if o := e.report(t, Options{}).Overview; o.TypedSec != 0 {
		t.Fatalf("removed repo still counted %+v", o)
	}
	// Re-adding the repo reads the skipped transcript again.
	e.cfg.Repos = []config.Repo{{Name: "api", Path: e.repo}}
	if _, err := ImportHistory(e.st, e.cfg, e.opts()); err != nil {
		t.Fatal(err)
	}
	if o := e.report(t, Options{}).Overview; o.TypedSec != 60 {
		t.Fatalf("re-added %+v", o)
	}
}

func TestWorktreeCwdBelongsToRepo(t *testing.T) {
	e := newEnv(t)
	wt := filepath.Join(os.Getenv("GUILD_HOME"), "worktrees", "api", "abc123")
	_ = os.MkdirAll(wt, 0o755)
	e.writeTranscript(t, "w.jsonl", tline("user", "2026-12-09T10:00:30Z", wt, "feat/w", `"hi"`))
	if _, err := ImportHistory(e.st, e.cfg, e.opts()); err != nil {
		t.Fatal(err)
	}
	if rep := e.report(t, Options{}); rep.Overview.TypedSec != 60 || rep.Repos[0].Repo != "api" {
		t.Fatalf("worktree %+v", rep.Repos)
	}
}

func TestWorkInsideMeetingIsCountedOnce(t *testing.T) {
	e := newEnv(t)
	at := func(h, m int) int64 { return time.Date(2026, 12, 9, h, m, 0, 0, time.UTC).Unix() / 60 }
	for _, b := range []int64{at(10, 5), at(11, 0)} {
		if err := e.st.AddActivity(store.Activity{Bucket: b, SessionID: "s", Repo: "api", Tool: "claude", TypedSec: 40, AgentSec: 20}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.st.SaveMeeting(store.Meeting{ID: "m", Title: "sync", Repo: "api",
		Start: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC), End: time.Date(2026, 12, 9, 10, 30, 30, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}
	rep := e.report(t, Options{IdleMin: new(int)})
	o := rep.Overview
	// The meeting takes exactly its 30m30s; the 10:05 minute of work is overlap.
	if o.MeetSec != 1830 || o.OverlapSec != 40 || o.TypedSec != 80 || o.AgentSec != 40 {
		t.Fatalf("overview %+v", o)
	}
	if rep.Repos[0].OverlapSec != 40 {
		t.Fatalf("repo %+v", rep.Repos[0])
	}
	// Hours: the meeting plus only the work outside it (11:00).
	if !strings.Contains(rep.HoursCSV, "api,0:31:10") {
		t.Fatalf("csv %q", rep.HoursCSV)
	}
}

func TestPromptAndToolCallCountsAndDayHistory(t *testing.T) {
	e := newEnv(t)
	tool := `[{"type":"tool_use","name":"Bash"},{"type":"tool_use","name":"Read"}]`
	e.writeTranscript(t, "s1.jsonl",
		tline("user", "2026-12-09T10:00:30Z", e.repo, "main", `"go"`),
		tline("assistant", "2026-12-09T10:00:40Z", e.repo, "main", tool),
		tline("assistant", "2026-12-09T10:01:10Z", e.repo, "main", tool),
		tline("user", "2026-12-09T10:02:00Z", e.repo, "main", `"more"`),
	)
	if _, err := ImportHistory(e.st, e.cfg, e.opts()); err != nil {
		t.Fatal(err)
	}
	rep := e.report(t, Options{})
	if o := rep.Overview; o.Prompts != 2 || o.ToolCalls != 4 {
		t.Fatalf("overview %+v", o)
	}
	if s := rep.Sessions[0]; s.Prompts != 2 || s.ToolCalls != 4 || !s.History {
		t.Fatalf("session %+v", s)
	}
	if a := rep.Agents[0]; a.Tool != "claude" || a.Prompts != 2 || a.ToolCalls != 4 {
		t.Fatalf("agent %+v", a)
	}
	if rep.Time[0].HistorySec == 0 || rep.Time[0].HistorySec != rep.Overview.HistorySec {
		t.Fatalf("day %+v", rep.Time[0])
	}
	if o := e.report(t, Options{NoHistory: true}).Overview; o.Prompts != 0 || o.ToolCalls != 0 {
		t.Fatalf("no_history counts %+v", o)
	}

	// The same transcript belongs to a session guild ran: its live minutes
	// win the time, and the counts land on that session.
	sess := store.Session{ID: "live", Name: "n", Repo: "api", Tool: "claude", Status: "finished", ProviderSession: "s1", StartedAt: day, StateAt: day}
	if err := e.st.SaveSession(sess); err != nil {
		t.Fatal(err)
	}
	b := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC).Unix() / 60
	if err := e.st.AddActivity(store.Activity{Bucket: b, SessionID: "live", Repo: "api", Tool: "claude", TypedSec: 5}); err != nil {
		t.Fatal(err)
	}
	rep = e.report(t, Options{})
	var live *SessionStat
	for i := range rep.Sessions {
		if rep.Sessions[i].SessionID == "live" {
			live = &rep.Sessions[i]
		}
		if strings.HasPrefix(rep.Sessions[i].SessionID, "claude:") {
			t.Fatalf("transcript of a live session listed separately: %+v", rep.Sessions)
		}
	}
	if live == nil || live.Prompts != 2 || live.ToolCalls != 4 || live.History {
		t.Fatalf("live %+v", live)
	}
}

func TestOutOfOfficeAndCategories(t *testing.T) {
	e := newEnv(t)
	e.cfg.TimesheetCategories = map[string]string{"api": "Pricing (1006802)"}
	at := func(h, m int) time.Time { return time.Date(2026, 12, 9, h, m, 0, 0, time.UTC) }
	// Two minutes of work, one of them inside the out-of-office block.
	for _, b := range []time.Time{at(9, 30), at(10, 10)} {
		if err := e.st.AddActivity(store.Activity{Bucket: b.Unix() / 60, SessionID: "s", Repo: "api", Tool: "claude", TypedSec: 60}); err != nil {
			t.Fatal(err)
		}
	}
	save := func(m store.Meeting) {
		t.Helper()
		if err := e.st.SaveMeeting(m); err != nil {
			t.Fatal(err)
		}
	}
	save(store.Meeting{ID: "o", Title: "pto", Kind: "ooo", Start: at(10, 0), End: at(11, 0)})
	// A meeting inside the out-of-office block is a meeting, not out of office.
	save(store.Meeting{ID: "m1", Title: "review", Category: "Reviews", Start: at(10, 30), End: at(10, 40)})
	save(store.Meeting{ID: "m2", Title: "chat", Start: at(14, 0), End: at(14, 10)})
	rep := e.report(t, Options{IdleMin: new(int)})
	o := rep.Overview
	// 60m block - 10m meeting - 1m worked = 49m out of office.
	if o.OOOSec != 49*60 || o.WorkedOOOSec != 60 || o.MeetSec != 20*60 {
		t.Fatalf("overview %+v", o)
	}
	byName := map[string]CategoryStat{}
	for _, c := range rep.Categories {
		byName[c.Category] = c
	}
	if c := byName["Pricing (1006802)"]; c.WorkSec != 120 || c.TotalSec != 120 {
		t.Fatalf("repo category %+v", byName)
	}
	if c := byName["Reviews"]; c.MeetingSec != 600 {
		t.Fatalf("meeting category %+v", byName)
	}
	if c := byName[NoCategory]; c.MeetingSec != 600 {
		t.Fatalf("no-category %+v", byName)
	}
	if c := byName[OOOCategory]; c.OOOSec != 49*60 {
		t.Fatalf("ooo category %+v", byName)
	}
	if rep.Categories[0].Category != OOOCategory {
		t.Fatalf("largest first: %+v", rep.Categories)
	}
	if !strings.Contains(rep.HoursCSV, "(out of office),0:49:00") {
		t.Fatalf("csv %q", rep.HoursCSV)
	}
	if rep.Time[0].OOOSec != 49*60 {
		t.Fatalf("day %+v", rep.Time[0])
	}
	// A repo filter leaves out-of-office out.
	if only := e.report(t, Options{Repo: "api"}); only.Overview.OOOSec != 0 {
		t.Fatalf("filtered %+v", only.Overview)
	}
}

func TestPullRequestsWithoutTimeAppearWhenDatedInWindow(t *testing.T) {
	e := newEnv(t)
	// "quiet" has a PR merged in the window but no activity: it must still show.
	// "live" has activity on PR 9 and a recorded row for it: both must merge.
	// PR 7 was merged two months ago and has no time: it must stay out.
	for _, s := range []store.Session{
		{ID: "quiet", Name: "q", Repo: "api", Tool: "claude", Status: "finished", StartedAt: day, StateAt: day},
		{ID: "live", Name: "l", Repo: "api", Branch: "feat/timed", Tool: "claude", Status: "finished", StartedAt: day, StateAt: day, PRNumber: 9},
	} {
		if err := e.st.SaveSession(s); err != nil {
			t.Fatal(err)
		}
	}
	merged := store.SessionPR{Number: 42, URL: "https://x/pull/42", Title: "Add cache", State: "MERGED", CI: "passing",
		Review: "APPROVED", Additions: 120, Deletions: 30, ChangedFiles: 4, CommitCount: 3, Author: "nick",
		Head: "feat/cache", CreatedAt: day.Add(-time.Hour), MergedAt: day.Add(3 * time.Hour)}
	timed := store.SessionPR{Number: 9, Title: "Timed", State: "OPEN", Additions: 5}
	old := store.SessionPR{Number: 7, Title: "Old change", State: "MERGED", Additions: 1,
		CreatedAt: day.AddDate(0, -2, 0), MergedAt: day.AddDate(0, -2, 1)}
	for _, p := range []struct {
		session string
		pr      store.SessionPR
		updated time.Time
	}{
		{"quiet", merged, day.Add(3 * time.Hour)},
		{"live", timed, day.AddDate(0, -2, 0)},
		{"quiet", old, day.AddDate(0, -2, 1)},
	} {
		if err := e.st.SavePR(p.session, p.pr, nil); err != nil {
			t.Fatal(err)
		}
		// SavePR stamps updated_at with the wall clock; pin it so the window is deterministic.
		if _, err := e.st.DB.Exec(`UPDATE session_prs SET updated_at = ? WHERE session_id = ? AND number = ?`,
			p.updated.Unix(), p.session, p.pr.Number); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range []int{10 * 60} {
		if err := e.st.AddActivity(store.Activity{Bucket: day.Unix()/60 + int64(m), SessionID: "live", Repo: "api", Tool: "claude", TypedSec: 30, AgentSec: 60}); err != nil {
			t.Fatal(err)
		}
	}
	rep := e.report(t, Options{})
	if len(rep.PullRequests) != 2 {
		t.Fatalf("want PRs 42 and 9 only, got %+v", rep.PullRequests)
	}
	got := rep.PullRequests[0]
	if got.Number != 42 || got.Title != "Add cache" || got.State != "MERGED" || got.Review != "APPROVED" ||
		got.Additions != 120 || got.Deletions != 30 || got.ChangedFiles != 4 || got.Commits != 3 ||
		got.Author != "nick" || got.Branch != "feat/cache" || got.URL == "" || got.MergedAt.IsZero() || got.TypedSec != 0 {
		t.Fatalf("merged PR %+v", got)
	}
	if got := rep.PullRequests[1]; got.Number != 9 || got.Title != "Timed" || got.AgentSec != 60 || got.TypedSec != 30 {
		t.Fatalf("timed PR %+v", got)
	}
	// The window check is on the report window only: PR 7 must not appear.
	for _, p := range rep.PullRequests {
		if p.Number == 7 {
			t.Fatalf("PR outside the window appeared: %+v", p)
		}
	}
}
