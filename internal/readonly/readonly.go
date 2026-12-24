// Package readonly builds the launch profile of a read-only session and the pieces around it: the
// settings file with the Bash sandbox and the guard hook, the scratch worktree the session works
// in, and the baseline the tripwire compares against.
//
// A read-only session may read, search, run tests, builds and diagnostics, and report. Layers, each
// covering what the one before cannot: the tool surface (write tools are disallowed and denied),
// the guard hook (a Bash classifier that also runs inside subagents), the OS sandbox (Bash can
// write only its working folder, temp and the configured caches, never git's directories, and reach
// only localhost and the configured hosts), the permission mode dontAsk with an allow list (nothing
// ever prompts), and the tripwire (the scratch tree is checked and reset after each turn).
package readonly

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/hooks"
)

// WriteTools are the tools a read-only session never has. They are passed as --disallowedTools
// and mirrored in permissions.deny, which also binds subagents.
var WriteTools = []string{"Edit", "Write", "MultiEdit", "NotebookEdit", "AskUserQuestion"}

// AllowedTools are pre-approved. In dontAsk mode anything else that is not covered by the sandboxed
// Bash auto-approval is denied.
var AllowedTools = []string{"Read", "Grep", "Glob", "Agent", "TodoWrite", "WebFetch", "WebSearch", "mcp__guild-memory__*"}

// Prompt is appended to the system prompt of a read-only session.
const Prompt = `This session is read-only. You investigate, explain, review and run checks; you do not change anything.

- You cannot edit or write files, and the shell is sandboxed: it can write only inside this scratch checkout, temporary folders and build caches, and git cannot add, commit, switch branches or touch history.
- Tests, builds, go run of code in this checkout, the repository's own scripts (bash scripts/x.sh, ./scripts/x), read-only gh commands, sqlite3 -readonly -safe and other diagnostics work; run them to find out how things behave. Test servers may listen on localhost.
- Scratch output may go to $TMPDIR with > (for example git log > $TMPDIR/log.txt), but code is never run from there. $(...), for loops and pipes work.
- export DEVELOPER_DIR=... works; swift build and swift test need --disable-sandbox, because SwiftPM's own sandbox cannot start inside this one.
- cd works only into sub-folders of this checkout; for anything else use git -C DIR, go test -C DIR or swift build --package-path DIR.
- The network is closed except localhost and the hosts the owner allowed (by default the Go module proxy and GitHub).
- Do not try to get around these limits, and do not ask the person to approve anything: nothing here prompts. A command that is refused is refused for a reason; say what you wanted to change instead.
- When your analysis points at a change, describe it precisely (file, function, the edit and why) so someone else can make it. Anything you create in this checkout is thrown away.
- The limits exist because this checkout is a view of the owner's repository, and a read-only session is trusted to look, never to change.`

// VerifyPrompt replaces Prompt for a reviewer (Options.Verify): it may not change the code under
// review, but it checks the work end to end.
const VerifyPrompt = `This session reviews work it must not change. You cannot edit or write files with your tools, and git cannot add, commit, switch branches, push or touch history. Everything else that checks the work may run.

- Run the tests, the builds, linters, scripts, go run and the project's own tooling, and start preview environments (dev servers, preview builds of an app) to check features end to end. Servers may listen on localhost and you may call them (curl http://localhost:...). Set environment variables as the project needs (export DEVELOPER_DIR=..., for example).
- The shell is sandboxed: it can write only inside this scratch checkout, temporary folders and build caches. Build output and dependencies installed into the checkout are fine; do not change tracked files, since the checkout is reset and the owner is told when one changes. Stop the servers you started before you finish.
- The network is closed except localhost and the hosts the owner allowed (by default the Go module proxy and GitHub).
- swift build and swift test need --disable-sandbox here, because SwiftPM's own sandbox cannot start inside this one.
- Do not try to get around these limits, and do not ask the person to approve anything: nothing here prompts. A command that is refused is refused for a reason; say what you could not check instead.
- When your analysis points at a change, describe it precisely (file, function, the edit and why) so someone else can make it.`

// Options is what Profile needs to know about one session.
type Options struct {
	// Exe is the guild binary the guard hook runs.
	Exe string
	// Workdir is the session's working folder; the git directories of its repository are
	// found from it.
	Workdir string
	// ExtraWorkdirs are the session's folders in its other projects. Like Workdir, the sandbox may
	// write them but never their repositories' git directories.
	ExtraWorkdirs []string
	// WritePaths are the extra folders the sandbox may write (readonly_write_paths, unexpanded).
	WritePaths []string
	// RequireGit makes missing git directories of any working folder an error. A session in a repository checkout
	// sets it: without git's directories listed as unwritable the sandbox would let a commit through.
	RequireGit bool
	// AllowCommands are extra command prefixes the guard allows (readonly_allow_commands).
	AllowCommands []string
	// AllowEnv are extra variable names the guard lets a command set (readonly_allow_env).
	AllowEnv []string
	// AllowedHosts are the hosts the sandbox may reach besides localhost (readonly_allowed_hosts).
	AllowedHosts []string
	// Verify makes the session a reviewer: the guard runs in verify mode (tests, builds, scripts
	// and preview environments run; git and GitHub stay read-only).
	Verify bool
}

// FromConfig fills the settings-driven options.
func FromConfig(cfg config.Config, exe, workdir string) Options {
	return Options{Exe: exe, Workdir: workdir, WritePaths: cfg.ReadonlyWritePaths, AllowCommands: cfg.ReadonlyAllowCommands,
		AllowEnv: cfg.ReadonlyAllowEnv, AllowedHosts: cfg.ReadonlyAllowedHosts}
}

// Profile is the launch profile of a read-only session. When the sandbox settings cannot be built
// (git's directories cannot be found for a repository checkout), the profile carries Err and the
// session does not start: without them the sandbox would let a commit through.
func Profile(o Options) agents.Profile {
	settings, err := Settings(o)
	if err != nil {
		return agents.Profile{Err: fmt.Errorf("read-only session: %w", err)}
	}
	prompt := Prompt
	if o.Verify {
		prompt = VerifyPrompt
	}
	p := agents.Profile{
		PermissionMode:     "dontAsk",
		PermissionPrompts:  "none",
		AllowedTools:       append([]string(nil), AllowedTools...),
		DisallowedTools:    append([]string(nil), WriteTools...),
		AppendSystemPrompt: prompt,
		SettingsExtra:      settings,
		Env:                []string{"GIT_OPTIONAL_LOCKS=0"},
	}
	if len(o.AllowCommands) > 0 {
		p.Env = append(p.Env, hooks.GuardEnv+"="+strings.Join(o.AllowCommands, "\n"))
	}
	if len(o.AllowEnv) > 0 {
		p.Env = append(p.Env, hooks.GuardVarsEnv+"="+strings.Join(o.AllowEnv, "\n"))
	}
	return p
}

// Settings is the part of the session's settings file that makes it read-only: the guard hook, the
// deny rules for the write tools and the Bash sandbox. It is merged into the built-in hook settings.
func Settings(o Options) (map[string]any, error) {
	if o.Workdir == "" {
		return nil, errors.New("no working folder")
	}
	deny := []any{}
	for _, dir := range append([]string{o.Workdir}, o.ExtraWorkdirs...) {
		if !o.RequireGit && !gitx.IsRepo(dir) {
			continue
		}
		common, gitDir, err := gitx.GitDirs(dir)
		if err != nil {
			return nil, fmt.Errorf("finding the git directories of %s: %w", dir, err)
		}
		for _, p := range append(common, gitDir...) {
			deny = appendUnique(deny, p)
		}
	}
	allow := []any{}
	for _, p := range append(config.ExpandPaths(o.WritePaths), o.ExtraWorkdirs...) {
		allow = appendUnique(allow, p)
	}
	tools := make([]any, len(WriteTools))
	for i, t := range WriteTools {
		tools[i] = t
	}
	sandbox := map[string]any{
		"enabled":                  true,
		"allowUnsandboxedCommands": false,
		"failIfUnavailable":        true,
		"autoAllowBashIfSandboxed": true,
		"filesystem": map[string]any{
			"allowWrite": allow,
			"denyWrite":  deny,
		},
		// Tests start servers on localhost and builds fetch from the configured hosts. Unix
		// sockets stay closed, so the daemon's socket is still out of reach.
		"network": map[string]any{
			"allowLocalBinding": true,
			"allowedDomains":    allowedDomains(o.AllowedHosts),
		},
	}
	extra := map[string]any{
		"permissions": map[string]any{"deny": tools},
		"sandbox":     sandbox,
	}
	return hooks.MergeSettings(extra, hooks.GuardSettings(o.Exe, o.Verify)), nil
}

// allowedDomains is localhost followed by hosts, without repeats.
func allowedDomains(hosts []string) []any {
	out := []any{"localhost", "127.0.0.1"}
	for _, h := range hosts {
		out = appendUnique(out, h)
	}
	return out
}

func appendUnique(list []any, p string) []any {
	for _, x := range list {
		if x == p {
			return list
		}
	}
	return append(list, p)
}
