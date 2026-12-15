<p align="center">
  <img src="assets/header.svg" alt="agentctl: mission control for your coding agents" width="100%">
</p>

<p align="center">
  <b>Run Claude Code and Grok side by side, each task in its own git worktree, with memory that outlives every session and budgets that keep the bill honest.</b>
</p>

<p align="center">
  <img src="assets/walkthrough.gif" alt="Walkthrough: switching between sessions with the keyboard, then opening Analytics, To-dos and History" width="100%">
</p>

<p align="center"><sub>Switch sessions from the keyboard, then check spend and active time in Analytics, your To-dos, and the History of closed sessions.</sub></p>

<p align="center">
  <img src="assets/wizard.gif" alt="The new-session wizard: pick a repo, branch, model, effort and how it runs" width="100%">
</p>

<p align="center"><sub>Starting a session takes a few keystrokes: repo, branch, model, effort, then open it now or run it in the background.</sub></p>

---

Coding agents are good enough now that the bottleneck is you: five terminals, three branches, a half-remembered decision from last Tuesday, and no idea what this month's spend looks like. agentctl is the layer that sits above the agents and handles that. It does not replace Claude Code or Grok. It runs them, keeps them apart, keeps them informed, and shows you what they cost.

## Why agentctl

- **Parallel work without collisions.** Every session gets its own branch and git worktree, so five agents can work on five tasks in one repo at once. Ignored files such as `.env` are copied in, so each worktree runs.
- **Claude and Grok in one place.** Start the same prompt on both with `--compare` and diff the results, or pick the right agent per task. Switch models mid-session and agentctl hands over a summary.
- **Memory shared across sessions and agents.** Decisions, lessons and preferences are captured from your sessions into a local graph and fed back into the next one, for Claude and Grok alike. Say it once. Nothing leaves your machine.
- **Spend you can see and cap.** Monthly dollar and token budgets per agent, priced from real transcripts, shown live in the app header.
- **From prompt to pull request.** `agentctl ship` commits, pushes and opens a PR with a description drafted from the diff. Sessions track their PRs, CI and review comments, and close when the PR merges.
- **Know where the time went.** Hours by repo and day, built from what you and your agents actually did, ready for a timesheet.
- **Survives everything.** Sessions run under a daemon, not your terminal. Close the window, quit the app, lose the SSH connection: open sessions come back on the next start.

## How it fits together

```
   you ── Mac app ─┐                        ┌─ Claude Code ─ worktree ─ branch
                   ├─ agentctl daemon ──────┼─ Grok ──────── worktree ─ branch
   you ── CLI ─────┘   (one local socket)   └─ ...
                              │
              memory graph · budgets · analytics · git and GitHub
```

The Mac app and the command line are two front ends over one local daemon, one SQLite database and one memory store under `~/.agentctl`. Agents attach through hooks and an MCP server, so they use agentctl without you wiring anything per project.

## Install

The repository is a Homebrew tap and agentctl ships as a cask. There is no formula.

```bash
brew tap nickreck/agentctl https://github.com/nickreck/agentctl
brew install --cask nickreck/agentctl/agentctl
agentctl setup
```

The cask installs `Agentctl.app` and links the bundled command line onto your path as `agentctl`. It needs macOS 26 or later and `gh` (Homebrew installs it). Update with `agentctl update`, which runs `brew upgrade --cask nickreck/agentctl/agentctl` and restarts the daemon.

Install the agents separately. agentctl finds them by name and checks that each binary identifies as the right product:

```bash
brew install --cask claude-code grok-build
```

## First run

`agentctl setup` asks which agents to enable (`claude`, `grok` or both), offers to sign in to any that are signed out, asks for a folder that holds your git repositories, and installs memory hooks and the MCP server for both agents. Use `-y` for no questions, `--tools claude,grok` to choose, `--no-memory` to skip the memory wiring and `--dry-run` to change nothing. `agentctl doctor` then reports what is ready.

## Quick tour

```bash
agentctl                                   # open the Mac app
agentctl new -r my-repo "fix the login timeout"   # session in a new worktree, attached
agentctl ls                                # sessions and their status
agentctl "why is the login test flaky?"    # one shot in this terminal, no session
agentctl ship fix-login                    # commit, push, open a pull request
agentctl usage                             # monthly spend and tokens vs budgets
agentctl analytics --week --view time      # hours table
agentctl memory search "retry policy"      # search what past sessions learned
```

Detach from an attached session with Ctrl-\ (or your keymap's `back` key). The session keeps running. The Mac app and the command line share one daemon, one database and one memory store under `~/.agentctl`.

## Themes

<p align="center">
  <img src="assets/themes.svg" alt="The built-in color schemes: Day, Night, Auburn, Atlanta Falcons and Nordic" width="100%">
</p>

The Mac app colors the whole window and every terminal from a color scheme. Choose a built-in one (`system`, `day`, `night`, `auburn`, `falcons`, `nordic`) in Settings, Appearance, or with `agentctl config set active_scheme nordic`. `system` follows macOS light and dark.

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
| [Parity](docs/parity.md) | How agentctl compares with promptctl, and what is not done |

## Status

agentctl is a clean-room rewrite of promptctl. See [docs/parity.md](docs/parity.md) for what carries over, what changed on purpose and the known gaps.
