# agentctl

One screen for Claude Code and Grok. agentctl is a Mac app and a command line over one local daemon. Each session runs in its own git worktree, is quit by closing the window (it asks first if an agent is still working, and open sessions resume next start), and counts spend and tokens against monthly budgets you set. A memory service remembers decisions and lessons across sessions and across both agents.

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
