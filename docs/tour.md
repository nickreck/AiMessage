# Tour of the Mac app

Everything the app does, in the order you will meet it. Each section is a short recording and a link to the full guide.

## Talk to an agent

![Chatting with a session](../assets/chat.gif)

A session opens as a conversation drawn like a text thread: your messages on the right, the agent's replies on the left, tool calls as small rows you can expand. When a tool call needs approval you get an Allow or Deny card. The strip at the top shows the model, permission mode, cost, tokens, context left, branch and pull request.

Guide: [Chat view](sessions.md#chat-view)

## Start a session

![The new-session wizard](../assets/wizard.gif)

Press `n`. Five quick questions: repo, branch, model and effort, how it runs, a name. Every session gets its own branch and git worktree, so agents never step on each other.

Guide: [The new-session wizard](sessions.md#the-new-session-wizard-mac-app)

## Hand off a problem

Press `a` (or click the bolt in the sidebar), describe the problem, paste a screenshot or drop a screen recording, and press Return. A quick session works on it in the background, in its own branch, and asks you at most two questions.

Guide: [Quick mode](sessions.md#quick-mode)

## Plan work before it is built

For something that needs thinking first, press `w` (or use the `+` menu in the sidebar, File, Plan Work, or the command palette). Five steps: the objective (with screenshots or logs if they help, and optionally what kind of work it is), the repo, where to start (from scratch or an open pull request), the autonomy, and the agents. A read-only manager then investigates your repository, keeps a versioned plan, and asks you only what it must. It appears in the sidebar as a work item with its own session nested under it.

The autonomy slider has five stops, from Loose to Strict. Under it, three lists say what that stop means: what the manager decides alone, what it decides and tells you, and what it asks you first. You can move it at any time on the work page, and it applies at once.

Click the work item to see its page: what needs you (questions, with a "You decide" button that hands the choice back, and plans waiting for your approval with a diff), where it stands, the plan and its earlier versions, a live feed of what the manager found and decided, and the agents with their cost. Type to the manager at the bottom of the page. Once the plan is approved the worker starts by itself and its chat opens under the work item, along with the worker's questions to the manager, its milestones and the manager's final report. "Start a separate session from this plan" (only before a worker exists) opens an ordinary session on the plan instead. The work menu pauses, resumes (which also reopens a session you closed by hand), restarts the manager or the worker and sets a cost cap. If the two agents go back and forth without the worker's branch changing, or the work reaches its cost cap, it pauses and asks you what to do.

The agents card also splits the spend between the manager and the worker. **Open Manager and Worker Side by Side** (in the work menu, the work row's context menu and the Session menu) shows both chats next to each other once the worker has started; the toolbar's split button, or the View menu, switches back to one at a time. A work chat's header shows the work's title: click it to go back to the work page. The worker's composer reminds you that what you type there is also passed to the manager.

A to-do can start as work too: press `w` on it in the To-dos sheet and the Plan Work sheet opens with its text filled in. The to-do links to the work item and finishes when the work is done or closed.

Guide: [Structured work](work.md), [To-dos](todos.md#planning-a-to-do-as-work)

## Run many at once

![Switching between sessions](../assets/sessions.gif)

`cmd+]` and `cmd+[` hop between open sessions. The list shows each one's status, branch and how many files changed. `cmd+k` finds any session by name.

Guide: [Sessions](sessions.md)

## Chat or terminal, your call

![Switching between chat and terminal](../assets/terminal.gif)

`shift+cmd+e` flips a session between the chat and the agent's own terminal. It resumes the same conversation, so nothing is lost.

Guide: [Chat view](sessions.md#chat-view)

## See and ship the changes

![Show changes and the Ship sheet](../assets/git.gif)

Run **Show changes** from `cmd+k` to read the diff. `p` opens the Ship sheet: a commit message, a pull request title and body (or **Draft with AI**), and toggles for commit, push and open PR. Sessions track their PR, CI and reviews, and close when it merges.

Guide: [Shipping](shipping.md)

## Keep a to-do list that starts agents

![To-dos](../assets/todos.gif)

`d` opens your to-dos. Filter by repo or tag, add one with a three-step wizard, then **Create & Run** to hand it to a session, or press `w` to plan it as structured work.

Guide: [To-dos](todos.md)

## Know where the time and money went

![Analytics](../assets/analytics.gif)

`t` opens Analytics: active hours, spend, tokens, tool calls, models, workflow, git, memory, time, repos, branches and pull requests. Switch between day, week and month, or copy the hours as CSV for a timesheet. Spend and time are also listed per work item, and Explore can group by work item or by role (manager, worker, quick).

Guide: [Analytics](analytics.md) and [Models and budget](models-and-budget.md)

## And the rest

![History, palette, memory and doctor](../assets/more.gif)

- **History** (`h`): closed sessions, with Reopen and Forget.
- **Palette** (`cmd+k`): go to a session or run any action by typing.
- **Memory** (`m`): search what your agents learned in past sessions.
- **Doctor** (`shift+cmd+o`): checks that git, gh, your agents and memory are ready.
- **Themes**: pick or generate a color scheme in Settings, Appearance.

Guides: [Memory](memory.md), [Settings](settings.md), [Troubleshooting](troubleshooting.md), and the [keyboard cheat sheet](keyboard.md).
