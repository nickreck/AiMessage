package analytics

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/gitx"
	"github.com/nickreck/aimessage/internal/paths"
	"github.com/nickreck/aimessage/internal/store"
)

const (
	// readMinutes is how long after a prompt the answer counts as being read.
	readMinutes = 10
	// agentGapMin bridges pauses between agent lines inside one turn.
	agentGapMin = 3
	// gitNearMin is how close an agent's work must be for a commit to be
	// treated as the agent's rather than yours.
	gitNearMin = 10
)

// ImportOptions locates the history sources. Empty fields use the defaults.
type ImportOptions struct {
	ClaudeDir string // default ~/.claude/projects
	GrokDir   string // default ~/.grok/sessions
	GitEmail  string // default: each repo's user.email
	NoGit     bool
}

// ImportResult is the body of POST /v1/analytics/import.
type ImportResult struct {
	FilesScanned  int `json:"files_scanned"`
	FilesImported int `json:"files_imported"`
	Minutes       int `json:"minutes"`
	Commits       int `json:"commits"`
	Pruned        int `json:"pruned"`
}

var importMu sync.Mutex

// ImportHistory reads Claude Code transcripts, grok prompt logs and git
// commits for the known repos and stores them as history minutes. It is
// idempotent and incremental: a file is only read from where the last run
// stopped, and a minute stored twice is not counted twice. Only the time,
// folder, branch and session of each line are read, never what it says.
func ImportHistory(st *store.Store, cfg config.Config, opt ImportOptions) (ImportResult, error) {
	importMu.Lock()
	defer importMu.Unlock()
	var res ImportResult
	names := make([]string, 0, len(cfg.Repos))
	for _, r := range cfg.Repos {
		names = append(names, r.Name)
	}
	n, err := st.PruneHistory(names)
	if err != nil {
		return res, err
	}
	if err := st.PruneFacts(names); err != nil {
		return res, err
	}
	res.Pruned = int(n)
	if opt.ClaudeDir == "" || opt.GrokDir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			if opt.ClaudeDir == "" {
				opt.ClaudeDir = filepath.Join(home, ".claude", "projects")
			}
			if opt.GrokDir == "" {
				opt.GrokDir = filepath.Join(home, ".grok", "sessions")
			}
		}
	}
	imp := &importer{st: st, repos: newRepoIndex(cfg), sig: repoSig(cfg), res: &res}
	claude, _ := filepath.Glob(filepath.Join(opt.ClaudeDir, "*", "*.jsonl"))
	// Sub-agents the session started keep their own transcripts.
	sub, _ := filepath.Glob(filepath.Join(opt.ClaudeDir, "*", "*", "subagents", "*.jsonl"))
	claude = append(claude, sub...)
	for _, p := range claude {
		if err := imp.file(p, imp.claudeLines); err != nil {
			return res, err
		}
	}
	grok, _ := filepath.Glob(filepath.Join(opt.GrokDir, "*", "prompt_history.jsonl"))
	for _, p := range grok {
		if err := imp.file(p, imp.grokLines); err != nil {
			return res, err
		}
	}
	if !opt.NoGit {
		for _, r := range cfg.Repos {
			if err := imp.git(r, opt.GitEmail); err != nil {
				return res, err
			}
		}
	}
	return res, nil
}

type importer struct {
	st    *store.Store
	repos *repoIndex
	sig   string
	res   *ImportResult
	// facts is what the last parse found beyond time; file stores it.
	facts []store.Fact
	snaps []store.CostSnapshot
}

// parser reads one file's unread bytes into history rows.
type parser func(path string, r io.Reader) ([]store.HistoryRow, int64, error)

// file feeds the unread part of path to parse and records progress.
func (i *importer) file(path string, parse parser) error {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return nil
	}
	i.res.FilesScanned++
	prev, ok, err := i.st.HistoryFileState(path)
	if err != nil {
		return err
	}
	if ok && prev.Sig == i.sig && prev.Size == info.Size() && prev.MTime == info.ModTime().UnixNano() {
		return nil
	}
	var off int64
	if ok && prev.Sig == i.sig && prev.Off <= info.Size() {
		off = prev.Off
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return err
	}
	i.facts, i.snaps = nil, nil
	if off == 0 {
		// A read from the start has no message carried over from a previous one.
		_ = i.st.KVSet("facts:lastmsg:"+path, "")
	}
	rows, used, err := parse(path, f)
	if err != nil {
		return err
	}
	if err := i.st.PutHistory(rows); err != nil {
		return err
	}
	if off == 0 || len(i.facts) > 0 {
		if err := i.st.AddFacts(path, off == 0, i.facts); err != nil {
			return err
		}
	}
	if len(i.snaps) > 0 {
		if err := i.st.PutCostSnapshots(i.snaps); err != nil {
			return err
		}
	}
	i.facts, i.snaps = nil, nil
	i.res.FilesImported++
	i.res.Minutes += len(rows)
	return i.st.SetHistoryFileState(store.HistoryFile{
		Path: path, Size: info.Size(), MTime: info.ModTime().UnixNano(), Off: off + used, Sig: i.sig,
	})
}

// eachLine calls fn for every complete line and returns the bytes consumed. A
// trailing line without a newline is left for the next run.
func eachLine(r io.Reader, fn func([]byte)) (int64, error) {
	br := bufio.NewReaderSize(r, 256<<10)
	var used int64
	for {
		b, err := br.ReadBytes('\n')
		if err != nil {
			if err == io.EOF {
				return used, nil
			}
			return used, err
		}
		used += int64(len(b))
		if b = bytes.TrimSpace(b); len(b) > 0 {
			fn(b)
		}
	}
}

// turns accumulates minutes for one source. A prompt is typing, the
// following readMinutes are reading, and agent lines are agent time with short
// pauses bridged. Every counter is a flat 60 seconds per minute because the
// sources have no finer clock.
type turns struct {
	source, tool string
	rows         map[minuteKey]*store.HistoryRow
	prompt       map[string]promptAt
	lastAgent    map[string]int64
}

type minuteKey struct {
	bucket  int64
	session string
}

type promptAt struct {
	min          int64
	repo, branch string
}

func newTurns(source, tool string) *turns {
	return &turns{source: source, tool: tool, rows: map[minuteKey]*store.HistoryRow{},
		prompt: map[string]promptAt{}, lastAgent: map[string]int64{}}
}

func (t *turns) row(min int64, session, repo, branch string) *store.HistoryRow {
	k := minuteKey{min, session}
	r := t.rows[k]
	if r == nil {
		r = &store.HistoryRow{Bucket: min, Source: t.source, SessionID: session, Tool: t.tool}
		t.rows[k] = r
	}
	r.Repo = repo
	if branch != "" {
		r.Branch = branch
	}
	return r
}

// viewUntil credits reading for the minutes after the session's last prompt,
// stopping before limit.
func (t *turns) viewUntil(session string, limit int64) {
	p, ok := t.prompt[session]
	if !ok {
		return
	}
	for m := p.min + 1; m <= p.min+readMinutes && m < limit; m++ {
		t.row(m, session, p.repo, p.branch).ViewedSec = 60
	}
}

func (t *turns) typed(min int64, session, repo, branch string) {
	t.viewUntil(session, min)
	r := t.row(min, session, repo, branch)
	r.TypedSec = 60
	r.Prompts++
	t.prompt[session] = promptAt{min, repo, branch}
	t.lastAgent[session] = min
}

func (t *turns) agent(min int64, session, repo, branch string, toolCalls int) {
	if last, ok := t.lastAgent[session]; ok && min > last+1 && min-last-1 <= agentGapMin {
		for m := last + 1; m < min; m++ {
			t.row(m, session, repo, branch).AgentSec = 60
		}
	}
	r := t.row(min, session, repo, branch)
	r.AgentSec = 60
	r.ToolCalls += toolCalls
	if min > t.lastAgent[session] {
		t.lastAgent[session] = min
	}
}

func (t *turns) finish() []store.HistoryRow {
	for s := range t.prompt {
		t.viewUntil(s, 1<<62)
	}
	out := make([]store.HistoryRow, 0, len(t.rows))
	for _, r := range t.rows {
		out = append(out, *r)
	}
	return out
}

// transcriptLine is the part of a Claude Code JSONL line that is read.
type transcriptLine struct {
	Type        string `json:"type"`
	Timestamp   string `json:"timestamp"`
	CWD         string `json:"cwd"`
	GitBranch   string `json:"gitBranch"`
	SessionID   string `json:"sessionId"`
	IsSidechain bool   `json:"isSidechain"`
	IsMeta      bool   `json:"isMeta"`
	Origin      *struct {
		Kind string `json:"kind"`
	} `json:"origin"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

// humanPrompt reports whether a user line is something the person typed,
// rather than a tool result or a system-injected message.
func (l *transcriptLine) humanPrompt() bool {
	if l.Type != "user" || l.IsSidechain || l.IsMeta {
		return false
	}
	if l.Origin != nil && l.Origin.Kind != "" && l.Origin.Kind != "human" {
		return false
	}
	c := bytes.TrimSpace(l.Message.Content)
	switch {
	case len(c) == 0:
		return false
	case c[0] == '"':
		return len(c) > 2
	case c[0] == '[':
		return !bytes.Contains(c, []byte(`"tool_result"`))
	}
	return false
}

func (i *importer) claudeLines(path string, r io.Reader) ([]store.HistoryRow, int64, error) {
	t := newTurns("claude", "claude")
	lastKey := "facts:lastmsg:" + path
	last, _, _ := i.st.KVGet(lastKey)
	acc := newFactAcc(last)
	used, err := eachLine(r, func(b []byte) {
		if bytes.Contains(b, []byte(`"type":"cost-state"`)) {
			var cs costState
			if json.Unmarshal(b, &cs) == nil {
				i.snaps = append(i.snaps, cs.snapshots()...)
			}
			return
		}
		var rl richLine
		if json.Unmarshal(b, &rl) == nil && rl.SessionID != "" && rl.CWD != "" {
			if repo, ok := i.repos.resolve(rl.CWD); ok {
				var tl transcriptLine
				_ = json.Unmarshal(b, &tl)
				acc.add(&rl, repo, tl.humanPrompt())
			}
		}
		var l transcriptLine
		if json.Unmarshal(b, &l) != nil || (l.Type != "user" && l.Type != "assistant") || l.SessionID == "" {
			return
		}
		ts, err := time.Parse(time.RFC3339Nano, l.Timestamp)
		if err != nil {
			return
		}
		repo, ok := i.repos.resolve(l.CWD)
		if !ok {
			return
		}
		session, min := "claude:"+l.SessionID, ts.Unix()/60
		if l.humanPrompt() {
			t.typed(min, session, repo, l.GitBranch)
		} else {
			t.agent(min, session, repo, l.GitBranch, bytes.Count(l.Message.Content, []byte(`"type":"tool_use"`)))
		}
	})
	i.facts = acc.out()
	if acc.lastMsg != "" {
		_ = i.st.KVSet(lastKey, acc.lastMsg)
	}
	return t.finish(), used, err
}

// grokLines reads grok's per-folder prompt log. The folder name is the
// URL-escaped working directory.
func (i *importer) grokLines(path string, r io.Reader) ([]store.HistoryRow, int64, error) {
	cwd, err := url.PathUnescape(filepath.Base(filepath.Dir(path)))
	if err != nil {
		return nil, 0, nil
	}
	repo, ok := i.repos.resolve(cwd)
	if !ok {
		return nil, 0, nil
	}
	t := newTurns("grok", "grok")
	used, err := eachLine(r, func(b []byte) {
		var l struct {
			Timestamp string `json:"timestamp"`
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal(b, &l) != nil || l.SessionID == "" {
			return
		}
		if ts, err := time.Parse(time.RFC3339Nano, l.Timestamp); err == nil {
			t.typed(ts.Unix()/60, "grok:"+l.SessionID, repo, "")
		}
	})
	return t.finish(), used, err
}

// git imports the user's commits for one repo, every branch and worktree
// included. A commit is one minute of typing; whether an agent made it is
// decided when the report is built.
func (i *importer) git(r config.Repo, email string) error {
	if !gitx.IsRepo(r.Path) {
		return nil
	}
	if email == "" {
		email, _ = gitx.Run(r.Path, "config", "user.email")
	}
	if email == "" {
		return nil
	}
	key := "git:" + r.Path
	prev, _, err := i.st.HistoryFileState(key)
	if err != nil {
		return err
	}
	args := []string{"log", "--all", "--source", "--format=%ct%x09%ae%x09%S"}
	if prev.Sig == i.sig && prev.Off > 0 {
		args = append(args, "--since="+time.Unix(prev.Off, 0).UTC().Format(time.RFC3339))
	}
	out, err := gitx.Run(r.Path, args...)
	if err != nil {
		return nil // an empty or unreadable repo has no history to add
	}
	newest := prev.Off
	var rows []store.HistoryRow
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, "\t", 3)
		if len(f) < 3 || !strings.EqualFold(f[1], email) {
			continue
		}
		ct, err := strconv.ParseInt(f[0], 10, 64)
		if err != nil {
			continue
		}
		branch, pr := refBranch(f[2])
		if branch == "" && pr == 0 {
			continue
		}
		rows = append(rows, store.HistoryRow{
			Bucket: ct / 60, Source: "git", SessionID: "git:" + r.Name, Repo: r.Name,
			Branch: branch, PR: pr, Tool: "git", TypedSec: 60,
		})
		newest = max(newest, ct)
	}
	// Several commits in one minute collapse to one row (the key is the minute).
	if err := i.st.PutHistory(rows); err != nil {
		return err
	}
	i.res.Commits += len(rows)
	return i.st.SetHistoryFileState(store.HistoryFile{Path: key, Off: newest, Sig: i.sig})
}

// refBranch names the branch a commit was reached from. refs/pull/N/head and
// refs/pull/N/merge give a pull request number instead.
func refBranch(ref string) (string, int) {
	switch {
	case strings.HasPrefix(ref, "refs/pull/"):
		n, _, _ := strings.Cut(strings.TrimPrefix(ref, "refs/pull/"), "/")
		pr, _ := strconv.Atoi(n)
		return "", pr
	case strings.HasPrefix(ref, "refs/heads/"):
		return strings.TrimPrefix(ref, "refs/heads/"), 0
	case strings.HasPrefix(ref, "refs/remotes/"):
		b := strings.TrimPrefix(ref, "refs/remotes/")
		if _, rest, ok := strings.Cut(b, "/"); ok && rest != "HEAD" {
			return rest, 0
		}
	}
	return "", 0
}

// repoSig changes when the set of known repos does, which forces a re-read
// of files that were skipped for belonging to no repo.
func repoSig(cfg config.Config) string {
	h := fnv.New64a()
	for _, r := range cfg.Repos {
		fmt.Fprintf(h, "%s\x00%s\x00", r.Name, r.Path)
	}
	return "v4:" + strconv.FormatUint(h.Sum64(), 16) // v4 added the fact table and sub-agent transcripts
}

// repoIndex maps a working directory to a known repo, counting each repo's
// linked worktrees and aimessage's own worktree folder as that repo.
type repoIndex struct {
	roots []rootRepo // longest path first
	cache map[string]string
}

type rootRepo struct{ path, name string }

func newRepoIndex(cfg config.Config) *repoIndex {
	x := &repoIndex{cache: map[string]string{}}
	wt := paths.Worktrees()
	for _, r := range cfg.Repos {
		x.roots = append(x.roots, rootRepo{clean(r.Path), r.Name})
		x.roots = append(x.roots, rootRepo{filepath.Join(clean(wt), gitx.Slug(r.Name)), r.Name})
		x.roots = append(x.roots, rootRepo{filepath.Join(clean(wt), r.Name), r.Name})
		if list, err := gitx.ListWorktrees(r.Path); err == nil {
			for _, p := range list {
				x.roots = append(x.roots, rootRepo{clean(p), r.Name})
			}
		}
	}
	sort.SliceStable(x.roots, func(a, b int) bool { return len(x.roots[a].path) > len(x.roots[b].path) })
	return x
}

// clean resolves symlinks when it can so /var and /private/var agree.
func clean(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return filepath.Clean(p)
}

func (x *repoIndex) resolve(cwd string) (string, bool) {
	if cwd == "" {
		return "", false
	}
	if n, ok := x.cache[cwd]; ok {
		return n, n != ""
	}
	c := clean(cwd)
	name := ""
	for _, r := range x.roots {
		if c == r.path || strings.HasPrefix(c, r.path+string(filepath.Separator)) {
			name = r.name
			break
		}
	}
	x.cache[cwd] = name
	return name, name != ""
}
