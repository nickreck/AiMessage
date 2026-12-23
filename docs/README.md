# Guild docs

Guild is how an organization hands AI coding tools to business teams and stays in control. People get one easy app. A master plans the work, builders make it in their own worktrees, reviewers check every piece, and one pull request goes to engineering. You see the plan, its cost and the spend, and the app works the same when you change coding agent plans. These pages explain how to use it and how it works.

The app is called Guild; its command is `guild`.

Commissions come first here, because a commission is the careful way to work. An errand, one agent started straight away, is the quick way.

## I just want to use it

| Read | When |
| --- | --- |
| [Getting started](getting-started.md) | Install, run setup, start your first commission and your first errand |
| [Tour of the Mac app](tour.md) | See every feature, in the order you will meet it |
| [Keyboard cheat sheet](keyboard.md) | Drive the app without the mouse |
| [To-dos](todos.md) | Keep a list that starts agents |
| [Shipping](shipping.md) | Commit, push, pull request, merge |
| [Troubleshooting](troubleshooting.md) | Something is not working |

## I want to understand how the guild works

| Read | When |
| --- | --- |
| [Structured work](work.md) | Commissions: a read-only master plans, an autonomy slider decides what it asks you, builders and reviewers do the rest |
| [The factory](factory.md) | The master grades and slices a plan into pieces; code routes each piece to the cheapest fitting model and estimates the cost |
| [Memory](memory.md) | What is remembered and how agents use it |
| [Skills](skills.md) | Give sessions database or cloud access: instructions, tools and credentials kept in the Keychain |
| [Sessions](sessions.md) | Errands: worktrees, statuses, compare, retry, model changes, history |
| [Bugs](bugs.md) | Bugs found after delivery: filing, triage, severity, category, impact, area, fixing |
| [Linked work](links.md) | How commissions and errands link to each other (builds on, related to) and the work map |
| [Models and budget](models-and-budget.md) | Choosing models, monthly spend and token limits |
| [Analytics](analytics.md) | Hours, tokens, spend, tools, pull requests |
| [Settings](settings.md) | Every setting, color schemes, the keymap |
| [Command line](command-line.md) | Every command and flag |
| [Upgrading](upgrading.md) | Keep Guild up to date |

## I want to build on it or work on it

New to the project? Read [CONTRIBUTING.md](https://github.com/nickreck/Guild/blob/master/CONTRIBUTING.md) first.

| Read | When |
| --- | --- |
| [Daemon API](api.md) | Talk to the daemon over its socket |
| [Events](events.md) | Hook events and token fields |
| [Development](development.md) | Layout, build, test, CI |
| [Releasing](releasing.md) | Versions, automated releases, the cask |
