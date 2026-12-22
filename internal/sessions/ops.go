package sessions

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/github"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/grokaccess"
	"github.com/nickreck/guild/internal/headless"
	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/status"
	"github.com/nickreck/guild/internal/store"
)

// SummaryNeeded is returned when switching tools should show a handoff summary first.
type SummaryNeeded struct {
	Preview string
}

func (e *SummaryNeeded) Error() string { return "confirm the handoff summary" }

// Retry relaunches a failed session, using the tool's fallback model when one is set.
func (m *Manager) Retry(id string) (Row, error) {
	row, err := m.Get(id)
	if err != nil {
		return Row{}, err
	}
	cfg, err := m.store.LoadConfig()
	if err != nil {
		return Row{}, err
	}
	if row.Tool == agents.Claude && cfg.ClaudeFallback != "" {
		row.Model = cfg.ClaudeFallback
	}
	if row.Tool == agents.Grok && cfg.GrokFallback != "" {
		row.Model = cfg.GrokFallback
	}
	return m.relaunch(row.Session, "", true)
}

// ChangeModel restarts the session on another model. The same tool resumes the
// conversation. A tool change starts a new conversation; when handoff summaries
// are on, the caller first gets a summary to review, then confirms with it and
// the new agent starts from that summary.
func (m *Manager) ChangeModel(id, model, tool string, confirm bool, summary string) (Row, error) {
	row, err := m.Get(id)
	if err != nil {
		return Row{}, err
	}
	if row.Role == RoleWorker || row.Role == RoleReviewer {
		// A builder's and a reviewer's model is chosen by the work item's routing; Retry, the
		// rate-limit fallback and the work restart route keep working because they do not go
		// through here. A planner may switch model, but only within Claude: it is Restricted, so
		// the tool check below refuses any model that resolves to another tool.
		return Row{}, errRestricted("Changing the model")
	}
	cfg, err := m.store.LoadConfig()
	if err != nil {
		return Row{}, err
	}
	if tool == "" || tool == "auto" {
		tool = agents.Pick(m.agentPaths(cfg), model, row.Tool)
	}
	if tool != row.Tool && Restricted(row.Session) {
		return Row{}, errRestricted("Changing the agent")
	}
	if tool == row.Tool {
		row.Model = model
		return m.relaunch(row.Session, "", true)
	}
	if cfg.SwitchSummary && !confirm {
		return Row{}, &SummaryNeeded{Preview: m.handoffSummary(cfg, row.Session)}
	}
	prevTool := row.Tool
	row.Model = model
	row.Tool = tool
	if !agents.HasChat(tool) {
		row.Mode = "" // this agent has no chat view
	}
	row.ProviderSession = ""
	row.Prompt = ""
	if strings.TrimSpace(summary) != "" {
		row.Prompt = "You are taking over this task from another coding agent (" + prevTool + "). " +
			"The working folder and any files it changed are already in place. Here is where it left off:\n\n" +
			summary + "\n\nContinue from here."
	}
	return m.relaunch(row.Session, "", false)
}

func (m *Manager) handoffSummary(cfg config.Config, rec store.Session) string {
	tail := ""
	m.mu.Lock()
	if lv := m.live[rec.ID]; lv != nil && lv.proc != nil {
		if lv.chat != nil {
			tail = lv.chat.Transcript(16000)
		} else {
			tail = lv.proc.Tail(12000)
		}
	}
	m.mu.Unlock()
	if strings.TrimSpace(tail) == "" && rec.Mode == ModeChat {
		tail = chat.TranscriptOf(chat.LoadThread(chatHistoryPath(rec.ID)), 16000)
	}
	tail = stripANSI(tail)
	if strings.TrimSpace(tail) == "" {
		return rec.Prompt
	}
	prompt := "Summarize this coding session for another agent who will continue it. " +
		"Include the goal, what was done, files touched, decisions made, open problems and next steps. Be brief.\n\n" +
		"Original task: " + rec.Prompt + "\n\nTranscript:\n" + tail
	out, err := m.ask(cfg, rec.Tool, prompt, handoffSummaryTimeout)
	if err != nil || strings.TrimSpace(out) == "" {
		return tail
	}
	return out
}

const handoffSummaryTimeout = 60 * time.Second

// ask runs a one-shot prompt on tool. The grok tool goes through GrokAccess, so it runs on
// Cursor Agent while Grok Build refuses the account.
func (m *Manager) ask(cfg config.Config, tool, prompt string, timeout time.Duration) (string, error) {
	if tool == agents.Grok && m.GrokAccess != nil {
		return grokaccess.Ask(context.Background(), m.GrokAccess, cfg.GrokPath, "", prompt, timeout)
	}
	info, err := agents.FindAny(tool, cfg.ClaudePath, cfg.GrokPath)
	if err != nil {
		return "", fmt.Errorf("finding %s: %w", tool, err)
	}
	return headless.Run(tool, info.Path, prompt, timeout)
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[@-Z\\-_]`)

func stripANSI(s string) string {
	s = ansi.ReplaceAllString(s, "")
	return strings.ReplaceAll(s, "\r", "")
}

// Reopen resumes a closed session.
func (m *Manager) Reopen(id string) (Row, error) {
	rec, err := m.store.GetSession(id)
	if err != nil {
		return Row{}, err
	}
	rec.Closed = false
	m.event(id, "reopened", "", "", "")
	return m.relaunch(rec, "", true)
}

func (m *Manager) relaunch(rec store.Session, rules string, resume bool) (Row, error) {
	return m.relaunchAs(rec, rules, modeFor(resume))
}

// relaunchAs replaces a session's process with a new one started in mode.
func (m *Manager) relaunchAs(rec store.Session, rules string, mode launchMode) (Row, error) {
	m.mu.Lock()
	if m.relaunching[rec.ID] {
		m.mu.Unlock()
		return Row{}, fmt.Errorf("session %s is already being relaunched", rec.ID)
	}
	if m.relaunching == nil {
		m.relaunching = map[string]bool{}
	}
	m.relaunching[rec.ID] = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.relaunching, rec.ID)
		m.mu.Unlock()
	}()
	m.mu.Lock()
	var old runner
	if lv := m.live[rec.ID]; lv != nil && lv.proc != nil {
		old = lv.proc
		if ch, ok := old.(*chat.Chat); ok {
			if m.retired == nil {
				m.retired = map[*chat.Chat]bool{}
			}
			m.retired[ch] = true
		}
		_ = old.Kill()
	}
	delete(m.live, rec.ID)
	m.mu.Unlock()
	if old != nil {
		// The old agent must let go of its conversation before --resume opens it.
		select {
		case <-old.Done():
		case <-time.After(3 * time.Second):
		}
	}
	// Closing a session removes its worktree; bring it back from the branch.
	if rec.Worktree != "" && rec.RepoPath != "" && rec.Branch != "" {
		if _, err := os.Stat(rec.Worktree); err != nil {
			create := gitx.BranchTip(rec.RepoPath, rec.Branch) == ""
			if create && rec.Role == RoleWorker && rec.WorkID != "" {
				// Starting this builder again on a new empty branch would throw its work away
				// without a word: it is for the owner to see.
				return Row{}, fmt.Errorf("the branch %s of this builder no longer exists, so its work cannot be brought back", rec.Branch)
			}
			from := rec.BaseBranch
			if create {
				from = gitx.FreshBase(rec.RepoPath, from)
			}
			_ = gitx.PruneWorktrees(rec.RepoPath)
			if err := gitx.AddWorktree(rec.RepoPath, rec.Worktree, rec.Branch, from, create); err != nil {
				return Row{}, err
			}
		}
	}
	// A read-only session's scratch tree has no branch to bring back; make a fresh one.
	if err := m.ensureScratch(rec); err != nil {
		return Row{}, err
	}
	dir := Workdir(rec)
	if dir == "" {
		dir = paths.ChatDir()
	}
	cfg, err := m.store.LoadConfig()
	if err != nil {
		return Row{}, err
	}
	if rec.ProviderSession == "" {
		rec.ProviderSession = id.UUID()
	}
	proc, err := m.launch(cfg, &rec, dir, rules, mode)
	if err != nil {
		return Row{}, err
	}
	sm := status.FromRecord(rec.Status, rec.HookState, rec.StatusSource, rec.StateAt, rec.ExitCode)
	tr := sm.Apply(status.Event{Kind: status.Launched, Source: "launch"}, m.timeNow())
	writeRecord(&rec, sm)
	rec.Closed = false
	if err := m.store.SaveSession(rec); err != nil {
		_ = proc.Kill()
		return Row{}, err
	}
	if tr.Changed {
		m.event(rec.ID, "status", tr.From.Public(), tr.To.Public(), rec.StatusSource)
	}
	m.mu.Lock()
	m.live[rec.ID] = m.liveFor(rec, proc, sm)
	m.mu.Unlock()
	m.noteAgentSession(rec.ID)
	go m.watchExit(rec.ID, proc)
	m.publish(rec, false)
	if old != nil {
		m.resetChat(rec.ID)
	}
	return Row{Session: rec, Actions: actionsFor(rec)}, nil
}

// Targets are the running sessions usage collection should poll.
type Target struct {
	ID              string
	Tool            string
	ProviderSession string
	Worktree        string
	Exited          bool
}

// Targets lists sessions that have a process this daemon started.
func (m *Manager) Targets() []Target {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Target
	for _, lv := range m.live {
		t := Target{ID: lv.rec.ID, Tool: lv.rec.Tool, ProviderSession: lv.rec.ProviderSession, Worktree: Workdir(lv.rec)}
		if lv.proc != nil {
			t.Exited, _ = lv.proc.Exited()
		}
		out = append(out, t)
	}
	return out
}

// SetPR stores or clears the pull request on a session.
func (m *Manager) SetPR(id string, pr github.PR) error {
	return m.update(id, func(rec *store.Session) {
		rec.PRNumber = pr.Number
		rec.PRURL = pr.URL
		rec.PRState = pr.State
		rec.PRBase = pr.Base
		rec.PRHead = pr.Head
	})
}
