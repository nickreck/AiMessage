# Tour of the Mac app

Everything the app does, in the order you will meet it. The recordings below were made before the rename, so they may show the app's earlier name where the app now says Guild. One window holds all your work. A **commission** is something you ask for: a master makes a plan, you approve it, builders do the work, and you review one deliverable. An **errand** goes straight to one agent, in a chat or its terminal, with the developer tools (Ship, Change Model, Compare, the side-by-side lanes) to hand. You start them from the same three buttons.

## The work page

The work page lists every commission and errand, grouped by project, with **Needs me** first: a decision to make, or an errand that finished and is ready for you to review. Each card has a progress ring (a commission) or a status dot (an errand), the title, the project and a one-line status ("Building · 2 of 4 pieces", "Waiting for you", "Ready for review", "Merged"). Filters narrow it by project, by state (Needs me, Working, Done), by kind (commissions or errands) and, with teammates' items listed, by whose they are (Mine or Others, and a chip for each person). The Dock icon counts what Needs me lists. An errand is **Done** once its pull request is merged (or it is closed); done commissions and errands stay listed, greyed, under **Earlier** (**Show more** loads older ones), and **Past errands…** opens the history. While a commission or errand is open, the bar under the toolbar shows one pill per item and a menu with the same three ways to start.

Three buttons start work. **New commission** starts a commission. **Quick errand** opens a small panel: describe the problem, pick the project and the model, and one agent works on it in the background. **Mend a PR** opens a list of the project's open pull requests with their state ("CI failing · Changes requested", "Checks running", "All green", "Draft"). Pick one, choose what to fix (CI and comments, Failing CI or Review comments), add a note if it helps, pick a model and start. An agent works on the pull request's own branch in the background: it fixes what you chose, runs the tests, pushes, replies on each review thread it fixed and resolves it, and reports what it did and didn't fix. It never force-pushes, merges or opens a new pull request. New errand…, New errand in background… and Compare Claude and Grok… are in File, New and the palette. With nothing open, the start box on the right starts a commission or an errand.

Guide: [Structured work](work.md), [Quick mode](sessions.md#quick-mode)

## The request page

Click a request in the list on the left. Top to bottom:

- **Decisions** that need you, answered in place. A question card has a **You decide** button that hands the choice back to the master; a plan approval shows a summary and what changed, and can be approved or sent back with a reason.
- **Progress**: Planning, Waiting for your approval, Ready, Building, Reviewing, Delivered. Paused and cancelled requests look different.
- **Plan**: one row, folded away: the version, how old it is and how long it takes to read. Click it to read the whole plan, with the earlier versions and a line-by-line comparison.
- **Pieces**: the plan cut into pieces, with who builds each, where it stands and what it cost.
- **Deliverable**: the link to what was built, once there is one.
- **Spend**: "$1.20 of $5.00" with a bar, and the split between master and builder. **Change budget** is there too.
- **How involved do you want to be?** The same control as the New commission form, live: a change applies at once.
- **Message the master**: type to it at any time. **Chat with the master** at the top opens the conversation as a panel on the right; Esc or a click on the dimmed page closes it.
- **Activity**: what happened, in plain sentences, newest first, with filters.
- **Agents**, folded away: "Master: Opus 5.5", "Builder: Sonnet 4.5", with **Open session** to read an agent's chat.

The request menu (More) pauses and resumes, changes the budget, restarts an agent, opens the agents' chats (**Open session**) and cancels or closes the request.

Guide: [Structured work](work.md#in-the-mac-app)

## Projects

Projects are managed in **Settings > Projects**: **Add a project** takes a folder or a web address (and asks what to call it), the pencil renames it and the bin removes it from the list. The folder and its requests stay where they are.

## Spend

This month against your budget, per tool, then what each request cost. **Open full analytics** opens [Analytics](analytics.md) for the hours, tokens, models and everything else.

## Talk to an agent

An errand opens as a conversation drawn like a text thread: your messages on the right, the agent's replies on the left, tool calls as small rows you can expand. When a tool call needs approval you get an Allow or Deny card. The strip at the top shows the model, permission mode, cost, tokens, context left, branch and pull request.

Guide: [Chat view](sessions.md#chat-view)

## Start an errand by hand

Press `n` (or New, New errand…). Five quick questions: repo, branch, model and effort, how it runs, a name. Every session gets its own branch and git worktree, so agents never step on each other.

Guide: [The new-session wizard](sessions.md#the-new-session-wizard-mac-app)

## Run many at once

`cmd+]` and `cmd+[` walk your commissions and errands. `cmd+1` to `cmd+9` jump to a row. `cmd+k` finds any request or action by name.

Guide: [Sessions](sessions.md)

## Chat or terminal, your call

`shift+cmd+e` flips a session between the chat and the agent's own terminal. It resumes the same conversation, so nothing is lost.

Guide: [Chat view](sessions.md#chat-view)

## See and ship the changes

Run **Show changes** from `cmd+k` (or the Errand menu) to read the diff. `p` opens the Ship sheet: a commit message, a pull request title and body (or **Draft with AI**), and toggles for commit, push and open PR. Errands track their PR, CI and reviews. When the PR merges the errand closes and is listed as Done ("Merged"); it opens read-only, with **Reopen**.

Guide: [Shipping](shipping.md)

## Keep a to-do list that starts agents

`d` opens your to-dos. Filter by project or tag and add one with a three-step wizard. Every open to-do offers **Run as errand** (`Enter`: an agent works on it in the background) and **Plan as commission…** (`w`: a master plans it first).

Guide: [To-dos](todos.md)

## Know where the time and money went

`t` opens Analytics: active hours, spend, tokens, tool calls, models, workflow, git, memory, time, repos, branches and pull requests. Switch between day, week and month, or copy the hours as CSV for a timesheet. Spend and time are also listed per request, and Explore can group by request or by role (planner, builder, quick).

Guide: [Analytics](analytics.md) and [Models and budget](models-and-budget.md)

## And the rest

- **History** (`h`): closed sessions, with Reopen and Forget.
- **Palette** (`cmd+k`): go to a page or request, or run any action by typing.
- **Memory** (`m`): search what your agents learned in past sessions.
- **Doctor** (`shift+cmd+o`): checks that git, gh, your agents and memory are ready.
- **Themes**: pick or generate a color scheme in Settings, Appearance.

Guides: [Memory](memory.md), [Settings](settings.md), [Troubleshooting](troubleshooting.md), and the [keyboard cheat sheet](keyboard.md).
