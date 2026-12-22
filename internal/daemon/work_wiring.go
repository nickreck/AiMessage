package daemon

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/naming"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// workEvery is how often the orchestrator reconciles every open work item: the correctness path.
// Events and API calls only make it prompt.
const workEvery = 5 * time.Second

// workTokens holds the per-session token a work session's MCP server presents to the daemon. It is
// kept in memory and in state/work-token-<session> (mode 0600), so a daemon restart keeps the
// tokens of sessions that are restored.
type workTokens struct {
	mu sync.Mutex
	m  map[string]string
}

func tokenPath(session string) string {
	return filepath.Join(paths.StateDir(), "work-token-"+session)
}

// token returns the session's token, making and saving one the first time.
func (t *workTokens) token(session string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[string]string{}
	}
	if tok := t.m[session]; tok != "" {
		return tok, nil
	}
	if raw, err := os.ReadFile(tokenPath(session)); err == nil && len(strings.TrimSpace(string(raw))) >= 32 {
		t.m[session] = strings.TrimSpace(string(raw))
		return t.m[session], nil
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(buf)
	if err := os.MkdirAll(paths.StateDir(), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(tokenPath(session), []byte(tok+"\n"), 0o600); err != nil {
		return "", err
	}
	t.m[session] = tok
	return tok, nil
}

// valid reports whether tok is the session's token. A session with no token never matches.
func (t *workTokens) valid(session, tok string) bool {
	if session == "" || tok == "" {
		return false
	}
	t.mu.Lock()
	want := t.m[session]
	if want == "" { // this daemon has not seen the session yet: its token may be on disk
		if raw, err := os.ReadFile(tokenPath(session)); err == nil {
			want = strings.TrimSpace(string(raw))
		}
	}
	t.mu.Unlock()
	if want == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(want), []byte(tok)) == 1
}

// forget drops a session's token (the work ended).
func (t *workTokens) forget(session string) {
	t.mu.Lock()
	delete(t.m, session)
	t.mu.Unlock()
	_ = os.Remove(tokenPath(session))
}

// workMCPConfig writes the --mcp-config file of a work session: the stdio server `guild
// work-mcp`. The session's environment carries the same values; they are repeated in the file
// because an MCP client may start its servers with a trimmed environment.
func workMCPConfig(session, exe, token, role string) (string, error) {
	cfg := map[string]any{"mcpServers": map[string]any{"guild-work": map[string]any{
		"command": exe,
		"args":    []string{"work-mcp"},
		"env": map[string]string{
			"GUILD_SESSION": session, "GUILD_WORK_TOKEN": token, "GUILD_WORK_ROLE": role,
			"GUILD_HOME": paths.Home(), "GUILD_SOCK": paths.Socket(),
		},
	}}}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(paths.StateDir(), 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(paths.StateDir(), "mcp-"+session+".json")
	return path, os.WriteFile(path, raw, 0o600)
}

// workSvc is the work item logic, made on first use so a server built without Run has it too.
func (s *Server) workSvc() *work.Service {
	s.workOnce.Do(func() {
		s.workService = &work.Service{Store: s.store, Changed: s.workChanged, OwnerNeeded: s.workOwnerNeeded, Wake: s.wakeWork, Quit: s.quit, Refresh: s.refreshWorkspace, Routing: s.routingEnv, Skills: s.workSkills, RunChecks: s.runRubricChecks,
			Activity:        s.workActivity,
			Links:           s.workLinks,
			OverlapScanSoon: s.overlapScanSoon,
			RepoPath:        s.workRepoPath,
		}
	})
	return s.workService
}

// linkedSummaryMax and linkedPlanMax bound the text of a linked item in related_work.
const (
	linkedSummaryMax = 500
	linkedPlanMax    = 1500
)

// workLinks lists the commissions and errands linked to w, suggested or kept, finished ones included,
// for the planner's related_work. A link whose other end is gone is left out. Each linked item is read
// once more for its objective or prompt and plan.
func (s *Server) workLinks(w store.Work) ([]work.LinkedWork, error) {
	links, err := s.store.LinksOf(w.ID)
	if err != nil {
		return nil, fmt.Errorf("reading the links: %w", err)
	}
	views, _, err := s.linkViews(links)
	if err != nil {
		return nil, err
	}
	out := []work.LinkedWork{}
	for _, v := range views {
		other := v.To
		if v.ToID == w.ID {
			other = v.From
		}
		summary, plan, err := s.linkedText(other)
		if err != nil {
			return nil, err
		}
		out = append(out, work.LinkedWork{LinkID: v.ID, Kind: v.Kind, State: v.State, Direction: work.LinkDirection(v.Kind, v.FromID, w.ID),
			ItemKind: other.Kind, ItemID: other.ID, Title: other.Title, Status: other.Status, Summary: summary, PRURL: other.PRURL, PlanExcerpt: plan})
	}
	return out, nil
}

// linkedText is what a linked item was asked to do (a commission's objective, an errand's prompt) and
// a commission's current plan, clipped.
func (s *Server) linkedText(it LinkItem) (summary, plan string, err error) {
	if it.Kind == naming.LinkErrand {
		rec, err := s.store.GetSession(it.ID)
		if err != nil {
			return "", "", fmt.Errorf("reading errand %s: %w", it.ID, err)
		}
		return store.Excerpt(rec.Prompt, linkedSummaryMax), "", nil
	}
	wk, err := s.store.GetWork(it.ID)
	if err != nil {
		return "", "", fmt.Errorf("reading commission %s: %w", it.ID, err)
	}
	p, _, err := s.store.PlanInState(it.ID, store.PlanCurrent)
	if err != nil {
		return "", "", fmt.Errorf("reading the plan of commission %s: %w", it.ID, err)
	}
	return store.Excerpt(wk.Objective, linkedSummaryMax), truncateText(p.Body, linkedPlanMax), nil
}

// workChanged publishes the `work` event: the app refetches the item. A work item that closed
// finishes its to-dos and settles the bugs it was fixing.
func (s *Server) workChanged(id string) {
	s.workTodoSync(id)
	s.settleCommissionBugs(id)
	s.bus.Publish(events.Event{Type: "work", Data: map[string]string{"id": id}})
}

// workOwnerNeeded raises a notify event for a new item that waits on the owner. The work item owns
// notifications for its sessions, so this carries the work item's id and title.
func (s *Server) workOwnerNeeded(w store.Work, e store.WorkEntry) {
	s.bus.Publish(events.Event{Type: "notify", Data: map[string]string{
		"id": w.ID, "work_id": w.ID, "name": w.Title, "status": sessions.StatusWaiting, "kind": "work", "entry": e.Kind, "entry_id": fmt.Sprint(e.ID),
	}})
}

// wakeWork asks the orchestrator to look at a work item soon.
func (s *Server) wakeWork(id string) {
	if o := s.orch.Load(); o != nil {
		o.Wake(id)
	}
}

// startWork starts the orchestrator. tick is its periodic trigger; nil makes a 5 second ticker.
// It runs until the daemon quits. Call it after sessions are restored.
func (s *Server) startWork(tick <-chan time.Time) {
	s.sweepClosedWorkSessions()
	s.settleAllMendRuns()
	if tick == nil {
		t := time.NewTicker(workEvery)
		go func() { <-s.quit; t.Stop() }()
		tick = t.C
	}
	o := work.NewOrchestrator(work.Options{Store: s.store, Service: s.workSvc(), Agents: workAgents{m: s.sess, srv: s}, Tick: tick,
		LoopRounds:   func() int { return configOf(s.store).WorkLoopRounds },
		MaxBuilders:  func() int { return configOf(s.store).MaxBuilders() },
		ConsultLimit: func() int { return configOf(s.store).ConsultLimit() },
		CostCap:      func() int64 { return work.MicrosOfUSD(configOf(s.store).WorkCostCapUSD) },
		CostEvery: func() time.Duration {
			if d := time.Duration(s.workCostEvery.Load()); d > 0 {
				return d
			}
			return 30 * time.Second
		}})
	s.orch.Store(o)
	go o.Run(s.quit)
}

// workAgents is the orchestrator's view of the session manager.
type workAgents struct {
	m   *sessions.Manager
	srv *Server
}

// StartManager creates the manager of a work item that was saved without one (the daemon stopped
// before it could). The model and effort of the original request were not kept, so the settings of
// now choose them.
func (a workAgents) StartManager(w store.Work) error {
	cfg := configOf(a.srv.store)
	return a.srv.startManager(w, cfg.PlannerModel(), cfg.PlannerEffort())
}

// StartWorker creates the worker session of a work item: an ordinary chat session with the worker
// role, in its own worktree and a generated branch from the work's start point.
func (a workAgents) StartWorker(w store.Work, plan store.WorkPlan, sessionID, kickoff string) (string, string, error) {
	cfg := configOf(a.srv.store)
	// V1a runs one worker for the whole plan: it gets the route of the plan's top piece, and the
	// work_worker_* settings when no graph was submitted (or that piece could not be routed).
	// V1b replaces this with one builder per piece.
	model, effort := cfg.WorkWorkerModel, cfg.WorkWorkerEffort
	if m, e, ok := a.srv.workSvc().InterimRoute(w); ok {
		model, effort = m, e
	}
	row, err := a.srv.startSession(sessions.CreateRequest{ID: sessionID, Name: "Implement: " + w.Title, Repo: w.Repo, Base: w.Base, Tool: agents.Claude,
		Model: model, Effort: effort, Role: sessions.RoleWorker, WorkID: w.ID, Mode: sessions.ModeChat, Prompt: kickoff})
	if err != nil {
		return "", "", err
	}
	return row.Worktree, row.Branch, nil
}

// Summary is what a worker's branch holds: its commits and changed files against the start point,
// and uncommitted changes. It is part of the bootstrap of a relaunched worker.
func (a workAgents) Summary(id string) string {
	rec, err := a.srv.store.GetSession(id)
	if err != nil || rec.Worktree == "" {
		return ""
	}
	dir := rec.Worktree
	var b strings.Builder
	base := rec.BaseBranch
	if base == "" {
		base = "HEAD"
	}
	if out, err := gitx.Run(dir, "log", "--oneline", "-30", base+"..HEAD"); err == nil && strings.TrimSpace(out) != "" {
		b.WriteString("Commits on the branch:\n" + out + "\n")
	}
	if out, err := gitx.Run(dir, "diff", "--stat", base+"...HEAD"); err == nil && strings.TrimSpace(out) != "" {
		b.WriteString("Changes against " + base + ":\n" + out + "\n")
	}
	if out, err := gitx.Run(dir, "status", "--short"); err == nil && strings.TrimSpace(out) != "" {
		b.WriteString("Uncommitted:\n" + out + "\n")
	}
	return b.String()
}

// Close closes a work session by the normal close path: the process stops, the worktree is
// removed unless it holds uncommitted work, the branch is kept unless merged.
func (a workAgents) Close(id string) error {
	if err := a.m.Close(id); err != nil {
		return err
	}
	if row, err := a.m.Get(id); err == nil {
		a.srv.cleanupClosed(row.Session)
	}
	a.srv.workTokens.forget(id)
	_ = os.Remove(filepath.Join(paths.StateDir(), "mcp-"+id+".json"))
	return nil
}

func (a workAgents) BudgetWarning() string { return a.srv.budgetWarning() }

// Fingerprint is the loop guard's view of a session's worktree: HEAD, the status (which lists
// untracked files) and the diff of tracked files against HEAD. "" when the tree cannot be read.
func (a workAgents) Fingerprint(id string) string {
	rec, err := a.srv.store.GetSession(id)
	if err != nil || rec.Worktree == "" {
		return ""
	}
	head, err := gitx.Head(rec.Worktree)
	if err != nil {
		return ""
	}
	status, _ := gitx.Run(rec.Worktree, "status", "--porcelain")
	diff, _ := gitx.Run(rec.Worktree, "diff", "HEAD")
	return work.Fingerprint(head, status, diff)
}

// Cost is the summed cost of the work item's sessions at list price.
func (a workAgents) Cost(workID string) work.CostReading {
	c := a.srv.workCost(a.srv.workSessions(workID))
	if c.CostMicros == nil {
		return work.CostReading{}
	}
	return work.CostReading{Micros: *c.CostMicros, Priced: true, LowerBound: c.LowerBound}
}

// Interrupt stops the session's turn in progress; the conversation stays open.
func (a workAgents) Interrupt(id string) error {
	ch, err := a.m.Chat(id)
	if err != nil {
		return err
	}
	return ch.Interrupt()
}

func (a workAgents) SessionModel(id string) string {
	rec, err := a.srv.store.GetSession(id)
	if err != nil {
		return ""
	}
	return rec.Model
}

func (a workAgents) Info(id string) work.SessionInfo {
	l := a.m.Liveness(id)
	return work.SessionInfo{Exists: l.Exists, Closed: l.Closed, Exited: l.Exited, Settled: l.Settled, ChatID: l.ChatID}
}

func (a workAgents) Send(id, text, source string) (string, error) {
	ch, err := a.m.Chat(id)
	if err != nil {
		return "", err
	}
	return ch.SendAs(text, source)
}

func (a workAgents) snapshot(id string) (chat.Snapshot, bool) {
	ch, err := a.m.Chat(id)
	if err != nil {
		return chat.Snapshot{}, false
	}
	return ch.Snapshot(), true
}

// SeenEntry reports whether the session's conversation holds the ledger entry in a user message the
// agent has started answering. Every message the orchestrator sends for an entry carries
// "(ledger #<id>)", which is what is looked for.
func (a workAgents) SeenEntry(id string, entry int64) bool {
	snap, ok := a.snapshot(id)
	if !ok {
		return false
	}
	tag := fmt.Sprintf("(ledger #%d)", entry)
	for _, m := range snap.Messages {
		if m.Role != chat.RoleUser || !m.Delivered {
			continue
		}
		for _, p := range m.Parts {
			if p.Type == chat.PartText && strings.Contains(p.Text, tag) {
				return true
			}
		}
	}
	return false
}

func (a workAgents) Delivered(id, msgID string) bool {
	snap, ok := a.snapshot(id)
	if !ok {
		return false
	}
	for _, m := range snap.Messages {
		if m.ID == msgID {
			return m.Delivered
		}
	}
	return false
}

// CutOff reports a conversation whose last turn did not finish: it ends on a user message nobody
// answered, a message still streaming, or a tool call without its result.
func (a workAgents) CutOff(id string) bool {
	snap, ok := a.snapshot(id)
	if !ok || len(snap.Messages) == 0 {
		return false
	}
	last := snap.Messages[len(snap.Messages)-1]
	if last.Role == chat.RoleUser || last.Streaming {
		return true
	}
	for _, p := range last.Parts {
		if p.Type == chat.PartTool && !p.Done {
			return true
		}
	}
	return false
}

func (a workAgents) LastAssistant(id string) (string, string) {
	snap, ok := a.snapshot(id)
	if !ok {
		return "", ""
	}
	for i := len(snap.Messages) - 1; i >= 0; i-- {
		m := snap.Messages[i]
		if m.Role != chat.RoleAssistant {
			if m.Role == chat.RoleUser {
				return "", "" // the newest word is the owner's or the daemon's: nothing of the agent's to judge yet
			}
			continue
		}
		var b strings.Builder
		for _, p := range m.Parts {
			if p.Type == chat.PartText {
				b.WriteString(p.Text)
			}
		}
		return m.ID, b.String()
	}
	return "", ""
}

func (a workAgents) Resume(id string) error { _, err := a.m.Resume(id); return err }

func (a workAgents) Restart(id, prompt string) error { _, err := a.m.Restart(id, prompt); return err }
