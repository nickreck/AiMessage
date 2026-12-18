<p align="center">
  <img src="assets/header.svg" alt="AiMessage: mission control for your coding agents" width="100%">
</p>

<p align="center">
  <b>Run Claude Code and Grok side by side, each task in its own git worktree, with memory that outlives every session and budgets that keep the bill honest.</b>
</p>

<p align="center">
  <img src="assets/chat.gif" alt="Chatting with a Claude session: tool calls and a formatted reply" width="100%">
</p>

<p align="center"><sub>Every session is a conversation, drawn like a text thread.</sub></p>

## Quick start

```bash
brew tap nickreck/aimessage https://github.com/nickreck/AiMessage
brew install --cask nickreck/aimessage/aimessage claude-code
aimessage setup        # sign in, pick a model, wire memory. Then:
aimessage              # open the app, press n, and you are working
```

Needs macOS 26 or later. Add `grok-build` to the install line if you use Grok. Check everything with `aimessage doctor`.

**Never opened it before?** Watch the [tour of the app](docs/tour.md), then keep the [keyboard cheat sheet](docs/keyboard.md) handy.

## What you get

| | |
| --- | --- |
| **Sessions that do not collide** | One branch and one git worktree per task, so five agents work in one repo at once. |
| **Chat or terminal** | Talk to an agent as a conversation, or flip to its real terminal with `shift+cmd+e`. |
| **Requests, not sessions** | Say what you want in a New request: a read-only planner makes the plan, you choose how involved to be, builders do the work, and you review the deliverable. Home shows what needs you, what is in progress and what was delivered; the fast lane skips planning for small fixes. The session list, chat and terminal are one switch away under the hood. [Structured work](docs/work.md), [Tour](docs/tour.md) |
| **To-dos that start agents** | Press **Create & Run** on a to-do to start a session on it. [To-dos](docs/todos.md) |
| **Prompt to pull request** | Show the diff, then ship: commit, push and open a PR with an AI-drafted description. [Shipping](docs/shipping.md) |
| **Claude and Grok together** | Run one prompt on both with `--compare`, or pick the right agent per task. |
| **Shared memory** | Decisions and lessons are captured and fed back into the next session. Local only. [Memory](docs/memory.md) |
| **Spend you can see and cap** | Monthly dollar and token budgets, priced from real transcripts. [Budgets](docs/models-and-budget.md) |
| **Know where the time went** | Hours by repo and day, ready for a timesheet. [Analytics](docs/analytics.md) |
| **Keyboard first** | `cmd+k` goes to anything, `;` clicks anything. [Cheat sheet](docs/keyboard.md) |
| **Survives everything** | Sessions run under a daemon. Quit the app or lose SSH and they come back. |

## Everyday commands

```bash
aimessage                                          # open the Mac app
aimessage new -r my-repo "fix the login timeout"   # session in a new worktree, attached
aimessage ls                                       # sessions and their status
aimessage "why is the login test flaky?"           # one shot in this terminal, no session
aimessage ship fix-login                           # commit, push, open a pull request
aimessage todos add "retry flaky login test"       # add a to-do (then: todos run ID)
aimessage usage                                    # this month's spend vs budgets
aimessage memory search "retry policy"             # what past sessions learned
```

Detach from an attached session with `ctrl+\`. It keeps running. All commands: [command line](docs/command-line.md).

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

## Install in detail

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

Coming from agentctl? See [Upgrading from agentctl](docs/upgrading.md).

`aimessage setup` asks which agents to enable (`claude`, `grok` or both), offers to sign in to any that are signed out, asks for a folder that holds your git repositories, and installs memory hooks and the MCP server for both agents. Use `-y` for no questions, `--tools claude,grok` to choose, `--no-memory` to skip the memory wiring and `--dry-run` to change nothing. `aimessage doctor` then reports what is ready.

## Themes

<p align="center">
  <img src="assets/themes.svg" alt="The built-in color schemes: Day, Night, Auburn, Atlanta Falcons and Nordic" width="100%">
</p>

The Mac app colors the whole window and every terminal from a color scheme. Choose a built-in one (`system`, `day`, `night`, `auburn`, `falcons`, `nordic`) in Settings, Appearance, or with `aimessage config set active_scheme nordic`. `system` follows macOS light and dark.

To make your own, tweak any scheme with the color pickers (six colors, with live contrast checks) and save it under a new name, or let AI do it: type a description such as "warm dusk" and press Generate, and Claude fills in a palette for you to adjust and save. See [Settings](docs/settings.md#color-schemes).

## Documentation

Start at the [docs index](docs/README.md). The short version:

| If you want to | Read |
| --- | --- |
| Get going | [Getting started](docs/getting-started.md), [Tour of the app](docs/tour.md) |
| Go faster | [Keyboard cheat sheet](docs/keyboard.md), [To-dos](docs/todos.md) |
| Ship work | [Shipping](docs/shipping.md) |
| Understand a feature | [Sessions](docs/sessions.md), [Models and budget](docs/models-and-budget.md), [Analytics](docs/analytics.md), [Memory](docs/memory.md), [Settings](docs/settings.md) |
| Look something up | [Command line](docs/command-line.md), [Troubleshooting](docs/troubleshooting.md) |
| Build on it | [Daemon API](docs/api.md), [Events](docs/events.md), [Development](docs/development.md), [Releasing](docs/releasing.md) |
