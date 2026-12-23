<p align="center">
  <img src="assets/header.svg" alt="Guild: AI coding your organization can govern" width="100%">
</p>

<p align="center">
  <b>AI coding your whole organization can govern. One easy app for the business people you hand AI tools to, control over the work and the spend, closer pairing with engineering, and no lock-in to one coding agent plan.</b>
</p>

<p align="center"><sub>Plan first, build in small pieces, review every piece, and see the cost before you commit.</sub></p>

<p align="center">
  <a href="https://nickreck.github.io/Guild/">Website</a> ·
  <a href="docs/README.md">Docs</a> ·
  <a href="CONTRIBUTING.md">Contribute</a>
</p>

The app is called Guild; its command is `guild`.

## Who it is for

You are giving AI coding tools to people who are not full-time engineers: product managers, analysts, designers, domain experts. That works only if someone can see and steer what happens. Guild is the Mac app those people work in, and the control point for the organization around them.

- **Govern the work and the cost.** Every plan carries an estimated cost before anyone approves it. Monthly dollar and token budgets cap the spend per agent. An independent reviewer checks every piece against its acceptance criteria. [Analytics](docs/analytics.md) show hours, tokens and money by project, and a slider sets how much the AI may decide alone.
- **Pair business with engineering.** A domain expert is asked only business questions, in plain words, and the technical decisions go to the master and to engineering. The result is one pull request that engineers review the usual way. [Cloud sync](docs/cloud-sync.md) shares commissions, rubrics, skills and memory across the team and shows them on a phone.
- **One interface, whatever the plan.** Claude Code and Grok Build run behind the same app (Grok work falls back to Cursor Agent when Grok Build is not available to the account). When your enterprise plan moves from one coding agent to another, the agent changes and how people work does not.

## Quick start

```bash
brew tap nickreck/guild https://github.com/nickreck/Guild
brew install --cask nickreck/guild/guild claude-code
guild setup        # sign in, pick a model, wire memory. Then:
guild              # open the app, press o, and you are working
```

Needs macOS 26 or later. Add `grok-build` to the install line if you use Grok. Check everything with `guild doctor`.

**Never opened it before?** Read [Getting started](docs/getting-started.md), watch the [tour of the app](docs/tour.md), then keep the [keyboard cheat sheet](docs/keyboard.md) handy.

## How the guild works

A **commission** is the careful way to work. You describe what you want and choose how involved to be. Then:

1. **Plan.** A read-only master studies your repository, asks only what it has to, and writes a plan with the acceptance criteria.
2. **Slice.** The plan is graded and cut into pieces, each with its own scope. Plain code routes every piece to the cheapest model that fits it and estimates the cost before you approve.
3. **Build.** One builder makes each piece in its own branch and git worktree, so several can work at once without colliding.
4. **Review.** An independent reviewer checks every piece against its acceptance criteria. Pieces that fail go back to their builder.
5. **Deliver.** The pieces are merged into one integration branch and delivered as one pull request. You review it and decide.

![A commission from the request to the plan approval, then its progress, agents and spend](assets/commission.gif)

An **errand** is the quick way: one agent, straight away, in a chat or its terminal. Commissions and errands sit in one window and start from the same New menu.

![The work page: Needs me first, filters, the list view, and a plan approved from its notification](assets/work.gif)

Read more: [Structured work](docs/work.md), [The factory](docs/factory.md), [Tour](docs/tour.md).

## What you get

| | |
| --- | --- |
| **Cost you see before you commit** | The plan carries an estimated cost range before you approve it, and monthly dollar and token budgets cap the spend. [Budgets](docs/models-and-budget.md) |
| **Work you can govern** | The How involved slider has nine positions, from free rein to strict. It sets what the master may decide alone, how closely it supervises, how strict review is and how much testing is required. [Choosing autonomy](docs/tutorials/choosing-autonomy.md) |
| **Built for business people and engineers** | One view, two audiences. A domain expert sees no key hints and is asked only business questions. An engineer sees the technical detail. [Settings](docs/settings.md) |
| **Any agent plan** | Claude Code and Grok Build behind one interface. Run one prompt on both with `--compare`, or pick the right agent per errand. [Compare agents](docs/how-to/compare-claude-and-grok.md) |
| **Commissions that are planned, built and reviewed** | A master plans, builders build one piece each, reviewers check every piece, and you review one deliverable. The work page shows what needs you first. [Structured work](docs/work.md), [The factory](docs/factory.md) |
| **Sessions that do not collide** | One branch and one git worktree per errand or piece, so five agents work in one repo at once. |
| **Errands, for the quick things** | One agent, straight away. Talk to it as a conversation. An errand is Done once its pull request merges. [Sessions](docs/sessions.md) |
| **Memory that carries lessons forward** | Decisions and lessons are captured and fed back into the next session. Local only. [Memory](docs/memory.md) |
| **Prompt to pull request** | Show the diff, then ship: commit, push and open a PR with an AI-drafted description. [Shipping](docs/shipping.md) |
| **To-dos that start agents** | Run a to-do as an errand, or plan it as a commission. [To-dos](docs/todos.md) |
| **Know where the time went** | Hours by repo and day, ready for a timesheet. [Analytics](docs/analytics.md) |
| **Keyboard first** | `cmd+k` goes to anything, `;` clicks anything. [Cheat sheet](docs/keyboard.md) |
| **Survives everything** | Sessions run under a daemon. Quit the app or lose SSH and they come back. |

## Everyday commands

```bash
guild                                          # open the Mac app
guild new -r my-repo "fix the login timeout"   # an errand: session in a new worktree, attached
guild ls                                       # sessions and their status
guild "why is the login test flaky?"           # one shot in this terminal, no session
guild ship fix-login                           # commit, push, open a pull request
guild todos add "retry flaky login test"       # add a to-do (then: todos run ID)
guild usage                                    # this month's spend vs budgets
guild memory search "retry policy"             # what past sessions learned
```

Commissions are best followed in the Mac app, and `guild work new` starts one from a terminal. Detach from an attached session with `ctrl+\`. It keeps running. All commands: [command line](docs/command-line.md).

## Why Guild

- **Governance built in.** Plan, cost estimate, independent review and one deliverable to approve, for every piece of work, whoever asked for it.
- **Small, scoped pieces.** Each piece names the paths it may touch, so builders work in parallel and their changes merge cleanly.
- **Engineering stays in the loop.** The work arrives as a pull request on your repository, built in its own branch and worktree.
- **No lock-in to one agent.** The interface, the memory and the budgets stay the same when the coding agent behind them changes.
- **Memory shared across sessions and agents.** Decisions, lessons and preferences are captured into a local graph and fed back into the next session, for Claude and Grok alike. Nothing leaves your machine except the model calls.
- **Spend you can see and cap.** Monthly dollar and token budgets per agent, priced from real transcripts, shown live in the app header.
- **Survives everything.** Sessions run under a daemon, not your terminal. Close the window, quit the app, lose the SSH connection: open sessions come back on the next start.

## How it fits together

```
   you ── Mac app ─┐                        ┌─ master ──── (read-only)
                   ├─ guild daemon ──────┼─ builders ── worktree ─ branch (one per piece)
   you ── CLI ─────┘   (one local socket)   ├─ reviewers ─ (one per piece)
                              │             └─ errands ─── Claude or Grok ─ worktree ─ branch
              memory graph · budgets · analytics · git and GitHub
```

The Mac app and the command line are two front ends over one local daemon, one SQLite database and one memory store under `~/.guild`. Agents attach through hooks and an MCP server, so they use Guild without you wiring anything per project.

## Install in detail

The repository is a Homebrew tap and Guild ships as a cask. There is no formula.

```bash
brew tap nickreck/guild https://github.com/nickreck/Guild
brew install --cask nickreck/guild/guild
guild setup
```

The cask installs `Guild.app` and links the bundled command line onto your path as `guild`. It needs macOS 26 or later and `gh` (Homebrew installs it). Update with `guild update`, which runs `brew upgrade --cask nickreck/guild/guild` and restarts the daemon.

Install the agents separately. Guild finds them by name and checks that each binary identifies as the right product:

```bash
brew install --cask claude-code grok-build
```

Keep it current with `guild update`; see [Upgrading](docs/upgrading.md).

`guild setup` asks which agents to enable (`claude`, `grok` or both), offers to sign in to any that are signed out, asks for a folder that holds your git repositories, and installs memory hooks and the MCP server for both agents. Use `-y` for no questions, `--tools claude,grok` to choose, `--no-memory` to skip the memory wiring and `--dry-run` to change nothing. `guild doctor` then reports what is ready.

## Themes

<p align="center">
  <img src="assets/themes.svg" alt="The built-in color schemes: Day, Night, Auburn, Atlanta Falcons and Nordic" width="100%">
</p>

The Mac app colors the whole window and every terminal from a color scheme. Choose a built-in one (`system`, `day`, `night`, `auburn`, `falcons`, `nordic`) in Settings, Appearance, or with `guild config set active_scheme nordic`. `system` follows macOS light and dark.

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
| Share work with your team and use it from your phone | [Cloud sync](docs/cloud-sync.md) |
| Build on it | [Daemon API](docs/api.md), [Events](docs/events.md), [Development](docs/development.md), [Releasing](docs/releasing.md) |
