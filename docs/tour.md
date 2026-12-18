# Tour of the Mac app

Everything the app does, in the order you will meet it. The app is built for the person who wants something built, not for the person watching an agent type: you describe what you want, a planner makes a plan, you approve it, builders do the work, and you review one deliverable. The developer tools are still there, one switch away.

Some of the recordings below show the earlier, session-first app. They are marked and still describe the developer view.

## Home

The first thing you see. Three lanes:

- **Needs you**: every decision and approval waiting on you, across all requests. Questions, plan approvals and budget approvals are answerable right here, with the same cards as on the request page. When there is nothing, the lane is not shown.
- **In progress**: one card per request with its title, project, where it is (Planning, Waiting for your approval, Ready, Building, Reviewing), what it has spent against its budget, the planner's name, and the newest thing that happened. Click a card to open the request.
- **Delivered**: what is finished, with its deliverable links (the pull requests), what it cost and how long it took.

With no requests yet, Home invites the first one.

Guide: [Structured work](work.md#in-the-mac-app)

## New request

Press `n` (or `cmd+n`, or click **New request** at the top of the sidebar, or File, New Request, or `cmd+k`). It is the one way to start work. One roomy sheet:

- **What do you want?** Say it in your own words. Paste or drop screenshots, logs and screen recordings (a recording brings stills of itself).
- **Which project?** Your repositories, by name. **Add a project** takes a folder or a web address to copy.
- **Fast lane.** A switch for small fixes: no planning, one quick builder starts right away. It hides the questions below.
- **How involved do you want to be?** The five-stop slider, with three lists under it that say what the planner decides alone, what it decides and tells you, and what it asks you first. You can move it any time later.
- **Who plans it?** A Claude model for the planner, with a short hint about its cost, and how much care it takes. The default comes from Settings.
- **Budget.** The most the request may spend. The request pauses and asks you at 100%, with a warning at 80%. Empty uses the default from Settings.

`cmd+return` starts it. The app remembers your last choices.

Guide: [Structured work](work.md), [Quick mode](sessions.md#quick-mode)

## The request page

Click a request in the rail (the slim column of icons on the left; the sidebar button in the toolbar widens it into a list with names). Top to bottom:

- **Decisions** that need you, answered in place. A question card has a **You decide** button that hands the choice back to the planner; a plan approval shows a summary and what changed, and can be approved or sent back with a reason.
- **Progress**: Planning, Waiting for your approval, Ready, Building, Reviewing, Delivered. Paused and cancelled requests look different.
- **Plan**: one row, folded away: the version, how old it is and how long it takes to read. Click it to read the whole plan, with the earlier versions and a line-by-line comparison.
- **Tasks**: the plan cut into tasks, with who builds each, where it stands and what it cost.
- **Deliverable**: the link to what was built, once there is one.
- **Spend**: "$1.20 of $5.00" with a bar, and the split between planner and builder. **Change budget** is there too.
- **How involved do you want to be?** The slider, live.
- **Message the planner**: type to it at any time. **Chat with the planner** at the top opens the conversation as a panel on the right; Esc or a click on the dimmed page closes it.
- **Activity**: what happened, in plain sentences, newest first, with filters.
- **Agents**, folded away: "Planner: Opus 5.5", "Builder: Sonnet 4.5", with **Open in developer view** to read an agent's chat.

The request menu (More) pauses and resumes, changes the budget, restarts an agent, opens the agents in the developer view and cancels or closes the request.

Guide: [Structured work](work.md#in-the-mac-app)

## Needs you

The second icon of the rail (and the second row of the sidebar), with a badge of how many decisions are waiting. The same decisions as Home's first lane, on a page of their own. The dock badge and system notifications use the same count: "Needs your decision", "Plan ready for your approval", "Delivered".

## Projects

Your repositories as projects: how many requests are active and delivered, and what they cost. Click one to see its requests, start a new request in it or show it in Finder. **Add a project** takes a folder or a web address.

## Spend

This month against your budget, per tool, then what each request cost. **Open full analytics** opens [Analytics](analytics.md) for the hours, tokens, models and everything else.

## Under the hood

The Factory / Developer switch in the window header (also `shift+cmd+u`, View, Switch to Developer View, or Settings, General, View) puts the developer app back as a whole: the Sessions list with past sessions, New session (`n`), Compare Claude and Grok (`v`), Ship, Change Model and the rest, and the side-by-side toggle in the toolbar. Everything below this heading in the tour is the Developer view. Factory is the default. With it off, **Open in developer view** on a request's agents still opens that agent's chat directly.

## Talk to an agent

![Chatting with a session](../assets/chat.gif)

A session opens as a conversation drawn like a text thread: your messages on the right, the agent's replies on the left, tool calls as small rows you can expand. When a tool call needs approval you get an Allow or Deny card. The strip at the top shows the model, permission mode, cost, tokens, context left, branch and pull request.

Guide: [Chat view](sessions.md#chat-view)

## Start a session by hand

![The new-session wizard](../assets/wizard.gif)

In the Developer view, press `n`. Five quick questions: repo, branch, model and effort, how it runs, a name. Every session gets its own branch and git worktree, so agents never step on each other.

Guide: [The new-session wizard](sessions.md#the-new-session-wizard-mac-app)

## Run many at once

![Switching between sessions](../assets/sessions.gif)

`cmd+]` and `cmd+[` walk the rail (or the sidebar). `cmd+1` to `cmd+9` jump to an item: Home, Needs you, Projects, History, then the requests in progress. `cmd+k` finds any request, page or action by name.

Guide: [Sessions](sessions.md)

## Chat or terminal, your call

![Switching between chat and terminal](../assets/terminal.gif)

`shift+cmd+e` flips a session between the chat and the agent's own terminal. It resumes the same conversation, so nothing is lost.

Guide: [Chat view](sessions.md#chat-view)

## See and ship the changes

![Show changes and the Ship sheet](../assets/git.gif)

In the developer view, run **Show changes** from `cmd+k` to read the diff. `p` opens the Ship sheet: a commit message, a pull request title and body (or **Draft with AI**), and toggles for commit, push and open PR. Sessions track their PR, CI and reviews, and close when it merges.

Guide: [Shipping](shipping.md)

## Keep a to-do list that starts agents

![To-dos](../assets/todos.gif)

`d` opens your to-dos. Filter by repo or tag, add one with a three-step wizard, then **Create & Run** to hand it to an agent, or press `w` to make it a request with a planner.

Guide: [To-dos](todos.md)

## Know where the time and money went

![Analytics](../assets/analytics.gif)

`t` opens Analytics: active hours, spend, tokens, tool calls, models, workflow, git, memory, time, repos, branches and pull requests. Switch between day, week and month, or copy the hours as CSV for a timesheet. Spend and time are also listed per request, and Explore can group by request or by role (planner, builder, quick).

Guide: [Analytics](analytics.md) and [Models and budget](models-and-budget.md)

## And the rest

![History, palette, memory and doctor](../assets/more.gif)

- **History** (`h`): closed sessions, with Reopen and Forget.
- **Palette** (`cmd+k`): go to a page or request, or run any action by typing.
- **Memory** (`m`): search what your agents learned in past sessions.
- **Doctor** (`shift+cmd+o`): checks that git, gh, your agents and memory are ready.
- **Themes**: pick or generate a color scheme in Settings, Appearance.

Guides: [Memory](memory.md), [Settings](settings.md), [Troubleshooting](troubleshooting.md), and the [keyboard cheat sheet](keyboard.md).
