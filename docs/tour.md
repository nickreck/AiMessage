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

`d` opens your to-dos. Filter by repo or tag, add one with a three-step wizard, then **Create & Run** to hand it to a session.

Guide: [To-dos](todos.md)

## Know where the time and money went

![Analytics](../assets/analytics.gif)

`t` opens Analytics: active hours, spend, tokens, tool calls, models, workflow, git, memory, time, repos, branches and pull requests. Switch between day, week and month, or copy the hours as CSV for a timesheet.

Guide: [Analytics](analytics.md) and [Models and budget](models-and-budget.md)

## And the rest

![History, palette, memory and doctor](../assets/more.gif)

- **History** (`h`): closed sessions, with Reopen and Forget.
- **Palette** (`cmd+k`): go to a session or run any action by typing.
- **Memory** (`m`): search what your agents learned in past sessions.
- **Doctor** (`shift+cmd+o`): checks that git, gh, your agents and memory are ready.
- **Themes**: pick or generate a color scheme in Settings, Appearance.

Guides: [Memory](memory.md), [Settings](settings.md), [Troubleshooting](troubleshooting.md), and the [keyboard cheat sheet](keyboard.md).
