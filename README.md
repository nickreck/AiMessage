<p align="center">
  <img src="assets/header.svg" alt="AiMessage: mission control for your coding agents" width="100%">
</p>

<p align="center">
  <b>Run Claude Code and Grok side by side, each task in its own git worktree, with memory that outlives every session and budgets that keep the bill honest.</b>
</p>

<p align="center">
  <img src="assets/chat.gif" alt="Chatting with a Claude session: tool calls and a formatted reply" width="100%">
</p>

<p align="center"><sub>Every session is a conversation, drawn like a text thread: your prompt, the agent's tool calls, then its answer.</sub></p>

<p align="center">
  <img src="assets/wizard.gif" alt="The new-session wizard: repo, branch, model, effort, how it runs, name" width="100%">
</p>

<p align="center"><sub>Starting a session takes a few keystrokes: repo, branch, model, effort, open it now or run it in the background, then a name.</sub></p>

<p align="center">
  <img src="assets/sessions.gif" alt="Switching between sessions with the keyboard" width="100%">
</p>

<p align="center"><sub>Run several agents at once and hop between them with the keyboard. Each has its own branch and worktree.</sub></p>

<p align="center">
  <img src="assets/terminal.gif" alt="Switching a session between chat and terminal" width="100%">
</p>

<p align="center"><sub>Flip any session between the chat view and the real terminal at any time.</sub></p>

<p align="center">
  <img src="assets/git.gif" alt="Show changes and the Ship sheet" width="100%">
</p>

<p align="center"><sub>See what an agent changed, then commit, push and open a pull request from one sheet.</sub></p>

<p align="center">
  <img src="assets/todos.gif" alt="Filtering to-dos, the new to-do wizard, and running one as a session" width="100%">
</p>

<p align="center"><sub>Keep a to-do list per repo, tag and prioritise it, and press Create &amp; Run to start a session on one.</sub></p>

<p align="center">
  <img src="assets/analytics.gif" alt="Analytics: spend, tokens, tools, models, git, memory, time, repos and pull requests" width="100%">
</p>

<p align="center"><sub>Analytics: spend, tokens, tools, models, workflow, git, memory, time, repos, branches and pull requests.</sub></p>

<p align="center">
  <img src="assets/more.gif" alt="History, the command palette, Memory and Doctor" width="100%">
</p>

<p align="center"><sub>History of closed sessions, the Go-to palette, shared Memory and Doctor.</sub></p>

---

Coding agents are good enough now that the bottleneck is you: five terminals, three branches, a half-remembered decision from last Tuesday, and no idea what this month's spend looks like. AiMessage is the layer that sits above the agents and handles that. It does not replace Claude Code or Grok. It runs them, keeps them apart, keeps them informed, and shows you what they cost.

## Why AiMessage

- **Parallel work without collisions.** Every session gets its own branch and git worktree, so five agents can work on five tasks in one repo at once. Ignored files such as `.env` are copied in, so each worktree runs.
- **Claude and Grok in one place.** Start the same prompt on both with `--compare` and diff the results, or pick the right agent per task. Switch models mid-session and AiMessage hands over a summary.
- **Memory shared across sessions and agents.** Decisions, lessons and preferences are captured from your sessions into a local graph and fed back into the next one, for Claude and Grok alike. Say it once. Nothing leaves your machine.
- **Spend you can see and cap.** Monthly dollar and token budgets per agent, priced from real transcripts, shown live in the app header.
- **From prompt to pull request.** `aimessage ship` commits, pushes and opens a PR with a description drafted from the diff. Sessions track their PRs, CI and review comments, and close when the PR merges.
- **Know where the time went.** Hours by repo and day, built from what you and your agents actually did, ready for a timesheet.
- **Survives everything.** Sessions run under a daemon, not your terminal. Close the window, quit the app, lose the SSH connection: open sessions come back on the next start.

## How it fits together

```
   you ── Mac app ─┐                        ┌─ Claude Code ─ worktree ─ branch
                   ├─ aimessage daemon ──────┼─ Grok ──────── worktree ─ branch
   you ── CLI ─────┘   (one local socket)   └─ ...
                              │
              memory graph · budgets · analytics · git and GitHub
```

The Mac app and the command line are two front ends over one local daemon, one SQLite database and one memory store under `~/.aimessage`. Agents attach through hooks and an MCP server, so they use AiMessage without you wiring anything per project.

## Install

The repository is a Homebrew tap and AiMessage ships as a cask. There is no formula.

```bash
brew tap nickreck/aimessage https://github.com/nickreck/AiMessage
brew install --cask nickreck/aimessage/aimessage
aimessage setup
```

The cask installs `AiMessage.app` and links the bundled command line onto your path as `aimessage`. It needs macOS 26 or later and `gh` (Homebrew installs it). Update with `aimessage update`, which runs `brew upgrade --cask nickreck/aimessage/aimessage` and restarts the daemon.

Install the agents separately. AiMessage finds them by name and checks that each binary identifies as the right product:

```bash
brew install --cask claude-code grok-build
```

### Upgrading from agentctl

AiMessage is the new name of agentctl. Nothing needs to be done by hand:

- Replace the old cask with the new one. Quit the old daemon first: the new app moves `~/.agentctl` to `~/.aimessage` on its first start (the database becomes `aimessage.db`, and `~/.agentctl` is left as a link to the new folder), and asks a still-running old daemon to quit before it does.

  ```bash
  agentctl quit                    # the old command; stops the old daemon
  brew uninstall --cask agentctl   # removes the old app, keeps your data
  brew untap nickreck/agentctl     # the tap had the old repository's name
  brew tap nickreck/aimessage https://github.com/nickreck/AiMessage
  brew install --cask nickreck/aimessage/aimessage
  aimessage setup
  ```

  From then on `aimessage update` upgrades it.
- Memory wiring is redone: the old hooks, status line, Grok hook file and `agentctl-memory` server in `~/.claude` and `~/.grok` are replaced by the new ones. Other hooks and servers are left alone.
- The command is now `aimessage`. The environment variables are `AIMESSAGE_*`; the old `AGENTCTL_*` names are still read.
- Not carried over: macOS permissions granted to the old app (Screen Recording, Accessibility, notifications) and the app's own window preferences, because the app has a new identity.

## First run

`aimessage setup` asks which agents to enable (`claude`, `grok` or both), offers to sign in to any that are signed out, asks for a folder that holds your git repositories, and installs memory hooks and the MCP server for both agents. Use `-y` for no questions, `--tools claude,grok` to choose, `--no-memory` to skip the memory wiring and `--dry-run` to change nothing. `aimessage doctor` then reports what is ready.

## Quick tour

```bash
aimessage                                   # open the Mac app
aimessage new -r my-repo "fix the login timeout"   # session in a new worktree, attached
aimessage ls                                # sessions and their status
aimessage "why is the login test flaky?"    # one shot in this terminal, no session
aimessage ship fix-login                    # commit, push, open a pull request
aimessage usage                             # monthly spend and tokens vs budgets
aimessage analytics --week --view time      # hours table
aimessage memory search "retry policy"      # search what past sessions learned
```

Detach from an attached session with Ctrl-\ (or your keymap's `back` key). The session keeps running. The Mac app and the command line share one daemon, one database and one memory store under `~/.aimessage`.

## Themes

<p align="center">
  <img src="assets/themes.svg" alt="The built-in color schemes: Day, Night, Auburn, Atlanta Falcons and Nordic" width="100%">
</p>

The Mac app colors the whole window and every terminal from a color scheme. Choose a built-in one (`system`, `day`, `night`, `auburn`, `falcons`, `nordic`) in Settings, Appearance, or with `aimessage config set active_scheme nordic`. `system` follows macOS light and dark.

To make your own, tweak any scheme with the color pickers (six colors, with live contrast checks) and save it under a new name, or let AI do it: type a description such as "warm dusk" and press Generate, and Claude fills in a palette for you to adjust and save. See [Settings](docs/settings.md#color-schemes).

## Documentation

| Guide | What it covers |
| --- | --- |
| [Getting started](docs/getting-started.md) | Install, setup, first session, where data lives |
| [Sessions](docs/sessions.md) | Starting, comparing, attaching, statuses, worktrees, retry, model changes, history |
| [Settings](docs/settings.md) | Every setting, color schemes, keymap, tools |
| [Models and budget](docs/models-and-budget.md) | Choosing models, monthly spend and token budgets, pricing |
| [Shipping](docs/shipping.md) | Commit, push, pull requests, merge, issue reports |
| [Analytics](docs/analytics.md) | Time reports, tokens and spend, tool use, an explorer for any split, history import, meetings |
| [Memory](docs/memory.md) | What is stored, MCP tools, search, projects, embeddings |
| [Troubleshooting](docs/troubleshooting.md) | Doctor, sockets, hooks, embeddings, budgets |
| [Command line](docs/command-line.md) | Every command and flag |
| [Events](docs/events.md) | Hook events, token enrichment fields |
| [Daemon API](docs/api.md) | Socket, events, attach frames, routes, OpenAPI |
| [Development](docs/development.md) | Layout, build and test, CI |
| [Releasing](docs/releasing.md) | Version files, automated releases, cask |
| [Parity](docs/parity.md) | How AiMessage compares with promptctl, and what is not done |

## Status

AiMessage is a clean-room rewrite of promptctl. See [docs/parity.md](docs/parity.md) for what carries over, what changed on purpose and the known gaps.
