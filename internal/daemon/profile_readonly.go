package daemon

import (
	"github.com/nickreck/aimessage/internal/agents"
	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/paths"
	"github.com/nickreck/aimessage/internal/readonly"
	"github.com/nickreck/aimessage/internal/sessions"
	"github.com/nickreck/aimessage/internal/store"
)

// readonlyProfile is the launch profile of a read-only session: the dontAsk mode with no prompts,
// the write tools disallowed, an allow list for the read tools, the read-only rule in the system
// prompt, and a settings file with the guard hook, the deny rules and the Bash sandbox (git's
// directories unwritable, build caches writable). exe is the aimessage binary the guard hook runs.
// When the sandbox cannot be set up the profile carries an error and the session does not start.
func readonlyProfile(sess store.Session, cfg config.Config, exe string) agents.Profile {
	dir := sessions.Workdir(sess)
	if dir == "" {
		dir = paths.ChatDir()
	}
	o := readonly.FromConfig(cfg, exe, dir)
	o.RequireGit = sess.RepoPath != ""
	return readonly.Profile(o)
}

// configOf is the stored settings, or the defaults when they cannot be read.
func configOf(st *store.Store) config.Config {
	cfg, err := st.LoadConfig()
	if err != nil {
		return config.Default()
	}
	return cfg
}
