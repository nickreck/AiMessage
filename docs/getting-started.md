# Getting started

Guild is a guild of AI craftsmen for your codebase. You ask for a **commission**. A master studies the repository and writes a plan, journeymen each make one piece in their own git worktree, inspectors inspect every piece, and you approve the result as one pull request. For smaller things you start a **errand**: one agent, straight away. A Mac app and a command line sit over one local daemon that runs Claude Code and Grok, gives them shared memory, tracks spend against budgets, and ships their work as pull requests. This page takes you from install to your first commission and your first errand.

**The app is called Guild; its command is still `aimessage`.** The command, the `~/.aimessage` data folder, the environment variables and `AiMessage.app` keep their old names. Guild was formerly AiMessage, and nothing needs to move. See [Upgrading](upgrading.md).

## What you need

- macOS 26 or later (the app and the cask require it).
- `git` and `gh` (GitHub CLI). `gh` is used for pull requests, merges and issue reports. The cask installs it.
- Claude Code, Grok, or both. Guild does not install them for you unless you ask: the app's onboarding and `GET /v1/tools` offer an installer command for each.

```bash
brew tap nickreck/aimessage https://github.com/nickreck/AiMessage
brew install --cask nickreck/aimessage/aimessage
brew install --cask claude-code grok-build
```

The cask puts `AiMessage.app` in `/Applications` and links `AiMessage.app/Contents/MacOS/aimessage-cli` as `aimessage` on your path. The command line, the daemon and the MCP server are all that one binary.

## How Guild finds the agents

For each tool it tries, in order: the path in settings (`claude_path` or `grok_path`), the `AIMESSAGE_CLAUDE_BIN` or `AIMESSAGE_GROK_BIN` environment variable, then `claude` and `claude-code`, or `grok` and `grok-build`, on your path. A binary must identify itself as that product through `--version` or `--help`. A bare `agent` binary is always ignored. The daemon adds the usual install folders (Homebrew, `~/.local/bin`, `~/.claude/local`, `~/.grok/bin`, `~/.bun/bin`, `~/.npm-global/bin`) to its path, because an app launched from Finder starts with a minimal one.

## Run setup

The first time you run any Guild command in a terminal, it offers to run setup (once; say no and it won't ask again). The Mac app shows a welcome wizard on first launch instead, with no terminal: panes for agents (install and sign in with buttons; progress and any sign-in link show in the pane), your repositories folder, default model, how to track spend (money or tokens), memory, and optional steps to write [rubrics](factory.md#your-own-rubrics-the-rubric-library) and [skills](skills.md#managing-skills-in-the-app) of your own. Under the hood it uses `GET /v1/setup`, background commissions on `/v1/setup/jobs` and `POST /v1/setup/finish`.

Every daemon start checks the memory wiring and repairs it: if the hooks or the MCP server are missing, or point at an old binary after a move or upgrade, it reinstalls them (unless memory is turned off). Opening the app or running any command starts the daemon, so memory works after the first launch even before you run setup. Setup is still where you pick agents and sign in.

```bash
aimessage setup
```

Setup asks which agents to enable, offers to install any that are missing (`claude` with Anthropic's installer, `grok` with `brew install --cask grok-build`), offers to sign in to any that are signed out (it runs `claude auth login` or `grok login` for you), asks for the folder that holds your repositories if none is set, saves the choices, and installs memory hooks and the MCP server for Claude and Grok. Flags:

| Flag | Effect |
| --- | --- |
| `-y`, `--yes` | No questions. Enables both agents unless `--tools` says otherwise, and answers yes to installing and signing in |
| `--tools claude,grok` | Which agents to enable |
| `--no-memory` | Do not install memory hooks or the MCP server, and turn `memory_enabled` off |
| `-n`, `--dry-run` | Ask the questions, but sign in to nothing, save nothing and install no hooks |

Then check the install:

```bash
aimessage doctor
```

Doctor prints a line per check: `git`, `gh`, `claude`, `grok` (with path and sign-in state), `memory` (with the active embedder), `memory wiring` (hooks and MCP server installed for this binary), `log` (the daemon log path) and `lazygit` (optional).

## Tell Guild where your repos are

Either set a folder and every git repository directly under it appears, or add repositories one at a time:

```bash
aimessage config set repos_dir ~/src
aimessage repo add ~/work/api api
aimessage repo clone git@github.com:me/site.git
aimessage repo ls
aimessage repo use api        # the current repo for one shots and new sessions
```

`repo clone` clones into `repos_dir` (or `~/src` when it is empty).

## Start your first commission

A commission is the way to hand over work that needs thinking first. In the Mac app, choose **New**, then **New commission…**, describe what you want, and pick how involved you want to be with the **How involved** slider. The master reads your repository (it cannot change anything), asks only what it has to, and shows you a plan with an estimated cost. You approve it. Journeymen then make the pieces in their own worktrees, inspectors inspect each piece, and you review one deliverable.

Start with a small, clear change in a repository you know, and leave the slider in the middle. Read the plan before you approve it. [Structured work](work.md) explains every step and [The factory](factory.md) explains how the plan is sliced and priced.

## Start your first errand

An errand is one agent, straight away. Use it for a small fix or a question where a plan would be more work than the change.

```bash
cd ~/work/api
aimessage new "add rate limiting to the upload route"
```

From inside a git repository the repo is picked up automatically; otherwise pass `-r NAME` or run `aimessage repo use NAME`. Guild creates a branch `agent/<words-from-the-prompt>` and a worktree for it, starts the agent there and attaches your terminal. Press Ctrl-\ to detach. The session keeps running.

```bash
aimessage ls                  # all open sessions
aimessage attach rate         # id, id prefix or a unique name (or part of one)
aimessage new -d -n docs "update the docs"   # start without attaching
```

Open the Mac app with `aimessage` (no arguments). It shows the same sessions, with a terminal for each. See [Sessions](sessions.md). Closing the window quits Guild, asking first if an agent is still working; open sessions resume the next time you start it.

## Where things live

Everything is under `~/.aimessage` (override the whole folder with `AIMESSAGE_HOME`).

| Path | Contents |
| --- | --- |
| `aimessage.db` | Sessions, settings, usage, activity, meetings, to-dos, saved prompts |
| `memory/memory.db` | The memory graph. Also `projects.toml`, `models/`, `spool.jsonl` and pre-tidy backups |
| `worktrees/` | One git worktree per session |
| `chat/` | Working folder for sessions started without a repo |
| `daemon/daemon.sock` | The daemon's Unix socket |
| `logs/daemon.log` | The daemon's log (rotates at 2 MB, keeps `.1` and `.2`) |
| `state/` | Per-session hook settings, rules files and hook de-duplication marks |
| `issues/` | Copies of images attached to issue reports |
| `pricing.json` | Optional Grok price table, see [Models and budget](models-and-budget.md) |

Settings are stored in `aimessage.db`. `aimessage config path` prints that file.

Under its earlier name, agentctl, this lived in `~/.agentctl`. The first start of Guild moves that folder to `~/.aimessage` and leaves `~/.agentctl` as a link to it; see [Upgrading from agentctl](upgrading.md).

## Next

- [Structured work](work.md) for how commissions plan, build, review and deliver.
- [Sessions](sessions.md) for errand statuses, worktrees and model changes.
- [Models and budget](models-and-budget.md) to set monthly limits.
- [Memory](memory.md) to see what is remembered between sessions.
