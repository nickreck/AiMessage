package daemon

import (
	"fmt"
	"strings"

	"github.com/nickreck/aimessage/internal/agents"
	"github.com/nickreck/aimessage/internal/hooks"
	"github.com/nickreck/aimessage/internal/sessions"
	"github.com/nickreck/aimessage/internal/skills"
	"github.com/nickreck/aimessage/internal/store"
)

// secretStore is where keychain: references are read and written. It is the macOS Keychain unless
// a test set another one.
func (s *Server) secretStore() skills.Store {
	s.secretsMu.Lock()
	defer s.secretsMu.Unlock()
	if s.secrets == nil {
		s.secrets = skills.NewKeychain()
	}
	return s.secrets
}

// withSkills adds a session's skills to its launch profile: --plugin-dir for each skill with a
// plugin, one per-session mcp-config file that merges the work server (when the profile has one)
// with the skills' servers, secrets resolved into their env, the resolved env vars in the agent's
// environment, and allow rules for the skills' tools. A read-only session (planner, reviewer,
// read-only policy) with a skill that is not read-only gets an error, so it does not start; a read-only
// session's guard also allows the skills' allow_commands. Nothing resolved here is logged, stored
// in the ledger or put in a prompt: it goes to the 0600 mcp-config file and the process environment.
func (s *Server) withSkills(sess store.Session, prof agents.Profile) agents.Profile {
	if prof.Err != nil || len(sess.Skills) == 0 {
		return prof
	}
	readOnly := sessions.ReadOnlySession(sess)
	res, err := skills.Resolve(configOf(s.store), sess.Skills, sess.Repo, readOnly, skills.Resolver{Store: s.secretStore()})
	if err != nil {
		return agents.Profile{Err: fmt.Errorf("session %s: %w", sess.ID, err)}
	}
	path, err := skills.MergeMCPConfig(prof.MCPConfig, sessions.MCPConfigPath(sess.ID), res.MCPServers)
	if err != nil {
		return agents.Profile{Err: fmt.Errorf("session %s: skills mcp config: %w", sess.ID, err)}
	}
	prof.MCPConfig = path
	prof.PluginDirs = append(prof.PluginDirs, res.PluginDirs...)
	prof.AllowedTools = append(prof.AllowedTools, res.AllowTools...)
	prof.Env = append(prof.Env, res.Env...)
	if len(res.AllowCommands) > 0 {
		prof.Env = addGuardCommands(prof.Env, res.AllowCommands)
	}
	return prof
}

// addGuardCommands adds command prefixes to the guard's allow list in env (one per line).
func addGuardCommands(env, cmds []string) []string {
	key := hooks.GuardEnv + "="
	for i, e := range env {
		if strings.HasPrefix(e, key) {
			env[i] = e + "\n" + strings.Join(cmds, "\n")
			return env
		}
	}
	return append(env, key+strings.Join(cmds, "\n"))
}
