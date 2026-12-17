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
	if sess.Role == sessions.RoleManager {
		return s.managerProfile(sess)
	}
	if sess.Policy == sessions.PolicyReadOnly {
		return readonlyProfile(sess, configOf(s.store), s.sess.Exe())
	}
	switch sess.Role {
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
	prof := readonlyProfile(sess, configOf(s.store), s.sess.Exe())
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
	prof.AppendSystemPrompt += "\n\n" + work.ManagerPrompt(w, work.ParsePolicy(w.PolicyJSON, w.Autonomy))
	prof.AllowedTools = append(prof.AllowedTools, workToolsAllow)
	prof.MCPConfig = mcp
	prof.Env = append(prof.Env, "AIMESSAGE_WORK_TOKEN="+token, "AIMESSAGE_WORK_ROLE="+work.RoleManager)
	// The worker's worktree joins here when there is one. The owner's attachments are readable.
	if dir := workAttachmentsDir(w.ID); dir != "" {
		prof.AddDirs = append(prof.AddDirs, dir)
	}
	return prof
}

// workAttachmentsDir is the folder holding a work item's attachments, or "" when it has none.
func workAttachmentsDir(workID string) string {
	dir := filepath.Join(paths.StateDir(), "attachments", workID)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return ""
	}
	return dir
}
