# Tour of the Mac app

Everything the app does, in the order you will meet it. One window holds all your work. A **commission** is something you ask for: a master makes a plan, you approve it, builders do the work, and you review one deliverable. An **errand** goes straight to one agent, in a chat or its terminal, with the developer tools (Ship, Change Model, Compare, the side-by-side lanes) to hand. You start them from the same three buttons.

## The work page

The work page lists every commission and errand, grouped by project, with **Needs me** first: a decision to make, or an errand that finished and is ready for you to review. Each card has a progress ring (a commission) or a status dot (an errand), the title, the project and a one-line status ("Building · 2 of 4 pieces", "Waiting for you", "Ready for review", "Merged"). Filters narrow it by project, by state (Needs me, Working, Done), by kind (commissions or errands) and, with teammates' items listed, by whose they are (Mine or Others, and a chip for each person). The Dock icon counts what Needs me lists. An errand is **Done** once its pull request is merged (or it is closed); done commissions and errands stay listed, greyed, under **Earlier** (**Show more** loads older ones), and **Past errands…** opens the history. While a commission or errand is open, the bar under the toolbar shows one pill per item and a menu with the same three ways to start.

Three buttons start work. **New commission** starts a commission. **Quick errand** opens a small panel: describe the problem, pick the project and the model, and one agent works on it in the background. **Also change**, in this panel and in the start box, adds more projects, so one commission or errand can change, say, the Mac app and the iPhone app; each project gets its own pull request, and the work list shows the projects joined with " + ". **Mend a PR** opens a list of the project's open pull requests with their state ("CI failing · Changes requested", "Checks running", "All green", "Draft"). Pick one, choose what to fix (CI and comments, Failing CI or Review comments), add a note if it helps, pick a model and start. An agent works on the pull request's own branch in the background: it fixes what you chose, runs the tests, pushes, replies on each review thread it fixed and resolves it, and reports what it did and didn't fix. It never force-pushes, merges or opens a new pull request. New errand…, New errand in background… and Compare Claude and Grok… are in File, New and the palette. With nothing open, the start box on the right starts a commission or an errand.

![The work page: Needs me first, filters, the list view, and a plan approved from its notification](https://raw.githubusercontent.com/nickreck/Guild/master/assets/work.gif)

Guide: [Structured work](work.md), [Quick mode](sessions.md#quick-mode)

## The request page

Click a request in the list on the left. It is one page: the title and a **progress band** (where it stands in words, a bar and the steps Planning, Waiting for your approval, Ready, Building, Reviewing, Delivered) stay at the top while the rest scrolls. The page has four blocks, and the request's stage sets their order and which of them start open:

- **Needs you** comes first, and only when something waits for you: **Decisions** (a question card has a **You decide** button that hands the choice back to the master; a plan approval shows a summary and what changed, and can be approved or sent back with a reason), questions waiting on the master and other notices.
- **Outcome**: the **Summary** once delivered, **Deliverables** (the pull request with its checks, comments and next step, plus its description and Mend runs, folded away) and the **Review of the whole change**. Each one appears only when it has something to show.
- **The work**: **What you asked for** and the **Plan**, one row each. They start open while planning and fold once building starts. The plan row shows its version, how old it is and how long it takes to read; open it for the whole plan, the earlier versions and a line-by-line comparison. The master's agent row sits under the plan. Then the **Pieces**: the plan cut into pieces, each with who builds it, where it stands, how it was graded and what it cost. Each piece shows its own builder and reviewer agents in its row, and **Details** on a piece shows what it has to meet, where it may work and what happened on it. A request without a board shows its worker agent under the plan. Any other agent is listed once under **Other agents**, so every agent appears exactly once.
- **History and spend** is one folded group, closed by default. Its label gives the spend in one line ("$1.20 of $5.00", or "Nothing spent yet"). Open it for the spend card with the split between master and builder and **Change budget**, the **Activity** in plain sentences (newest first, with filters), and the **Questions** and **Bugs** lists, each with its own fold.

The stage sets the order:

- **Planning** (waiting for the plan, the plan is ready for your approval, or it is ready to build): Needs you, then The work with the request and the plan open, then Outcome if there is any, then History and spend.
- **Building**: Needs you, then The work with the pieces open (the request and the plan are folded, but the master's agent row stays visible), then Outcome, then History and spend.
- **Delivered** (and cancelled): Needs you, then Outcome open, then The work folded behind a line that says where the pieces stand, then History and spend.

**Chat with the master** at the top opens the conversation as a panel on the right; Esc or a click on the dimmed page closes it. The keys `alt+cmd+]` and `alt+cmd+[` jump to the next and previous section.

**How involved do you want to be?** and **Related work** are not on the page. They are in **Commission settings…**, in the request's More menu. How involved is the same control as the New commission form, and a change applies at once. Related work lists other work in the same project, and it is hidden for a read-only request. A closed or cancelled request shows How involved dimmed and cannot be changed.

The request menu (More) pauses and resumes, changes the budget, opens **Commission settings…**, opens the agents' chats (**Open session**) and cancels or closes the request.

![A commission from the request to the plan approval, then its progress, agents and spend](https://raw.githubusercontent.com/nickreck/Guild/master/assets/commission.gif)

Guide: [Structured work](work.md#in-the-mac-app)

## Projects

Projects are managed in **Settings > Projects**: **Add a project** takes a folder or a web address (and asks what to call it), the pencil renames it and the bin removes it from the list. The folder and its requests stay where they are.

## Talk to an agent

An errand opens as a conversation drawn like a text thread: your messages on the right, the agent's replies on the left, the tool calls between replies folded into one closed Tools dropdown (moving dots while calls are still coming in) that you open to see each call and expand it. When a tool call needs approval you get an Allow or Deny card. The strip at the top shows the model, permission mode, cost, tokens, context left, branch and pull request.

![A Quick errand started from the work page, then its chat while the agent works](https://raw.githubusercontent.com/nickreck/Guild/master/assets/errand.gif)

Guide: [Chat view](sessions.md#chat-view)

## Start an errand by hand

Press `o` (or `cmd+n`, or File, New Errand…). Five quick questions: repo, branch, model and effort, how it runs, a name. Every session gets its own branch and git worktree, so agents never step on each other.

Guide: [The new-session wizard](sessions.md#the-new-session-wizard-mac-app)

## Run many at once

`cmd+]` and `cmd+[` walk your commissions and errands. `cmd+1` to `cmd+9` jump to a row. `cmd+k` finds any request or action by name.

Guide: [Sessions](sessions.md)

## Chat or terminal, your call

Errands open as a chat. The `session_view` setting opens new ones in the agent's own terminal instead, and `guild attach` joins any session from a terminal; it is the same conversation either way.

Guide: [Chat view](sessions.md#chat-view)

## See and ship the changes

Run **Show changes** from `cmd+k` (or the Errand menu) to read the diff. `p` opens the Ship sheet: a commit message, a pull request title and body (or **Draft with AI**), and toggles for commit, push and open PR. Errands track their PR, CI and reviews. When the PR merges the errand closes and is listed as Done ("Merged"); it opens read-only, with **Reopen**.

Guide: [Shipping](shipping.md)

## Keep a to-do list that starts agents

`gd` opens your to-dos. Filter by project or tag and add one with a three-step wizard. Every open to-do offers **Run as errand** (`Enter`: an agent works on it in the background) and **Plan as commission…** (`w`: a master plans it first).

Guide: [To-dos](todos.md)

## Know where the time and money went

`ga` opens Analytics, in tabs: Overview, Delivery, Quality (bugs found after delivery), Costs, Agents, Code, Memory, Questions and Explore. Switch between day, week, month, quarter and year, or copy the hours as CSV for a timesheet. Spend and time are also listed per request, and Explore can group by request or by role (master, builder, reviewer, errand).

![Every Analytics tab, from Overview to Explore](https://raw.githubusercontent.com/nickreck/Guild/master/assets/analytics.gif)

Guide: [Analytics](analytics.md) and [Models and budget](models-and-budget.md)

## Engineer or domain expert

Settings, General asks who you are. An **Engineer** sees key hints everywhere (the hint bar, tooltips, menus, the palette and the Keys tab), and the master raises technical decisions with you. A **Domain expert** sees no key hints, though every key still works, and the master asks only business questions and tells you about technical consequences in plain words.

![Settings, General: switching from Engineer to Domain expert hides the key hints](https://raw.githubusercontent.com/nickreck/Guild/master/assets/audience.gif)

Guide: [Settings](settings.md)

## On your iPhone

The iPhone app works from the same synced repos, once you sign in with GitHub (see [Cloud sync](cloud-sync.md)).

- **Home** lists commissions and errands together. Items that need you come first, then each project, then **Earlier** for finished work, with **Show more**. Filter by Needs me, Working or Done, by kind, by project, or by whose work it is (Mine, Others, or one person). Search finds any item by title, project or person.
- **A commission** is one page: decisions waiting for you, the pieces, the pull request, the agents, the spend against the budget, how involved you want to be, and the activity in plain sentences. **Pause**, **Change budget**, **Cancel** and **Close** are in its menu, and they take effect on the Mac that runs the work.
- **Pieces** can be routed to another model or retried, and the master or a builder can be restarted. Only the commission's owner can **Skip** a piece; the confirmation names the waiting pieces that will go ahead without it.
- **How involved** shows the commission's real dials, in the Mac's wording. Changing one changes only that dial, and the others keep their values. It is read-only when the Mac has not sent its dials, for example an older Mac.
- **A commission's bugs** are listed on its page, and you can file a new one, start its fix (the suggested way first), reopen it or mark it deployed.
- **A commission's pull request** can be marked ready, merged (with a confirmation), have its merge cancelled, be tried again, or be mended. The buttons follow the Mac's real state: Ready shows for a draft, Cancel merge for a merge waiting on checks, and Mend says a Mend run is already working on it while one runs.
- **An errand** shows its cost and pull request, with **Stop** while it works and **Close** in its menu. Once closed, it opens read-only.
- **New** starts a Quick errand with the Mac's choices (project, branch, tool, model, effort, how it runs and name), or a commission. **Compare Claude and Grok** starts the same errand with each tool, both in chat, with the model and effort you pick for each.
- **History** lists finished errands. Open one to read it, **Reopen** brings it back, and **Forget** deletes a closed errand from every device.
- **Ship** commits, pushes and opens a pull request, with a commit message, a title and body, and switches for each step. **Draft with AI** fills in the title and body from your Mac's reply. The changes stay on your Mac; open them there to read them. An errand's pull request can be **merged** from the phone, with a confirmation.
- **Mend a PR** (New) lists a repo's open pull requests, read from GitHub, with their state and labels. Pick one, choose what to fix, add a note and a model, and start a Mend on the Mac you choose. Private repos work once the Guild GitHub App is installed on them.
- **Memory** searches the memories your Macs have synced, read-only.
- **Analytics** shows every tab and period for one of your Macs, for you only. It keeps the last figures, with their age, for when the Mac is offline.
- **To-dos** can be added, edited, marked done, run as an errand or planned as a commission.
- **Settings** choose **Engineer** or **Domain expert** (domain experts see no model names, branches or tool details), and whether you are told about teammates' work. **Your Macs** lists each Mac read-only; nothing on the phone changes a Mac's tools or permissions.
- **Faces** at the top of a page show who else is looking, with a laptop or iPhone glyph.
- **The phone's rule.** The phone creates, changes and deletes only commissions and errands, with their bugs and to-dos. Everything else is read-only: no Mac's settings, Rubrics or Skills pages, and nothing that changes a Mac's sandbox, tools or permission lists.

The app has the Guild icon, and it shows no key hints.

Guide: [Cloud sync](cloud-sync.md)

## And the rest

- **History** (`gh`): closed sessions, with Reopen and Forget.
- **Palette** (`cmd+k`): go to a page or request, or run any action by typing.
- **Memory** (`gm`): search what your agents learned in past sessions.
- **Doctor** (`shift+cmd+o`): checks that git, gh, your agents and memory are ready.
- **Themes**: pick or generate a color scheme in Settings, Appearance.

Guides: [Memory](memory.md), [Settings](settings.md), [Troubleshooting](troubleshooting.md), and the [keyboard cheat sheet](keyboard.md).
