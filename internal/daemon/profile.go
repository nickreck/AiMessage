package daemon

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/nickreck/aimessage/internal/agents"
	"github.com/nickreck/aimessage/internal/paths"
	"github.com/nickreck/aimessage/internal/sessions"
	"github.com/nickreck/aimessage/internal/store"
	"github.com/nickreck/aimessage/internal/work"
)

// workToolsAllow is the allow rule for the work server's tools.
const workToolsAllow = "mcp__aimessage-work__*"

// profileFor is what a session's role and policy add to its Claude launch. It is the
// Manager.Profile hook: every launch, restore and retry asks it again from the stored row.
func (s *Server) profileFor(sess store.Session) agents.Profile {
	return s.withSkills(sess, s.roleProfile(sess))
}

// roleProfile is the profile of the session's role and policy, before its skills are added.
func (s *Server) roleProfile(sess store.Session) agents.Profile {
	if sess.Role == sessions.RoleManager {
		return s.managerProfile(sess)
	}
	if sess.Role == sessions.RoleReviewer {
		return s.reviewerProfile(sess)
	}
	if sess.Policy == sessions.PolicyReadOnly {
		return readonlyProfile(sess, configOf(s.store), s.sess.Exe())
	}
	switch sess.Role {
	case sessions.RoleWorker:
		return s.workerProfile(sess)
	case sessions.RoleQuick:
		return agents.Profile{AppendSystemPrompt: work.QuickPrompt()}
	}
	return agents.Profile{}
}

// managerProfile is the read-only profile plus what makes the session a work item's manager: the
// manager prompt for that item (built from the item as it is now), the work MCP server with the
// session's token, and the tools to call it. A manager whose work item is gone does not start.
func (s *Server) managerProfile(sess store.Session) agents.Profile {
	w, err := s.store.GetWork(sess.WorkID)
	if err != nil {
		return agents.Profile{Err: fmt.Errorf("manager session %s: work item %q: %w", sess.ID, sess.WorkID, err)}
	}
	cfg := configOf(s.store)
	prof := readonlyProfile(sess, cfg, s.sess.Exe())
	if prof.Err != nil {
		return prof
	}
	token, err := s.workTokens.token(sess.ID)
	if err != nil {
		return agents.Profile{Err: fmt.Errorf("manager session %s: token: %w", sess.ID, err)}
	}
	mcp, err := workMCPConfig(sess.ID, s.sess.Exe(), token, work.RoleManager)
	if err != nil {
		return agents.Profile{Err: fmt.Errorf("manager session %s: mcp config: %w", sess.ID, err)}
	}
	prof.AppendSystemPrompt += "\n\n" + work.ManagerPromptFor(w, work.ParsePolicy(w.PolicyJSON, w.Autonomy), s.workSkills(w), cfg.Audience)
	prof.AllowedTools = append(prof.AllowedTools, workToolsAllow)
	prof.MCPConfig = mcp
	prof.Env = append(prof.Env, "AIMESSAGE_WORK_TOKEN="+token, "AIMESSAGE_WORK_ROLE="+work.RoleManager)
	// The worker's worktree is readable for the manager once there is one (the flag is frozen per
	// launch, so a manager that was running when the worker started gets it at its next relaunch and
	// is told the path in a message meanwhile). It is never writable: the manager's sandbox only
	// writes its own scratch tree. The owner's attachments are readable.
	prof.AddDirs = append(prof.AddDirs, s.workerWorktrees(w)...)
	if dir := workAttachmentsDir(w.ID); dir != "" {
		prof.AddDirs = append(prof.AddDirs, dir)
	}
	return prof
}

// reviewerProfile is the read-only profile plus what makes the session a reviewer: the reviewer
// prompt for the piece (or the whole change) it serves, built from the database at every launch,
// the work MCP server with the session's token (role reviewer), and no AskUserQuestion: a
// reviewer cannot reach the owner. A reviewer that serves nothing does not start.
func (s *Server) reviewerProfile(sess store.Session) agents.Profile {
	w, err := s.store.GetWork(sess.WorkID)
	if err != nil {
		return agents.Profile{Err: fmt.Errorf("reviewer session %s: work item %q: %w", sess.ID, sess.WorkID, err)}
	}
	plan, ok, _ := s.store.PlanInState(w.ID, store.PlanCurrent)
	if !ok {
		return agents.Profile{Err: fmt.Errorf("reviewer session %s: work item %q has no current plan", sess.ID, w.ID)}
	}
	var piece *work.BuilderPiece
	if p, ok, _ := s.store.PieceByReviewer(w.ID, sess.ID); ok {
		gx, err := s.workSvc().ExecGraph(w)
		if err != nil || gx == nil {
			return agents.Profile{Err: fmt.Errorf("reviewer session %s: work item %q has no plan graph", sess.ID, w.ID)}
		}
		bp := s.workSvc().BuilderPieceFor(w, gx, p)
		piece = &bp
	} else if w.IntegrationReviewer != sess.ID {
		return agents.Profile{Err: fmt.Errorf("reviewer session %s reviews nothing of work item %q", sess.ID, w.ID)}
	}
	cfg := configOf(s.store)
	prof := readonlyProfile(sess, cfg, s.sess.Exe())
	if prof.Err != nil {
		return prof
	}
	token, err := s.workTokens.token(sess.ID)
	if err != nil {
		return agents.Profile{Err: fmt.Errorf("reviewer session %s: token: %w", sess.ID, err)}
	}
	mcp, err := workMCPConfig(sess.ID, s.sess.Exe(), token, work.RoleReviewer)
	if err != nil {
		return agents.Profile{Err: fmt.Errorf("reviewer session %s: mcp config: %w", sess.ID, err)}
	}
	prof.AppendSystemPrompt += "\n\n" + work.ReviewerPrompt(w, plan, piece)
	prof.AllowedTools = append(prof.AllowedTools, workToolsAllow)
	prof.DisallowedTools = append(prof.DisallowedTools, "AskUserQuestion")
	prof.MCPConfig = mcp
	prof.Env = append(prof.Env, "AIMESSAGE_WORK_TOKEN="+token, "AIMESSAGE_WORK_ROLE="+work.RoleReviewer)
	return prof
}

// workerWorktree is the worktree of a work item's worker, or "" before it has one.
func (s *Server) workerWorktree(w store.Work) string {
	if w.WorkerSession == "" {
		return ""
	}
	rec, err := s.store.GetSession(w.WorkerSession)
	if err != nil {
		return ""
	}
	return rec.Worktree
}

// workerProfile is the launch profile of a work item's worker: an ordinary chat session in its own
// worktree (the usual permission mode), plus the worker prompt with the plan, the work server with
// its token, the work and memory tools pre-allowed so they never prompt, and no AskUserQuestion:
// the worker cannot reach the owner. A worker whose work item or plan is gone does not start.
func (s *Server) workerProfile(sess store.Session) agents.Profile {
	w, err := s.store.GetWork(sess.WorkID)
	if err != nil {
		return agents.Profile{Err: fmt.Errorf("worker session %s: work item %q: %w", sess.ID, sess.WorkID, err)}
	}
	plan, ok, _ := s.store.PlanInState(w.ID, store.PlanCurrent)
	if !ok {
		return agents.Profile{Err: fmt.Errorf("worker session %s: work item %q has no current plan", sess.ID, w.ID)}
	}
	token, err := s.workTokens.token(sess.ID)
	if err != nil {
		return agents.Profile{Err: fmt.Errorf("worker session %s: token: %w", sess.ID, err)}
	}
	mcp, err := workMCPConfig(sess.ID, s.sess.Exe(), token, work.RoleWorker)
	if err != nil {
		return agents.Profile{Err: fmt.Errorf("worker session %s: mcp config: %w", sess.ID, err)}
	}
	prompt := work.WorkerPrompt(w, plan)
	if p, ok, _ := s.store.PieceBySession(w.ID, sess.ID); ok {
		// One builder per piece: its prompt is the plan for context and this piece as the task. The
		// piece is read from the database at every launch, so a resumed or relaunched builder keeps it.
		if gx, err := s.workSvc().ExecGraph(w); err == nil && gx != nil {
			prompt = work.BuilderPrompt(w, plan, s.workSvc().BuilderPieceFor(w, gx, p))
		}
	}
	return agents.Profile{
		AppendSystemPrompt: prompt,
		DisallowedTools:    []string{"AskUserQuestion"},
		AllowedTools:       []string{workToolsAllow, "mcp__aimessage-memory__*"},
		MCPConfig:          mcp,
		Env:                []string{"AIMESSAGE_WORK_TOKEN=" + token, "AIMESSAGE_WORK_ROLE=" + work.RoleWorker},
	}
}

// workAttachmentsDir is the folder holding a work item's attachments, or "" when it has none.
func workAttachmentsDir(workID string) string {
	dir := filepath.Join(paths.StateDir(), "attachments", workID)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return ""
	}
	return dir
}
